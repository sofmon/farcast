package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.7, for the commands that would call Google's APIs with the
// installer's key outside a plan: the storage and secret commands (through
// storage.Open) and toolchain's registry ensure (connect's re-ensure of the
// registry on a reconnect was one until ADR 0024 M3b.9, which made the
// reconnect make no Google call on any route). The installer's key serves a
// writer on the Google-made-key route alone, the one writer route M3b.7
// opens; on every other each of them refuses, credential_missing, before
// credentials.yaml is read, though one holding a key sits beside the record,
// and nothing of Google's is opened. On the certificate route, since ADR 0024
// M3b.9, toolchain's ensure and pushes are the federated writer's, after the
// writer's consent, so it is not refused there, and since ADR 0024 M3b.10 so
// are storage cp's upload and secret set's write; since ADR 0024 M3b.11
// storage's reads and a plan's Google reads are the reader's, whatever the
// writer's route, and the certificate route makes the writer's calls; on
// the uploaded-key route the
// refusal names M3b.17, on the public-key route M3b.18, and a record that
// names no writer, or leaves the writer's entry out, is one whose Google API
// calls are not made with the installer's key at all. The plans that read
// Google are held to it in m3b7r5plans_test.go, and release in
// m3b7records_test.go.
//
// No failure message here quotes an email, a role ID, the project number or a
// path: what a command said, when it is not what is wanted, is shown through
// printable, and no subtest is named after a path.

// googleRefusalTail ends every refusal of the Google calls of a writer on a
// route farcast does not make them on (googleWriterRefused's texts), as it
// ended the certificate route's refusals of storage's reads and of a plan's
// Google reads until ADR 0024 M3b.11 made those the reader's: a reconnect on
// the certificate route, which makes no Google call, is held never to say
// it.
const googleRefusalTail = "the installer's key was not read"

// writerLeftOut stands, as a writer's route in these tests, for a record
// whose identity leaves the writer's entry out, which routeOf reads as none.
// It is never written to a record: withWriterOn removes the entry instead.
const writerLeftOut config.Route = "(no writer entry)"

// googleWriterRoute is a writer's route that a record CheckedIdentity
// accepts can name, beside a reader on the certificate route, and the words
// a Google API call the installer's key would make is refused in for it
// (googleAPIRefused), after "instance %q's ".
type googleWriterRoute struct {
	route   config.Route
	refusal string
}

func (w googleWriterRoute) String() string {
	if w.route == writerLeftOut {
		return "no writer entry"
	}
	return "the writer on " + string(w.route)
}

// refusalOf is w's refusal for the instance name, in full: a %s in it is
// the name too (ADR 0024 M3b.8's 'device add' remedy).
func (w googleWriterRoute) refusalOf(name string) string {
	return fmt.Sprintf("instance %q's %s", name, strings.ReplaceAll(w.refusal, "%s", name))
}

// otherWriterRoutes are the writer's routes, but the certificate route and
// the Google-made-key route, that a record CheckedIdentity accepts can name,
// each with its refusal (ADR 0024 M3b.7, Q1): none, the writer's entry left
// out, which routeOf reads as none, the public-key route and the
// uploaded-key route.
func otherWriterRoutes() []googleWriterRoute {
	const noWriter = "record names no writer on this machine (" + deviceAddWriterAt + "), so its Google API calls are not made with the installer's key; the installer's key was not read"
	return []googleWriterRoute{
		{config.RouteNone, noWriter},
		{writerLeftOut, noWriter},
		{config.RoutePublicKey, "Google API calls on the public-key route are not made before M3b.18; the installer's key was not read"},
		{config.RouteUploadedKey, "Google API calls on the uploaded-key route are not made before M3b.17; the installer's key was not read"},
	}
}

