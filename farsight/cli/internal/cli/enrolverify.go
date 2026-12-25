package cli

import (
	"context"
	"errors"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// Enrolment verification (ADR 0024, design D4's "Verifying every enrolment";
// the M3b plan's M3b.6). Once a human has pasted a block that enrols this
// device, the device checks that Google holds what it made: each role's
// exchange at its own provider and its token for its own service account,
// then each of its providers read back as the reader.
//
// install calls it since ADR 0024 M3b.14, once the human's line came back,
// and device add (M3b.16) will. This file imports devicekey, so from M3b.6
// farcast links devicekey; it opens no key and calls none of devicekey's
// watched functions (the custody scan, devicekey/custody_scan_test.go): the
// identities are its caller's.

// enrolmentDeps is what verifyEnrolment reaches Google through, built by its
// caller: kube.NewFederation in a command, kube.NewLoopbackFederation over
// kubetest's fakes in a test. It has no package-level default, so
// refusingdefaults_test.go has no seam to replace for it.
//
// events is told of the two phases, verify.tokens and verify.read_back, and
// of each try that did not pass; nil says nothing.
type enrolmentDeps struct {
	federation *kube.Federation
	events     *eventLog
}

// enrolmentRole is one of this device's roles: its identity, opened by the
// caller, and its provider's ID. A role being enrolled has its identity
// from devicekey.Enrol or the Store's AddRole or OpenForEnrolment; a reader
// already verified has it from the Store's OpenForRead (device add --role
// writer, M3b.16, on a device that holds the reader), whose verification
// then runs again, so that the read-back has the reader's credential.
type enrolmentRole struct {
	identity devicekey.Identity
	provider string
}

// enrolmentIDs are this device's roles. The reader is required, because
// every read-back runs as the reader; the writer is nil on a reader-only
// device.
type enrolmentIDs struct {
	reader enrolmentRole
	writer *enrolmentRole
}

// enrolmentCoordinates are the instance's: the project's ID and number, the
// pool's ID, and the reader's and writer's account IDs (not emails;
// config.ServiceAccountEmail makes those). writerAccount may be "" on a
// reader-only device.
type enrolmentCoordinates struct {
	project, number, pool        string
	readerAccount, writerAccount string
}

// The steps of a verification, as an enrolmentError names them.
const (
	enrolStepExchange      = "exchange"                   // the role's exchange at its provider (STS)
	enrolStepImpersonation = "impersonation"              // generateAccessToken for the role's account (IAM Credentials)
	enrolStepToken         = "exchange and impersonation" // a failure of the role's token that names neither
	enrolStepReadBackRead  = "read-back read"             // the reader's read of the role's provider (IAM's API)
	enrolStepReadBack      = "read-back"                  // the provider read back is not what this device made
)

// enrolmentError is a verification step that failed for one role. Its text
// names the role and the step, then carries err's, which is kube's,
// devicekey's or the settle rule's fixed words and never a body, a token, an
// email, an ID or a number; the settle rule's words say when the step was
// still refused at the settle bound. It unwraps to err, so classified finds
// kube's sentinel through it, and a read-back that answered and does not
// match the kind setup_mismatch, which no other step carries: what is there
// is not this machine's, so waiting or pasting the line again changes
// nothing.
type enrolmentError struct {
	role devicekey.Role
	step string
	err  error
}

func (e *enrolmentError) Error() string {
	return "enrolment verification: the " + e.role.String() + "'s " + e.step + " failed: " + e.err.Error()
}

func (e *enrolmentError) Unwrap() error { return e.err }

// enrolmentInputError is verifyEnrolment's refusal of its own input, before
// anything is sent: its caller's bug. It names the input, never its value,
// and wraps nothing, so its kind is internal and never a cluster kind it
// does not mean. why is fixed words naming no value, or "".
type enrolmentInputError struct {
	field, why string
}

func (e *enrolmentInputError) Error() string {
	msg := "enrolment verification: the " + e.field + " is refused before anything was sent"
	if e.why != "" {
		msg += ": " + e.why
	}
	return msg
}

// enrolmentVerified is what a verification that passed hands its caller
// (ADR 0024 M3b.14, C6): the reader's federated credential, whose exchange
// it ran, for install's read of the project's clusters as the reader before
// the cost question; and how long after its mark the last role's token, and
// the last provider's read-back, came, the settle times install reports.
// The writer's credential is not handed on: the writer is opened again
// after the cost question's consent, from the instance's store, as every
// command opens it (openRole), at the cost of one more exchange.
type enrolmentVerified struct {
	reader           kube.Credential
	tokens, readBack time.Duration
}

// enrolmentStep is one role as verifyEnrolment checks it, from checked input.
type enrolmentStep struct {
	role     devicekey.Role
	as       kube.Identity
	identity devicekey.Identity
	provider string
	audience string
	email    string
}

// verifyEnrolment verifies this device's enrolment (design D4), after the
// human says the paste is done. Its caller opens each role's identity: from
// devicekey.Enrol or the Store's AddRole or OpenForEnrolment for a role
// being enrolled, and from the Store's OpenForRead for a reader already
// verified (device add --role writer, M3b.16), whose verification then runs
// again, its exchange, impersonation and read-back included, so that the
// read-back has the reader's credential.
//
// Before anything is sent it checks its input (enrolmentInputError): a
// federation and a clock; each identity of its slot's role; each role's
// audience, kube.Audience(number, pool, provider), and its account's email;
// a writer's account present and not the reader's; and the writer's
// provider not the reader's. Then, from one mark, since, read from clock
// once the input is checked:
//
//  1. per role, the reader first: its token for its own account, with
//     cluster scopes, through its federated credential, which is one
//     exchange at its provider and one impersonation of its account;
//  2. per role, the reader's first: the reader reads the role's provider
//     back (kube.IAMReader.GetProvider; the writer's credential is never
//     used for it), and devicekey.CheckNamedProvider holds the answer to
//     exactly what this device made: the provider's name, ACTIVE and
//     enabled, no display name and no description, D3's mapping, the
//     role's condition, its one anchor and no intermediate.
//
// Each token and each read runs under the settle rule (settle), every
// step's bound measured from since, as M3a measured each from its setup's
// mark, and each step tried at least once. A failed exchange caches nothing
// in kube, so the next try exchanges again; an impersonation refused after
// an accepted exchange impersonates again with the cached federated token.
// What is tried again is enrolmentRetries'. A read that answered but does
// not match is not tried again: the exchange already passed under the
// settle rule, so no later answer is waited for. The first failure ends the
// verification as an *enrolmentError.
//
// It does not close the enrolment window: its caller calls
// devicekey's EnrolmentVerified for each role once the verification is
// recorded where a resumed command reads it (design §12).
//
// What it returns once every step passed is enrolmentVerified: the reader's
// credential, and the times from the mark to the last token and to the
// last read-back, each read from clock once its steps passed.
func verifyEnrolment(ctx context.Context, deps enrolmentDeps, ids enrolmentIDs, coords enrolmentCoordinates, clock settleClock) (enrolmentVerified, error) {
	steps, err := enrolmentSteps(deps, ids, coords, clock)
	if err != nil {
		return enrolmentVerified{}, err
	}
	since := clock.now()
	deps.events.begin(phaseVerifyTokens, "")
	clock.waiting = deps.events.settling(phaseVerifyTokens)
	var readerCred kube.Credential
	for i, s := range steps {
		cred, err := kube.NewFederatedCredential(deps.federation, s.audience, kube.NewClientIdentity([][]byte{s.identity.LeafDER()}, s.identity.Signer()), s.email, s.as)
		if err != nil {
			return enrolmentVerified{}, &enrolmentError{role: s.role, step: enrolStepToken, err: err}
		}
		tokens, err := kube.TokenSourceFor(cred, kube.ScopesCluster)
		if err != nil {
			return enrolmentVerified{}, &enrolmentError{role: s.role, step: enrolStepToken, err: err}
		}
		if _, err := settle(ctx, clock, since, func() error {
			_, _, err := tokens.Token(ctx)
			return err
		}, enrolmentRetries); err != nil {
			return enrolmentVerified{}, &enrolmentError{role: s.role, step: tokenStep(err), err: err}
		}
		if i == 0 {
			readerCred = cred
		}
	}
	tokensAt := clock.now()
	deps.events.end(phaseVerifyTokens, "")
	deps.events.begin(phaseVerifyReadBack, "")
	clock.waiting = deps.events.settling(phaseVerifyReadBack)
	reader, err := kube.NewIAMReader(readerCred)
	if err != nil {
		return enrolmentVerified{}, &enrolmentError{role: devicekey.Reader, step: enrolStepReadBackRead, err: err}
	}
	for _, s := range steps {
		var answer []byte
		if _, err := settle(ctx, clock, since, func() error {
			var err error
			answer, err = reader.GetProvider(ctx, coords.number, coords.pool, s.provider)
			return err
		}, enrolmentRetries); err != nil {
			return enrolmentVerified{}, &enrolmentError{role: s.role, step: enrolStepReadBackRead, err: err}
		}
		if err := devicekey.CheckNamedProvider(answer, coords.number, coords.pool, s.provider, s.identity.AnchorDER(), s.identity.ID()); err != nil {
			return enrolmentVerified{}, &enrolmentError{role: s.role, step: enrolStepReadBack, err: withKind(kindSetupMismatch, err)}
		}
	}
	verified := enrolmentVerified{reader: readerCred, tokens: tokensAt.Sub(since), readBack: clock.now().Sub(since)}
	deps.events.end(phaseVerifyReadBack, "")
	return verified, nil
}

// enrolmentSteps checks verifyEnrolment's input and gives its roles, the
// reader first.
func enrolmentSteps(deps enrolmentDeps, ids enrolmentIDs, coords enrolmentCoordinates, clock settleClock) ([]enrolmentStep, error) {
	switch {
	case deps.federation == nil:
		return nil, &enrolmentInputError{field: "federation"}
	case clock.now == nil || clock.sleep == nil:
		return nil, &enrolmentInputError{field: "clock"}
	case ids.reader.identity.Role() != devicekey.Reader:
		return nil, &enrolmentInputError{field: "reader's identity", why: "it is not a reader's"}
	case ids.writer != nil && ids.writer.identity.Role() != devicekey.Writer:
		return nil, &enrolmentInputError{field: "writer's identity", why: "it is not a writer's"}
	}
	steps := []enrolmentStep{{role: devicekey.Reader, as: kube.Reader, identity: ids.reader.identity, provider: ids.reader.provider}}
	accounts := []string{coords.readerAccount}
	if ids.writer != nil {
		switch coords.writerAccount {
		case "":
			return nil, &enrolmentInputError{field: "writer's account", why: "it is absent"}
		case coords.readerAccount:
			return nil, &enrolmentInputError{field: "writer's account", why: "it is the reader's"}
		}
		steps = append(steps, enrolmentStep{role: devicekey.Writer, as: kube.Writer, identity: ids.writer.identity, provider: ids.writer.provider})
		accounts = append(accounts, coords.writerAccount)
	}
	for i := range steps {
		s := &steps[i]
		aud, err := kube.Audience(coords.number, coords.pool, s.provider)
		if err != nil {
			return nil, &enrolmentInputError{field: s.role.String() + "'s audience", why: err.Error()}
		}
		email, err := config.ServiceAccountEmail(accounts[i], coords.project)
		if err != nil {
			return nil, &enrolmentInputError{field: s.role.String() + "'s account", why: err.Error()}
		}
		s.audience, s.email = aud, email
	}
	if len(steps) == 2 && steps[1].provider == steps[0].provider {
		return nil, &enrolmentInputError{field: "writer's provider", why: "it is the reader's"}
	}
	return steps, nil
}

// tokenStep is the step of a role's token that err names: the exchange or
// the impersonation, by the *kube.FederationError it carries, and otherwise
// both.
func tokenStep(err error) string {
	var fe *kube.FederationError
	if errors.As(err, &fe) {
		switch fe.Step {
		case kube.StepExchange:
			return enrolStepExchange
		case kube.StepImpersonate:
			return enrolStepImpersonation
		}
	}
	return enrolStepToken
}

// enrolmentRetries is the settle rule's again for verifyEnrolment: whether a
// refused step is tried again. IAM applies a paste over time: in M3a's walk
// a new binding's first impersonation was accepted from its first try
// (within 3 to 4 s of its mark) up to 78 to 79 s after it (design §6, the
// walk's note). M3a's rounds polled every error again within the bound,
// stopping early only when kube refused to send a request for its
// credential or its endpoint (kube.ErrCredentialInvalid,
// kube.ErrEndpointRefused). This keeps M3a's retrying of refusals within
// the bound, except that kube.ErrUnreadable and kube.ErrUnsafeEnvironment,
// which M3a's rounds polled again, are final here, because no IAM change
// turns them: the first is an answer kube could not use, the second a
// process environment under which kube sends nothing, and IAM applying the
// paste changes neither.
//
// Tried again, until the bound: an exchange or an impersonation refused
// (kube.ErrTokenRefused), the TLS alerts handshake_failure and decrypt_error
// at STS among them; no answer (kube.ErrUnreachable), an alert at IAM
// Credentials or IAM's API, and kube's own 30 s cap on one call, among them;
// and IAM's API refusing the read while the reader's pool viewer grant
// applies (kube.ErrIAMRefused). Not tried again: a request kube refused to
// build or send (kube.ErrCredentialInvalid, kube.ErrEndpointRefused,
// kube.ErrUnsafeEnvironment), an answer it could not use (kube.ErrUnreadable),
// and anything else. The verification's own context ending stops it too:
// settle reads the context after every refused try.
func enrolmentRetries(err error) bool {
	for _, final := range []error{kube.ErrCredentialInvalid, kube.ErrEndpointRefused, kube.ErrUnsafeEnvironment, kube.ErrUnreadable} {
		if errors.Is(err, final) {
			return false
		}
	}
	return errors.Is(err, kube.ErrTokenRefused) || errors.Is(err, kube.ErrUnreachable) || errors.Is(err, kube.ErrIAMRefused)
}
