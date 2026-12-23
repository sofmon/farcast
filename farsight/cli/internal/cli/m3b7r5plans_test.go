package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/fatline/identity"
	pbuild "github.com/sofmon/farcast/planck/build"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// ADR 0024 M3b.7, R5 on the certificate route, for the plans that read the
// cluster: kernel deploy's, storage deploy's, storage key pin's, storage key
// rotate's with a keyholder, build's, and run's deploy plan. Each reads the
// cluster as the federated reader under --plan and --confirm, and opens
// only the reader's keys. Since ADR 0024 M3b.11 the four that read Google
// (the registry and the IAM policies) read it as the reader too, where
// 'reader grant' granted it the registry and the bucket, and otherwise read
// nothing there (unread): these fixtures record the reader's grant before
// the registry and the bucket, so their plans read nothing of Google, and
// complete. storage key pin's and rotate's plans complete, and their
// --confirm opens the writer only after the comparison, with --confirm's
// consent (ADR 0024 M3b.8), and writes as the federated writer. With the
// reader on the certificate route and the writer on any route but the
// Google-made-key and the certificate route (Q1), the plans that read
// Google read it as the reader too (E6).
//
// The remedies a plan names that open the writer (round 3's P-b and P-c)
// are held here too: a plan's refusal of a reader that may not read a
// ServiceAccount (msgReaderLacksServiceAccounts), run's block of a
// namespace the kernel does not meter (msgUnmeteredNamespace), and kernel
// meter's warning that no reader binding is added (meteredReaderNote). Each
// names 'reader grant' or 'kernel meter' as a step to run only where this
// machine opens the writer, on the Google-made-key route, and otherwise says
// what the command does and when the writer opens (writerStep); run's block
// is reached only on the Google-made-key route since ADR 0024 M3b.8.

// r5ReadThenTheWriter fails t unless run read the cluster as the reader
// first, its keys opened once for a plan after a stat of its state, and
// then, only after that, opened the writer's keys once, with --confirm's
// consent, and called the cluster as the federated writer alone (ADR 0024
// M3b.8): the reader's exchange and impersonation, then the writer's, one
// of each, each role's leaf at its own audience impersonating its own
// account, and no request of the writer's before the reader's last.
func r5ReadThenTheWriter(t *testing.T, what string, fx r5Fixture, run r5PlanRun) {
	t.Helper()
	want := append(append(r5StateCalls(), r5Calls(purposePlan)...),
		identityCall{Op: "Open", Role: kube.Writer, Purpose: purposeWrite},
		identityCall{Op: "OpenForWrite", Role: kube.Writer, Purpose: purposeWrite, Consent: devicekey.ConsentConfirmed})
	if !slices.Equal(run.calls, want) {
		t.Errorf("%s: the identity store saw %+v; want %+v", what, run.calls, want)
	}
	first := slices.IndexFunc(run.cluster, func(r kubetest.Request) bool { return r.As != "reader" })
	if first <= 0 {
		t.Errorf("%s sent the cluster %d requests, the reader's first and then the writer's at %d; want the reader's, then the writer's", what, len(run.cluster), first)
	} else {
		for _, r := range run.cluster[first:] {
			if r.As != fedWriterLabel {
				t.Errorf("%s: %s %s after the reader's as an account other than the federated writer's", what, r.Method, r.Path)
			}
		}
	}
	m3b8dFederatedRoles(t, what, fx.cert, run.fed, []kube.Identity{kube.Reader, kube.Writer})
}

// r5WriteRecord is what writeInstance records beside the reader, for
// meta: a registry, a kernel metering farcast-system and a cost limit,
// FatLine behind a carrier, a keyholder, and storage.
func r5WriteRecord(meta *config.InstanceMetadata) {
	meta.Registry = &config.Registry{Prefix: "us-central1-docker.pkg.dev/proj-test1/farcast-" + writeName, Repository: "farcast-" + writeName, Location: "us-central1"}
	meta.Kernel = &config.Kernel{Deployed: true, Applied: true, Namespaces: []string{tcdeploy.DefaultNamespace}}
	meta.CostLimit = config.CostLimit{Amount: 100, Currency: "USD", Period: "monthly"}
	meta.FatLineDeployed = true
	meta.Carrier = &config.Carrier{Type: "nlb", Endpoint: "192.0.2.10:8443", ServerName: identity.ServerName(writeName)}
	meta.Keyholder = &config.Keyholder{Deployed: true, Replicas: 2}
	meta.Storage = &config.Storage{Bucket: "farcast-atlas-0b0b0b0b", Provider: "gcs", Location: "us-central1"}
}

// r5PlanFixture is planFixtureWith on the certificate route: writeInstance's
// record and keyring, changed by row's edit, prepare and seed, on a record
// whose reader and writer are both on the certificate route
// (r5CertificateInstance), the cluster fake settling what a write leaves
// stored, and the reader's RBAC rendered for the namespaces the record
// meters, as 'reader grant' renders it.
func r5PlanFixture(t *testing.T, row planCommand) r5Fixture {
	t.Helper()
	return r5PlanFixtureOn(t, row, config.RouteCertificate)
}

