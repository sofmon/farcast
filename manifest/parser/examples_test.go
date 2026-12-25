package parser

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// An example that idles must stop on SIGTERM. A shell started as PID 1 by
// `sh -c "… && sleep N"` has no handler for it, so the kernel drops the signal
// and the Pod bills through its whole grace period: the 2026-11-10 walk saw
// the egress fixture at the old pod count for three ticks after a stop. The
// shape that stops installs a TERM trap before it idles, and idles in `wait`,
// which returns the moment a trapped signal arrives.
//
// A container cannot be run as PID 1 in a unit test, so this checks the
// shape; the next live walk's stop step is the behavioural check.
func TestExampleContainersStopOnSIGTERM(t *testing.T) {
	instr := regexp.MustCompile(`(?im)^\s*(CMD|ENTRYPOINT)\s+(.*)$`)
	trap := regexp.MustCompile(`trap\s+'[^']*'\s+([A-Z ]*\bTERM\b[A-Z ]*);`)
	idle := regexp.MustCompile(`\bsleep\s+\d+\s*&\s*wait\b`)
	checked := 0
	err := filepath.WalkDir("../examples", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "Containerfile") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range instr.FindAllStringSubmatch(string(data), -1) {
			line := m[2]
			if !strings.Contains(line, "sleep") {
				continue
			}
			checked++
			at := trap.FindStringIndex(line)
			if at == nil || !idle.MatchString(line) || strings.Index(line, "sleep") < at[0] {
				t.Errorf("%s: %s %s idles without stopping on SIGTERM; trap TERM first, then 'sleep N & wait'", path, m[1], line)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no example idles, so this check checked nothing; the egress and with-build fixtures do")
	}
}

// Every example is a manifest farcast would read today, and its Containerfile
// and build context are where it says. An example that stands for a whole
// repository names them from its own directory; one that farcast deploys from
// this repository names them from the top of it.
func TestExampleManifestsAreGood(t *testing.T) {
	found := map[string]bool{}
	err := filepath.WalkDir("../examples", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "farcast" {
			return err
		}
		example := filepath.Base(filepath.Dir(path))
		found[example] = true
		m, err := ParseFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		there := func(name string) bool {
			for _, root := range []string{filepath.Dir(path), "../.."} {
				if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(name))); err == nil {
					return true
				}
			}
			return false
		}
		for _, app := range m.Apps {
			if !there(app.Containerfile) {
				t.Errorf("%s: %s's Containerfile %s is not there", path, app.Name, app.Containerfile)
			}
			if app.Context != "" && !there(app.Context) {
				t.Errorf("%s: %s's context %s is not there", path, app.Name, app.Context)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, example := range []string{"single-app", "monorepo", "website"} {
		if !found[example] {
			t.Errorf("the example %s was not found, so this check did not see it", example)
		}
	}
}

// The example website keeps the rules of manifest/docs/website.md that only
// its Containerfile can break. Its base images are the ones this repository
// already uses, it is no root user, and the server itself is the process that
// gets SIGTERM: a shell in front of it would not pass the signal on.
func TestExampleWebsiteContainer(t *testing.T) {
	read := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	text := read("../examples/website/Containerfile")

	from := regexp.MustCompile(`(?m)^FROM\s+(\S+)`)
	known := map[string]bool{}
	for _, m := range from.FindAllStringSubmatch(read("../../sdk/go/examples/demo/Containerfile"), -1) {
		known[m[1]] = true
	}
	images := from.FindAllStringSubmatch(text, -1)
	if len(images) != 2 {
		t.Errorf("%d base images, want one to build with and one to run on", len(images))
	}
	for _, m := range images {
		if !known[m[1]] {
			t.Errorf("base image %s is not one sdk/go/examples/demo uses", m[1])
		}
	}

	// What the finished image is given: everything after the last FROM.
	image := text[strings.LastIndex(text, "\nFROM "):]
	if !regexp.MustCompile(`(?m)^USER [1-9][0-9]*:[1-9][0-9]*$`).MatchString(image) {
		t.Error("no USER with two numbers above 0, so the server would run as root")
	}
	if !regexp.MustCompile(`(?m)^CMD \["website"\]$`).MatchString(image) || strings.Contains(image, "ENTRYPOINT") {
		t.Error("the server is not started directly, so it may not get SIGTERM")
	}
	if !regexp.MustCompile(`(?m)^EXPOSE 8080$`).MatchString(image) {
		t.Error("the image does not name port 8080")
	}
	if regexp.MustCompile(`(?m)^RUN\b`).MatchString(image) {
		t.Error("the finished image runs a command of its own; it needs none, and one could need a network")
	}
}