// withWriterOn records meta's writer on writer's route and its reader on
// the certificate route, granted, this machine's store enrolled for them
// (setTestRoutes); writerLeftOut records the writer on none and then leaves
// its entry out (leaveOutTheWriter).
func withWriterOn(t *testing.T, dir config.Dir, meta *config.InstanceMetadata, writer config.Route) {
	t.Helper()
	route := writer
	if writer == writerLeftOut {
		route = config.RouteNone
	}
	setTestRoutes(t, dir, meta, testRoutes{Writer: route, Reader: config.RouteCertificate, Granted: true})
	if writer == writerLeftOut {
		leaveOutTheWriter(t, meta)
	}
}

// leaveOutTheWriter removes the writer's entry from meta's identity, which
// CheckedIdentity must still accept and routeOf must read as none.
func leaveOutTheWriter(t *testing.T, meta *config.InstanceMetadata) {
	t.Helper()
	meta.Identity.Roles = slices.DeleteFunc(meta.Identity.Roles, func(r config.DeviceRole) bool { return r.Role == config.RoleWriter })
	if _, named := meta.Identity.RouteOf(config.RoleWriter); named || routeOf(meta, config.RoleWriter) != config.RouteNone {
		t.Fatal("the writer's entry was not left out")
	}
	if _, err := config.CheckedIdentity(meta); err != nil {
		stepFailed(t, "the record without its writer's entry is refused", err)
	}
}

// googleRouteRecord records "atlas" with its reader on the certificate route,
// granted, and its writer on writer's route (withWriterOn), this machine's
// identity store enrolled for them; and, beside them, everything a command
// that reads Google with the installer's key would go on to use: an image
// registry and a bucket recorded, the storage keyring, and a credentials.yaml
// holding a key (a stand-in, which nothing parses). It returns the config
// directory.
func googleRouteRecord(t *testing.T, writer config.Route) config.Dir {
	t.Helper()
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance("atlas"); err != nil {
		t.Fatal("the instance's directory could not be made")
	}
	meta := &config.InstanceMetadata{
		Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1",
		Cluster: "farcast-atlas", Endpoint: "uid.us-central1.gke.goog", Status: config.InstanceRunning,
		Registry: &config.Registry{Prefix: "us-central1-docker.pkg.dev/proj-test1/farcast-atlas", Repository: "farcast-atlas", Location: "us-central1"},
		Storage:  &config.Storage{Bucket: "farcast-atlas-0b0b0b0b", Provider: "gcs", Location: "us-central1", CreatedAt: bucketMadeAt},
	}
	withWriterOn(t, dir, meta, writer)
	if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
		t.Fatal("the record could not be saved")
	}
	if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: standInKey}); err != nil {
		t.Fatal("credentials.yaml could not be saved")
	}
	mintKeyring(t, dir, "atlas")
	return dir
}

// installerKeyPath is where an instance's credentials.yaml, the installer's
// key, sits in dir.
func installerKeyPath(dir config.Dir, name string) string {
	return filepath.Join(dir.InstancePath(name), "credentials.yaml")
}

// onTheCertificateRoute is a rigEdit that puts the rig's record on the
// certificate route: its writer and its reader, granted, this machine's store
// enrolled for both (setTestRoutes), with the project and the Google endpoint
// an install records. The rig's credentials.yaml stays beside it.
func onTheCertificateRoute(t *testing.T, dir config.Dir, meta *config.InstanceMetadata) {
	t.Helper()
	meta.Project, meta.Endpoint = "proj-1", "uid.us-central1.gke.goog"
	setTestRoutes(t, dir, meta, testRoutes{Writer: config.RouteCertificate, Reader: config.RouteCertificate, Granted: true})
}

// onTheWriterRoute is a rigEdit that puts the rig's writer on writer's route
// and its reader on the certificate route, granted (withWriterOn), with the
// project and the Google endpoint an install records. The rig's
// credentials.yaml stays beside it.
func onTheWriterRoute(writer config.Route) rigEdit {
	return func(t *testing.T, dir config.Dir, meta *config.InstanceMetadata) {
		t.Helper()
		meta.Project, meta.Endpoint = "proj-1", "uid.us-central1.gke.goog"
		withWriterOn(t, dir, meta, writer)
	}
}