// r5PlanFixtureOn is r5PlanFixture with the writer on writer's route and the
// reader on the certificate route, granted (r5Instance); writerLeftOut
// records the writer on none and then leaves its entry out
// (leaveOutTheWriter). Only on the certificate route is a writer enrolled.
func r5PlanFixtureOn(t *testing.T, row planCommand, writer config.Route) r5Fixture {
	t.Helper()
	probe := &config.InstanceMetadata{}
	r5WriteRecord(probe)
	if row.edit != nil {
		row.edit(probe)
	}
	var metered []string
	if probe.Kernel != nil {
		metered = probe.Kernel.Namespaces
	}
	var fx r5Fixture
	switch writer {
	case config.RouteCertificate:
		fx = r5CertificateInstance(t, writeName, metered, kubetest.WithSettledWorkloads())
	case writerLeftOut:
		fx = r5Instance(t, writeName, config.RouteNone, metered, kubetest.WithSettledWorkloads())
	default:
		fx = r5Instance(t, writeName, writer, metered, kubetest.WithSettledWorkloads())
	}
	if row.seed != nil {
		row.seed(fx.s)
	}
	r5WriteRecord(fx.meta)
	if row.edit != nil {
		row.edit(fx.meta)
	}
	if writer == writerLeftOut {
		leaveOutTheWriter(t, fx.meta)
	}
	if err := fx.dir.SaveInstanceMetadata(writeName, fx.meta); err != nil {
		t.Fatal("the record could not be saved")
	}
	saveKeyring(t, fx.dir, writeName, appsKeyring(t, "web"))
	if row.prepare != nil {
		row.prepare(t, fx.dir)
	}
	loaded, err := fx.dir.LoadInstanceMetadata(writeName)
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	fx.meta = loaded
	return fx
}

// r5Mark is where each of a fixture's logs stood before one run, so the run's
// own entries can be told apart: the identity seam's calls, the cluster's
// requests, and the federation's requests and issued tokens.
type r5Mark struct{ calls, cluster, fed, tokens int }

func r5MarkOf(fx r5Fixture) r5Mark {
	return r5Mark{len(fx.log.Calls()), len(fx.s.Requests()), len(fx.fed.Requests()), len(fx.fed.ServiceAccountTokens())}
}

// r5PlanRun is one run of a plan row's command: what it printed, its error,
// and what each log gained during it.
type r5PlanRun struct {
	out     []byte
	err     error
	calls   []identityCall
	cluster []kubetest.Request
	fed     []kubetest.FederationRequest
	tokens  []kubetest.ServiceAccountToken
}

// r5RunPlan runs row's command with its flags and extra, in JSON mode, with
// no terminal, wire (when set) setting its seams after its flags are
// parsed. Each run is a process of its own: openRole's credentials are
// forgotten first, so each run opens the reader, and exchanges, afresh.
func r5RunPlan(t *testing.T, fx r5Fixture, row planCommand, wire func(Command), extra ...string) r5PlanRun {
	t.Helper()
	cmd := withFlags(t, row.cmd(), append(slices.Clone(row.flags), extra...)...)
	if wire != nil {
		wire(cmd)
	}
	forgetRoleCredentials()
	m := r5MarkOf(fx)
	env, out, _ := testEnvBoth(fx.dir, output.ModeJSON)
	err := cmd.Run(t.Context(), env, row.args)
	return r5PlanRun{
		out: out.Bytes(), err: err,
		calls:   fx.log.Calls()[m.calls:],
		cluster: fx.s.Requests()[m.cluster:],
		fed:     fx.fed.Requests()[m.fed:],
		tokens:  fx.fed.ServiceAccountTokens()[m.tokens:],
	}
}

// r5ReadAsTheReader fails t unless run read the cluster, and only as the
// reader, through the reader's federated credential alone, opened once, for
// a plan, after a stat of its state: the identity seam saw the reader's
// state (Open, Roles) and then the reader's keys opened for a plan (Open,
// OpenForRead), and nothing of the writer's; the cluster saw at least one
// request, each the reader's; and the federation one exchange and one
// impersonation, the reader's (r5FederatedReaderOnly).
func r5ReadAsTheReader(t *testing.T, what string, fx r5Fixture, run r5PlanRun) {
	t.Helper()
	r5PlanStoreSaw(t, what, run.calls)
	r5OnlyTheReader(t, what, run.cluster)
	r5FederatedReaderOnly(t, what, fx.fed, fx.cert, run.fed, run.tokens, 1, 1)
}

// r5PlanStoreSaw fails t unless the identity seam saw a plan's reader: its
// state by a stat, then its keys opened once for a plan, and after that
// nothing but stats of the reader's state, which a plan's Google reads make
// to tell whether the reader may read each resource (readerMayRead, ADR 0024
// M3b.11); none of them opens a key.
func r5PlanStoreSaw(t *testing.T, what string, got []identityCall) {
	t.Helper()
	head := append(r5StateCalls(), r5Calls(purposePlan)...)
	if len(got) < len(head) {
		r5StoreSaw(t, what, got, head)
		return
	}
	r5StoreSaw(t, what, got[:len(head)], head)
	for _, c := range got[len(head):] {
		if c.Role != kube.Reader || c.Purpose != purposeState || (c.Op != "Open" && c.Op != "RoleState") {
			t.Errorf("%s: after the plan's reader the identity store saw %+v; want stats of the reader's state alone", what, got[len(head):])
			break
		}
	}
}

// r5Digest is the digest of the plan out printed, in JSON mode; the
// document is not quoted when it does not decode.
func r5Digest(t *testing.T, what string, out []byte) string {
	t.Helper()
	var doc plan.Document
	if err := json.Unmarshal(out, &doc); err != nil || doc.Kind != plan.Kind || doc.Digest == "" {
		t.Fatalf("%s printed no plan with a digest", what)
	}
	return doc.Digest
}

// r5Refused fails t unless run was refused with exactly want, kind
// credential_missing, having printed nothing.
func r5Refused(t *testing.T, what string, run r5PlanRun, want string) {
	t.Helper()
	r5RefusedWith(t, what, run, want, kindCredentialMissing)
}

// r5RefusedWith fails t unless run was refused with exactly want, of kind,
// having printed nothing. The refusal itself is not quoted: one in other
// words may be an API server's, which names the account.
func r5RefusedWith(t *testing.T, what string, run r5PlanRun, want, kind string) {
	t.Helper()
	switch {
	case run.err == nil:
		t.Errorf("%s was not refused", what)
	case run.err.Error() != want:
		t.Errorf("%s was refused in other words (kind %s); want the refusal %q", what, kindOf(classified(run.err)), want)
	case kindOf(classified(run.err)) != kind:
		t.Errorf("%s was refused with kind %s; want %s", what, kindOf(classified(run.err)), kind)
	}
	if len(run.out) != 0 {
		t.Errorf("%s printed %d bytes before it was refused", what, len(run.out))
	}
}

