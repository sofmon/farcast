package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// enrolProject and enrolNumber are the verification tests' project.
const (
	enrolProject = "proj-enrol1"
	enrolNumber  = "246813579024"
)

// enrolClock is a settle clock that moves only when the code sleeps, by the
// wait asked, and never sleeps. onSleep, when set, runs at the n-th sleep
// (from 1) before the clock moves, as an IAM change that applies while the
// code waits; a sleep under an ended context returns its error, as the wall
// clock's does.
type enrolClock struct {
	t       time.Time
	nows    int
	sleeps  int
	onSleep func(n int)
}

func (c *enrolClock) clock() settleClock {
	return settleClock{
		now: func() time.Time { c.nows++; return c.t },
		sleep: func(ctx context.Context, d time.Duration) error {
			c.sleeps++
			if c.onSleep != nil {
				c.onSleep(c.sleeps)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			c.t = c.t.Add(d)
			return nil
		},
	}
}

// elapsed is how far the clock moved from settleT0.
func (c *enrolClock) elapsed() time.Duration { return c.t.Sub(settleT0) }

// enrolFixture is a device enrolled by devicekey into a temporary directory,
// its instance's coordinates, drawn, and kubetest's federation holding
// nothing yet: a test adds what Google is to hold. Index 0 is the reader,
// 1 the writer when there is one.
type enrolFixture struct {
	fake      *kubetest.Federation
	fed       *kube.Federation
	roles     []devicekey.Identity
	providers []string
	emails    []string
	coords    enrolmentCoordinates
	clock     *enrolClock
}

// enrolSetup is how newEnrolFixture makes one.
type enrolSetup struct {
	writer bool
	opts   []kubetest.FederationOption
	// sts and iamAPI are the STS and IAM API addresses the device dials;
	// the fake's own when nil.
	sts, iamAPI func(t *testing.T, fake *kubetest.Federation) string
}

func newEnrolFixture(t *testing.T, s enrolSetup) *enrolFixture {
	t.Helper()
	roles := []devicekey.Role{devicekey.Reader}
	if s.writer {
		roles = append(roles, devicekey.Writer)
	}
	_, ids, err := devicekey.Enrol(rand.Reader, filepath.Join(t.TempDir(), "identity"), roles, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	draw := func(kind devicekey.ObjectKind) string {
		id, err := devicekey.NewObjectID(kind, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	f := &enrolFixture{
		fake:  kubetest.NewFederation(t, s.opts...),
		roles: ids,
		coords: enrolmentCoordinates{
			project: enrolProject, number: enrolNumber, pool: draw(devicekey.PoolID),
			readerAccount: draw(devicekey.ServiceAccountID), writerAccount: draw(devicekey.ServiceAccountID),
		},
		clock: &enrolClock{t: settleT0},
	}
	for i := range ids {
		f.providers = append(f.providers, draw(devicekey.ProviderID))
		account := f.coords.readerAccount
		if i == 1 {
			account = f.coords.writerAccount
		}
		email, err := config.ServiceAccountEmail(account, enrolProject)
		if err != nil {
			t.Fatal(err)
		}
		f.emails = append(f.emails, email)
	}
	sts, iamAPI := f.fake.STSAddr(), f.fake.IAMAPIAddr()
	if s.sts != nil {
		sts = s.sts(t, f.fake)
	}
	if s.iamAPI != nil {
		iamAPI = s.iamAPI(t, f.fake)
	}
	if f.fed, err = kube.NewLoopbackFederation(sts, f.fake.IAMAddr(), iamAPI, f.fake.Roots()); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *enrolFixture) hex(i int) string { return f.roles[i].ID().Hex() }

// provide adds role i's provider in D3's shape; bind binds role i to its own
// account; all does each for every role and grants the reader's account the
// pool viewer role; allBut does all of that but skip: "provider <i>",
// "binding <i>" or "viewer".
func (f *enrolFixture) provide(i int) {
	f.fake.AddProvider(enrolNumber, f.coords.pool, f.providers[i], f.roles[i].AnchorDER(), f.hex(i))
}
func (f *enrolFixture) bind(i int) { f.fake.Bind(f.hex(i), f.emails[i]) }
func (f *enrolFixture) all()       { f.allBut("") }
func (f *enrolFixture) allBut(skip string) {
	for i := range f.roles {
		if skip != "provider "+strconv.Itoa(i) {
			f.provide(i)
		}
		if skip != "binding "+strconv.Itoa(i) {
			f.bind(i)
		}
	}
	if skip != "viewer" {
		f.fake.GrantPoolViewer(f.emails[0])
	}
}

// d3 is role i's provider as AddProvider stores it, for SetProvider to vary.
func (f *enrolFixture) d3(i int) kubetest.ProviderSpec {
	return kubetest.ProviderSpec{
		Anchors:   [][]byte{f.roles[i].AnchorDER()},
		Mapping:   map[string]string{"google.subject": "assertion.issuer.dn.cn"},
		Condition: devicekey.AttributeCondition(f.roles[i].ID()),
	}
}

func (f *enrolFixture) set(i int, p kubetest.ProviderSpec) {
	f.fake.SetProvider(enrolNumber, f.coords.pool, f.providers[i], p)
}

func (f *enrolFixture) ids() enrolmentIDs {
	ids := enrolmentIDs{reader: enrolmentRole{identity: f.roles[0], provider: f.providers[0]}}
	if len(f.roles) == 2 {
		ids.writer = &enrolmentRole{identity: f.roles[1], provider: f.providers[1]}
	}
	return ids
}

func (f *enrolFixture) verify(ctx context.Context) error {
	_, err := verifyEnrolment(ctx, enrolmentDeps{federation: f.fed}, f.ids(), f.coords, f.clock.clock())
	return err
}

// secrets is every value no verification error may quote: the coordinates,
// the providers, the accounts' emails, the role IDs, and the fake's tokens,
// which all begin "kubetest-".
func (f *enrolFixture) secrets() []string {
	out := []string{f.coords.project, f.coords.number, f.coords.pool, f.coords.readerAccount, f.coords.writerAccount, "kubetest-"}
	out = append(out, f.providers...)
	out = append(out, f.emails...)
	for i := range f.roles {
		out = append(out, f.hex(i))
	}
	return out
}

// quotesNothing fails t if err's text holds any of secrets.
func quotesNothing(t *testing.T, err error, secrets []string) {
	t.Helper()
	for _, s := range secrets {
		if s != "" && strings.Contains(err.Error(), s) {
			t.Errorf("the error quotes a value (%d bytes) it must not", len(s))
		}
	}
}

// exchanges is how many exchanges the STS fake saw at role i's audience; -1
// when it has none.
func (f *enrolFixture) exchanges(i int) int {
	aud, err := kube.Audience(enrolNumber, f.coords.pool, f.providers[i])
	if err != nil {
		return -1
	}
	n := 0
	for _, r := range f.fake.Requests() {
		if r.Server == "sts" && r.Form.Get("audience") == aud {
			n++
		}
	}
	return n
}

// impersonations is how many generateAccessToken requests IAM Credentials
// saw with role i's federated token, for the account whose email is email.
func (f *enrolFixture) impersonations(i int, email string) int {
	n := 0
	for _, r := range f.fake.Requests() {
		if r.Server == "iam" && r.As == f.hex(i) && strings.Contains(r.Path, "/"+email+":") {
			n++
		}
	}
	return n
}

// reads is how many reads IAM's API saw of role i's provider.
func (f *enrolFixture) reads(i int) int {
	n := 0
	for _, r := range f.fake.Requests() {
		if r.Server == "iamapi" && strings.HasSuffix(r.Path, "/providers/"+f.providers[i]) {
			n++
		}
	}
	return n
}

// TestVerifyEnrolmentPasses: a reader-and-writer device and a reader-only
// device, whose objects Google holds as the device made them, verify at the
// first try of every step. Each role is exchanged once, at its own
// provider's audience with its own leaf alone, and impersonates its own
// account once with the cluster's scopes; the read-back reads each provider
// once, the reader's first, every read as the reader's account, and its
// token is the reader's: the writer is never exchanged or impersonated for
// it. The clock is read three times: the mark, once the tokens passed, and
// once the read-backs passed (ADR 0024 M3b.14, C6). What it hands on is the
// reader's federated credential, for its own account, and the two settle
// times, each from the mark by the fake clock: none here, and, where the
// reader's binding lands at the second wait and its pool viewer grant at
// the third, 15 s to the last token and 20 s to the last read-back.
func TestVerifyEnrolmentPasses(t *testing.T) {
	for _, writer := range []bool{true, false} {
		name := "reader-only"
		if writer {
			name = "reader-and-writer"
		}
		t.Run(name, func(t *testing.T) {
			f := newEnrolFixture(t, enrolSetup{writer: writer})
			f.all()
			if err := f.verify(t.Context()); err != nil {
				t.Fatalf("verification: %v", err)
			}
			if f.clock.sleeps != 0 || f.clock.nows != 3 {
				t.Errorf("the clock was read %d times and slept %d; want three reads, the mark and each step's end, and no sleep", f.clock.nows, f.clock.sleeps)
			}

			var gets []string
			for _, r := range f.fake.Requests() {
				switch r.Server {
				case "sts":
					i := slices.IndexFunc(f.roles, func(id devicekey.Identity) bool {
						return len(r.PeerCertificates) == 1 && string(r.PeerCertificates[0]) == string(id.LeafDER())
					})
					if i < 0 {
						t.Error("an exchange presented something other than one of the device's leaves, alone")
					} else if aud, _ := kube.Audience(enrolNumber, f.coords.pool, f.providers[i]); r.Form.Get("audience") != aud {
						t.Errorf("the %s's leaf was exchanged at another audience", f.roles[i].Role())
					}
				case "iamapi":
					if r.As != f.emails[0] {
						t.Error("IAM's API was read as an account other than the reader's")
					}
					gets = append(gets, r.Path)
				default:
					if r.PeerCertificates != nil {
						t.Errorf("a request at %s carried a client certificate", r.Server)
					}
				}
			}
			for i := range f.roles {
				if n := f.exchanges(i); n != 1 {
					t.Errorf("the %s was exchanged %d times; want once", f.roles[i].Role(), n)
				}
			}
			var want []string
			for i := range f.roles {
				want = append(want, "/v1/projects/"+enrolNumber+"/locations/global/workloadIdentityPools/"+f.coords.pool+"/providers/"+f.providers[i])
			}
			if !slices.Equal(gets, want) {
				t.Errorf("IAM's API saw %d reads; want one of each provider, the reader's first", len(gets))
			}
			type token struct{ role, email, scopes string }
			var tokens, wantTokens []token
			for _, sa := range f.fake.ServiceAccountTokens() {
				tokens = append(tokens, token{sa.RoleID, sa.Email, strings.Join(sa.Scopes, " ")})
			}
			cluster := strings.Join(kube.ScopesCluster.List(), " ")
			for i := range f.roles {
				wantTokens = append(wantTokens, token{f.hex(i), f.emails[i], cluster})
			}
			wantTokens = append(wantTokens, token{f.hex(0), f.emails[0], strings.Join(kube.TokenScopes(), " ")}) // the read-back's
			cmp := func(a, b token) int { return strings.Compare(a.role+a.email+a.scopes, b.role+b.email+b.scopes) }
			slices.SortFunc(tokens, cmp)
			slices.SortFunc(wantTokens, cmp)
			if !slices.Equal(tokens, wantTokens) {
				t.Errorf("IAM Credentials issued %d tokens, not one per role for its own account and the reader's for the read-back", len(tokens))
			}
			// What it hands on, from a second verification.
			v, err := verifyEnrolment(t.Context(), enrolmentDeps{federation: f.fed}, f.ids(), f.coords, f.clock.clock())
			if err != nil {
				t.Fatalf("verification again: %v", err)
			}
			if !v.reader.Federated() || v.reader.Role() != kube.Reader || v.reader.Email != f.emails[0] {
				t.Errorf("it handed on a credential (federated %t, role %q) that is not the reader's own", v.reader.Federated(), v.reader.Role())
			}
			if v.tokens != 0 || v.readBack != 0 {
				t.Errorf("it took %s to the tokens and %s to the read-backs; want none, every step at its first try", v.tokens, v.readBack)
			}
		})
	}
	t.Run("its settle times", func(t *testing.T) {
		f := newEnrolFixture(t, enrolSetup{writer: true})
		f.provide(0)
		f.provide(1)
		f.bind(1)
		f.clock.onSleep = func(n int) {
			switch n {
			case 2:
				f.bind(0)
			case 3:
				f.fake.GrantPoolViewer(f.emails[0])
			}
		}
		v, err := verifyEnrolment(t.Context(), enrolmentDeps{federation: f.fed}, f.ids(), f.coords, f.clock.clock())
		if err != nil {
			t.Fatalf("verification: %v", err)
		}
		if v.tokens != 15*time.Second || v.readBack != 20*time.Second {
			t.Errorf("it took %s to the tokens and %s to the read-backs; want 15s and 20s", v.tokens, v.readBack)
		}
		if v.reader.Email != f.emails[0] || v.reader.Role() != kube.Reader {
			t.Error("it handed on a credential that is not the reader's own")
		}
	})
}

// TestVerifyEnrolmentNamesTheFailure: each way Google may hold other than
// what the device made fails, naming the role and the step, with kube's
// sentinel and so its kind where kube refused, and devicekey's field where
// the read-back did not match, whose kind is setup_mismatch and no other
// step's; a refusal is tried again to the settle bound
// (13 tries) and says so, and neither a read-back that answered nor the
// writer's read-back read that IAM answered unusably, after the reader's
// passed, is tried again. No error quotes a value.
func TestVerifyEnrolmentNamesTheFailure(t *testing.T) {
	stranger := func(t *testing.T) []byte {
		_, ids, err := devicekey.Enrol(rand.Reader, filepath.Join(t.TempDir(), "stranger"), []devicekey.Role{devicekey.Reader}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return ids[0].AnchorDER()
	}
	const (
		reader = devicekey.Reader
		writer = devicekey.Writer
	)
	// varied is the clean state, with role i's provider replaced by D3's
	// shape as vary changes it.
	varied := func(i int, vary func(t *testing.T, f *enrolFixture, p *kubetest.ProviderSpec)) func(*testing.T, *enrolFixture) {
		return func(t *testing.T, f *enrolFixture) {
			f.all()
			p := f.d3(i)
			vary(t, f, &p)
			f.set(i, p)
		}
	}
	for _, c := range []struct {
		name     string
		setup    func(t *testing.T, f *enrolFixture)
		role     devicekey.Role
		step     string
		sentinel error  // nil: no kube sentinel
		kind     string // the router's kind
		words    string // in the text
		tries    func(f *enrolFixture) int
		want     int // tries; 13 at the bound
	}{
		{"reader's provider absent", func(_ *testing.T, f *enrolFixture) { f.allBut("provider 0") },
			reader, enrolStepExchange, kube.ErrTokenRefused, kindCredentialRefused, "invalid_target",
			func(f *enrolFixture) int { return f.exchanges(0) }, 13},
		{"writer's provider absent", func(_ *testing.T, f *enrolFixture) { f.allBut("provider 1") },
			writer, enrolStepExchange, kube.ErrTokenRefused, kindCredentialRefused, "invalid_target",
			func(f *enrolFixture) int { return f.exchanges(1) }, 13},
		{"reader's binding absent", func(_ *testing.T, f *enrolFixture) { f.allBut("binding 0") },
			reader, enrolStepImpersonation, kube.ErrTokenRefused, kindCredentialRefused, "403 Forbidden",
			func(f *enrolFixture) int { return f.impersonations(0, f.emails[0]) }, 13},
		{"writer's binding absent", func(_ *testing.T, f *enrolFixture) { f.allBut("binding 1") },
			writer, enrolStepImpersonation, kube.ErrTokenRefused, kindCredentialRefused, "403 Forbidden",
			func(f *enrolFixture) int { return f.impersonations(1, f.emails[1]) }, 13},
		{"writer bound to the reader's account", func(_ *testing.T, f *enrolFixture) {
			f.allBut("binding 1")
			f.fake.Bind(f.hex(1), f.emails[0])
		}, writer, enrolStepImpersonation, kube.ErrTokenRefused, kindCredentialRefused, "403 Forbidden",
			func(f *enrolFixture) int { return f.impersonations(1, f.emails[1]) }, 13},
		{"pool viewer grant absent", func(_ *testing.T, f *enrolFixture) { f.allBut("viewer") },
			reader, enrolStepReadBackRead, kube.ErrIAMRefused, kindForbidden, "403 Forbidden",
			func(f *enrolFixture) int { return f.reads(0) }, 13},
		// The writer's provider alone answers with a display name over 1 MiB,
		// so both tokens and the reader's read pass, and the writer's read
		// alone is unreadable (kube.ErrUnreadable at StepProviderGet), a final
		// error: the writer's read-back read, once.
		{"writer's provider read unreadable", varied(1, func(_ *testing.T, _ *enrolFixture, p *kubetest.ProviderSpec) {
			p.DisplayName = strings.Repeat("x", 1<<20+1)
		}), writer, enrolStepReadBackRead, kube.ErrUnreadable, kindDocumentUnreadable, "without a usable provider read",
			func(f *enrolFixture) int { return f.reads(1) }, 1},
		{"reader's trust store holds a second anchor", varied(0, func(t *testing.T, _ *enrolFixture, p *kubetest.ProviderSpec) {
			p.Anchors = append(p.Anchors, stranger(t))
		}), reader, enrolStepReadBack, nil, kindSetupMismatch, "trust store", func(f *enrolFixture) int { return f.reads(0) }, 1},
		{"writer's trust store holds a second anchor", varied(1, func(t *testing.T, _ *enrolFixture, p *kubetest.ProviderSpec) {
			p.Anchors = append(p.Anchors, stranger(t))
		}), writer, enrolStepReadBack, nil, kindSetupMismatch, "trust store", func(f *enrolFixture) int { return f.reads(1) }, 1},
		{"a condition that names more than its ID, holding for it", varied(0, func(t *testing.T, f *enrolFixture, p *kubetest.ProviderSpec) {
			other, err := devicekey.NewRoleID(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			p.Condition += " || assertion.subject.dn.cn == '" + other.Hex() + "'"
			p.HoldsFor = f.hex(0)
		}), reader, enrolStepReadBack, nil, kindSetupMismatch, "attribute condition", func(f *enrolFixture) int { return f.reads(0) }, 1},
		{"another mapping", varied(1, func(_ *testing.T, _ *enrolFixture, p *kubetest.ProviderSpec) {
			p.Mapping = map[string]string{"google.subject": "assertion.subject.dn.cn"}
		}), writer, enrolStepReadBack, nil, kindSetupMismatch, "attribute mapping", func(f *enrolFixture) int { return f.reads(1) }, 1},
		{"a display name", varied(0, func(_ *testing.T, f *enrolFixture, p *kubetest.ProviderSpec) {
			p.DisplayName = f.providers[0]
		}), reader, enrolStepReadBack, nil, kindSetupMismatch, "display name", func(f *enrolFixture) int { return f.reads(0) }, 1},
		{"a description", varied(1, func(_ *testing.T, _ *enrolFixture, p *kubetest.ProviderSpec) {
			p.Description = "x"
		}), writer, enrolStepReadBack, nil, kindSetupMismatch, "description", func(f *enrolFixture) int { return f.reads(1) }, 1},
		{"an intermediate", varied(0, func(t *testing.T, _ *enrolFixture, p *kubetest.ProviderSpec) {
			p.Intermediates = [][]byte{stranger(t)}
		}), reader, enrolStepReadBack, nil, kindSetupMismatch, "intermediate certificates", func(f *enrolFixture) int { return f.reads(0) }, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newEnrolFixture(t, enrolSetup{writer: true})
			c.setup(t, f)
			err := f.verify(t.Context())
			var ee *enrolmentError
			if !errors.As(err, &ee) {
				t.Fatalf("got %v; want an enrolmentError", err)
			}
			if ee.role != c.role || ee.step != c.step {
				t.Errorf("the failure names the %s's %s; want the %s's %s", ee.role, ee.step, c.role, c.step)
			}
			if c.sentinel != nil && !errors.Is(err, c.sentinel) {
				t.Errorf("%v does not carry kube's sentinel", err)
			}
			if kind := kindOf(classified(err)); kind != c.kind {
				t.Errorf("its kind is %s, want %s", kind, c.kind)
			}
			msg := err.Error()
			wantStart := "enrolment verification: the " + c.role.String() + "'s " + c.step + " failed: "
			if !strings.HasPrefix(msg, wantStart) || !strings.Contains(msg, c.words) {
				t.Errorf("the text %q does not begin %q and name %q", msg, wantStart, c.words)
			}
			bound := c.want == 13
			got := errors.As(err, new(*settleExpired))
			says := strings.Contains(msg, "still refused at the settle bound of 10 minutes: ")
			if got != bound || says != bound {
				t.Errorf("at the settle bound: %v, and the text says so: %v; want %v", got, says, bound)
			}
			if n := c.tries(f); n != c.want {
				t.Errorf("the failing step was tried %d times, want %d", n, c.want)
			}
			if wantSleeps := c.want - 1; f.clock.sleeps != wantSleeps {
				t.Errorf("%d sleeps, want %d", f.clock.sleeps, wantSleeps)
			}
			quotesNothing(t, err, f.secrets())
		})
	}
}

// TestVerifyEnrolmentSettles: the settle rule as verifyEnrolment applies it.
// A binding that applies while the code waits after its 3rd try is accepted
// at the 4th, 35 s after the mark; every step's bound runs from the one mark
// taken when the verification starts, so a writer, or the read-back's read,
// still refused after the reader's token took 435 s is tried 6 times, not
// 13; a step refused to the bound is tried 13 times; a refusal no IAM change
// turns stops at its first try, at the token or at the read-back's read;
// and an ended context stops the verification at once, while a token or
// the read-back's read settles, or between the last token and the
// read-back's first read, its error matching the context's and the step's,
// a deadline's kind timeout. No error quotes a value.
func TestVerifyEnrolmentSettles(t *testing.T) {
	t.Run("late binding", func(t *testing.T) {
		f := newEnrolFixture(t, enrolSetup{writer: true})
		f.all()
		f.fake.Unbind(f.hex(1), f.emails[1])
		f.clock.onSleep = func(n int) {
			if n == 3 {
				f.bind(1)
			}
		}
		if err := f.verify(t.Context()); err != nil {
			t.Fatalf("verification: %v", err)
		}
		if n := f.impersonations(1, f.emails[1]); n != 4 || f.clock.elapsed() != 35*time.Second || f.exchanges(1) != 1 {
			t.Errorf("the writer impersonated %d times, exchanged %d, in %v; want 4, once, in 35s", n, f.exchanges(1), f.clock.elapsed())
		}
	})
	t.Run("one mark", func(t *testing.T) {
		f := newEnrolFixture(t, enrolSetup{writer: true})
		f.all()
		f.fake.Unbind(f.hex(0), f.emails[0])
		f.fake.Unbind(f.hex(1), f.emails[1])
		f.clock.onSleep = func(n int) {
			if n == 10 {
				f.bind(0)
			}
		}
		err := f.verify(t.Context())
		var ee *enrolmentError
		if !errors.As(err, &ee) || ee.role != devicekey.Writer || ee.step != enrolStepImpersonation || !errors.As(err, new(*settleExpired)) {
			t.Fatalf("got %v; want the writer's impersonation at the bound", err)
		}
		if r, w := f.impersonations(0, f.emails[0]), f.impersonations(1, f.emails[1]); r != 11 || w != 6 || f.clock.elapsed() != 570*time.Second {
			t.Errorf("the reader impersonated %d times, the writer %d, ending %v after the mark; want 11, 6 and 570s", r, w, f.clock.elapsed())
		}
		quotesNothing(t, err, f.secrets())
	})
	t.Run("one mark for the read-back", func(t *testing.T) {
		f := newEnrolFixture(t, enrolSetup{})
		f.allBut("viewer")
		f.fake.Unbind(f.hex(0), f.emails[0])
		f.clock.onSleep = func(n int) {
			if n == 10 {
				f.bind(0)
			}
		}
		err := f.verify(t.Context())
		var ee *enrolmentError
		if !errors.As(err, &ee) || ee.step != enrolStepReadBackRead || !errors.As(err, new(*settleExpired)) || !errors.Is(err, kube.ErrIAMRefused) {
			t.Fatalf("got %v; want the reader's read-back read at the bound", err)
		}
		if r := f.reads(0); r != 6 || f.clock.elapsed() != 570*time.Second {
			t.Errorf("%d reads, ending %v after the mark; want 6 and 570s", r, f.clock.elapsed())
		}
		quotesNothing(t, err, f.secrets())
	})
	t.Run("bound", func(t *testing.T) {
		f := newEnrolFixture(t, enrolSetup{})
		f.all()
		f.fake.Unbind(f.hex(0), f.emails[0])
		err := f.verify(t.Context())
		if !errors.As(err, new(*settleExpired)) || !errors.Is(err, kube.ErrTokenRefused) {
			t.Fatalf("got %v; want the bound's error over kube's refusal", err)
		}
		if n := f.impersonations(0, f.emails[0]); n != 13 || f.exchanges(0) != 1 || f.clock.sleeps != 12 || f.clock.elapsed() != 555*time.Second {
			t.Errorf("%d impersonations and %d exchanges, %d sleeps, ending %v; want 13, 1, 12 and 555s", n, f.exchanges(0), f.clock.sleeps, f.clock.elapsed())
		}
		if f.reads(0) != 0 {
			t.Error("the read-back ran after the reader's token failed")
		}
		quotesNothing(t, err, f.secrets())
	})
	t.Run("final", func(t *testing.T) {
		f := newEnrolFixture(t, enrolSetup{opts: []kubetest.FederationOption{kubetest.WithImpersonationAnswer(200, "{}")}})
		f.all()
		err := f.verify(t.Context())
		var ee *enrolmentError
		if !errors.As(err, &ee) || ee.step != enrolStepImpersonation || !errors.Is(err, kube.ErrUnreadable) || errors.As(err, new(*settleExpired)) {
			t.Fatalf("got %v; want the reader's impersonation, unusable, not at the bound", err)
		}
		if n := f.impersonations(0, f.emails[0]); n != 1 || f.clock.sleeps != 0 {
			t.Errorf("%d impersonations, %d sleeps; want one try and no wait", n, f.clock.sleeps)
		}
		quotesNothing(t, err, f.secrets())
	})
	// The read-back's read stops at a final error too: IAM's API answers 200
	// with a body over 1 MiB, which kube reads as kube.ErrUnreadable at
	// StepProviderGet, after every token passed.
	t.Run("final at the read-back", func(t *testing.T) {
		f := newEnrolFixture(t, enrolSetup{opts: []kubetest.FederationOption{kubetest.WithIAMAPIAnswer(200, strings.Repeat("x", 1<<20+1))}})
		f.all()
		err := f.verify(t.Context())
		var ee *enrolmentError
		if !errors.As(err, &ee) || ee.role != devicekey.Reader || ee.step != enrolStepReadBackRead || !errors.Is(err, kube.ErrUnreadable) || errors.As(err, new(*settleExpired)) {
			t.Fatalf("got %v; want the reader's read-back read, unusable, not at the bound", err)
		}
		if n := f.reads(0); n != 1 || f.clock.sleeps != 0 {
			t.Errorf("%d reads, %d sleeps; want one try and no wait", n, f.clock.sleeps)
		}
		quotesNothing(t, err, f.secrets())
	})
	t.Run("cancelled", func(t *testing.T) {
		f := newEnrolFixture(t, enrolSetup{})
		f.all()
		f.fake.Unbind(f.hex(0), f.emails[0])
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		f.clock.onSleep = func(n int) {
			if n == 2 {
				cancel()
			}
		}
		err := f.verify(ctx)
		var ee *enrolmentError
		if !errors.As(err, &ee) || ee.step != enrolStepImpersonation || !errors.Is(err, context.Canceled) || !errors.Is(err, kube.ErrTokenRefused) || errors.As(err, new(*settleExpired)) {
			t.Fatalf("got %v; want the reader's impersonation, stopped by its context, keeping kube's refusal", err)
		}
		if !strings.Contains(err.Error(), "stopped by its context or its clock's sleep (context canceled): ") {
			t.Errorf("the text %q does not say it stopped", err)
		}
		if n := f.impersonations(0, f.emails[0]); n != 2 {
			t.Errorf("%d impersonations; want 2, the second before the cancelled wait", n)
		}
		quotesNothing(t, err, f.secrets())
	})
	// A context cancelled while the read-back's read settles stops it there,
	// at the wait after its second read, keeping IAM's refusal: the
	// read-back's settle reads the verification's context.
	t.Run("cancelled at the read-back", func(t *testing.T) {
		f := newEnrolFixture(t, enrolSetup{writer: true})
		f.allBut("viewer")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		f.clock.onSleep = func(n int) {
			if n == 2 {
				cancel()
			}
		}
		err := f.verify(ctx)
		var ee *enrolmentError
		if !errors.As(err, &ee) || ee.role != devicekey.Reader || ee.step != enrolStepReadBackRead || !errors.Is(err, context.Canceled) || !errors.Is(err, kube.ErrIAMRefused) || errors.As(err, new(*settleExpired)) {
			t.Fatalf("got %v; want the reader's read-back read, stopped by its context, keeping IAM's refusal", err)
		}
		if !strings.Contains(err.Error(), "stopped by its context or its clock's sleep (context canceled): ") {
			t.Errorf("the text %q does not say it stopped", err)
		}
		if n := f.reads(0); n != 2 || f.reads(1) != 0 || f.clock.sleeps != 2 {
			t.Errorf("%d reads of the reader's provider, %d of the writer's, %d sleeps; want 2, none and 2, the second read before the cancelled wait", n, f.reads(1), f.clock.sleeps)
		}
		quotesNothing(t, err, f.secrets())
	})
	// A context that ends between the last token and the read-back's first
	// read stops the verification at that read: IAM's API is reached
	// through a proxy that cancels the context as it accepts the read's
	// connection and forwards the connection only 300 ms later. The read is
	// sent under the verification's context, so it ends with it, and IAM's
	// API records no read (mutant V22, the read sent under
	// context.Background, is answered after 300 ms and passes).
	t.Run("cancelled before the read-back's read", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		f := newEnrolFixture(t, enrolSetup{writer: true, iamAPI: func(t *testing.T, fake *kubetest.Federation) string {
			return newLateProxy(t, fake.IAMAPIAddr(), cancel, 300*time.Millisecond)
		}})
		f.all()
		err := f.verify(ctx)
		var ee *enrolmentError
		if !errors.As(err, &ee) || ee.role != devicekey.Reader || ee.step != enrolStepReadBackRead || !errors.Is(err, context.Canceled) ||
			!errors.Is(err, kube.ErrUnreachable) || !errors.As(err, new(*settleStopped)) || errors.As(err, new(*settleExpired)) {
			t.Fatalf("got %v; want the reader's read-back read, stopped by its context", err)
		}
		if f.exchanges(0) != 1 || f.exchanges(1) != 1 || f.reads(0) != 0 || f.reads(1) != 0 || f.clock.sleeps != 0 {
			t.Errorf("exchanges %d and %d, reads %d and %d, %d sleeps; want each role exchanged once, no read and no sleep",
				f.exchanges(0), f.exchanges(1), f.reads(0), f.reads(1), f.clock.sleeps)
		}
		quotesNothing(t, err, f.secrets())
	})
	t.Run("deadline", func(t *testing.T) {
		f := newEnrolFixture(t, enrolSetup{})
		f.all()
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		err := f.verify(ctx)
		var ee *enrolmentError
		if !errors.As(err, &ee) || !errors.Is(err, context.DeadlineExceeded) || kindOf(classified(err)) != kindTimeout {
			t.Fatalf("got %v (kind %s); want the reader's token, past its deadline, a timeout", err, kindOf(classified(err)))
		}
		if f.clock.sleeps != 0 || len(f.fake.Requests()) != 0 {
			t.Errorf("%d sleeps and %d requests after the deadline; want none", f.clock.sleeps, len(f.fake.Requests()))
		}
		quotesNothing(t, err, f.secrets())
	})
}

// newLateProxy starts a loopback TCP proxy in front of backend and returns
// its address. It calls onAccept as it accepts each connection, and forwards
// the connection to backend only after delay, or not at all if the test
// ends first.
func newLateProxy(t *testing.T, backend string, onAccept func(), delay time.Duration) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var open []net.Conn
	hold := func(c net.Conn) {
		mu.Lock()
		defer mu.Unlock()
		open = append(open, c)
	}
	done := make(chan struct{})
	t.Cleanup(wg.Wait)
	t.Cleanup(func() {
		close(done)
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range open {
			_ = c.Close()
		}
	})
	wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			hold(c)
			onAccept()
			wg.Go(func() {
				defer func() { _ = c.Close() }()
				late := time.NewTimer(delay)
				defer late.Stop()
				select {
				case <-late.C:
				case <-done:
					return
				}
				b, err := net.Dial("tcp", backend)
				if err != nil {
					return
				}
				hold(b)
				defer func() { _ = b.Close() }()
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				_ = b.SetDeadline(time.Now().Add(10 * time.Second))
				var pipe sync.WaitGroup
				pipe.Go(func() { _, _ = io.Copy(b, c); _ = b.Close() })
				_, _ = io.Copy(c, b)
				_ = c.Close()
				pipe.Wait()
			})
		}
	})
	return ln.Addr().String()
}

