package cli

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// Error kinds: a closed, stable set, carried in every JSON error envelope and
// in every section error of a world document (farsight/cli/README.md, "Error
// kinds"). A reader tells "no tunnel" from "no kernel" from "the reader's key
// was refused" by these, never by parsing prose — so a kind, once shipped,
// keeps its meaning, and a new failure gets a new kind rather than a reused
// one.
//
// There is no "usage" kind: a usage error, a flag that does not parse and an
// unknown command exit 2 with prose on stderr and no envelope at all.
const (
	kindRecordUnreadable   = "record_unreadable"
	kindNotFound           = "not_found"
	kindNotConnected       = "not_connected"
	kindTunnelUnreachable  = "tunnel_unreachable"
	kindKernelAbsent       = "kernel_absent"
	kindNotCheckpointed    = "not_checkpointed"
	kindVersionSkew        = "version_skew"
	kindCredentialMissing  = "credential_missing"
	kindCredentialRefused  = "credential_refused"
	kindCredentialExpired  = "credential_expired"
	kindUnsafeEnvironment  = "unsafe_environment"
	kindEndpointRefused    = "endpoint_refused"
	kindClusterUnreachable = "cluster_unreachable"
	kindUnauthorized       = "unauthorized"
	kindForbidden          = "forbidden"
	kindClusterRejected    = "cluster_rejected"
	kindCreateUnfinished   = "create_unfinished"
	kindClusterFailed      = "cluster_failed"
	kindClusterForeign     = "cluster_foreign"
	kindDocumentUnreadable = "document_unreadable"
	kindRolloutStalled     = "rollout_stalled"
	kindPlanChanged        = "plan_changed"
	kindLineRefused        = "line_refused"
	kindSetupMismatch      = "setup_mismatch"
	kindNameTaken          = "name_taken"
	kindInstallPending     = "install_pending"
	kindInstallState       = "install_state"
	kindPendingUnrecorded  = "pending_unrecorded"
	kindBucketHoldsData    = "bucket_holds_data"
	kindRunInProgress      = "run_in_progress"
	kindTimeout            = "timeout"
	kindInternal           = output.KindInternal
)

// errorKinds is the whole set, in the order the README lists it. A test holds
// the README and this list to each other.
var errorKinds = []string{
	kindRecordUnreadable, kindNotFound, kindNotConnected, kindTunnelUnreachable,
	kindKernelAbsent, kindNotCheckpointed, kindVersionSkew,
	kindCredentialMissing, kindCredentialRefused, kindCredentialExpired, kindUnsafeEnvironment, kindEndpointRefused,
	kindClusterUnreachable, kindUnauthorized, kindForbidden, kindClusterRejected,
	// install's, of the instance's cluster at Google (2026-12-24), so the
	// FarSight app tells a create that may still finish from one that timed
	// out or failed, and a cluster install cannot finish from one to look at
	// again, without reading prose. The third (2026-12-30) is a cluster of its
	// name that this install did not make: the app must not send its reader to
	// a release, which deletes the cluster of that name.
	kindCreateUnfinished, kindClusterFailed, kindClusterForeign,
	kindDocumentUnreadable, kindRolloutStalled, kindPlanChanged,
	// install's own (2026-12-23), so the FarSight app tells a line to paste
	// again from a setup that can never verify, and a taken name from an
	// install to go on with, without reading prose.
	kindLineRefused, kindSetupMismatch, kindNameTaken, kindInstallPending, kindInstallState, kindPendingUnrecorded,
	// release's own (2026-12-24), so the FarSight app offers to copy the data
	// out or to destroy it with the instance, without reading prose.
	kindBucketHoldsData,
	// install's and release's (2026-12-30): another farcast is at work on the
	// instance, so there is nothing to put right, only to look again.
	kindRunInProgress,
	kindTimeout, kindInternal,
}

// retiredKinds were shipped and are emitted no longer (ADR 0023 M2;
// not_migrated at M2.9a). A new kind never takes one of these names.
var retiredKinds = []string{"kubectl_missing", "kubectl_failed", "gcloud_mismatch", "gcloud_signed_out", "auth_tool_missing", "not_migrated"}

// kindError is an error that names its kind. It wraps, so whatever it wraps
// can still be matched, and its text is exactly the wrapped error's: giving an
// error a kind never changes what an operator reads.
type kindError struct {
	kind string
	err  error
}

func (e *kindError) Error() string     { return e.err.Error() }
func (e *kindError) Unwrap() error     { return e.err }
func (e *kindError) ErrorKind() string { return e.kind }

// withKind gives err a kind. A nil error stays nil.
func withKind(kind string, err error) error {
	if err == nil {
		return nil
	}
	return &kindError{kind: kind, err: err}
}

// kindOf is the kind err names anywhere in its chain, or internal.
func kindOf(err error) string { return output.KindOf(err) }

