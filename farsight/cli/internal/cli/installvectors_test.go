package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"math"
	mathrand "math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// The vectors of install's documents and of its error kinds
// (2026-12-23), which the FarSight app decodes. Each is made by running the
// command, but for the setup's, whose certificates are fixed and so rendered
// as the command renders them (TestInstallSetupVector). Nothing in them
// changes from one run to the next: the stamp, the name's draw, the drawn
// IDs, the role IDs and the times are the test's.

// installVectorFiles are the vectors under testdata/install, each written by
// one of this file's tests (TestEveryVectorFileIsProduced).
var installVectorFiles = []string{
	"check_offer", "check_ok", "check_new_project", "check_warned", "check_refused", "check_cannot_install", // TestInstallCheckVectors
	"setup", "setup_new_project", // TestInstallSetupVector
	"verified", "verified_before", // TestInstallVerifiedVectors, installverify_test.go
	"result", "result_priced_elsewhere", // TestInstallResultVectors
	"abandon", "abandon_never_shown", "abandon_ids_gone", "abandon_google_made_key", "abandon_raced", // TestInstallAbandonVectors
	"error_line_refused", "error_setup_mismatch", "error_name_taken", // TestInstallErrorVectors
	"error_install_pending", "error_install_state", "error_pending_unrecorded",
	"release_result", "release_result_no_teardown", "release_result_finish", "release_result_handoff", "error_bucket_holds_data", // releasevectors_test.go
}

// The vectors' two role IDs, and an anchor for each made once by devicekey's
// own template with a key that was then dropped: public test data, trusted
// nowhere.
const (
	vectorReaderRole   = "1a1a1a1a1a1a4a1a8a1a1a1a1a1a1a1a"
	vectorWriterRole   = "2b2b2b2b2b2b4b2b8b2b2b2b2b2b2b2b"
	vectorReaderAnchor = `-----BEGIN CERTIFICATE-----
MIIBnzCCAUWgAwIBAgIBATAKBggqhkjOPQQDAjArMSkwJwYDVQQDEyAxYTFhMWEx
YTFhMWE0YTFhOGExYTFhMWExYTFhMWExYTAeFw0yNjExMTIwOTAwMDBaFw0yNzEy
MDcwOTAwMDBaMCsxKTAnBgNVBAMTIDFhMWExYTFhMWExYTRhMWE4YTFhMWExYTFh
MWExYTFhMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAElpWUj7ogpHpy9OLg2BR5
Vd0vmXrygRJKWJWzUsCtgGJwVX+w9ZP9/fAIywIYBLN927PQNmLCatPI+MU+jWiG
taNaMFgwDgYDVR0PAQH/BAQDAgIEMBMGA1UdJQQMMAoGCCsGAQUFBwMCMBIGA1Ud
EwEB/wQIMAYBAf8CAQAwHQYDVR0OBBYEFKOC8h1I1+CMa2gBUUsAUw3z75QUMAoG
CCqGSM49BAMCA0gAMEUCIQDg4v0Ny6uz3Rl8Bm0qbpx70TT9n14zIf5rihKvhjt0
agIgH85mmnkPkOAyoT4iGmoNLQv1V6uqxCRUU3FD9Oc8DGc=
-----END CERTIFICATE-----
`
	vectorWriterAnchor = `-----BEGIN CERTIFICATE-----
MIIBoDCCAUWgAwIBAgIBAjAKBggqhkjOPQQDAjArMSkwJwYDVQQDEyAyYjJiMmIy
YjJiMmI0YjJiOGIyYjJiMmIyYjJiMmIyYjAeFw0yNjExMTIwOTAwMDBaFw0yNzEy
MDcwOTAwMDBaMCsxKTAnBgNVBAMTIDJiMmIyYjJiMmIyYjRiMmI4YjJiMmIyYjJi
MmIyYjJiMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAERHN5oENcSZ3j5Z5326g/
CtTR7maSNCD1F2xAlXKq9zd93gz+nC8VISCNmyRsAI/HoEuP1oaZbwdQ5Yluejva
RqNaMFgwDgYDVR0PAQH/BAQDAgIEMBMGA1UdJQQMMAoGCCsGAQUFBwMCMBIGA1Ud
EwEB/wQIMAYBAf8CAQAwHQYDVR0OBBYEFM47dI3cgXBQscugVFEQ8MuNmRMIMAoG
CCqGSM49BAMCA0kAMEYCIQD9hqgY6AoD2CRSYjmP6Qk9aEOoIL+NGllebSglUqC4
4AIhAMOU7U1f1C5Het13et/DuW54IsEathpFGlFSTdTkXFni
-----END CERTIFICATE-----
`
)

