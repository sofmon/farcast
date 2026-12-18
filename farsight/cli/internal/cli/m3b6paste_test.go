package cli

// ADR 0024 M3b.6's loop, end to end (the M3b plan's TestSetupPasteThenVerify):
// a device enrolled by devicekey; the setup block setupblock renders for it,
// run under sh against the fake gcloud; what that left in the project,
// loaded into kubetest's federation; the setup line the block printed,
// checked by setupblock against what was drawn; and verifyEnrolment over the
// loaded fakes. No product file of this package renders a setup block
// before M3b.14; since M3b.13 release.go renders its teardown block.

import (
	"crypto/rand"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// pasteProject and pasteNumber are the project the setup runs in.
const (
	pasteProject = "proj-paste1"
	pasteNumber  = "424242424242"
)

// The IAM roles the loader reads, as the setup block grants them.
const (
	pasteBindingRole = "roles/iam.workloadIdentityUser"
	pasteViewerRole  = "roles/iam.workloadIdentityPoolViewer"
)

// pasteLoad is what loadPaste is told beyond the fake gcloud's state, each
// by provider ID: the role ID a condition that is not D3's holds for at STS
// (Google would evaluate it; kubetest reads D3's form alone), and a display
// name, which the console route may set and gcloudtest does not model.
type pasteLoad struct {
	holdsFor    map[string]string
	displayName map[string]string
}

// pasteLoaded is what loadPaste loaded: the providers' IDs, each binding as
// "<role ID> <email>", and the pool viewers' emails, each sorted.
type pasteLoaded struct {
	providers, binds, viewers []string
}

// loadPaste loads into fake what the setup left in w for pool: each ACTIVE
// provider of the pool, through SetProvider, with its anchors, its mapping
// parsed from the flag's text, its condition verbatim, and the role ID it
// holds for from devicekey.RoleIDFromCondition when the condition is D3's
// (else at's, else none); each unconditional workloadIdentityUser binding on
// an account whose member is devicekey.Principal of w's number, pool and a
// role ID, through Bind (a member of another pool or number is not loaded);
// and each unconditional pool viewer grant on the project to a service
// account, through GrantPoolViewer. A provider with an intermediate fails t:
// gcloudtest keeps their count alone.
func loadPaste(t *testing.T, fake *kubetest.Federation, w gcloudtest.World, pool string, at pasteLoad) pasteLoaded {
	t.Helper()
	var out pasteLoaded
	p, ok := w.Pools[pool]
	if !ok || p.State != gcloudtest.Active {
		t.Fatal("the setup left no active pool")
	}
	for id, pr := range p.Providers {
		if pr.State != gcloudtest.Active {
			continue
		}
		if pr.Intermediates != 0 {
			t.Fatal("a provider holds intermediates, which the fake gcloud does not keep")
		}
		mapping := map[string]string{}
		for _, kv := range strings.Split(pr.Mapping, ",") {
			k, v, ok := strings.Cut(kv, "=")
			if !ok || k == "" || v == "" {
				t.Fatal("a provider's mapping is not key=value pairs")
			}
			mapping[k] = v
		}
		spec := kubetest.ProviderSpec{Anchors: pr.Anchors, Mapping: mapping, Condition: pr.Condition, HoldsFor: at.holdsFor[id], DisplayName: at.displayName[id]}
		if rid, err := devicekey.RoleIDFromCondition(pr.Condition); err == nil {
			spec.HoldsFor = rid.Hex()
		}
		fake.SetProvider(w.Number, pool, id, spec)
		out.providers = append(out.providers, id)
	}
	for email, a := range w.Accounts {
		for _, b := range a.Policy {
			if b.Role != pasteBindingRole || b.Condition != nil {
				continue
			}
			for _, m := range b.Members {
				rid, err := devicekey.ParseRoleID(m[strings.LastIndexByte(m, '/')+1:])
				if err != nil {
					continue
				}
				if want, err := devicekey.Principal(w.Number, pool, rid); err != nil || m != want {
					continue
				}
				fake.Bind(rid.Hex(), email)
				out.binds = append(out.binds, rid.Hex()+" "+email)
			}
		}
	}
	for _, b := range w.Policy {
		if b.Role != pasteViewerRole || b.Condition != nil {
			continue
		}
		for _, m := range b.Members {
			if email, ok := strings.CutPrefix(m, "serviceAccount:"); ok {
				fake.GrantPoolViewer(email)
				out.viewers = append(out.viewers, email)
			}
		}
	}
	slices.Sort(out.providers)
	slices.Sort(out.binds)
	slices.Sort(out.viewers)
	return out
}

// pasteLineCount is how many lines s holds, a last one with no newline
// included: what a failure says of the block's output in place of quoting it.
func pasteLineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(s, "\n"), "\n") + 1
}