// r5NothingToGoogle fails t if row's command reached anything of Google's
// with the installer's key: the provider (opened, a registry ensured, the
// project number or a registry's IAM policy read), the registry (a lookup,
// a push or a build), the bucket's IAM (opened, read or written), storage's
// mint, the keyholder, or the federation's IAM API; and if credentials.yaml,
// the installer's key, was read.
func r5NothingToGoogle(t *testing.T, row planCommand, fx r5Fixture, reads []string) {
	t.Helper()
	f := row.fakes
	if f.opened != 0 || len(f.provider.ensured) != 0 || len(f.provider.grantCalls) != 0 {
		t.Errorf("%s opened the provider %d times, ensured %d registries and made %d grant reads", row, f.opened, len(f.provider.ensured), len(f.provider.grantCalls))
	}
	if n := len(f.builder.resolved) + len(f.builder.built) + len(f.builder.embedded); n != 0 {
		t.Errorf("%s made %d registry lookups, builds or pushes", row, n)
	}
	if g := f.grants; g != nil && g.opened+g.reads+g.sets != 0 {
		t.Errorf("%s opened the bucket's IAM %d times, read it %d times and wrote it %d times", row, g.opened, g.reads, g.sets)
	}
	if f.storages != 0 || f.keyholders != 0 {
		t.Errorf("%s minted storage %d times and opened the keyholder %d times", row, f.storages, f.keyholders)
	}
	for _, r := range fx.fed.Requests() {
		if r.Server == "iamapi" {
			t.Errorf("%s reached the IAM API", row)
		}
	}
	r5NeverRead(t, row.String(), reads, fx.dir, writeName)
}

// r5RealPinWriter sets a storage key pin's or rotate's pin store to the
// writer farcast opens, openPinStore (openWriter), in place of the row's
// counting refusal: on the certificate route openRole opens it after the
// comparison, with --confirm's consent (ADR 0024 M3b.8). Its keyholder is
// a fake whose replicas are serving, each open counted on the row's fakes,
// so the hand-over, over FatLine's tunnel, completes.
func r5RealPinWriter(t *testing.T, f *planFakes) func(Command) {
	keyholder := func(ctx context.Context, env *Env, name string) (sealStateClient, func(), error) {
		f.keyholders++
		return openerFor(&fakeStateKeyholder{phase: "unsealed"})(ctx, env, name)
	}
	return func(cmd Command) {
		switch c := cmd.(type) {
		case *keyPinCommand:
			c.newPinStore, c.newKeyholder = openPinStore, keyholder
		case *keyRotateCommand:
			c.newPinStore, c.newKeyholder = openPinStore, keyholder
		default:
			t.Fatalf("%T has no pin store", cmd)
		}
	}
}

