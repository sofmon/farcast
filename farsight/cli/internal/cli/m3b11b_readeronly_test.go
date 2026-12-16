package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.11, builder B, test 9 (E6): a reader-only device, one whose
// writer is on a route this machine does not open (uploaded_key, none,
// public_key), plans and reads as its certificate reader. No failure
// message here quotes a path, an email, a key or a drawn ID.

// Test 9 (E6): with the reader on the certificate route, granted the
// registry and the bucket, and the writer on each route this machine does
// not open, kernel deploy --plan computes, reading the cluster and Google as
// the reader alone and opening no writer; its --confirm, the digest
// matching, reaches the writer only after the comparison, where it stops,
// nothing applied. storage ls through the router reads the bucket as the
// reader alone and never reads credentials.yaml; with the reader not
// granted the bucket it is refused, credential_missing, offering no --yes,
// since this machine could not open the writer it would read as. connect's
// first deploy and redeploy under --yes, which would make the writer's
// Google calls, are refused before anything is opened, in
// googleWriterRefused's words for the route.
func TestM3b11AReaderOnlyDevicePlansAndReads(t *testing.T) {
	for _, w := range otherWriterRoutes() {
		t.Run(w.String()+"; kernel deploy", func(t *testing.T) {
			row := planCommandNamed(t, "kernel deploy", "the carried image")
			fx := r5PlanFixtureOn(t, row, w.route)
			m3b10cRecordEdit(t, fx.dir, writeName, recordGrantedResources)
			reads := observeConfigReads(t)
			planned := r5RunPlan(t, fx, row, nil, "--plan")
			if planned.err != nil {
				t.Fatalf("kernel deploy --plan with %s = %s", w, m3b9dSaid(planned.err))
			}
			r5OnlyTheReader(t, "kernel deploy --plan", planned.cluster)
			if row.fakes.opened == 0 || len(row.fakes.builder.resolved) == 0 {
				t.Errorf("kernel deploy --plan with %s read nothing of the registry (opened %d)", w, row.fakes.opened)
			}
			if row.fakes.writers != 0 {
				t.Errorf("kernel deploy --plan with %s asked for the writer %d times", w, row.fakes.writers)
			}
			confirmed := r5RunPlan(t, fx, row, nil, "--confirm", r5Digest(t, "kernel deploy --plan", planned.out))
			if confirmed.err == nil || kindOf(classified(confirmed.err)) == kindPlanChanged {
				t.Errorf("kernel deploy --confirm of its plan with %s = %s; want it past the comparison and stopped at the writer", w, m3b9dSaid(confirmed.err))
			}
			if row.fakes.writers != 1 || len(row.fakes.provider.ensured)+len(row.fakes.builder.embedded)+len(row.fakes.builder.built) != 0 {
				t.Errorf("kernel deploy --confirm with %s asked for the writer %d times, ensured %d, pushed or built; want the writer once, nothing else",
					w, row.fakes.writers, len(row.fakes.provider.ensured))
			}
			for _, r := range confirmed.cluster {
				if r.Method != "GET" {
					t.Errorf("kernel deploy --confirm with %s sent %s %s", w, r.Method, r.Path)
				}
			}
			r5NeverRead(t, "kernel deploy", reads(), fx.dir, writeName)
		})
		for _, d := range []struct {
			name string
			rig  func(t *testing.T, edits ...rigEdit) *deployRig
		}{{"connect", newConnectRig}, {"redeploy", newRedeployRig}} {
			t.Run(w.String()+"; "+d.name+" --yes", func(t *testing.T) {
				r := d.rig(t, onTheWriterRoute(w.route))
				opened := 0
				r.configure = m3b11bCountOpens(&opened)
				_, _, err := r.run(t, output.ModeJSON, "--yes")
				if want := w.refusalOf(prodName); err == nil || err.Error() != want || kindOf(classified(err)) != kindCredentialMissing {
					t.Errorf("%s --yes with %s = %s; want %q, credential_missing", d.name, w, m3b9dSaid(err), want)
				}
				if r.writers+opened != 0 {
					t.Errorf("%s --yes with %s asked for its writer %d times and opened the provider %d", d.name, w, r.writers, opened)
				}
			})
		}
		t.Run(w.String()+"; storage ls", func(t *testing.T) {
			t.Chdir(t.TempDir())
			dir := googleRouteRecord(t, w.route)
			log := useCertificateSeams(t, kubetest.NewFederation(t))
			journalCloud(t, dir, "atlas", newDataCloud("atlas"), nil)
			journal := recordStorageTokens(t)
			reads := observeConfigReads(t)
			if _, _, code := farcastIn(t, dir, "-o", "json", "storage", "ls", "atlas"); code != 0 {
				t.Fatalf("storage ls with %s exited %d", w, code)
			}
			got := journal.Resolutions()
			if len(got) == 0 || slices.ContainsFunc(got, func(r storageResolution) bool { return r.Kind != sourceStorageRead }) {
				t.Errorf("storage ls with %s resolved %v; want the reader's storage read alone", w, got)
			}
			for _, c := range log.Calls() {
				if c.Role != kube.Reader {
					t.Errorf("storage ls with %s opened the identity store as the %s", w, c.Role)
				}
			}
			if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Errorf("storage ls with %s read credentials.yaml", w)
			}

			m3b10cRecordEdit(t, dir, "atlas", func(m *config.InstanceMetadata) { m.Reader.Bucket = "" })
			stdout, stderr, code := farcastIn(t, dir, "-o", "json", "storage", "ls", "atlas")
			if code != 1 || !strings.Contains(stdout, `"kind":"credential_missing"`) || strings.Contains(stdout+stderr, "--yes") {
				t.Errorf("storage ls with %s and no reader granted the bucket exited %d, said %s; want credential_missing, offering no --yes", w, code, printable(stdout))
			}
		})
	}
}