// useVectorInstallStamp makes install's documents name the vectors' farcast
// for the rest of the test.
func useVectorInstallStamp(t *testing.T) {
	t.Helper()
	saved := installStamp
	installStamp = func() buildStamp { return vectorStamp }
	t.Cleanup(func() { installStamp = saved })
}

// vectorDraws is a reader that gives the same bytes in every run: the
// vectors' names and role IDs are drawn from it.
func vectorDraws(seed byte) io.Reader {
	var s [32]byte
	s[0] = seed
	return mathrand.NewChaCha8(s)
}

// vectorNewProject is the project of the vectors' install whose setup makes
// one: test data in the shape farcast draws such an ID in.
const vectorNewProject = "t4k9w2m7q1x8b5n3"

// vectorPending is the vectors' pending install of atlas, on the certificate
// route at state.
func vectorPending(state config.PendingState) *config.Pending {
	p := &config.Pending{Kind: config.PendingInstall, Name: "atlas", Provider: "gke", Project: "proj-atlas", Region: "us-central1",
		CostLimit: config.CostLimit{Amount: 100, Currency: "USD", Period: "monthly"}, CreatedAt: vectorNow, State: state,
		Draw: config.PendingDraw{Pool: vecCertPool, ReaderProvider: vecCertReaderPrv, WriterProvider: vecCertWriterPrv,
			ReaderAccount: vecCertReaderAcc, WriterAccount: vecCertWriterAcc, NodeAccount: vecCertNodeAcc, ConditionTitle: vecCertCondition},
		Route: config.RouteCertificate}
	if state == config.PendingCoordinatesReceived || state == config.PendingVerified {
		p.ProjectNumber = vecCertNumber
	}
	return p
}

// vectorPendingGoogleMade is vectorPending's entry on fallback 3, which
// draws no pool and no provider.
func vectorPendingGoogleMade(state config.PendingState) *config.Pending {
	p := vectorPending(state)
	p.Route = config.RouteGoogleMadeKey
	p.Draw.Pool, p.Draw.ReaderProvider, p.Draw.WriterProvider = "", "", ""
	return p
}

// makeVectorPendingUnrecorded makes the vectors' pending install, shown, its
// keys made and its pending.yaml since gone.
func makeVectorPendingUnrecorded(t *testing.T, dir config.Dir) {
	t.Helper()
	makeVectorPending(t, dir, vectorPending(config.PendingSetupShown), true)
	if err := os.Remove(filepath.Join(dir.PendingDir(), "atlas", "pending.yaml")); err != nil {
		stepFailed(t, "os.Remove", err)
	}
}

// makeVectorPending saves p in dir and, with keys, enrols this machine's
// roles for it, their IDs drawn from vectorDraws.
func makeVectorPending(t *testing.T, dir config.Dir, p *config.Pending, keys bool) []devicekey.Identity {
	t.Helper()
	if err := dir.CreatePending(p.Name, p); err != nil {
		stepFailed(t, "dir.CreatePending", err)
	}
	if !keys {
		return nil
	}
	idDir, err := dir.PendingIdentityDir(p.Name)
	if err != nil {
		stepFailed(t, "dir.PendingIdentityDir", err)
	}
	_, ids, err := devicekey.Enrol(vectorDraws(7), idDir, []devicekey.Role{devicekey.Reader, devicekey.Writer}, vectorNow)
	if err != nil {
		stepFailed(t, "devicekey.Enrol", err)
	}
	return ids
}

// vectorRoles is the vectors' two roles, from their fixed anchors.
func vectorRoles(t *testing.T) []setupRole {
	t.Helper()
	var out []setupRole
	for _, r := range []struct {
		role        devicekey.Role
		id, encoded string
	}{{devicekey.Reader, vectorReaderRole, vectorReaderAnchor}, {devicekey.Writer, vectorWriterRole, vectorWriterAnchor}} {
		id, err := devicekey.ParseRoleID(r.id)
		if err != nil {
			stepFailed(t, "devicekey.ParseRoleID", err)
		}
		block, rest := pem.Decode([]byte(r.encoded))
		if block == nil || len(rest) != 0 {
			t.Fatal("a vector's anchor is not one PEM block")
		}
		out = append(out, setupRole{role: r.role, id: id, anchorDER: block.Bytes})
	}
	return out
}