// credentialMissingEnvelope is the envelope JSON mode prints alone on stdout
// for a refusal whose text is msg, kind credential_missing, exit 1.
func credentialMissingEnvelope(t *testing.T, msg string) string {
	t.Helper()
	quoted, err := json.Marshal(msg)
	if err != nil {
		t.Fatal("the refusal's text did not encode")
	}
	return `{"error":{"message":` + string(quoted) + `,"code":1,"kind":"credential_missing"}}`
}

// refusedThroughTheRouter runs args through the router, in JSON mode,
// against dir, and fails t unless the command was refused with want, kind
// credential_missing, exit 1, the envelope alone on stdout; nothing was
// printed on stderr, credentials.yaml was never read, and the config
// directory is as it was. Since ADR 0024 M3b.10 a storage read's source
// reads credentials.yaml before any storage is opened, and none of these
// records reaches the writer's, so a command that read none of it opened no
// storage, minted no keyring and recorded no bucket.
func refusedThroughTheRouter(t *testing.T, dir config.Dir, what string, args []string, want string) {
	t.Helper()
	before := treeOf(t, dir.Path())
	reads := observeConfigReads(t)
	envelope := credentialMissingEnvelope(t, want)

	out, errOut, code := farcastIn(t, dir, append([]string{"-o", "json"}, args...)...)
	if code != 1 || strings.TrimSpace(out) != envelope {
		t.Errorf("%s: exit %d\n got %s\nwant %s", what, code, printable(out), envelope)
	}
	if errOut != "" {
		t.Errorf("%s printed on stderr: %q", what, printable(errOut))
	}
	if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
		t.Errorf("%s read credentials.yaml", what)
	}
	sameTree(t, what, before, treeOf(t, dir.Path()))
}

// S1, C1, T2, since ADR 0024 M3b.10, and M3b.11 (design D5, E2): every
// storage and secret command that reads storage before any consent, through
// the router, on a record whose writer and reader are on the certificate
// route, the reader granted the bucket, reads it as the reader: the storage
// read (sourceStorageRead) alone is resolved, the identity store is opened
// as the reader alone, and credentials.yaml is never read. Under --yes the
// deletes read and delete as the writer, in one session: the writer alone
// is resolved, with --yes's consent. The bucket is a journaled fake, never
// the GCS adapter. Each layer of the reads is held on its own by
// TestM3b10aStorageReadsAreTheReadersAtBothLayers and by the storage
// package's TestOpenGatesEachRoleOnItsOwnRoute.
func TestStorageAndSecretCommandsOnTheCertificateRouteAreMadeAsTheReader(t *testing.T) {
	for _, row := range []struct {
		name string
		args []string
		kind roleSourceKind
	}{
		{"storage ls", []string{"storage", "ls", "atlas"}, sourceStorageRead},
		{"storage usage", []string{"storage", "usage", "atlas"}, sourceStorageRead},
		{"storage rm", []string{"storage", "rm", "atlas:key", "-y"}, sourceWriter},
		{"storage cp; a download", []string{"storage", "cp", "atlas:key", "-"}, sourceStorageRead},
		{"storage key rekey", []string{"storage", "key", "rekey", "atlas", "-y"}, sourceWriter},
		{"secret ls", []string{"secret", "ls", "atlas", "default/app"}, sourceStorageRead},
		{"secret rm", []string{"secret", "rm", "atlas", "default/app", "NAME", "-y"}, sourceWriter},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			dir := googleRouteRecord(t, config.RouteCertificate)
			log := useCertificateSeams(t, kubetest.NewFederation(t))
			journalCloud(t, dir, "atlas", newDataCloud("atlas"), nil)
			journal := recordStorageTokens(t)
			reads := observeConfigReads(t)
			farcastIn(t, dir, append([]string{"-o", "json"}, row.args...)...)
			got := journal.Resolutions()
			if len(got) == 0 || slices.ContainsFunc(got, func(r storageResolution) bool { return r.Kind != row.kind }) {
				t.Errorf("%s resolved %v; want the %s alone", row.name, got, row.kind)
			}
			if row.kind == sourceStorageRead {
				for _, c := range log.Calls() {
					if c.Role != kube.Reader {
						t.Errorf("%s opened the identity store as %q", row.name, c.Role)
					}
				}
			}
			if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Errorf("%s read credentials.yaml", row.name)
			}
		})
	}
}