// pasteShellWord is s as one POSIX single-quoted word, as setupblock quotes a
// value.
func pasteShellWord(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// pasteReplace is text with old, which it holds exactly once, replaced by new.
func pasteReplace(t *testing.T, text, old, new string) string {
	t.Helper()
	if n := strings.Count(text, old); n != 1 {
		t.Fatalf("the block holds the text to edit %d times, want once", n)
	}
	return strings.Replace(text, old, new, 1)
}

// TestSetupPasteThenVerify: a reader-and-writer device's setup block, run as
// rendered against the fake gcloud, exits 0 after one question and prints
// the setup line last; the line checks against what was drawn and gives the
// project's number; what the block left, loaded, holds exactly the device's
// two providers, each role bound on its own account, and the reader's pool
// viewer grant, and not a bystander's binding of another pool or number; and
// verifyEnrolment passes over it. Each mutated setup still prints a line
// that checks, and fails at the first step that can see it, naming the role
// and the step and, for a read-back, devicekey's field: a second anchor in
// the writer's trust store (read-back, after every token and the reader's
// read-back passed at their first try); a condition whose text names more
// than the reader's ID while it holds for it (read-back); the writer's
// binding made on the reader's account (the writer's impersonation, at the
// settle bound); and a display name, set as the console route may.
func TestSetupPasteThenVerify(t *testing.T) {
	t.Parallel()
	now := time.Now()
	_, enrolled, err := devicekey.Enrol(rand.Reader, filepath.Join(t.TempDir(), "identity"), []devicekey.Role{devicekey.Reader, devicekey.Writer}, now)
	if err != nil {
		t.Fatal(err)
	}
	reader, writer := enrolled[0], enrolled[1]
	_, others, err := devicekey.Enrol(rand.Reader, filepath.Join(t.TempDir(), "stranger"), []devicekey.Role{devicekey.Reader}, now)
	if err != nil {
		t.Fatal(err)
	}
	stranger := others[0]
	draw := func(kind devicekey.ObjectKind) string {
		id, err := devicekey.NewObjectID(kind, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	inst := setupblock.Instance{
		Project: pasteProject, Pool: draw(devicekey.PoolID), ReaderAccount: draw(devicekey.ServiceAccountID),
		WriterAccount: draw(devicekey.ServiceAccountID), NodeAccount: draw(devicekey.ServiceAccountID),
		ConditionTitle: draw(devicekey.ConditionTitle), BucketPrefix: datasphere.BucketNamePrefix,
	}
	readerProvider, writerProvider := draw(devicekey.ProviderID), draw(devicekey.ProviderID)
	block, err := setupblock.Setup(inst, setupblock.Device{Roles: []setupblock.Anchor{
		{Role: devicekey.Reader, Provider: readerProvider, RoleID: reader.ID(), AnchorDER: reader.AnchorDER()},
		{Role: devicekey.Writer, Provider: writerProvider, RoleID: writer.ID(), AnchorDER: writer.AnchorDER()},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := setupblock.SetupLine{
		Project: pasteProject, Pool: inst.Pool, ReaderProvider: readerProvider, WriterProvider: writerProvider,
		ReaderAccount: inst.ReaderAccount, WriterAccount: inst.WriterAccount, NodeAccount: inst.NodeAccount,
	}
	readerEmail, err := config.ServiceAccountEmail(inst.ReaderAccount, pasteProject)
	if err != nil {
		t.Fatal(err)
	}
	writerEmail, err := config.ServiceAccountEmail(inst.WriterAccount, pasteProject)
	if err != nil {
		t.Fatal(err)
	}
	secrets := []string{pasteProject, pasteNumber, inst.Pool, readerProvider, writerProvider, inst.ReaderAccount, inst.WriterAccount,
		inst.NodeAccount, readerEmail, writerEmail, reader.ID().Hex(), writer.ID().Hex(), stranger.ID().Hex(), "kubetest-"}
	ownBinds := []string{reader.ID().Hex() + " " + readerEmail, writer.ID().Hex() + " " + writerEmail}

	// The project before the setup: a bystander pool with a provider, and a
	// bystander account the reader's ID may impersonate from that pool, and
	// from the instance's pool ID in another project's number. The loader
	// loads neither.
	world := gcloudtest.NewWorld(pasteProject, pasteNumber)
	strangerTrust := gcloudtest.Provider{State: gcloudtest.Active, Mapping: devicekey.AttributeMapping,
		Condition: devicekey.AttributeCondition(stranger.ID()), Anchors: [][]byte{stranger.AnchorDER()}}
	world.Pools = map[string]gcloudtest.Pool{"bystander-pool": {State: gcloudtest.Active, Providers: map[string]gcloudtest.Provider{"bystander-provider": strangerTrust}}}
	if _, ok := world.CreateAccount("bystander-account"); !ok {
		t.Fatal("the bystander account exists already")
	}
	for _, member := range []struct{ number, pool string }{{pasteNumber, "bystander-pool"}, {"999999999999", inst.Pool}} {
		principal, err := devicekey.Principal(member.number, member.pool, reader.ID())
		if err != nil {
			t.Fatal(err)
		}
		world.Grant(world.AccountEmail("bystander-account"), pasteBindingRole, principal, nil)
	}

	readerTrust, err := devicekey.TrustStoreYAML(reader.AnchorDER())
	if err != nil {
		t.Fatal(err)
	}
	writerTrust, err := devicekey.TrustStoreYAML(writer.AnchorDER())
	if err != nil {
		t.Fatal(err)
	}
	strangerYAML, err := devicekey.TrustStoreYAML(stranger.AnchorDER())
	if err != nil {
		t.Fatal(err)
	}
	strangerAnchorLine := strings.TrimPrefix(string(strangerYAML), "trustStore:\n  trustAnchors:\n")
	if strings.Count(strangerAnchorLine, "\n") != 1 || !strings.HasPrefix(strangerAnchorLine, "  - pemCertificate: ") || strings.Contains(string(readerTrust), strangerAnchorLine) {
		t.Fatal("a trust store is not one anchor's line under trustAnchors")
	}
	condition := devicekey.AttributeCondition(reader.ID())

	for _, c := range []struct {
		name  string
		edit  func(t *testing.T, text string) string // the block's text before it runs; nil: as rendered
		load  pasteLoad
		binds []string // what loadPaste is to bind, in any order
		role  devicekey.Role
		step  string
		words string // in the failure's text
		bound bool
	}{
		{name: "as rendered", binds: ownBinds},
		{
			name: "a second anchor",
			edit: func(t *testing.T, text string) string {
				return pasteReplace(t, text, string(writerTrust), string(writerTrust)+strangerAnchorLine)
			},
			binds: ownBinds, role: devicekey.Writer, step: enrolStepReadBack, words: "the provider's trust store is not what this device made",
		},
		{
			name: "a condition naming more than its ID",
			edit: func(t *testing.T, text string) string {
				wider := condition + " || assertion.subject.dn.cn == '" + stranger.ID().Hex() + "'"
				return pasteReplace(t, text, "--attribute-condition="+pasteShellWord(condition), "--attribute-condition="+pasteShellWord(wider))
			},
			load:  pasteLoad{holdsFor: map[string]string{readerProvider: reader.ID().Hex()}},
			binds: ownBinds, role: devicekey.Reader, step: enrolStepReadBack, words: "the provider's attribute condition is not what this device made",
		},
		{
			name: "the writer bound to the reader's account",
			edit: func(t *testing.T, text string) string {
				lines := strings.Split(text, "\n")
				edited := 0
				for i, l := range lines {
					if strings.Contains(l, ` add-iam-policy-binding "$WRITER_SA" `) && strings.Contains(l, pasteShellWord(writer.ID().Hex())) {
						lines[i] = strings.Replace(l, `"$WRITER_SA"`, `"$READER_SA"`, 1)
						edited++
					}
				}
				if edited != 1 {
					t.Fatalf("%d writer binding lines, want 1", edited)
				}
				return strings.Join(lines, "\n")
			},
			binds: []string{reader.ID().Hex() + " " + readerEmail, writer.ID().Hex() + " " + readerEmail},
			role:  devicekey.Writer, step: enrolStepImpersonation, words: "IAM Credentials refused the service account's token (403 Forbidden", bound: true,
		},
		{
			name:  "a display name",
			load:  pasteLoad{displayName: map[string]string{readerProvider: readerProvider}},
			binds: ownBinds, role: devicekey.Reader, step: enrolStepReadBack, words: "the provider's display name is not what this device made",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			text := block.Text
			if c.edit != nil {
				text = c.edit(t, text)
			}
			f := gcloudtest.New(t, gcloudtest.State{World: world.Clone()})
			res := f.Run(text, "y")
			lines := strings.Split(strings.TrimRight(res.Stdout, "\n"), "\n")
			if res.Code != 0 || res.Prompts != 1 {
				// Counts only: the block's output holds the drawn IDs and the
				// project's number, and no test failure message quotes a value.
				t.Fatalf("the setup exited %d after %d questions, printing %d lines and %d on stderr",
					res.Code, res.Prompts, pasteLineCount(res.Stdout), pasteLineCount(res.Stderr))
			}
			line, err := setupblock.CheckSetupLine(lines[len(lines)-1]+"\n", want)
			if err != nil || line.Number != pasteNumber {
				t.Fatalf("the setup's last line does not check: %v", err)
			}

			fake := kubetest.NewFederation(t)
			loaded := loadPaste(t, fake, f.State().World, line.Pool, c.load)
			wantProviders := []string{readerProvider, writerProvider}
			slices.Sort(wantProviders)
			wantBinds := slices.Sorted(slices.Values(c.binds))
			if !slices.Equal(loaded.providers, wantProviders) || !slices.Equal(loaded.binds, wantBinds) || !slices.Equal(loaded.viewers, []string{readerEmail}) {
				t.Fatalf("loaded %d providers, %d bindings and %d pool viewers, not the device's", len(loaded.providers), len(loaded.binds), len(loaded.viewers))
			}

			fed, err := kube.NewLoopbackFederation(fake.STSAddr(), fake.IAMAddr(), fake.IAMAPIAddr(), fake.Roots())
			if err != nil {
				t.Fatal(err)
			}
			clock := &enrolClock{t: settleT0}
			err = verifyEnrolment(t.Context(), enrolmentDeps{federation: fed}, enrolmentIDs{
				reader: enrolmentRole{identity: reader, provider: line.ReaderProvider},
				writer: &enrolmentRole{identity: writer, provider: line.WriterProvider},
			}, enrolmentCoordinates{
				project: line.Project, number: line.Number, pool: line.Pool,
				readerAccount: line.ReaderAccount, writerAccount: line.WriterAccount,
			}, clock.clock())
			if c.role == 0 {
				if err != nil {
					t.Fatalf("verification: %v", err)
				}
				if clock.sleeps != 0 {
					t.Errorf("%d waits; want every step at its first try", clock.sleeps)
				}
				return
			}
			var ee *enrolmentError
			if !errors.As(err, &ee) || ee.role != c.role || ee.step != c.step || !strings.Contains(err.Error(), c.words) {
				t.Fatalf("got %v; want the %s's %s, naming %q", err, c.role, c.step, c.words)
			}
			if got := errors.As(err, new(*settleExpired)); got != c.bound {
				t.Errorf("at the settle bound: %v, want %v", got, c.bound)
			}
			// Nothing failed before it: every step before the failing one
			// passed at its first try, so the only waits are the failing
			// step's own (12 to the bound, none for a read-back).
			wantSleeps := 0
			if c.bound {
				wantSleeps = 12
			}
			if clock.sleeps != wantSleeps {
				t.Errorf("%d waits; want %d", clock.sleeps, wantSleeps)
			}
			for _, s := range secrets {
				if strings.Contains(err.Error(), s) {
					t.Errorf("the error quotes a value (%d bytes) it must not", len(s))
				}
			}
		})
	}
}