// carrying gives cmd the commands of a FarCast's parts, each of a farcast that
// carries c and is a release. A plain test binary carries nothing, and says so.
func carrying(cmd installCommand, c *fakeCarried) installCommand {
	for _, d := range cmd.wholeCommands().deployers() {
		asRelease(d, c)
	}
	return cmd
}

// installCheckOutput is 'install --check' of cmd against dir, in JSON, its
// name drawn from vectorDraws, and what it said on stderr.
func installCheckOutput(t *testing.T, dir config.Dir, cmd installCommand) []byte {
	t.Helper()
	env, out, errb := installEnvAt(dir, output.ModeJSON, nil)
	cmd.check, cmd.provider, cmd.nameRand = true, "gke", vectorDraws(1)
	if err := cmd.Run(t.Context(), env, nil); err != nil {
		t.Fatalf("install --check: %s", m3b9dSaid(err))
	}
	if errb.Len() != 0 {
		t.Errorf("install --check said on stderr:\n%s", printable(errb.String()))
	}
	return out.Bytes()
}

// The check, alone and with each input: good, warned of, and refused, each by a
// release farcast; and alone by one built from source where there is no
// checkout, as the app runs one. None names a project, a number, or another
// instance on this machine.
func TestInstallCheckVectors(t *testing.T) {
	useVectorInstallStamp(t)
	for _, v := range []struct {
		name string
		make func(t *testing.T, dir config.Dir)
		cmd  installCommand
		// source is a farcast that carries nothing.
		source bool
	}{
		{name: "check_offer"},
		{name: "check_ok", cmd: installCommand{name: "atlas", project: "proj-atlas", region: "us-central1", costLimit: 100}},
		{name: "check_new_project", cmd: installCommand{name: "atlas", newProject: true, region: "us-central1", costLimit: 100}},
		{name: "check_warned", make: func(t *testing.T, dir config.Dir) {
			// atlas is a pending install, and beacon an instance in the
			// project given.
			makeVectorPending(t, dir, vectorPending(config.PendingSetupShown), false)
			meta := vectorMeta()
			meta.Name, meta.Project = "beacon", vecPendingProject
			writeRecord(t, dir, meta)
		}, cmd: installCommand{name: "atlas", project: vecPendingProject, region: "me-central2", costLimit: 30}},
		{name: "check_refused", cmd: installCommand{name: "farcast-atlas", project: "Proj_Atlas", region: "us-central1-a", costLimit: math.NaN()}},
		{name: "check_cannot_install", source: true},
	} {
		t.Run(v.name, func(t *testing.T) {
			dir := vectorConfigDir(t)
			if v.make != nil {
				v.make(t, dir)
			}
			carried := newFakeCarried()
			carried.none = v.source
			got := installCheckOutput(t, dir, carrying(v.cmd, carried))
			quotesNoneOf(t, "the check", string(got), append(vecCertSecrets(t), "proj-atlas", "Proj_Atlas", vectorMeta().Project, "beacon", dir.Path()))
			checkVector(t, "install", v.name, got)
		})
	}
}