// ADR 0024 M3b.7, R5 (TestPlansOpenOnlyTheReaderKeys): on a record whose
// reader and writer are both on the certificate route, with identity/writer/
// mode 000 and the federation fake ready to answer the writer, each plan
// that reads the cluster, under --plan and under --confirm, opens only the
// reader: its state by a stat, then its keys for a plan, once per run; the
// cluster sees only the reader, and the federation the reader's exchange and
// impersonation alone.
//
//   - kernel deploy, storage deploy, ai deploy and build read the cluster, then, since
//     ADR 0024 M3b.11, read nothing of Google where the reader is not
//     granted the registry and the bucket (unread), and print their plan;
//     --confirm of another digest computes the plan again and is refused at
//     the comparison, plan_changed; nothing reaches the provider, the
//     registry or the bucket's IAM, credentials.yaml is never read, and the
//     writer's seam is never asked for.
//   - storage key pin and storage key rotate with a keyholder read no Google:
//     --plan prints the plan, with identity/writer/ at mode 000, and
//     --confirm of its digest, the writer's keys readable again, computes it
//     again as the reader, compares, and only then opens the writer, with
//     --confirm's consent (ADR 0024 M3b.8), and writes as the federated
//     writer, its leaf exchanged at the writer's audience; the keyholder is
//     reached over FatLine's tunnel, for the hand-over.
//   - run's deploy plan is printed by --confirm with the fetch plan's digest
//     and computed by --confirm of any other: its fetch plan, under --plan,
//     opens nothing and reads no cluster; --confirm of another digest reads
//     the fetch Job a deploy digest names as the reader, computes the deploy
//     plan, reading nothing of Google (unread), and is refused at the
//     comparison, plan_changed, the writer never asked for.
func TestPlansOpenOnlyTheReaderKeys(t *testing.T) {
	for _, tc := range []struct {
		name, shape string
		google      bool
	}{
		{"kernel deploy", "the carried image", true},
		{"storage deploy", "the recorded bucket", true},
		{"ai deploy", "a first deploy", true},
		{"build", "a named builder", true},
		{"storage key pin", "a pin to write", false},
		{"storage key rotate", "with a keyholder", false},
	} {
		row := planCommandNamed(t, tc.name, tc.shape)
		t.Run(row.String(), func(t *testing.T) {
			if !row.readsCluster || row.identity != "reader" {
				t.Fatalf("%s is not a plan that reads the cluster as the reader", row)
			}
			fx := r5PlanFixture(t, row)
			r5LockWriterKeys(t, fx.cert)
			reads := observeConfigReads(t)

			planned := r5RunPlan(t, fx, row, nil, "--plan")
			r5ReadAsTheReader(t, row.String()+" --plan", fx, planned)
			if tc.google {
				if planned.err != nil {
					t.Fatalf("%s --plan refused (kind %s)", row, kindOf(classified(planned.err)))
				}
				r5Digest(t, row.String()+" --plan", planned.out)
				confirmed := r5RunPlan(t, fx, row, nil, "--confirm", zeroDigest)
				r5ReadAsTheReader(t, row.String()+" --confirm", fx, confirmed)
				if kindOf(classified(confirmed.err)) != kindPlanChanged {
					t.Errorf("%s --confirm of another digest refused with kind %s; want plan_changed", row, kindOf(classified(confirmed.err)))
				}
			} else {
				if planned.err != nil {
					t.Fatalf("%s --plan refused (kind %s)", row, kindOf(classified(planned.err)))
				}
				digest := r5Digest(t, row.String()+" --plan", planned.out)
				if err := os.Chmod(filepath.Join(fx.cert.Dir, "writer"), 0o700); err != nil {
					t.Fatal("identity/writer/ could not be made readable again")
				}
				confirmed := r5RunPlan(t, fx, row, r5RealPinWriter(t, row.fakes), "--confirm", digest)
				if confirmed.err != nil {
					t.Fatalf("%s --confirm of its plan's digest failed (kind %s)", row, kindOf(classified(confirmed.err)))
				}
				r5ReadThenTheWriter(t, row.String()+" --confirm", fx, confirmed)
				var written bool
				for _, r := range confirmed.cluster {
					if r.As == fedWriterLabel && r.Method != http.MethodGet && strings.HasSuffix(r.Path, "/configmaps/"+dsdeploy.PinConfigMapName("")) ||
						r.As == fedWriterLabel && r.Method == http.MethodPost && strings.HasSuffix(r.Path, "/configmaps") {
						written = true
					}
				}
				if !written {
					t.Errorf("%s --confirm wrote no key pin as the federated writer", row)
				}
				if row.fakes.keyholders == 0 {
					t.Errorf("%s --confirm never opened the keyholder; want it reached for the hand-over", row)
				}
				// The hand-over goes over FatLine's tunnel, not to Google.
				row.fakes.keyholders = 0
			}
			if len(row.fakes.readers) == 0 || slices.ContainsFunc(row.fakes.readers, func(id kube.Identity) bool { return id != kube.Reader }) {
				t.Errorf("%s opened its reader seam as %v; want the reader", row, row.fakes.readers)
			}
			if row.fakes.writers != 0 {
				t.Errorf("%s asked for the writer %d times", row, row.fakes.writers)
			}
			r5NothingToGoogle(t, row, fx, reads())
		})
	}

	row := runDeployRowNamed(t, "deploy into a metered namespace")
	t.Run(row.String(), func(t *testing.T) {
		fx := r5PlanFixture(t, row)
		r5LockWriterKeys(t, fx.cert)
		reads := observeConfigReads(t)

		fetch := r5RunPlan(t, fx, row, nil, "--plan")
		if fetch.err != nil {
			t.Fatalf("run --plan refused (kind %s)", kindOf(classified(fetch.err)))
		}
		if len(fetch.calls)+len(fetch.cluster)+len(fetch.fed) != 0 {
			t.Errorf("run's fetch plan opened the identity store %d times and sent %d requests to the cluster and %d to the federation; it reads no cluster",
				len(fetch.calls), len(fetch.cluster), len(fetch.fed))
		}
		r5Digest(t, "run --plan", fetch.out)

		run := r5RunPlan(t, fx, row, nil, "--confirm", zeroDigest)
		if kindOf(classified(run.err)) != kindPlanChanged {
			t.Errorf("run --confirm of another digest refused with kind %s; want plan_changed", kindOf(classified(run.err)))
		}
		r5OnlyTheReader(t, "run --confirm of another digest", run.cluster)
		if row.fakes.writers != 0 {
			t.Errorf("run --confirm asked for the writer %d times; want none", row.fakes.writers)
		}
		r5NothingToGoogle(t, row, fx, reads())
	})
}

// ADR 0024 M3b.7, Q1, for a plan's Google reads, inverted at M3b.11 (E6):
// a plan's Google reads are the reader's, whatever the writer's route. On a
// record whose reader is on the certificate route, granted the registry and
// the bucket, and whose writer is on none, whose writer's entry is left
// out, or whose writer is on the public-key or the uploaded-key route,
// kernel deploy's plan (the registry's lookup of the carried image),
// storage deploy's (the bucket's IAM policy) and build's (the repository's
// IAM policy), under --plan, read the cluster as the reader alone and then
// Google, through the provider or the bucket's IAM, and print their plan:
// nothing is ensured, pushed, built, minted or written, the writer's seam
// is never asked for, and credentials.yaml is never read.
func TestPlansReadGoogleAsTheReaderOnEveryWriterRoute(t *testing.T) {
	for _, w := range otherWriterRoutes() {
		for _, tc := range []struct{ name, shape string }{
			{"kernel deploy", "the carried image"},
			{"storage deploy", "the recorded bucket"},
			{"build", "a named builder"},
		} {
			row := planCommandNamed(t, tc.name, tc.shape)
			t.Run(w.String()+", "+row.String(), func(t *testing.T) {
				if !row.readsCluster || row.identity != "reader" {
					t.Fatalf("%s is not a plan that reads the cluster as the reader", row)
				}
				fx := r5PlanFixtureOn(t, row, w.route)
				m3b10cRecordEdit(t, fx.dir, writeName, recordGrantedResources)
				reads := observeConfigReads(t)

				planned := r5RunPlan(t, fx, row, nil, "--plan")
				if planned.err != nil {
					t.Fatalf("%s --plan refused (kind %s)", row, kindOf(classified(planned.err)))
				}
				r5Digest(t, row.String()+" --plan", planned.out)
				r5OnlyTheReader(t, row.String()+" --plan", planned.cluster)
				f := row.fakes
				if f.opened == 0 && (f.grants == nil || f.grants.opened == 0) {
					t.Errorf("%s read nothing of Google as the reader", row)
				}
				if f.writers != 0 || len(f.provider.ensured)+len(f.builder.built)+len(f.builder.embedded) != 0 || f.storages != 0 ||
					(f.grants != nil && f.grants.sets != 0) {
					t.Errorf("%s asked for the writer %d times, ensured %d registries, built or pushed, minted storage or wrote a policy", row, f.writers, len(f.provider.ensured))
				}
				r5NeverRead(t, row.String(), reads(), fx.dir, writeName)
			})
		}
	}
}