// ADR 0024 M3b.7, Q1 (S2-1, FB1), M3b.11 (E6): the writer's Google calls are
// made on the Google-made-key route and the certificate route alone. A
// representative set of the storage and secret commands that write, through
// the router, on a record whose writer is on none, whose writer's entry is
// left out, or whose writer is on the public-key or the uploaded-key route,
// its reader on the certificate route and credentials.yaml and the keyring
// beside it, is refused in Q1's words for that route, kind
// credential_missing, exit 1, the envelope alone on stdout; nothing is
// printed on stderr, credentials.yaml is never read, and the config
// directory is as it was (refusedThroughTheRouter). storage ls, a pure
// read, is the reader's, granted on the certificate route, and reads on
// such a record. Each layer's refusal is held on its own by
// TestM3b10aStorageRefusesEveryOtherWriterRouteAtBothLayers and by the
// storage package's TestOpenRefusesEveryOtherWriterRouteForTheWriter.
func TestStorageAndSecretCommandsRefuseEveryOtherWriterRoute(t *testing.T) {
	value := filepath.Join(t.TempDir(), "value")
	if err := os.WriteFile(value, []byte("v"), 0o600); err != nil {
		t.Fatal("the value file could not be written")
	}
	for _, w := range otherWriterRoutes() {
		for _, row := range []struct {
			name string
			args []string
		}{
			{"storage cp; an upload", []string{"storage", "cp", value, "atlas:key"}},
			{"storage rm", []string{"storage", "rm", "atlas:key", "-y"}},
			{"storage key rekey", []string{"storage", "key", "rekey", "atlas", "-y"}},
			{"secret set", []string{"secret", "set", "atlas", "default/app", "NAME", "--from-file", value}},
		} {
			t.Run(w.String()+"; "+row.name, func(t *testing.T) {
				refusedThroughTheRouter(t, googleRouteRecord(t, w.route), w.String()+"; "+row.name, row.args, w.refusalOf("atlas"))
			})
		}
		t.Run(w.String()+"; storage ls reads as the reader", func(t *testing.T) {
			t.Chdir(t.TempDir())
			dir := googleRouteRecord(t, w.route)
			useCertificateSeams(t, kubetest.NewFederation(t))
			journalCloud(t, dir, "atlas", newDataCloud("atlas"), nil)
			journal := recordStorageTokens(t)
			out, errOut, code := farcastIn(t, dir, "-o", "json", "storage", "ls", "atlas")
			if code != 0 {
				t.Errorf("storage ls with %s: exit %d, %s %s", w, code, printable(out), printable(errOut))
			}
			if got := journal.Resolutions(); len(got) != 1 || got[0].Kind != sourceStorageRead {
				t.Errorf("storage ls with %s resolved %v; want the storage read alone", w, got)
			}
		})
	}
}