// The setup of a certificate-route install, in a project the operator named
// and in one the setup makes. Its certificates are fixed, so
// it is rendered as show renders it, from an entry at keys_made; and the
// same entry shown by 'install --setup-only' is the same document but for
// what this machine's own keys change: the anchors, the two texts and their
// digests.
func TestInstallSetupVector(t *testing.T) {
	useVectorInstallStamp(t)
	for _, v := range []struct {
		name, project string
		origin        config.ProjectOrigin
	}{{"setup", "proj-atlas", ""}, {"setup_new_project", vectorNewProject, config.ProjectFromSetup}} {
		t.Run(v.name, func(t *testing.T) {
			pending := vectorPending(config.PendingKeysMade)
			pending.Project, pending.ProjectOrigin = v.project, v.origin
			doc, err := renderSetup(pending, vectorRoles(t))
			if err != nil {
				stepFailed(t, "renderSetup", err)
			}
			got := vectorBytes(t, doc)
			checkVector(t, "install", v.name, got)

			dir := vectorConfigDir(t)
			makeVectorPending(t, dir, pending, true)
			shown, code := runRouter(t, "--config", dir.Path(), "-o", "json", "install", "--name", "atlas", "--setup-only")
			if code != 0 {
				t.Fatalf("install --setup-only: exit %d", code)
			}
			vector, printed := setupFields(t, got), setupFields(t, shown)
			for _, d := range []map[string]json.RawMessage{vector, printed} {
				for _, k := range []string{"anchors", "block", "sha256", "guide"} {
					if len(d[k]) == 0 {
						t.Errorf("a setup document has no %s", k)
					}
					delete(d, k)
				}
			}
			if !maps.EqualFunc(vector, printed, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
				t.Error("'install --setup-only' prints another document than the vector's, its keys' own fields left out")
			}
			if p, err := dir.LoadPending("atlas"); err != nil || p.State != config.PendingSetupShown {
				t.Error("the entry is not at the state the document gave")
			}
		})
	}
}

func setupFields(t *testing.T, doc []byte) map[string]json.RawMessage {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(doc, &fields); err != nil {
		stepFailed(t, "json.Unmarshal", err)
	}
	return fields
}

// The result of a certificate-route install: one of the whole FarCast, by
// --confirm, its storage sealed, in the region the prices are for; and one of
// the cluster alone, by --yes, in another. The instance's path is the one
// absolute path a document has, its provider the test's fake, and the whole
// one's cluster a loopback server: each is replaced by the vector's own words.
func TestInstallResultVectors(t *testing.T) {
	useVectorInstallStamp(t)
	replaced := func(t *testing.T, got []byte, words ...string) []byte {
		t.Helper()
		for i := 0; i < len(words); i += 2 {
			if bytes.Count(got, []byte(words[i])) != 1 {
				t.Fatalf("the result does not hold what is %s once", words[i+1])
			}
			got = bytes.Replace(got, []byte(words[i]), []byte(words[i+1]), 1)
		}
		return got
	}
	t.Run("result", func(t *testing.T) {
		r := newRunRig(t)
		r.edit(t, func(p *config.Pending) { p.CostLimit.Amount = 100 })
		stdout, stderr, code := r.confirm(t, nil)
		wholeResult(t, stdout, stderr, code)
		got := replaced(t, []byte(stdout), r.dir.InstancePath("atlas"), "/farcast/instances/atlas", r.prov, "gke",
			r.server.Endpoint(), "gke-0a1b2c.us-central1.gke.goog")
		quotesNoneOf(t, "the result", string(got), m3b14cValues(r.e))
		checkVector(t, "install", "result", got)
	})
	for _, v := range []struct{ name, region string }{{"result_priced_elsewhere", "europe-west4"}} {
		t.Run(v.name, func(t *testing.T) {
			fed := kubetest.NewFederation(t)
			useCertificateSeams(t, fed)
			dir := vectorConfigDir(t)
			prov := registerProvider(t, &fakeProvider{cluster: &planck.Cluster{Ref: planck.ClusterRef{Name: "farcast-atlas", Location: v.region},
				Status: planck.StatusRunning, Endpoint: "gke-0a1b2c." + v.region + ".gke.goog", SystemLogsOnly: true, Created: true}})
			e := pendingAtVerified(t, dir, "atlas", prov, config.RouteCertificate, fed)
			e.p.Region = v.region
			e.p.CostLimit.Amount = 100
			if err := dir.SavePending("atlas", e.p); err != nil {
				stepFailed(t, "dir.SavePending", err)
			}
			env, out, _ := installEnvAt(dir, output.ModeJSON, nil)
			if err := (&installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: true}).Run(t.Context(), env, nil); err != nil {
				t.Fatalf("install: %s", m3b9dSaid(err))
			}
			got := replaced(t, out.Bytes(), dir.InstancePath("atlas"), "/farcast/instances/atlas", prov, "gke")
			quotesNoneOf(t, "the result", string(got), m3b14cValues(e))
			checkVector(t, "install", v.name, got)
		})
	}
}

