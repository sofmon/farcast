package setupblock

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The module, and this package's path in it.
const (
	thisModule   = "github.com/sofmon/farcast"
	devicekeyPkg = thisModule + "/farsight/cli/internal/devicekey"
	selfPkg      = thisModule + "/farsight/cli/internal/setupblock"
	selfRel      = "farsight/cli/internal/setupblock"
)

// deniedImports are standard packages no product file of this package may
// import: no exec, no network, no file or system I/O, no printing, no cgo or
// unsafe, and nothing that would make a block differ between two renderings
// of one state (time, randomness).
var deniedImports = []string{
	"os", "os/exec", "os/signal", "os/user", "net", "syscall", "io/ioutil", "io/fs", "path/filepath",
	"unsafe", "C", "plugin", "runtime/cgo", "embed", "log", "log/slog", "time", "crypto/rand", "math/rand", "math/rand/v2",
}

// standard reports whether an import path is the standard library's: no dot
// in its first element.
func standard(p string) bool {
	first, _, _ := strings.Cut(p, "/")
	return !strings.Contains(first, ".")
}

// denied reports whether p is denied: one of deniedImports, or under net/ or
// os/. net/netip alone is allowed: it reads an address and opens nothing.
func denied(p string) bool {
	return p != "net/netip" && (slices.Contains(deniedImports, p) || strings.HasPrefix(p, "net/") || strings.HasPrefix(p, "os/"))
}

// The import rule (the M3b plan's M3b.5): a product file of this package
// imports the standard library, minus deniedImports, and devicekey alone,
// and only input.go imports devicekey (the custody scan lists it); a test
// file may import go-yaml too, and this package's own subtree (the fake
// gcloud's). No product file calls fmt's printers.
func TestImportRule(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var importers []string
	products := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		test := strings.HasSuffix(name, "_test.go")
		if !test {
			products++
		}
		for _, im := range f.Imports {
			p, err := strconv.Unquote(im.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case p == devicekeyPkg:
				if !test {
					importers = append(importers, name)
				}
			case test && (p == "github.com/goccy/go-yaml" || p == selfPkg || strings.HasPrefix(p, selfPkg+"/")):
			case standard(p) && (test || !denied(p)):
			default:
				t.Errorf("%s imports %s, which the rule does not allow", name, p)
			}
		}
		if test {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "fmt" && (strings.HasPrefix(sel.Sel.Name, "Print") || strings.HasPrefix(sel.Sel.Name, "Fprint")) {
					t.Errorf("%s prints, with fmt.%s", name, sel.Sel.Name)
				}
			}
			if id, ok := n.(*ast.Ident); ok && (id.Name == "print" || id.Name == "println") {
				t.Errorf("%s names %s", name, id.Name)
			}
			return true
		})
	}
	if products < 6 {
		t.Fatalf("read %d product files; the scan is not reading the package", products)
	}
	if !slices.Equal(importers, []string{"input.go"}) {
		t.Errorf("the product files that import devicekey are %v, want input.go alone", importers)
	}
	for _, p := range []string{"os", "os/exec", "net/http", "io/fs", "time"} {
		if !denied(p) || !standard(p) {
			t.Errorf("the rule would let a product file import %s", p)
		}
	}
	if standard("github.com/goccy/go-yaml") {
		t.Error("the rule reads go-yaml as the standard library")
	}
}

// moduleRoot is the directory of this module's go.mod, above the test's.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	for {
		if modulePath(filepath.Join(dir, "go.mod")) == thisModule {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod for the module above the test's directory")
		}
		dir = parent
	}
}

// modulePath is the module line of the go.mod at p, or "".
func modulePath(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.TrimSpace(m)
		}
	}
	return ""
}

// allowedProductImporters are the product files outside this package's
// subtree that may import it, sorted: install's setup glue, which renders
// its setup block, console guide and abandon's teardown since M3b.14; release,
// which renders its teardown block since M3b.13; and publish, which renders the
// public address's block and reads its line (ADR 0026 decision 7).
var allowedProductImporters = []string{
	"farsight/cli/internal/cli/installsetup.go",
	"farsight/cli/internal/cli/publishaddress.go", "farsight/cli/internal/cli/publishcheck.go",
	"farsight/cli/internal/cli/release.go",
}