// alertProxy is a loopback TCP proxy in front of backend that answers each
// of its first n connections (every one, for n < 0) with one raw TLS alert
// record, fatal, of the description given, once it has read the client's
// first record, and forwards every later connection to backend.
type alertProxy struct {
	addr  string
	conns atomic.Int32
}

func newAlertProxy(t *testing.T, backend string, n int, description byte) *alertProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &alertProxy{addr: ln.Addr().String()}
	var wg sync.WaitGroup
	// open is every connection the proxy holds, closed when the test ends,
	// so a client that keeps its connection (IAM's API's, which may keep it
	// for HTTP/2) does not hold the proxy until its deadline.
	var mu sync.Mutex
	var open []net.Conn
	hold := func(c net.Conn) {
		mu.Lock()
		defer mu.Unlock()
		open = append(open, c)
	}
	t.Cleanup(wg.Wait)
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range open {
			_ = c.Close()
		}
	})
	wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			hold(c)
			k := int(p.conns.Add(1))
			wg.Go(func() {
				defer func() { _ = c.Close() }()
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				if n < 0 || k <= n {
					header := make([]byte, 5)
					if _, err := io.ReadFull(c, header); err != nil {
						return
					}
					if _, err := io.CopyN(io.Discard, c, int64(header[3])<<8|int64(header[4])); err != nil {
						return
					}
					_, _ = c.Write([]byte{0x15, 0x03, 0x03, 0x00, 0x02, 0x02, description})
					return
				}
				b, err := net.Dial("tcp", backend)
				if err != nil {
					return
				}
				hold(b)
				defer func() { _ = b.Close() }()
				_ = b.SetDeadline(time.Now().Add(10 * time.Second))
				var pipe sync.WaitGroup
				pipe.Go(func() { _, _ = io.Copy(b, c); _ = b.Close() })
				_, _ = io.Copy(c, b)
				_ = c.Close()
				pipe.Wait()
			})
		}
	})
	return p
}