// r5ForbidServiceAccount queues, for the next GET of the ServiceAccount
// farcast-system/account, the API server's RBAC refusal: a 403 whose body
// is a Kubernetes Status naming the caller, as the API server answers a
// reader whose rule set lacks that read (a reader granted before ADR 0023
// M2.8, A33-17). The fixture's reader is bound with the read, under an email
// drawn for the test that no stream of the test's own can name, so the
// refusal is injected for the one read. It returns the request's path.
func r5ForbidServiceAccount(s *kubetest.Server, account string) string {
	path := "/api/v1/namespaces/" + tcdeploy.DefaultNamespace + "/serviceaccounts/" + account
	s.Fail(http.MethodGet, path, http.StatusForbidden, kube.Status{})
	return path
}

// ADR 0024 M3b.7, round 3's P-b (msgReaderLacksServiceAccounts): on a record
// whose reader is on the certificate route, granted, and whose ServiceAccount
// read the API server's RBAC refuses (r5ForbidServiceAccount), build --plan
// (the builder's account, the push grant), storage deploy --plan (the
// keyholder's, the bucket grant), run's deploy plan computed by --confirm of
// another digest, and run --confirm of the fetch plan's digest, which reads
// the builder's account before the writer opens, are refused there, kind
// forbidden, having printed nothing, in exactly these words: with the writer
// on the Google-made-key route "run 'farcast reader grant atlas' again,
// which adds that read, then plan again", as before M3b.7; on every other
// writer route (certificate, uploaded_key, public_key, none) "'farcast
// reader grant atlas' adds that read" and when the writer opens
// (writerStep), never "run 'farcast reader grant". Each names 'reader grant'
// once and the reader's email nowhere, and the fetch plan's adds that
// nothing was written. The account was read, as the reader alone, through
// the reader's keys opened once for a plan; the writer was never asked for,
// nothing reached Google, credentials.yaml was never read, and nothing was
// applied. Since ADR 0024 M3b.8 run --confirm, of either digest, reaches
// that read only with the writer on the Google-made-key route: on every
// other it is refused first, in googleAPIRefused's words for that route,
// before anything is opened, since its deploy plan would need the
// installer's key.
func TestAPlansServiceAccountRefusalNamesTheGrantByTheWritersRoute(t *testing.T) {
	const (
		another = "another digest"
		fetched = "the fetch plan's digest"
	)
	for _, w := range readerRemedyRows {
		for _, tc := range []struct {
			name, shape    string
			account, grant string
			// confirm is "" for --plan, another for --confirm of
			// zeroDigest, and fetched for --confirm of the fetch plan's
			// digest.
			confirm string
		}{
			{"build", "a named builder", pbuild.ServiceAccount, plan.GrantPush, ""},
			{"storage deploy", "the recorded bucket", dsdeploy.DefaultName, plan.GrantBucket, ""},
			{"run", "deploy into a metered namespace", pbuild.ServiceAccount, plan.GrantPush, another},
			{"run", "deploy into a metered namespace", pbuild.ServiceAccount, plan.GrantPush, fetched},
		} {
			what := tc.name + " --plan"
			if tc.confirm != "" {
				what = tc.name + " --confirm of " + tc.confirm
			}
			t.Run(string(w.writer)+", "+what, func(t *testing.T) {
				var row planCommand
				if tc.name == "run" {
					row = runDeployRowNamed(t, tc.shape)
				} else {
					row = planCommandNamed(t, tc.name, tc.shape)
				}
				fx := r5PlanFixtureOn(t, row, w.writer)
				reads := observeConfigReads(t)
				remedy := "run 'farcast reader grant atlas' again, which adds that read, then plan again"
				if !w.opens() {
					remedy = "'farcast reader grant atlas' adds that read" + w.step
				}
				want := "the instance's reader may not read the ServiceAccount " + tcdeploy.DefaultNamespace + "/" + tc.account +
					", whose uid the " + tc.grant + " grant names since ADR 0023 M2.8; " + remedy + " (kube: forbidden)"

				args := []string{"--plan"}
				switch tc.confirm {
				case another:
					args = []string{"--confirm", zeroDigest}
				case fetched:
					fetch := r5RunPlan(t, fx, row, nil, "--plan")
					if fetch.err != nil {
						t.Fatalf("run --plan refused (kind %s)", kindOf(classified(fetch.err)))
					}
					args = []string{"--confirm", r5Digest(t, "run --plan", fetch.out)}
					want += " Nothing was written."
				}
				// run's deploy needs the writer's Google calls: on every
				// writer route but the Google-made-key and the certificate
				// route --confirm of either digest is refused in that
				// route's words before anything is opened (ADR 0024 M3b.8;
				// since M3b.11 in googleWriterRefused's words), so the
				// account is never read.
				if refused := googleWriterRefused(writeName, fx.meta); tc.name == "run" && refused != nil {
					run := r5RunPlan(t, fx, row, nil, args...)
					r5Refused(t, what, run, refused.Error())
					if len(run.calls)+len(run.cluster)+len(run.fed) != 0 || row.fakes.writers != 0 || len(row.fakes.readers) != 0 {
						t.Errorf("%s opened the identity store %d times, sent %d requests to the cluster and %d to the federation, and asked for the writer %d times and the reader %d times; want none",
							what, len(run.calls), len(run.cluster), len(run.fed), row.fakes.writers, len(row.fakes.readers))
					}
					r5NothingToGoogle(t, row, fx, reads())
					return
				}
				path := r5ForbidServiceAccount(fx.s, tc.account)
				run := r5RunPlan(t, fx, row, nil, args...)

				r5RefusedWith(t, what, run, want, kindForbidden)
				if run.err != nil {
					msg := run.err.Error()
					if !errors.Is(run.err, tkube.ErrForbidden) {
						t.Errorf("%s's refusal does not match the forbidden sentinel", what)
					}
					if strings.Count(msg, "reader grant") != 1 || strings.Contains(msg, fx.cert.ReaderEmail) {
						t.Errorf("%s's refusal names 'reader grant' %d times, and the reader's email %t; want once, and no email",
							what, strings.Count(msg, "reader grant"), strings.Contains(msg, fx.cert.ReaderEmail))
					}
					if !w.opens() && strings.Contains(msg, "run 'farcast reader grant") {
						t.Errorf("%s's refusal says to run 'farcast reader grant', which opens the writer on %s", what, w.writer)
					}
				}
				if !slices.ContainsFunc(run.cluster, func(r kubetest.Request) bool {
					return r.Method == http.MethodGet && r.Path == path && r.As == "reader"
				}) {
					t.Errorf("%s never read the ServiceAccount %s/%s as the reader", what, tcdeploy.DefaultNamespace, tc.account)
				}
				for _, r := range run.cluster {
					if r.Method != http.MethodGet {
						t.Errorf("%s sent %s %s; a refused plan writes nothing", what, r.Method, r.Path)
					}
				}
				r5OnlyTheReader(t, what, run.cluster)
				r5PlanStoreSaw(t, what, run.calls)
				if row.fakes.writers != 0 {
					t.Errorf("%s asked for the writer %d times", what, row.fakes.writers)
				}
				r5NothingToGoogle(t, row, fx, reads())
			})
		}
	}
}

