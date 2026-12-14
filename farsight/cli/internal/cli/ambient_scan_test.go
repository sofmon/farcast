package cli

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/planck"
)

// The role token sources M3b.3 built are what farcast hands planck since
// ADR 0024 M3b.9 (role sources, googlecreds.go) and datasphere since M3b.10
// (D6's wiring, resolveStorageTokens); M3b.4's neutral interfaces must take
// them as they are.
var (
	_ planck.TokenSource     = kube.RoleTokens{}
	_ datasphere.TokenSource = kube.RoleTokens{}
)

// ambientAllowed are the shipped files that may name Ambient: the two
// configs that define it, the two adapters that read it, and the two
// harnesses that set it when they are given no key, one of which is the
// in-cluster datasphered. A directory ends in '/'.
var ambientAllowed = []string{
	"planck/types.go",
	"planck/internal/providers/gke/",
	"planck/cmd/planck/main.go",
	"datasphere/types.go",
	"datasphere/internal/providers/gcs/",
	"datasphere/cmd/datasphere/main.go",
}

// ADR 0024 M3b.4: farcast never sets planck.Config.Ambient or
// datasphere.Config.Ambient, so no farcast command reaches the machine's
// Application Default Credentials: a blank installer key fails closed in the
// adapters instead (release, storage and the registry ensure among them). The
// scan covers every shipped file of the module, not only the CLI's, and
// refuses any use of a field named Ambient outside the files that define,
// read or set it on purpose, so a new caller has to be allowed here by name.
func TestCLINeverSetsAmbient(t *testing.T) {
	root := ambientScanRoot(t)
	var parsed int
	setters := map[string]bool{}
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
			name := d.Name()
			if rel == "vendor" || rel == "sdk" || name == "testdata" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		parsed++
		uses := ambientUses(f)
		if len(uses) == 0 {
			return nil
		}
		if ambientAllowedPath(rel) {
			setters[rel] = true
			return nil
		}
		t.Errorf("%s names Ambient (%s): only %v may, so no farcast command reaches Application Default Credentials", rel, strings.Join(uses, ", "), ambientAllowed)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if parsed < 100 {
		t.Fatalf("the scan parsed %d shipped files, want at least 100: it is not walking the module", parsed)
	}
	// The detector finds the uses that are there: both harnesses set it.
	for _, want := range []string{"planck/cmd/planck/main.go", "datasphere/cmd/datasphere/main.go"} {
		if !setters[want] {
			t.Errorf("the scan found no use of Ambient in %s, which sets it: the scan does not see what it looks for", want)
		}
	}
}

// ambientUses lists f's uses of a field named Ambient: a composite literal's
// key, and a selector, whether it reads or sets.
func ambientUses(f *ast.File) []string {
	var uses []string
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.KeyValueExpr:
			if id, ok := n.Key.(*ast.Ident); ok && id.Name == "Ambient" {
				uses = append(uses, "a composite literal's Ambient:")
			}
		case *ast.SelectorExpr:
			if n.Sel.Name == "Ambient" {
				uses = append(uses, "a selector .Ambient")
			}
		}
		return true
	})
	return uses
}

// ambientAllowedPath reports whether rel, a slash path from the module root,
// is one of ambientAllowed: the file itself, or a file directly in an allowed
// directory, never in one below it.
func ambientAllowedPath(rel string) bool {
	for _, a := range ambientAllowed {
		if rel == a || (strings.HasSuffix(a, "/") && strings.HasPrefix(rel, a) && !strings.Contains(rel[len(a):], "/")) {
			return true
		}
	}
	return false
}

// ADR 0024 M3b.4 (review): the scan's detector sees each way a file can use
// the field, and its path rule allows the named files and the files directly
// in the named directories alone. Without this, a detector or a rule that
// stopped working would leave the module scan green.
func TestTheAmbientScanSeesEveryForm(t *testing.T) {
	for name, row := range map[string]struct {
		src  string
		uses int
	}{
		"a keyed literal":           {src: `package x; func f() { _ = planck.Config{Project: "p", Ambient: true} }`, uses: 1},
		"a nested keyed literal":    {src: `package x; func f() { _ = []any{datasphere.Config{Ambient: x}} }`, uses: 1},
		"an assignment":             {src: `package x; func f(cfg *planck.Config) { cfg.Ambient = true }`, uses: 1},
		"a read":                    {src: `package x; func f(cfg planck.Config) bool { return cfg.Ambient }`, uses: 1},
		"an address taken":          {src: `package x; func f(cfg *planck.Config) *bool { return &cfg.Ambient }`, uses: 1},
		"both":                      {src: `package x; func f() { c := planck.Config{Ambient: true}; c.Ambient = false }`, uses: 2},
		"none":                      {src: `package x; func f() { _ = planck.Config{Project: "p"}; ambient := true; _ = ambient }`, uses: 0},
		"another field of the name": {src: `package x; type y struct{ ambient bool }; func f(v y) bool { return v.ambient }`, uses: 0},
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", row.src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := len(ambientUses(f)); got != row.uses {
			t.Errorf("%s: ambientUses found %d, want %d", name, got, row.uses)
		}
	}

	for path, want := range map[string]bool{
		"planck/types.go":                             true,
		"planck/internal/providers/gke/client.go":     true,
		"planck/cmd/planck/main.go":                   true,
		"datasphere/types.go":                         true,
		"datasphere/internal/providers/gcs/client.go": true,
		"datasphere/cmd/datasphere/main.go":           true,
		"farsight/cli/internal/cli/fatline.go":        false,
		"farsight/cli/internal/storage/storage.go":    false,
		"planck/internal/providers/gke/sub/x.go":      false,
		"planck/internal/providers/gkex/x.go":         false,
		"planck/types_x.go":                           false,
		"planck/planck.go":                            false,
		"planck/cmd/planck/other.go":                  false,
		"datasphere/cmd/datasphere/serve.go":          false,
		"technocore/cmd/technocore/main.go":           false,
	} {
		if got := ambientAllowedPath(path); got != want {
			t.Errorf("ambientAllowedPath(%q) = %v, want %v", path, got, want)
		}
	}
}

// ambientScanRoot walks up from the test's directory to the module's go.mod.
func ambientScanRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	for {
		if ambientModulePath(filepath.Join(dir, "go.mod")) == "github.com/sofmon/farcast" {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod for github.com/sofmon/farcast above the test's directory")
		}
		dir = parent
	}
}

// ambientModulePath is the module line of the go.mod at p, or "".
func ambientModulePath(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			if q, err := strconv.Unquote(strings.TrimSpace(rest)); err == nil {
				return q
			}
			return strings.TrimSpace(rest)
		}
	}
	return ""
}