// classified is err with the kinds the router can infer for a command that
// did not name one: an instance with no record on this machine is not_found,
// a blank installer key refused where it is loaded is credential_missing,
// and a failure clusterKind knows (the in-process cluster client's, and the
// refusals of openCluster) carries that kind. Everything else unnamed is
// internal.
func classified(err error) error {
	if err == nil {
		return nil
	}
	var k output.Kinded
	if errors.As(err, &k) {
		return err
	}
	if errors.Is(err, config.ErrNoInstanceRecord) {
		return withKind(kindNotFound, err)
	}
	if errors.Is(err, config.ErrNoServiceAccountKey) || errors.Is(err, storage.ErrReaderRoute) || errors.Is(err, storage.ErrWriterRoute) {
		// ADR 0024 M3b.2: the kind loadInstallerKey's refusal of a blank key
		// names. Since ADR 0024 M3b.10 nothing outside loadInstallerKey
		// calls config's LoadInstanceCredentials (release and the storage
		// and secret commands loaded the key themselves until then), so
		// this arm is kept as defence, and no shipped path reaches it.
		// ADR 0024 M3b.7, M3b.11: storage.Open's refusal of a writer's
		// session with the writer on any route but the Google-made-key
		// route and the certificate route is the kind googleWriterRefused's
		// names, and its refusal of a read with the reader on any route but
		// the uploaded-key route and the certificate route the kind
		// openRole's refusal of that reader names. Each is the second layer
		// of a refusal the cli makes first.
		return withKind(kindCredentialMissing, err)
	}
	if kind := clusterKind(err); kind != "" {
		return withKind(kind, err)
	}
	return err
}

// clusterKind is the kind of a failed cluster call (ADR 0023 M2.4, design
// §8.1), or "" when err is none it knows.
//
// Every kind is found with errors.Is or errors.As, never by matching a
// message, and the order is significant: an attempt that ran out of time
// is a timeout even though it also failed to reach the server; a refusal
// before anything was sent comes before anything the server said; and a
// kind a command named itself comes after every sentinel, so a cluster
// failure is never read as a kind that means something else.
//
// IAM's API refusing a read of the instance's providers (kube.ErrIAMRefused,
// ADR 0024 M3b.6) is mapped as the cluster API's answers are, row by row: a
// refusal whose *kube.FederationError carries 401 is unauthorized, in
// tkube.ErrUnauthorized's row, and one that carries 403 forbidden, in
// tkube.ErrForbidden's, wherever they stand in the chain; any other is
// cluster_rejected, in *kube.APIError's row. So a chain that holds an IAM
// refusal and an error of another row has the kind it would have with a
// cluster API answer of the same status in the refusal's place. It comes
// after kube.ErrUnreachable, so an IAM read that got no answer stays
// cluster_unreachable.
func clusterKind(err error) string {
	var ae *kube.APIError
	var k output.Kinded
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, kube.ErrTimedOut):
		return kindTimeout
	case errors.Is(err, errCredentialMissing), errors.Is(err, kube.ErrCredentialInvalid):
		return kindCredentialMissing
	case errors.Is(err, kube.ErrUnsafeEnvironment):
		return kindUnsafeEnvironment
	case errors.Is(err, kube.ErrEndpointRefused):
		return kindEndpointRefused
	case errors.Is(err, kube.ErrTokenRefused):
		return kindCredentialRefused
	case errors.Is(err, kube.ErrUnreachable):
		return kindClusterUnreachable
	case errors.Is(err, tkube.ErrUnauthorized), iamRefusedWith(err, http.StatusUnauthorized):
		return kindUnauthorized
	case errors.Is(err, tkube.ErrForbidden), iamRefusedWith(err, http.StatusForbidden):
		return kindForbidden
	case errors.Is(err, kube.ErrUnreadable):
		return kindDocumentUnreadable
	case errors.Is(err, kube.ErrRolloutStalled):
		return kindRolloutStalled
	case errors.Is(err, kube.ErrRefusedDocument):
		// A document farcast rendered and its own checks refused: a bug in
		// farcast, not a cluster's answer.
		return kindInternal
	case errors.As(err, &ae), errors.Is(err, kube.ErrIAMRefused):
		// Any other IAM refusal, and one that carries no status, is a
		// rejection, as a cluster API answer of another status is.
		return kindClusterRejected
	case errors.Is(err, errCredentialExpired):
		// ADR 0024 M3b.12: a role's anchor on this machine that has expired
		// (openRole), which a human paste renews. farcast tells it before
		// anything is sent, so it is no answer of Google's.
		return kindCredentialExpired
	case errors.As(err, &k):
		return k.ErrorKind()
	}
	return ""
}

// iamRefusedWith reports whether err's chain, joined errors included, holds
// a *kube.FederationError that wraps kube.ErrIAMRefused and carries status.
func iamRefusedWith(err error, status int) bool {
	return slices.Contains(iamRefusedStatuses(err, nil), status)
}

// iamRefusedStatuses appends to into the status of every
// *kube.FederationError in err's chain, joined errors included, that wraps
// kube.ErrIAMRefused.
func iamRefusedStatuses(err error, into []int) []int {
	if fe, ok := err.(*kube.FederationError); ok && errors.Is(fe, kube.ErrIAMRefused) {
		into = append(into, fe.Status)
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		if next := u.Unwrap(); next != nil {
			into = iamRefusedStatuses(next, into)
		}
	case interface{ Unwrap() []error }:
		for _, next := range u.Unwrap() {
			into = iamRefusedStatuses(next, into)
		}
	}
	return into
}

// tunnelKind is the kind of a failed read through the FatLine tunnel.
func tunnelKind(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return kindTimeout
	}
	var k output.Kinded
	if errors.As(err, &k) {
		return k.ErrorKind()
	}
	return kindTunnelUnreachable
}