// An abandon with the teardown of a setup that was shown; one of an install
// that stopped before it made its keys, whose setup never was; one of an
// entry whose pending.yaml is gone; and one on fallback 3, whose writer's
// key the operator may have downloaded.
func TestInstallAbandonVectors(t *testing.T) {
	useVectorInstallStamp(t)
	for _, v := range []struct {
		name string
		make func(t *testing.T, dir config.Dir)
	}{
		{"abandon", func(t *testing.T, dir config.Dir) {
			makeVectorPending(t, dir, vectorPending(config.PendingSetupShown), true)
		}},
		{"abandon_never_shown", func(t *testing.T, dir config.Dir) {
			makeVectorPending(t, dir, vectorPending(config.PendingKeysMade), false)
		}},
		{"abandon_ids_gone", makeVectorPendingUnrecorded},
		{"abandon_google_made_key", func(t *testing.T, dir config.Dir) {
			makeVectorPending(t, dir, vectorPendingGoogleMade(config.PendingSetupShown), false)
		}},
	} {
		t.Run(v.name, func(t *testing.T) {
			dir := vectorConfigDir(t)
			v.make(t, dir)
			got, code := runRouter(t, "--config", dir.Path(), "-o", "json", "install", "--name", "atlas", "--abandon", "--yes")
			if code != 0 {
				t.Fatalf("install --abandon: exit %d:\n%s", code, printable(string(got)))
			}
			checkVector(t, "install", v.name, got)
		})
	}

	// A run that prints two documents: another farcast finished the install
	// after the block was printed, so the envelope, on a line of its own
	// after it, says not to paste that block. A reader must find it there:
	// the block deletes the accounts that instance uses. (A --setup-only
	// that cannot save the entry after its print prints two as well.)
	t.Run("abandon_raced", func(t *testing.T) {
		dir := vectorConfigDir(t)
		makeVectorPending(t, dir, vectorPending(config.PendingSetupShown), true)
		abandonAfterPrint = func() {
			meta := vectorMeta()
			meta.Name = "atlas"
			writeRecord(t, dir, meta)
		}
		t.Cleanup(func() { abandonAfterPrint = nil })
		got, code := runRouter(t, "--config", dir.Path(), "-o", "json", "install", "--name", "atlas", "--abandon", "--yes")
		if code != 1 {
			t.Fatalf("a raced install --abandon: exit %d; want 1:\n%s", code, printable(string(got)))
		}
		lines := strings.Split(strings.TrimSuffix(string(got), "\n"), "\n")
		if len(lines) != 2 || !strings.HasPrefix(lines[1], `{"error":{"message":`) || !strings.Contains(lines[1], `"kind":"`+kindInstallState+`"`) {
			t.Fatalf("a raced install --abandon prints %d lines; want its document, then the envelope:\n%s", len(lines), printable(string(got)))
		}
		checkVector(t, "install", "abandon_raced", got)
	})
}

// abandonPlanVectorFiles are the plan vectors of install --abandon, under
// testdata/plan (TestInstallAbandonPlanVectors). They are not among
// planVectors, whose plans are made from an instance's record: an abandon's
// is made from a pending install.
var abandonPlanVectorFiles = []string{
	"install_abandon", "install_abandon_new_project", "install_abandon_never_shown", "install_abandon_ids_gone", "install_abandon_google_made_key",
}

// useAbandonPlanVectorSeams binds the vectors' farcast and clock in an
// abandon's plan for the rest of the test.
func useAbandonPlanVectorSeams(t *testing.T) {
	t.Helper()
	usePlanVectorStamp(t)
	saved := abandonNow
	abandonNow = vectorClock
	t.Cleanup(func() { abandonNow = saved })
}