// TestVerifyEnrolmentRetriesTheAlerts: STS ending a handshake with
// handshake_failure or decrypt_error decides nothing while IAM applies a
// paste, so the exchange is tried again within the bound: after two alerts
// the third try passes; an alert on every try ends at the bound, naming the
// reader's exchange and the alert's words, a refusal (credential_refused).
// At IAM's API the same alerts are no answer (kube.ErrUnreachable), and the
// read-back's read is tried again the same way, ending, when every try
// meets one, at the bound as cluster_unreachable.
func TestVerifyEnrolmentRetriesTheAlerts(t *testing.T) {
	for _, at := range []struct {
		server   string
		step     string
		sentinel error
		kind     string
		text     string // kube's words, around the alert's
		reached  func(f *enrolFixture) int
	}{
		{"sts", enrolStepExchange, kube.ErrTokenRefused, kindCredentialRefused,
			"kube: Google's token exchange refused the client certificate at the handshake (%s)", func(f *enrolFixture) int { return f.exchanges(0) }},
		{"iamapi", enrolStepReadBackRead, kube.ErrUnreachable, kindClusterUnreachable,
			"kube: IAM could not be reached: %s", func(f *enrolFixture) int { return f.reads(0) }},
	} {
		for _, a := range []struct {
			name        string
			description byte
			words       string
		}{
			{"handshake_failure", 0x28, "tls: handshake failure"},
			{"decrypt_error", 0x33, "tls: error decrypting message"},
		} {
			for _, n := range []int{2, -1} {
				name := at.server + "/" + a.name + "/twice"
				if n < 0 {
					name = at.server + "/" + a.name + "/always"
				}
				t.Run(name, func(t *testing.T) {
					var proxy *alertProxy
					via := func(addr func(*kubetest.Federation) string) func(*testing.T, *kubetest.Federation) string {
						return func(t *testing.T, fake *kubetest.Federation) string {
							proxy = newAlertProxy(t, addr(fake), n, a.description)
							return proxy.addr
						}
					}
					s := enrolSetup{sts: via((*kubetest.Federation).STSAddr)}
					if at.server == "iamapi" {
						s = enrolSetup{iamAPI: via((*kubetest.Federation).IAMAPIAddr)}
					}
					f := newEnrolFixture(t, s)
					f.all()
					err := f.verify(t.Context())
					if n > 0 {
						if err != nil {
							t.Fatalf("verification after %d alerts: %v", n, err)
						}
						if c := proxy.conns.Load(); c != 3 || at.reached(f) != 1 || f.clock.sleeps != 2 {
							t.Errorf("%d connections, %d reached the fake, %d sleeps; want 3, 1 and 2", c, at.reached(f), f.clock.sleeps)
						}
						return
					}
					var ee *enrolmentError
					var fe *kube.FederationError
					if !errors.As(err, &ee) || ee.role != devicekey.Reader || ee.step != at.step || !errors.As(err, new(*settleExpired)) ||
						!errors.As(err, &fe) || !fe.Handshake || fe.Alert != a.words || !errors.Is(err, at.sentinel) {
						t.Fatalf("got %v; want the reader's %s ended at the handshake (%s) at the bound", err, at.step, a.words)
					}
					want := "enrolment verification: the reader's " + at.step + " failed: still refused at the settle bound of 10 minutes: " +
						strings.Replace(at.text, "%s", a.words, 1)
					if err.Error() != want {
						t.Errorf("the text is %q, want %q", err, want)
					}
					if kind := kindOf(classified(err)); kind != at.kind {
						t.Errorf("its kind is %s, want %s", kind, at.kind)
					}
					if c := proxy.conns.Load(); c != 13 || at.reached(f) != 0 {
						t.Errorf("%d connections, %d reached the fake; want 13 and none", c, at.reached(f))
					}
				})
			}
		}
	}
}