// ADR 0024 M3b.7, round 3's P-b (msgUnmeteredNamespace): run's deploy plan
// into my-platform, which exists and which the kernel does not meter, on a
// record whose reader is on the certificate route, granted, is blocked,
// forbidden. Since ADR 0024 M3b.8 that block is reached only with the
// writer on the Google-made-key route, where this machine opens the writer:
// --confirm of another digest computes it as the reader and is refused at
// the comparison, plan_changed, naming it; --confirm of that digest
// computes it again and is refused with its block, kind forbidden, having
// printed nothing, in exactly these words: "run 'farcast kernel meter atlas
// my-platform' first", as before M3b.7, and never 'reader grant'. Both
// read as the reader alone, the writer is never asked for, nothing reaches
// Google, and nothing is applied. On every other writer route
// (certificate, uploaded_key, public_key, none), whose deploy plan would
// need the installer's key at the push grant, --confirm of any digest is
// refused first, in googleAPIRefused's words for that route, before
// anything is opened or read (fix round 2, Q10: the route-keyed block
// msgUnmeteredNamespaceOnly could no longer be reached, and went).
func TestRunsUnmeteredNamespaceNamesKernelMeterByTheWritersRoute(t *testing.T) {
	const lead = `namespace "` + runTarget + `" exists and is not metered, so its reader cannot read it; `
	const remedy = "run 'farcast kernel meter " + writeName + " " + runTarget + "' first"
	for _, w := range readerRemedyRows {
		t.Run("the writer on "+string(w.writer), func(t *testing.T) {
			row := runDeployRowNamed(t, "deploy into an unmetered namespace")
			fx := r5PlanFixtureOn(t, row, w.writer)
			reads := observeConfigReads(t)

			computed := r5RunPlan(t, fx, row, nil, "--confirm", zeroDigest)
			if refused := googleWriterRefused(writeName, fx.meta); refused != nil {
				r5Refused(t, "run --confirm of another digest", computed, refused.Error())
				if len(computed.calls)+len(computed.cluster)+len(computed.fed) != 0 || row.fakes.writers != 0 || len(row.fakes.readers) != 0 {
					t.Errorf("run --confirm of another digest opened the identity store %d times, sent %d requests to the cluster and %d to the federation, and asked for the writer %d times and the reader %d times; want none",
						len(computed.calls), len(computed.cluster), len(computed.fed), row.fakes.writers, len(row.fakes.readers))
				}
				r5NothingToGoogle(t, row, fx, reads())
				return
			}
			var m []string
			if computed.err != nil {
				m = planChangedNaming.FindStringSubmatch(computed.err.Error())
			}
			if m == nil || kindOf(classified(computed.err)) != kindPlanChanged {
				t.Fatalf("run --confirm of another digest was not refused at the comparison, naming its deploy plan (kind %s)", kindOf(classified(computed.err)))
			}
			blocked := r5RunPlan(t, fx, row, nil, "--confirm", m[1])
			r5RefusedWith(t, "run --confirm of its deploy plan's digest", blocked, lead+remedy, kindForbidden)
			if blocked.err != nil {
				msg := blocked.err.Error()
				if strings.Count(msg, "kernel meter") != 1 || strings.Contains(msg, "reader grant") {
					t.Errorf("the block names kernel meter %d times and reader grant %t; want kernel meter once and no reader grant",
						strings.Count(msg, "kernel meter"), strings.Contains(msg, "reader grant"))
				}
			}
			for _, run := range []struct {
				what string
				run  r5PlanRun
			}{{"run --confirm of another digest", computed}, {"run --confirm of its deploy plan's digest", blocked}} {
				r5OnlyTheReader(t, run.what, run.run.cluster)
				r5PlanStoreSaw(t, run.what, run.run.calls)
				for _, r := range run.run.cluster {
					if r.Method != http.MethodGet {
						t.Errorf("%s sent %s %s; a blocked plan writes nothing", run.what, r.Method, r.Path)
					}
				}
			}
			if row.fakes.writers != 0 {
				t.Errorf("run asked for the writer %d times", row.fakes.writers)
			}
			r5NothingToGoogle(t, row, fx, reads())
		})
	}
}