// toolchainRefused runs toolchain with flag naming ref against "atlas" in
// dir, in JSON mode with no terminal and no --yes, and fails t unless it was
// refused with want, word for word, credential_missing: since ADR 0024
// M3b.9 from the record alone (googleWriterRefused, Run's step 4), before it
// settles the image (step 5), so with ref a tag, which settling would
// resolve upstream and refuse as a tag, nothing is resolved (its builder
// counts each Resolve); and before the consent's mode is asked for (step 6),
// so not msgToolchainYes. The provider is never opened, nothing is
// mirrored, credentials.yaml is never read, nothing is printed and the
// config directory is as it was.
func toolchainRefused(t *testing.T, dir config.Dir, flag, ref, want string) {
	t.Helper()
	f := &fakeMirror{}
	m := &m3b9cMirror{fakeMirror: f}
	c := withFlags(t, toolchainCmd(f), flag, ref)
	c.newBuilder = func(func(string)) mirroringBuilder { return m }
	opened := 0
	open := c.openProvider
	c.openProvider = func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		opened++
		return open(meta, src)
	}
	before := treeOf(t, dir.Path())
	reads := observeConfigReads(t)
	env, out, errb := testEnvBoth(dir, output.ModeJSON)

	err := c.Run(t.Context(), env, []string{"atlas"})
	switch {
	case err == nil:
		t.Errorf("toolchain %s was not refused", flag)
	case err.Error() != want:
		t.Errorf("toolchain %s was refused in other words (kind %s)\n got %q\nwant %q",
			flag, kindOf(classified(err)), printable(err.Error()), want)
	case !errors.Is(err, errCredentialMissing) || kindOf(classified(err)) != kindCredentialMissing:
		t.Errorf("toolchain %s was refused with kind %s; want %s", flag, kindOf(classified(err)), kindCredentialMissing)
	}
	if opened != 0 || len(f.mirrored) != 0 || m.resolved != 0 {
		t.Errorf("toolchain %s opened the provider %d times, mirrored %d images and resolved %d tags; want none", flag, opened, len(f.mirrored), m.resolved)
	}
	if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
		t.Errorf("toolchain %s read credentials.yaml", flag)
	}
	if out.Len()+errb.Len() != 0 {
		t.Errorf("toolchain %s printed %d bytes and, on stderr, %q", flag, out.Len(), printable(errb.String()))
	}
	sameTree(t, "toolchain "+flag, before, treeOf(t, dir.Path()))
}

// kanikoRef and gitRef are the images toolchain's --builder and --fetcher
// name here.
var (
	kanikoRef = "cgr.dev/chainguard/kaniko@sha256:" + strings.Repeat("a", 64)
	gitRef    = "cgr.dev/chainguard/git@sha256:" + strings.Repeat("b", 64)
)

// C2, T3, since ADR 0024 M3b.9 (N2): toolchain with --builder or --fetcher,
// on a record whose writer is on the certificate route and whose registry is
// recorded, is no longer refused in Google's words: its ensure and pushes are
// the federated writer's, after the writer's consent. It settles the image
// and, with no terminal and no --yes, is refused, a usage error, exit 2
// (msgToolchainYes), before the identity store is opened, even for the
// writer's state: the provider is never opened, nothing is mirrored,
// credentials.yaml is never read, nothing is printed and the config directory
// is as it was. Its run as the federated writer after a yes is
// m3b9c_toolchain_test.go's.
func TestToolchainOnTheCertificateRouteAsksForTheWritersConsent(t *testing.T) {
	for _, row := range []struct{ flag, ref string }{
		{"--builder", kanikoRef},
		{"--fetcher", gitRef},
	} {
		t.Run(row.flag, func(t *testing.T) {
			dir := googleRouteRecord(t, config.RouteCertificate)
			log := useCertificateSeams(t, kubetest.NewFederation(t))
			f := &fakeMirror{}
			c := withFlags(t, toolchainCmd(f), row.flag, row.ref)
			opened := 0
			open := c.openProvider
			c.openProvider = func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
				opened++
				return open(meta, src)
			}
			before := treeOf(t, dir.Path())
			reads := observeConfigReads(t)
			env, out, errb := testEnvBoth(dir, output.ModeJSON)
			err := c.Run(t.Context(), env, []string{"atlas"})
			if err == nil || err.Error() != m3b9cToolchainYes || exitCodeOf(err) != 2 {
				t.Errorf("toolchain %s with no terminal and no --yes = %v (exit %d); want %q, exit 2", row.flag, err, exitCodeOf(err), m3b9cToolchainYes)
			}
			if opened != 0 || len(f.mirrored) != 0 || len(log.Calls()) != 0 {
				t.Errorf("toolchain %s opened the provider %d times, mirrored %d images and opened the identity store %d times", row.flag, opened, len(f.mirrored), len(log.Calls()))
			}
			if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Errorf("toolchain %s read credentials.yaml", row.flag)
			}
			if out.Len()+errb.Len() != 0 {
				t.Errorf("toolchain %s printed %d bytes and, on stderr, %q", row.flag, out.Len(), printable(errb.String()))
			}
			sameTree(t, "toolchain "+row.flag, before, treeOf(t, dir.Path()))
		})
	}
}