// The plan of an abandon: with a teardown block, of a project the operator
// named and of one the setup makes, with the notice that it stays; of a
// setup never shown; of an entry whose pending.yaml is gone, which names no
// target; and on fallback 3, its Google-made key staged. Each names this
// machine's project, and the instance's IDs, inside its block alone.
func TestInstallAbandonPlanVectors(t *testing.T) {
	useAbandonPlanVectorSeams(t)
	made := map[string]func(t *testing.T, dir config.Dir){
		"install_abandon": func(t *testing.T, dir config.Dir) {
			makeVectorPending(t, dir, vectorPending(config.PendingVerified), true)
		},
		"install_abandon_new_project": func(t *testing.T, dir config.Dir) {
			p := vectorPending(config.PendingSetupShown)
			p.Project, p.ProjectOrigin = vectorNewProject, config.ProjectFromSetup
			makeVectorPending(t, dir, p, true)
		},
		"install_abandon_never_shown": func(t *testing.T, dir config.Dir) {
			makeVectorPending(t, dir, vectorPending(config.PendingKeysMade), false)
		},
		"install_abandon_ids_gone": makeVectorPendingUnrecorded,
		"install_abandon_google_made_key": func(t *testing.T, dir config.Dir) {
			p := vectorPendingGoogleMade(config.PendingVerified)
			makeVectorPending(t, dir, p, false)
			email, err := config.ServiceAccountEmail(p.Draw.WriterAccount, p.Project)
			if err != nil {
				stepFailed(t, "config.ServiceAccountEmail", err)
			}
			if err := dir.SavePendingCredentials("atlas", &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: string(serviceAccountKeyJSON(t, email))}); err != nil {
				stepFailed(t, "dir.SavePendingCredentials", err)
			}
		},
	}
	for _, name := range abandonPlanVectorFiles {
		t.Run(name, func(t *testing.T) {
			dir := vectorConfigDir(t)
			made[name](t, dir)
			got, code := runRouter(t, "--config", dir.Path(), "-o", "json", "install", "--name", "atlas", "--abandon", "--plan")
			if code != 0 {
				t.Fatalf("install --abandon --plan: exit %d:\n%s", code, printable(string(got)))
			}
			quotesNoneOf(t, "the plan", string(got), []string{vecCertNumber, vecCertCondition, dir.Path()})
			checkVector(t, "plan", name, got)
		})
	}
}

// onWrite is a stderr that runs then, once, when it is first written text
// that holds what.
type onWrite struct {
	bytes.Buffer
	what string
	then func()
}

func (w *onWrite) Write(b []byte) (int, error) {
	n, err := w.Buffer.Write(b)
	if w.then != nil && strings.Contains(w.String(), w.what) {
		then := w.then
		w.then = nil
		then()
	}
	return n, err
}