// TestVerifyEnrolmentRefusesItsInput: every input verifyEnrolment cannot use
// is refused before anything is sent (the fake records no request and no
// handshake) and before the clock is read or slept, naming the input and
// never its value, with no kube sentinel: its kind is internal, the caller's
// bug. A clock with no now and one with no sleep are each refused (mutants
// V04 and V05, each half of the clock check dropped). Where the reason is
// verifyEnrolment's own fixed words, the whole text is held to them (mutant
// V18, the reason dropped); where it is kube's or config's, only the words
// before it are.
func TestVerifyEnrolmentRefusesItsInput(t *testing.T) {
	for _, c := range []struct {
		name  string
		edit  func(f *enrolFixture, deps *enrolmentDeps, ids *enrolmentIDs, co *enrolmentCoordinates, clock *settleClock)
		field string
		why   string // verifyEnrolment's own reason ("" none), held with the whole text, unless theirs
		// theirs: the reason is kube's or config's words, not held here.
		theirs bool
	}{
		{"no federation", func(_ *enrolFixture, d *enrolmentDeps, _ *enrolmentIDs, _ *enrolmentCoordinates, _ *settleClock) {
			d.federation = nil
		}, "federation", "", false},
		// Each half is the wall clock's own, counted on the fixture's clock.
		{"a clock with no now", func(f *enrolFixture, _ *enrolmentDeps, _ *enrolmentIDs, _ *enrolmentCoordinates, c *settleClock) {
			*c = settleClock{sleep: func(ctx context.Context, d time.Duration) error {
				f.clock.sleeps++
				return sleepContext(ctx, d)
			}}
		}, "clock", "", false},
		{"a clock with no sleep", func(f *enrolFixture, _ *enrolmentDeps, _ *enrolmentIDs, _ *enrolmentCoordinates, c *settleClock) {
			*c = settleClock{now: func() time.Time {
				f.clock.nows++
				return time.Now()
			}}
		}, "clock", "", false},
		{"no reader", func(_ *enrolFixture, _ *enrolmentDeps, ids *enrolmentIDs, _ *enrolmentCoordinates, _ *settleClock) {
			ids.reader.identity = devicekey.Identity{}
		}, "reader's identity", "it is not a reader's", false},
		{"the writer as the reader", func(f *enrolFixture, _ *enrolmentDeps, ids *enrolmentIDs, _ *enrolmentCoordinates, _ *settleClock) {
			ids.reader.identity = f.roles[1]
		}, "reader's identity", "it is not a reader's", false},
		{"the reader as the writer", func(f *enrolFixture, _ *enrolmentDeps, ids *enrolmentIDs, _ *enrolmentCoordinates, _ *settleClock) {
			ids.writer.identity = f.roles[0]
		}, "writer's identity", "it is not a writer's", false},
		{"one provider for both", func(f *enrolFixture, _ *enrolmentDeps, ids *enrolmentIDs, _ *enrolmentCoordinates, _ *settleClock) {
			ids.writer.provider = f.providers[0]
		}, "writer's provider", "it is the reader's", false},
		{"no writer's account", func(_ *enrolFixture, _ *enrolmentDeps, _ *enrolmentIDs, co *enrolmentCoordinates, _ *settleClock) {
			co.writerAccount = ""
		}, "writer's account", "it is absent", false},
		{"the reader's account as the writer's", func(_ *enrolFixture, _ *enrolmentDeps, _ *enrolmentIDs, co *enrolmentCoordinates, _ *settleClock) {
			co.writerAccount = co.readerAccount
		}, "writer's account", "it is the reader's", false},
		{"a reader's account out of shape", func(_ *enrolFixture, _ *enrolmentDeps, _ *enrolmentIDs, co *enrolmentCoordinates, _ *settleClock) {
			co.readerAccount = "Reader-account-out-of-shape-x1"
		}, "reader's account", "", true},
		{"a writer's account out of shape", func(_ *enrolFixture, _ *enrolmentDeps, _ *enrolmentIDs, co *enrolmentCoordinates, _ *settleClock) {
			co.writerAccount = "writer-account-out-of-shape-x9"
		}, "writer's account", "", true},
		{"a project out of shape", func(_ *enrolFixture, _ *enrolmentDeps, _ *enrolmentIDs, co *enrolmentCoordinates, _ *settleClock) {
			co.project = "Project_Out_Of_Shape"
		}, "reader's account", "", true},
		{"a number out of shape", func(_ *enrolFixture, _ *enrolmentDeps, _ *enrolmentIDs, co *enrolmentCoordinates, _ *settleClock) {
			co.number = "1234567890123456789012"
		}, "reader's audience", "", true},
		{"a pool out of shape", func(_ *enrolFixture, _ *enrolmentDeps, _ *enrolmentIDs, co *enrolmentCoordinates, _ *settleClock) {
			co.pool = "gcp-pool-out-of-shape"
		}, "reader's audience", "", true},
		{"a reader's provider out of shape", func(_ *enrolFixture, _ *enrolmentDeps, ids *enrolmentIDs, _ *enrolmentCoordinates, _ *settleClock) {
			ids.reader.provider = ""
		}, "reader's audience", "", true},
		{"a writer's provider out of shape", func(_ *enrolFixture, _ *enrolmentDeps, ids *enrolmentIDs, _ *enrolmentCoordinates, _ *settleClock) {
			ids.writer.provider = "Writer_Provider"
		}, "writer's audience", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newEnrolFixture(t, enrolSetup{writer: true})
			f.all()
			deps, ids, co, clock := enrolmentDeps{federation: f.fed}, f.ids(), f.coords, f.clock.clock()
			c.edit(f, &deps, &ids, &co, &clock)
			secrets := append(f.secrets(), co.project, co.number, co.pool, co.readerAccount, co.writerAccount, ids.reader.provider, ids.writer.provider)
			_, err := verifyEnrolment(t.Context(), deps, ids, co, clock)
			var ie *enrolmentInputError
			if !errors.As(err, &ie) || ie.field != c.field {
				t.Fatalf("got %v; want the %s refused", err, c.field)
			}
			prefix := "enrolment verification: the " + c.field + " is refused before anything was sent"
			want := prefix
			if c.why != "" {
				want += ": " + c.why
			}
			if c.theirs {
				if !strings.HasPrefix(err.Error(), prefix+": ") {
					t.Errorf("the text %q does not name the %s, then its reason", err, c.field)
				}
			} else if err.Error() != want {
				t.Errorf("the text is %q, want %q", err, want)
			}
			if kind := kindOf(classified(err)); kind != output.KindInternal || clusterKind(err) != "" {
				t.Errorf("its kind is %s; want internal, no cluster kind", kind)
			}
			if n, h := len(f.fake.Requests()), len(f.fake.Handshakes()); n != 0 || h != 0 {
				t.Errorf("%d requests and %d handshakes; want nothing sent", n, h)
			}
			if f.clock.nows != 0 || f.clock.sleeps != 0 {
				t.Errorf("the clock was read %d times and slept %d before the input was checked; want neither", f.clock.nows, f.clock.sleeps)
			}
			quotesNothing(t, err, secrets)
		})
	}
}