// ADR 0024 M3b.7, round 3's P-c (meteredReaderNote): kernel meter atlas
// extra --plan, on a record whose reader is on the certificate route,
// granted the metered scope, and whose recorded reader email is not its
// reader account's, binds no reader in extra and carries, as its one
// notice, the warning that none is added, in exactly these words: with the
// writer on the Google-made-key route "'farcast reader grant atlas' binds
// the reader in every metered namespace once the record is fixed.", as
// before M3b.7; on every other writer route (certificate, uploaded_key,
// public_key, none) "Once the record is fixed, 'farcast reader grant atlas'
// binds the reader in every metered namespace" and when the writer opens
// (writerStep), never "run 'farcast reader grant". The human rendering shows the same notice, nothing is
// printed on stderr, and the plan reads the record alone: nothing reaches
// the cluster, the federation or the identity store.
func TestKernelMetersReaderWarningNamesTheGrantByTheWritersRoute(t *testing.T) {
	const lead = `Warning: no reader binding is added: instance "atlas" records a reader email that is not its reader account's on the certificate route; ` +
		"no RBAC was rendered for it. "
	for _, w := range readerRemedyRows {
		t.Run("the writer on "+string(w.writer), func(t *testing.T) {
			fx := r5Instance(t, writeName, w.writer, nil)
			if fx.meta.Reader == nil || fx.meta.Reader.Scope != readerScopeMetered {
				t.Fatal("the fixture's reader was not granted the metered scope")
			}
			fx.meta.Kernel = &config.Kernel{Deployed: true, Applied: true, Namespaces: []string{tcdeploy.DefaultNamespace}}
			fx.meta.Reader.Email = "someone-else@proj-test1.iam.gserviceaccount.com"
			if err := fx.dir.SaveInstanceMetadata(writeName, fx.meta); err != nil {
				t.Fatal("the record could not be saved")
			}
			want := lead + "'farcast reader grant atlas' binds the reader in every metered namespace once the record is fixed."
			if !w.opens() {
				want = lead + "Once the record is fixed, 'farcast reader grant atlas' binds the reader in every metered namespace" + w.step + "."
			}

			for _, mode := range []output.Mode{output.ModeJSON, output.ModeHuman} {
				cmd := withFlags(t, &kernelMeterCommand{}, "--plan")
				env, out, errb := testEnvBoth(fx.dir, mode)
				if err := cmd.Run(t.Context(), env, []string{writeName, writeNewNamespace}); err != nil {
					t.Fatalf("kernel meter --plan refused (kind %s)", kindOf(classified(err)))
				}
				if errb.Len() != 0 {
					t.Errorf("kernel meter --plan printed %d bytes on stderr", errb.Len())
				}
				if mode == output.ModeHuman {
					if !strings.Contains(out.String(), strings.Join(noticeLines(noticeFact(want)), "\n")+"\n") {
						t.Errorf("the rendering does not show the warning for the writer on %s, %q", w.writer, want)
					}
					continue
				}
				var doc plan.Document
				if err := json.Unmarshal(out.Bytes(), &doc); err != nil || doc.Kind != plan.Kind {
					t.Fatal("kernel meter --plan printed no plan")
				}
				b := decodedBound(t, doc)
				if got := noticesOf(b); len(got) != 1 || got[0] != want {
					once := len(got) == 1
					t.Errorf("the plan's notices are not the warning for the writer on %s, %q (%d notices; it says 'Once the record is fixed' first %t, "+
						"and when the writer opens %t)", w.writer, want, len(got), once && strings.Contains(got[0], "Once the record is fixed,"),
						once && w.step != "" && strings.Contains(got[0], w.step))
				}
				i := slices.IndexFunc(b.Facts, func(f plan.Fact) bool { _, ok := f.(plan.MeterFact); return ok })
				if i < 0 {
					t.Fatal("the plan carries no meter fact")
				}
				if mf := b.Facts[i].(plan.MeterFact); mf.Reader != "" || len(mf.ReaderBindingsCreated) != 0 || !slices.Equal(mf.Add, []string{writeNewNamespace}) {
					t.Errorf("the meter fact binds a reader %t in %d namespaces, adding %v; want no reader, adding %s",
						mf.Reader != "", len(mf.ReaderBindingsCreated), mf.Add, writeNewNamespace)
				}
			}
			if n := len(fx.s.Requests()) + len(fx.fed.Requests()); n != 0 {
				t.Errorf("kernel meter --plan sent %d requests to the cluster and the federation; it reads the record alone", n)
			}
			if calls := fx.log.Calls(); len(calls) != 0 {
				t.Errorf("kernel meter --plan opened the identity store (%+v); it reads the record alone", calls)
			}
		})
	}
}