// The envelope of each of install's six error kinds, from the command as a
// process runs it. None makes a key, and none quotes the line it was given.
func TestInstallErrorVectors(t *testing.T) {
	setupOnly := []string{"--setup-only", "--project", "proj-atlas", "--cost-limit", "100"}
	for _, v := range []struct {
		name string
		kind string
		// make prepares dir and returns the run's flags after --name atlas,
		// and what runs once stderr holds the floor's warning, if anything.
		make func(t *testing.T, dir config.Dir) (flags []string, atFloor func())
	}{
		{"error_line_refused", kindLineRefused, func(t *testing.T, dir config.Dir) ([]string, func()) {
			// The line of the same setup pasted into another project.
			p := vectorPending(config.PendingSetupShown)
			makeVectorPending(t, dir, p, true)
			other := *p
			other.Project = vecPendingProject
			return []string{"--coordinates", m3b14cLine(t, &other, vecCertNumber), "--yes"}, nil
		}},
		{"error_setup_mismatch", kindSetupMismatch, func(t *testing.T, dir config.Dir) ([]string, func()) {
			// The setup pasted, and its reader's provider given a
			// description since.
			p := vectorPending(config.PendingSetupShown)
			ids := makeVectorPending(t, dir, p, true)
			fed := kubetest.NewFederation(t)
			useCertificateSeams(t, fed)
			e := entryOf(t, p)
			e.ids = ids
			m3b14cPasteAt(fed, e, vecCertNumber)
			fed.SetProvider(vecCertNumber, p.Draw.Pool, p.Draw.ReaderProvider, kubetest.ProviderSpec{Anchors: [][]byte{ids[0].AnchorDER()},
				Mapping: map[string]string{"google.subject": "assertion.issuer.dn.cn"}, Condition: devicekey.AttributeCondition(ids[0].ID()), Description: "x"})
			return []string{"--coordinates", m3b14cLine(t, p, vecCertNumber), "--yes"}, nil
		}},
		{"error_name_taken", kindNameTaken, func(t *testing.T, dir config.Dir) ([]string, func()) {
			meta := vectorMeta()
			meta.Name = "atlas"
			writeRecord(t, dir, meta)
			return setupOnly, nil
		}},
		{"error_install_pending", kindInstallPending, func(t *testing.T, dir config.Dir) ([]string, func()) {
			// Another farcast's entry made while this one warned of its
			// limit: with --setup-only an entry already there is shown again.
			return []string{"--setup-only", "--project", "proj-atlas", "--cost-limit", "1"}, func() {
				makeVectorPending(t, dir, vectorPending(config.PendingKeysMade), false)
			}
		}},
		{"error_install_state", kindInstallState, func(t *testing.T, dir config.Dir) ([]string, func()) {
			// A hand-off that stopped: the entry, and the record made after it.
			makeVectorPending(t, dir, vectorPending(config.PendingVerified), false)
			meta := vectorMeta()
			meta.Name, meta.Status = "atlas", config.InstanceProvisioning
			writeRecord(t, dir, meta)
			return setupOnly, nil
		}},
		{"error_pending_unrecorded", kindPendingUnrecorded, func(t *testing.T, dir config.Dir) ([]string, func()) {
			emptyPendingEntry(t, dir, "atlas")
			return setupOnly, nil
		}},
	} {
		t.Run(v.name, func(t *testing.T) {
			endSettle(t)
			dir := vectorConfigDir(t)
			flags, atFloor := v.make(t, dir)
			made := countEnrols(t)
			errb := &onWrite{what: floorWarning, then: atFloor}
			var out bytes.Buffer
			args := append([]string{"farcast", "--config", dir.Path(), "-o", "json", "install", "--name", "atlas"}, flags...)
			if code := run(context.Background(), args, strings.NewReader(""), &out, errb); code != 1 {
				t.Fatalf("exit %d; want 1:\n%s", code, printable(errb.String()))
			}
			if made() != 0 {
				t.Errorf("made %d keys; want none", made())
			}
			var envelope struct {
				Error struct{ Kind string }
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil || envelope.Error.Kind != v.kind {
				t.Fatalf("kind %q; want %s:\n%s", envelope.Error.Kind, v.kind, printable(out.String()))
			}
			quotesNoneOf(t, "the envelope", out.String(), append(vecCertSecrets(t), dir.Path()))
			checkVector(t, "install", v.name, out.Bytes())
		})
	}
}

// emptyPendingEntry makes name's pending entry with nothing in it, as an
// install that stopped as it began leaves one.
func emptyPendingEntry(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	for _, d := range []string{dir.PendingDir(), filepath.Join(dir.PendingDir(), name)} {
		if err := os.Mkdir(d, 0o700); err != nil && !os.IsExist(err) {
			stepFailed(t, "os.Mkdir", err)
		}
	}
}

// m3b14cPasteAt is m3b14cPaste in the project of that number.
func m3b14cPasteAt(fed *kubetest.Federation, e m3b14cEntry, number string) {
	fed.AddProvider(number, e.p.Draw.Pool, e.p.Draw.ReaderProvider, e.ids[0].AnchorDER(), e.ids[0].ID().Hex())
	fed.AddProvider(number, e.p.Draw.Pool, e.p.Draw.WriterProvider, e.ids[1].AnchorDER(), e.ids[1].ID().Hex())
	fed.Bind(e.ids[0].ID().Hex(), e.readerEmail)
	fed.Bind(e.ids[1].ID().Hex(), e.writerEmail)
	fed.GrantPoolViewer(e.readerEmail)
}

// Every install document begins with its schema, its kind and the farcast
// that wrote it, in that order, and an error envelope is not one of them:
// what a reader tells them apart by.
func TestInstallVectorsBeginAlike(t *testing.T) {
	kinds := map[string]string{"check": installCheckKind, "setup": installSetupKind, "verified": installVerifiedKind, "result": installResultKind, "abandon": installAbandonKind,
		"release": releaseResultKind}
	for _, name := range installVectorFiles {
		raw, err := os.ReadFile(filepath.Join("testdata", "install", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		first, _, _ := strings.Cut(name, "_")
		if first == "error" {
			if !bytes.HasPrefix(raw, []byte(`{"error":{"message":`)) {
				t.Errorf("%s does not begin as an envelope", name)
			}
			continue
		}
		want := fmt.Sprintf(`{"schema":2,"kind":%q,"farcast":{"version":%q,"commit":%q},`, kinds[first], vectorStamp.Version, vectorStamp.Commit)
		if !bytes.HasPrefix(raw, []byte(want)) {
			t.Errorf("%s does not begin %s", name, want)
		}
		if bytes.Contains(raw, []byte("generated_at")) {
			t.Errorf("%s says when it was made", name)
		}
	}
}