// allowedTestImporters are the test files outside this package's subtree
// that may import it, sorted: the cli test that holds the bucket prefix
// FarCast passes to the one it mints (M3b.5); the cli test that writes the
// three lines' Go vectors for the Swift copy (M3b.6); the cli test that runs
// the setup block under gcloudtest and verifies the enrolment it made
// (M3b.6); the cli test that holds release's printed teardown block to the
// generator's (M3b.13); the cli test that runs that block under gcloudtest
// to each of its four endings (M3b.13); the cli tests that hold install's
// setup document and its abandon's teardown to the generators', and run the
// abandon's block under gcloudtest to each of its four endings (M3b.14);
// the cli test that runs install's own setup block, and fallback 3's,
// under gcloudtest and gives install the line it prints (M3b.14);
// the cli test that holds install's prompt to joining a setup line a
// terminal broke, by the line's tag and its check's refusals (the install
// walk of 2026-12-21);
// the cli test that holds the setup document of a project the setup makes to
// the generators' (install --new-project, 2026-12-24);
// the cli test that writes the vectors of a line on stdin, broken and whole
// (install --coordinates -, 2026-12-24); the cli test that holds the
// teardown block an abandon's plan states to the generator's (2026-12-24);
// and cli's TestMain, which answers as gcloudtest's gcloud when those
// tests' blocks start the cli test binary as gcloud (M3b.6).
var allowedTestImporters = []string{
	"farsight/cli/internal/cli/installabandonplan_test.go",
	"farsight/cli/internal/cli/installnewproject_test.go",
	"farsight/cli/internal/cli/installverify_test.go",
	"farsight/cli/internal/cli/m3b13b_release_test.go",
	"farsight/cli/internal/cli/m3b13c_teardown_test.go",
	"farsight/cli/internal/cli/m3b14b_abandon_test.go",
	"farsight/cli/internal/cli/m3b14b_setup_test.go",
	"farsight/cli/internal/cli/m3b14c_paste_test.go",
	"farsight/cli/internal/cli/m3b14walk_line_test.go",
	"farsight/cli/internal/cli/m3b5setupblock_test.go",
	"farsight/cli/internal/cli/m3b6lines_test.go",
	"farsight/cli/internal/cli/m3b6paste_test.go",
	"farsight/cli/internal/cli/main_test.go",
	"farsight/cli/internal/cli/publish_test.go",
}

// Wired since M3b.13 by release, and since M3b.14 by install's setup glue:
// no file of the module outside this package's subtree imports it but the
// product files allowedProductImporters names and the cli tests
// allowedTestImporters names.
// It skips vendor/, sdk/ (its own module), testdata, and directories whose
// name starts with a dot or that hold a go.mod of their own.
func TestNothingOutsideItCallsIt(t *testing.T) {
	root := moduleRoot(t)
	fset := token.NewFileSet()
	var importers []string
	parsed := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "." {
				return nil
			}
			if rel == "vendor" || rel == "sdk" || d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".") || rel == selfRel || strings.HasPrefix(rel, selfRel+"/") {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		parsed++
		for _, im := range f.Imports {
			if v, _ := strconv.Unquote(im.Path.Value); v == selfPkg || strings.HasPrefix(v, selfPkg+"/") {
				importers = append(importers, rel)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if parsed < 500 {
		t.Fatalf("parsed %d files under the module; the walk is skipping the tree", parsed)
	}
	// A file that imports the package and gcloudtest (m3b6paste_test.go) is
	// one importer.
	slices.Sort(importers)
	importers = slices.Compact(importers)
	allowed := slices.Concat(allowedProductImporters, allowedTestImporters)
	slices.Sort(allowed)
	if !slices.Equal(importers, allowed) {
		t.Errorf("the files outside the package that import it are %v, want %v: release wires it since M3b.13, install since M3b.14, and publish since ADR 0026's P3", importers, allowed)
	}
}
