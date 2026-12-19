package rehearsal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// worldVectors are the CLI's world vectors, by base name.
func worldVectors(t *testing.T) map[string][]byte {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "cli", "testdata", "world", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no world vectors: %v", err)
	}
	out := map[string][]byte{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(f)] = data
	}
	return out
}

// sectionKeys are the keys of a world document's sections object, in the
// order it holds them; ok is false for a document with none, the error
// envelope.
func sectionKeys(t *testing.T, data []byte) (keys []string, ok bool) {
	t.Helper()
	var head map[string]json.RawMessage
	if err := json.Unmarshal(data, &head); err != nil {
		t.Fatal(err)
	}
	raw, ok := head["sections"]
	if !ok {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		t.Fatalf("sections is not an object: %v", err)
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, tok.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatal(err)
		}
	}
	return keys, true
}

// TestSectionNamesAreWorlds (ADR 0024 M3b.12, T15): summarize's sections are
// the ones every world document holds, in its order, the sixth, identity,
// last. A section world added and summarize did not know would never be
// summarized, with nothing else noticing.
func TestSectionNamesAreWorlds(t *testing.T) {
	documents := 0
	for name, data := range worldVectors(t) {
		keys, ok := sectionKeys(t, data)
		if !ok {
			continue
		}
		documents++
		if !slices.Equal(keys, sectionNames) {
			t.Errorf("%s holds the sections %q; summarize knows %q", name, keys, sectionNames)
		}
	}
	if documents == 0 {
		t.Fatal("no world vector holds sections")
	}
}

// TestEveryVectorSummarizesInClosedWords (ADR 0024 M3b.12, T15): every word
// any world vector holds in a field summarize prints is one of its closed
// sets, so no summary of what world writes says "other" or names a section
// "absent": schema 3's identity section, its skip, credential_expired and
// the identity alerts among them.
func TestEveryVectorSummarizesInClosedWords(t *testing.T) {
	for name, data := range worldVectors(t) {
		var out bytes.Buffer
		if err := Summarize(bytes.NewReader(data), &out); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		s := out.String()
		if otherWord.MatchString(s) {
			t.Errorf("%s: the summary says other:\n%s", name, s)
		}
		for _, section := range sectionNames {
			if strings.Contains(s, section+" absent") {
				t.Errorf("%s: the summary says the section %s is absent:\n%s", name, section, s)
			}
		}
	}
}

// otherWord is the word summarize prints for a value outside its closed
// sets.
var otherWord = regexp.MustCompile(`\bother\b`)

// reservedAlertKinds are alert kinds summarize knows before world raises
// them: none since ADR 0024 M3b.14, whose world raises fallback_route, the
// one M3b.12 reserved (F9).
var reservedAlertKinds []string

// scanAlertKinds reads the kinds world can raise from the Go files in dir,
// test files aside: the first argument of every call of a method named
// alert, sorted, each once. A call whose kind is not a string literal is a
// problem, never skipped, so the scan sees every kind or says it cannot.
func scanAlertKinds(dir string) (kinds, problems []string, err error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, nil, err
	}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, perr := parser.ParseFile(fset, f, nil, 0)
		if perr != nil {
			return nil, nil, perr
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if sel, isSel := call.Fun.(*ast.SelectorExpr); !isSel || sel.Sel.Name != "alert" {
				return true
			}
			kind, read := "", false
			if len(call.Args) > 0 {
				if lit, isLit := call.Args[0].(*ast.BasicLit); isLit && lit.Kind == token.STRING {
					k, uerr := strconv.Unquote(lit.Value)
					kind, read = k, uerr == nil
				}
			}
			if !read {
				problems = append(problems, fmt.Sprintf("%s: an alert whose kind is not a string literal", fset.Position(call.Pos())))
				return true
			}
			if !slices.Contains(kinds, kind) {
				kinds = append(kinds, kind)
			}
			return true
		})
	}
	slices.Sort(kinds)
	return kinds, problems, nil
}

// TestTheAlertScanSeesEveryCall: the scan takes each literal kind once,
// whatever the receiver, passes test files and other methods over, and
// reports a kind it cannot read.
func TestTheAlertScanSeesEveryCall(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a.go", "package p\n\nfunc f(b, c x) {\n\tb.alert(\"zeta\", 1)\n\tc.alert(`alpha`)\n\tb.alert(\"zeta\")\n\tb.alerts(\"plural\")\n\talert(\"bare\")\n}\n")
	write("a_test.go", "package p\n\nfunc g(b x) { b.alert(\"test_only\") }\n")
	kinds, problems, err := scanAlertKinds(dir)
	if err != nil || len(problems) != 0 || !slices.Equal(kinds, []string{"alpha", "zeta"}) {
		t.Errorf("scan: %q, problems %q, %v; want alpha and zeta alone", kinds, problems, err)
	}
	write("b.go", "package p\n\nconst k = \"kappa\"\n\nfunc h(b x) {\n\tb.alert(k)\n\tb.alert(string(\"s\"))\n\tb.alert()\n}\n")
	if _, problems, err := scanAlertKinds(dir); err != nil || len(problems) != 3 {
		t.Errorf("scan of three unreadable kinds: problems %q, %v; want three", problems, err)
	}
}

// TestAlertKindsAreWorlds (ADR 0024 M3b.12, T15): summarize's alert kinds
// are every kind world raises, and the reserved ones, each once. A kind
// missing from summarize's hand copy would print as "other", as at_floor did
// until M3b.12; two of world's kinds (not_ready and logging_unverified)
// appear in no vector, so the vectors alone cannot hold the list.
func TestAlertKindsAreWorlds(t *testing.T) {
	raised, problems, err := scanAlertKinds(filepath.Join("..", "cli"))
	if err != nil || len(problems) != 0 || len(raised) == 0 {
		t.Fatalf("the scan of world's alerts: %q, problems %q, %v", raised, problems, err)
	}
	want := slices.Clone(raised)
	for _, k := range reservedAlertKinds {
		if !slices.Contains(want, k) {
			want = append(want, k)
		}
	}
	slices.Sort(want)
	got := slices.Clone(alertKinds)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("summarize knows the alerts %q; world raises %q, and %q are reserved", alertKinds, raised, reservedAlertKinds)
	}
}
