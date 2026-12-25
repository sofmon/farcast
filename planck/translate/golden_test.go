package translate

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/manifest/parser"
)

// updateGoldenEnv rewrites the golden files instead of comparing with them,
// as it does in the packages that keep vectors:
//
//	FARCAST_UPDATE_VECTORS=1 go test ./planck/translate/ -run Golden
const updateGoldenEnv = "FARCAST_UPDATE_VECTORS"

// oneApp is sampleConfig cut down to its first app.
func oneApp() Config {
	c := sampleConfig()
	c.Manifest.Apps = []parser.App{{Name: "api", Containerfile: "./services/api/Containerfile"}}
	delete(c.Storage, "web")
	return c
}

// unpublished are the translations whose every byte is pinned.
func unpublished() map[string]Config {
	plain := oneApp()
	plain.Storage, plain.StorageCAPEM = nil, nil

	ai := withAI()
	ai.Manifest.Apps = ai.Manifest.Apps[:1]
	ai.Storage, ai.StorageCAPEM = nil, nil

	return map[string]Config{
		"plain":    plain,
		"storage":  oneApp(),
		"ai":       ai,
		"two-apps": withAI(),
	}
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name+".yaml")
	if os.Getenv(updateGoldenEnv) == "1" {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s: the rendered stream is not %s\n%s", name, path, firstDifference(want, got))
	}
}

// firstDifference names the first line two streams disagree on.
func firstDifference(want, got []byte) string {
	w, g := bytes.Split(want, []byte("\n")), bytes.Split(got, []byte("\n"))
	line := func(s [][]byte, i int) string {
		if i >= len(s) {
			return "(the end)"
		}
		return string(s[i])
	}
	for i := 0; ; i++ {
		if a, b := line(w, i), line(g, i); a != b || i >= len(w) && i >= len(g) {
			return "line " + strconv.Itoa(i+1) + "\nwant " + a + "\ngot  " + b
		}
	}
}

// The golden files are what this package rendered before ADR 0026. Publishing
// may change nothing for an application that is not published but one label, so
// the test takes that label out, once for each application, and what is left
// must be the old stream to the byte: every deployed application's objects and
// every plan's digest rest on it.
func TestGoldenUnpublished(t *testing.T) {
	label := "        " + routes.OriginLabel + `: "` + origin + "\"\n"
	for name, c := range unpublished() {
		out, _ := render(t, c)
		if n := strings.Count(out, routes.OriginLabel); n != len(c.Manifest.Apps) || strings.Count(out, label) != n {
			t.Errorf("%s: the origin label is there %d times, want once for each of %d applications, on a line of its own",
				name, n, len(c.Manifest.Apps))
		}
		golden(t, name, []byte(strings.ReplaceAll(out, label, "")))
	}
}

// What publish will apply, to the byte: the Deployment and the Service with
// the app's door, and the three objects that stand beside them.
func TestGoldenPublished(t *testing.T) {
	one := 1
	out, err := RenderWorkload(Workload{
		Namespace: "my-platform", Deployment: "my-platform", App: "web",
		Image: "reg/app/my-platform/web" + digest, Origin: origin, Replicas: &one,
		Door: &Door{Image: doorImage},
	})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "published", out)

	service, err := RenderDoorService("my-platform", "web", "my-platform")
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "published-second-service", service)
	for name, closed := range map[string]bool{"published-policy": false, "published-policy-closed": true} {
		policy, err := RenderEntrancePolicy(EntrancePolicy{
			Namespace: "my-platform", App: "web", Deployment: "my-platform", Origin: origin, Closed: closed,
		})
		if err != nil {
			t.Fatal(err)
		}
		golden(t, name, policy)
	}
	secret, err := RenderCertificateSecret("my-platform", "web", "my-platform")
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "published-certificate-secret", secret)

	// These and the ones above are also what the tests against a real API server
	// apply (farsight/cli/internal/kube/realapi_published_test.go), which may not
	// import this package.
	for name, w := range map[string]Workload{
		"published-any-copies":   {Door: &Door{Image: doorImage}},
		"unpublished":            {Replicas: &one},
		"unpublished-any-copies": {},
	} {
		w.Namespace, w.Deployment, w.App = "my-platform", "my-platform", "web"
		w.Image, w.Origin = "reg/app/my-platform/web"+digest, origin
		out, err := RenderWorkload(w)
		if err != nil {
			t.Fatal(err)
		}
		golden(t, name, out)
	}
}
