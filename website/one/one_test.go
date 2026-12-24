// Package one holds what makes farcast.one out of the website: its manifest and
// its Containerfile. It has no code, only this check that `farcast run
// --manifest website/one/farcast` finds what the two name.
package one

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sofmon/farcast/manifest/parser"
)

// The repository's root, which is the build context.
const root = "../.."

func TestTheManifestNamesWhatIsThere(t *testing.T) {
	m, err := parser.ParseFile("farcast")
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "farcast-one" || len(m.Apps) != 1 {
		t.Fatalf("the manifest is %q with %d applications, want farcast-one with one: the pages and the board are one application", m.Name, len(m.Apps))
	}
	app := m.Apps[0]
	if app.Name != "web" || app.Containerfile != "website/one/Containerfile" || app.Context != "." {
		t.Errorf("the application is %+v", app)
	}
	// It names no outside service, so the running site can contact none.
	if len(app.External) != 0 {
		t.Errorf("the site declares outside services: %v", app.External)
	}
	// Paths in a manifest are relative to the repository's root, not to the
	// manifest, so this is where the build will look.
	if _, err := os.Stat(filepath.Join(root, app.Containerfile)); err != nil {
		t.Errorf("the manifest's Containerfile is not there: %v", err)
	}
}

func TestTheContainerfileTakesWhatIsThere(t *testing.T) {
	raw, err := os.ReadFile("Containerfile")
	if err != nil {
		t.Fatal(err)
	}
	file := string(raw)

	// Everything it copies out of the build context is in the repository.
	copies := regexp.MustCompile(`(?m)^COPY\s+(\S+)\s+\S+$`).FindAllStringSubmatch(file, -1)
	if len(copies) != 3 {
		t.Fatalf("the Containerfile copies %d things out of the repository, want the SDK's module, the finished pages and the board's frame", len(copies))
	}
	for _, c := range copies {
		if _, err := os.Stat(filepath.Join(root, c[1])); err != nil {
			t.Errorf("the Containerfile copies %s, which is not there: %v", c[1], err)
		}
	}
	// The program it builds, and the first page it serves.
	for _, name := range []string{"sdk/go/examples/site/main.go", "sdk/go/go.mod", "website/site/index.html", "website/site/theme/golden-hour.css", "website/frame.html"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Errorf("%s is not there: %v", name, err)
		}
	}
	// The build downloads nothing: the SDK's module has no dependencies, and
	// the build says so loudly if that ever changes.
	mod, err := os.ReadFile(filepath.Join(root, "sdk/go/go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(mod), "require") {
		t.Error("the SDK's module has dependencies, so this build would have to download them")
	}
	for _, want := range []string{
		"GOPROXY=off", "GOTOOLCHAIN=local", "CGO_ENABLED=0", "./examples/site",
		// What a FarCast asks of an application: a server on port 8080 on
		// every address, which needs no Linux capability.
		"EXPOSE 8080", `"-listen", ":8080"`, "USER 65534:65534", "FROM scratch",
	} {
		if !strings.Contains(file, want) {
			t.Errorf("the Containerfile lacks %s", want)
		}
	}
	// The image gets the finished pages and the board's frame, and not what
	// they are made from, nor the whole repository.
	takes := map[string]bool{"sdk/go/": true, "website/site/": true, "website/frame.html": true}
	for _, c := range copies {
		if !takes[c[1]] {
			t.Errorf("the Containerfile takes %s", c[1])
		}
	}
	// The frame lies beside the pages in the image, where the program looks
	// for it, and not among them, where it would be served as a page.
	if !strings.Contains(file, "COPY website/frame.html /frame.html\n") || !strings.Contains(file, "COPY website/site/ /site/\n") {
		t.Error("the Containerfile does not put the board's frame beside the pages")
	}
}
