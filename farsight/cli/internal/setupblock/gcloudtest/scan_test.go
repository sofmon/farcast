package gcloudtest

import (
	"bufio"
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

const (
	scanModule = "github.com/sofmon/farcast"
	selfPkg    = scanModule + "/farsight/cli/internal/setupblock/gcloudtest"
)

// scanRoot walks up from the test's directory to the module's go.mod.
func scanRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	for {
		if modulePath(filepath.Join(dir, "go.mod")) == scanModule {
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

// The fake is test support: only _test files import it, so farcast, or any
// binary, never links it, and nothing ships the fake gcloud's test-binary
// re-execution (the M3b plan's M3b.5). The walk covers the whole module but
// vendor/, sdk/ (its own module), testdata, directories named with a leading
// dot, and directories holding a go.mod of their own; it must find the
// setupblock test that hosts the fake, so a walk that skips the tree fails.
func TestOnlyTestFilesImportIt(t *testing.T) {
	root := scanRoot(t)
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
			if rel == "vendor" || rel == "sdk" || d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".") {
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
				if !strings.HasSuffix(rel, "_test.go") {
					t.Errorf("%s imports the fake gcloud and is not a _test file: the fake must never be linked into a binary", rel)
				}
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
	if !slices.Contains(importers, "farsight/cli/internal/setupblock/main_test.go") {
		t.Errorf("the fake's importers are %v; the scan does not see setupblock's TestMain, which hosts it", importers)
	}
}

// The fake's own files import the standard library and go-yaml only: never
// setupblock, whose tests import the fake, nor devicekey, which would put it
// on the custody scan's list, nor anything else of the module's.
func TestItImportsNoPackageOfTheModule(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	products := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		products++
		f, err := parser.ParseFile(fset, e.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range f.Imports {
			p, _ := strconv.Unquote(im.Path.Value)
			first, _, _ := strings.Cut(p, "/")
			if strings.Contains(first, ".") && p != "github.com/goccy/go-yaml" {
				t.Errorf("%s imports %s", e.Name(), p)
			}
		}
	}
	if products < 4 {
		t.Fatalf("read %d of the fake's files", products)
	}
}