// TestVerifyEnrolmentRetriesBySentinel: enrolmentRetries, the settle rule's
// again for verifyEnrolment, tries again what IAM applying a paste may turn,
// and nothing else. kube's own 30 s cap on one call ends it as no answer
// whose cause is context.DeadlineExceeded (FederationError's Unwrap gives
// both; kube's own test pins that chain for the client's timeout,
// federated_test.go's "the client's timeout over a server's words"), and it
// is tried again (mutant M1, a deadline made final, refuses it); so is one
// whose cause is context.Canceled, after which settle stops through the
// context it reads. kube's own error for a token whose context had passed
// its deadline, or was cancelled, before the exchange was sent unwraps the
// same way, and is tried again too.
func TestVerifyEnrolmentRetriesBySentinel(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"kube's capped call: no answer, past its deadline", errors.Join(kube.ErrUnreachable, context.DeadlineExceeded), true},
		{"no answer, its context cancelled", errors.Join(kube.ErrUnreachable, context.Canceled), true},
		{"no answer", fmt.Errorf("x: %w", kube.ErrUnreachable), true},
		{"an exchange or an impersonation refused", fmt.Errorf("x: %w", kube.ErrTokenRefused), true},
		{"IAM's API refusing the read", fmt.Errorf("x: %w", kube.ErrIAMRefused), true},
		{"a credential kube refused to use", fmt.Errorf("x: %w", kube.ErrCredentialInvalid), false},
		{"an endpoint kube refused", fmt.Errorf("x: %w", kube.ErrEndpointRefused), false},
		{"an environment kube sends nothing under", fmt.Errorf("x: %w", kube.ErrUnsafeEnvironment), false},
		{"an answer kube could not use", fmt.Errorf("x: %w", kube.ErrUnreadable), false},
		{"a plain error", errors.New("plain"), false},
	} {
		if got := enrolmentRetries(c.err); got != c.want {
			t.Errorf("%s: tried again %v, want %v", c.name, got, c.want)
		}
	}

	f := newEnrolFixture(t, enrolSetup{})
	f.all()
	aud, err := kube.Audience(enrolNumber, f.coords.pool, f.providers[0])
	if err != nil {
		t.Fatal(err)
	}
	cred, err := kube.NewFederatedCredential(f.fed, aud, kube.NewClientIdentity([][]byte{f.roles[0].LeafDER()}, f.roles[0].Signer()), f.emails[0], kube.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := kube.TokenSourceFor(cred, kube.ScopesCluster)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		ctx   func() (context.Context, context.CancelFunc)
		cause error
	}{
		{"past its deadline", func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		}, context.DeadlineExceeded},
		{"cancelled", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return ctx, cancel
		}, context.Canceled},
	} {
		ctx, cancel := c.ctx()
		_, _, err := tokens.Token(ctx)
		cancel()
		var fe *kube.FederationError
		if !errors.As(err, &fe) || fe.Step != kube.StepExchange || !errors.Is(err, kube.ErrUnreachable) || !errors.Is(err, c.cause) || errors.Is(err, kube.ErrTokenRefused) {
			t.Errorf("kube's token, its context %s: a FederationError %v at the exchange %v, unreachable %v, its cause %v; want each",
				c.name, fe != nil, fe != nil && fe.Step == kube.StepExchange, errors.Is(err, kube.ErrUnreachable), errors.Is(err, c.cause))
			continue
		}
		if !enrolmentRetries(err) {
			t.Errorf("kube's token, its context %s: not tried again", c.name)
		}
	}
	if n := len(f.fake.Requests()); n != 0 {
		t.Errorf("%d requests reached the fakes; want none, every context ended before it was sent", n)
	}
}