// ADR 0024 M3b.7, round 4's S-b (meteredReaderNote): kernel meter atlas
// extra --plan, on a record whose reader is recorded with the metered
// scope, as 'reader grant' records it, on a route openRole refuses other
// than none: the public-key route, and the Google-made-key route, which
// farcast does not open for a reader. Each reader is tried with the email
// farcast derives and with another one, beside a writer on the
// certificate route, on none, and on the Google-made-key route. The plan
// binds no reader in extra. Its one notice is openRole's own refusal of the
// reader, in exactly its words, kind credential_missing, and nothing more:
// no 'reader grant', no "once the record is fixed", and no clause saying
// when the writer opens (writerStep). With the writer on the
// Google-made-key route and the reader on the uploaded-key route, the plan
// is as before M3b.7. For the reader farcast derives it carries no notice
// and binds the reader in extra. For another email its one notice is
// readerSubject's refusal, then "'farcast reader grant atlas' binds the
// reader in every metered namespace once the record is fixed.". The human
// rendering shows the same notice, nothing is printed on stderr, and
// nothing in the config directory changes.
func TestKernelMetersReaderWarningIsOpenRolesRefusalOfARouteItRefuses(t *testing.T) {
	const other = "someone-else@proj-test1.iam.gserviceaccount.com"
	refusals := map[config.Route]string{
		config.RoutePublicKey:     `instance "atlas"'s reader on the public-key route opens from M3b.18; nothing was sent`,
		config.RouteGoogleMadeKey: `instance "atlas"'s reader on the google_made_key route is not one farcast opens; nothing was sent`,
	}
	// The warning is the refusal without its "; nothing was sent": the
	// commands that carry it go on to write.
	warnings := map[config.Route]string{
		config.RoutePublicKey:     `Warning: no reader binding is added: instance "atlas"'s reader on the public-key route opens from M3b.18.`,
		config.RouteGoogleMadeKey: `Warning: no reader binding is added: instance "atlas"'s reader on the google_made_key route is not one farcast opens.`,
	}
	type row struct {
		writer, reader config.Route
		derived        bool
	}
	var rows []row
	for _, reader := range []config.Route{config.RoutePublicKey, config.RouteGoogleMadeKey} {
		for _, writer := range []config.Route{config.RouteCertificate, config.RouteNone, config.RouteGoogleMadeKey} {
			for _, derived := range []bool{true, false} {
				rows = append(rows, row{writer, reader, derived})
			}
		}
	}
	rows = append(rows, row{config.RouteGoogleMadeKey, config.RouteUploadedKey, true}, row{config.RouteGoogleMadeKey, config.RouteUploadedKey, false})

	for _, r := range rows {
		email := "the derived email"
		if !r.derived {
			email = "another email"
		}
		t.Run("the reader on "+string(r.reader)+", "+email+", the writer on "+string(r.writer), func(t *testing.T) {
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			meta := gateRecord(t, dir, writeName, r.writer, r.reader, readerGranted)
			if meta.Reader == nil || meta.Reader.Scope != readerScopeMetered || meta.Reader.Email != readerEmail(writeName, meta.Project) {
				t.Fatal("the fixture's reader is not the derived reader granted the metered scope")
			}
			meta.Kernel = &config.Kernel{Deployed: true, Applied: true, Namespaces: []string{tcdeploy.DefaultNamespace}}
			if !r.derived {
				meta.Reader.Email = other
			}
			if err := dir.SaveInstanceMetadata(writeName, meta); err != nil {
				t.Fatal("the record could not be saved")
			}
			loaded, err := dir.LoadInstanceMetadata(writeName)
			if err != nil {
				t.Fatal("the record could not be loaded")
			}

			var want string // "" for no notice, and the reader bound in extra
			refusal, refused := refusals[r.reader]
			switch {
			case refused:
				// openRole's own refusal of this reader, in its words and kind.
				_, oerr := openRole(clusterRef{Dir: dir, Meta: loaded, Identity: kube.Reader}, purposePlan)
				if oerr == nil || oerr.Error() != refusal || kindOf(classified(oerr)) != kindCredentialMissing {
					t.Fatalf("openRole does not refuse the reader on %s as the row says (kind %s): %q", r.reader, kindOf(classified(oerr)), printable(fmt.Sprint(oerr)))
				}
				want = warnings[r.reader]
			case !r.derived:
				want = fmt.Sprintf(`Warning: no reader binding is added: instance %q records the reader %q, which is not the reader farcast derives for it (%s); `+
					`no RBAC was rendered for it. 'farcast reader grant %s' binds the reader in every metered namespace once the record is fixed.`,
					writeName, other, readerEmail(writeName, loaded.Project), writeName)
			}
			before := treeOf(t, string(dir))

			for _, mode := range []output.Mode{output.ModeJSON, output.ModeHuman} {
				cmd := withFlags(t, &kernelMeterCommand{}, "--plan")
				env, out, errb := testEnvBoth(dir, mode)
				if err := cmd.Run(t.Context(), env, []string{writeName, writeNewNamespace}); err != nil {
					t.Fatalf("kernel meter --plan refused (kind %s)", kindOf(classified(err)))
				}
				if errb.Len() != 0 {
					t.Errorf("kernel meter --plan printed %d bytes on stderr", errb.Len())
				}
				if mode == output.ModeHuman {
					switch {
					case want == "" && strings.Contains(out.String(), "Warning:"):
						t.Error("the rendering shows a warning; want none")
					case want != "" && !strings.Contains(out.String(), strings.Join(noticeLines(noticeFact(want)), "\n")+"\n"):
						t.Errorf("the rendering does not show the warning %q", printable(want))
					}
					continue
				}
				var doc plan.Document
				if err := json.Unmarshal(out.Bytes(), &doc); err != nil || doc.Kind != plan.Kind {
					t.Fatal("kernel meter --plan printed no plan")
				}
				b := decodedBound(t, doc)
				got := noticesOf(b)
				switch {
				case want == "" && len(got) != 0:
					t.Errorf("the plan carries %d notices; want none", len(got))
				case want != "" && (len(got) != 1 || got[0] != want):
					t.Errorf("the plan's notices are not the one warning %q (%d notices)", printable(want), len(got))
					for _, n := range got {
						t.Errorf("  notice: %q", printable(n))
					}
				}
				for _, n := range got {
					if refused && (strings.Contains(n, "reader grant") || strings.Contains(n, "record is fixed") || strings.Contains(n, "when the writer") ||
						strings.Contains(n, "record names none")) {
						t.Error("the warning names 'reader grant', the record's fix or when the writer opens; want openRole's refusal alone")
					}
				}
				i := slices.IndexFunc(b.Facts, func(f plan.Fact) bool { _, ok := f.(plan.MeterFact); return ok })
				if i < 0 {
					t.Fatal("the plan carries no meter fact")
				}
				mf := b.Facts[i].(plan.MeterFact)
				if !slices.Equal(mf.Add, []string{writeNewNamespace}) {
					t.Errorf("the meter fact adds %v; want %s", mf.Add, writeNewNamespace)
				}
				if want != "" && (mf.Reader != "" || len(mf.ReaderBindingsCreated) != 0) {
					t.Errorf("the meter fact binds a reader %t in %d namespaces; want no reader", mf.Reader != "", len(mf.ReaderBindingsCreated))
				}
				if want == "" && (mf.Reader != readerEmail(writeName, loaded.Project) || !slices.Equal(mf.ReaderBindingsCreated, []string{writeNewNamespace})) {
					t.Errorf("the meter fact binds the derived reader %t in %v; want it bound in %s",
						mf.Reader == readerEmail(writeName, loaded.Project), mf.ReaderBindingsCreated, writeNewNamespace)
				}
			}
			sameTree(t, "kernel meter --plan", before, treeOf(t, string(dir)))
		})
	}
}