// ADR 0024 M3b.7, Q1: toolchain --builder, on a record whose writer is on
// none, whose writer's entry is left out, or whose writer is on the
// public-key or the uploaded-key route, is refused in Q1's words for that
// route, word for word, credential_missing, having opened no provider,
// mirrored nothing, read no credentials.yaml and printed nothing
// (toolchainRefused): since ADR 0024 M3b.9 from the record alone, before it
// settles the image or asks for the writer's consent, with no terminal and
// no --yes. A digest-pinned builder and a tagged one are refused alike: the
// tag is never resolved, so the refusal came before settling (ADR 0024
// M3b.9 fix round 1, S-1), and is the route's, not the tag's.
func TestToolchainRefusesEveryOtherWriterRoute(t *testing.T) {
	for _, w := range otherWriterRoutes() {
		for _, ref := range []struct{ name, ref string }{
			{"a digest", kanikoRef},
			{"a tag", "cgr.dev/chainguard/kaniko:latest"},
		} {
			t.Run(w.String()+"; "+ref.name, func(t *testing.T) {
				toolchainRefused(t, googleRouteRecord(t, w.route), "--builder", ref.ref, w.refusalOf("atlas"))
			})
		}
	}
}

// reconnectSaysNothingOfGoogle runs connect, answered by answer (--yes, or
// --confirm of its plan's digest), on "prod" reconnected and changed by edit,
// and fails t unless the reconnect, which since ADR 0024 M3b.9 makes no
// Google call on any route, warned of nothing, read the status through the
// tunnel and printed it, and succeeded: it neither opens the provider,
// ensures a registry nor opens the writer, and neither it nor its plan reads
// credentials.yaml. want, the route's Google refusal, which the reconnect's
// failed ensure warned with until M3b.9, is not said; on the certificate
// route, which has none since ADR 0024 M3b.11, it is the tail every such
// refusal ends with (googleRefusalTail).
func reconnectSaysNothingOfGoogle(t *testing.T, edit rigEdit, answer, want string) {
	t.Helper()
	r := newConnectRig(t, reconnected, edit)
	opened := countProviderOpens(r)
	reads := observeConfigReads(t)
	flags := []string{answer}
	if answer == "--confirm" {
		flags = append(flags, r.plan(t).Digest)
	}

	stdout, errb, err := r.run(t, output.ModeJSON, flags...)
	if strings.Contains(errb, "Warning:") || strings.Contains(errb, "Continuing:") || strings.Contains(errb, want) {
		t.Errorf("connect %s warned:\n%s", answer, printable(errb))
	}
	if r.dials != 1 || !strings.Contains(stdout, `"connected":true`) {
		t.Errorf("connect %s dialled %d times and printed %q; want the status read and printed", answer, r.dials, printable(stdout))
	}
	if err != nil {
		t.Errorf("connect %s failed (kind %s): %q", answer, kindOf(classified(err)), printable(err.Error()))
	}
	if *opened != 0 || len(r.fp.ensured) != 0 || r.writers != 0 {
		t.Errorf("connect %s opened the provider %d times, ensured %d registries and opened the writer %d times",
			answer, *opened, len(r.fp.ensured), r.writers)
	}
	if slices.Contains(reads(), installerKeyPath(r.dir, prodName)) {
		t.Errorf("connect %s read credentials.yaml", answer)
	}
}

// C2, T3: a reconnect opens no writer, and until ADR 0024 M3b.9 its
// re-ensure of the registry was the one place on its path that would read
// the installer's key, refused on the certificate route with a warning.
// Since M3b.9 (the operator's decision of 2026-12-05) a reconnect makes no
// Google call in any mode: on a connected record whose writer is on the
// certificate route, under --yes and under --confirm of its plan's digest,
// it warns of nothing, opens no provider, reads no credentials.yaml and
// succeeds (reconnectSaysNothingOfGoogle). redeploy --yes, whose plan reads
// the registry, was refused there before its writer opened until ADR 0024
// M3b.11 (E5, E6): it now opens the federated writer first, its plan's
// Google reads and the ensure the writer's, with --yes's consent, and
// redeploys, never reading credentials.yaml.
func TestReconnectOnTheCertificateRouteMakesNoGoogleCall(t *testing.T) {
	for _, m := range []string{msgGoogleUploadedKey, msgGooglePublicKey, msgGoogleNoWriter, msgGoogleRouteNotMade} {
		if !strings.HasSuffix(m, "; "+googleRefusalTail) {
			t.Fatalf("a refusal of the writer's Google calls does not end with %q, so the reconnect's check of it tests nothing: %q", googleRefusalTail, m)
		}
	}
	for _, answer := range []string{"--yes", "--confirm"} {
		t.Run("connect "+answer, func(t *testing.T) {
			reconnectSaysNothingOfGoogle(t, onTheCertificateRoute, answer, googleRefusalTail)
		})
	}

	t.Run("redeploy --yes", func(t *testing.T) {
		r := newRedeployRig(t, onTheCertificateRoute)
		c := testRedeploy(r.fp, r.fb)
		writers := 0
		c.newCluster = func(clusterRef) (clusterApplier, error) {
			writers++
			return r.fc, nil
		}
		log := &m3b9aOpens{}
		c.openProvider = log.wrap(c.openProvider)
		reads := observeConfigReads(t)
		env, _, errb := testEnvBoth(r.dir, output.ModeJSON)
		if err := withFlags(t, c, "--yes").Run(t.Context(), env, r.args); err != nil {
			t.Fatalf("redeploy --yes on the certificate route = %s\n%s", m3b9dSaid(err), printable(errb.String()))
		}
		if writers == 0 || len(r.fc.applied) == 0 {
			t.Errorf("redeploy --yes asked for the writer %d times and applied %d streams; want it redeployed", writers, len(r.fc.applied))
		}
		got := log.got()
		if len(got) == 0 || slices.ContainsFunc(got, func(o m3b9aOpen) bool { return o != m3b9aOpen{sourceWriter, devicekey.ConsentYes} }) {
			t.Errorf("redeploy --yes opened the provider as %v; want the writer with --yes's consent alone", got)
		}
		if slices.Contains(reads(), installerKeyPath(r.dir, prodName)) {
			t.Error("redeploy --yes read credentials.yaml on the certificate route")
		}
	})
}

// ADR 0024 M3b.7, Q1: a reconnect of a record whose writer is on none, whose
// writer's entry is left out, or whose writer is on the public-key or the
// uploaded-key route, its reader on the certificate route, warned at its
// re-ensure of the registry in Q1's words for that route until ADR 0024
// M3b.9; since then it makes no Google call, so under --yes and under
// --confirm it warns of nothing, opens no provider, reads no
// credentials.yaml and succeeds (reconnectSaysNothingOfGoogle).
func TestReconnectOnEveryOtherWriterRouteMakesNoGoogleCall(t *testing.T) {
	for _, w := range otherWriterRoutes() {
		for _, answer := range []string{"--yes", "--confirm"} {
			t.Run(w.String()+"; connect "+answer, func(t *testing.T) {
				reconnectSaysNothingOfGoogle(t, onTheWriterRoute(w.route), answer, w.refusalOf(prodName))
			})
		}
	}
}
