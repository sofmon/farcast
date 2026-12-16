package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// ADR 0024 M3b.11, builder D (T17): every Usage says who reads before
// consent and who reads after it, and nothing farcast ships still describes
// a read as the installer's or names M3b.11 as a step to come. No failure
// message here quotes a path beyond the repository's own relative ones.

// m3b11dRetired are wordings of a read with the installer's credential that
// M3b.10's texts used and M3b.11 retired: a read clause naming the
// installer's key some other way than "with the installer's key", and the
// stored credential's refusal of a policy read (msgPushGrantUnknown,
// msgBucketGrantUnreadable).
var m3b11dRetired = []string{
	"use the installer's key",
	"stored credential may not read",
}

// m3b11dReadVerb is a verb of reading, in a clause that names the
// installer's key.
var m3b11dReadVerb = regexp.MustCompile(`\b(read|reads|reading|list|lists|listed|listing|looks? up|looked up|counts?|counted)\b`)

// m3b11dClause splits a text, its whitespace collapsed, into its sentences
// and the clauses a semicolon divides.
var m3b11dClause = regexp.MustCompile(`[.;]\s`)

// m3b11dSays lists what text says that M3b.11 retired: "until M3b.11" or
// "from M3b.11", a clause that reads "with the installer's key", or a
// retired wording (m3b11dRetired). Whitespace, a raw string's hard wrapping
// among it, is collapsed first.
func m3b11dSays(text string) []string {
	flat := m3b10eFlat(text)
	var said []string
	for _, step := range []string{"until M3b.11", "from M3b.11"} {
		if strings.Contains(flat, step) {
			said = append(said, step)
		}
	}
	for _, clause := range m3b11dClause.Split(flat, -1) {
		if strings.Contains(clause, "with the installer's key") && m3b11dReadVerb.MatchString(clause) {
			said = append(said, "a read with the installer's key")
		}
	}
	for _, w := range m3b11dRetired {
		if strings.Contains(flat, w) {
			said = append(said, w)
		}
	}
	return said
}

// m3b11dLiterals is every string a file's code holds: each string literal,
// and each sum of string literals alone, folded, so a text split across a
// "+" is seen whole. Comments hold no literal.
func m3b11dLiterals(file *ast.File) []string {
	var out []string
	var fold func(x ast.Expr) (string, bool)
	fold = func(x ast.Expr) (string, bool) {
		switch e := x.(type) {
		case *ast.BasicLit:
			if e.Kind != token.STRING {
				return "", false
			}
			s, err := strconv.Unquote(e.Value)
			return s, err == nil
		case *ast.ParenExpr:
			return fold(e.X)
		case *ast.BinaryExpr:
			if e.Op != token.ADD {
				return "", false
			}
			l, ok := fold(e.X)
			if !ok {
				return "", false
			}
			r, ok := fold(e.Y)
			return l + r, ok
		}
		return "", false
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit, *ast.BinaryExpr:
			if s, ok := fold(n.(ast.Expr)); ok {
				out = append(out, s)
			}
		}
		return true
	})
	return out
}

// m3b11dShippedDirs are the trees whose shipped strings the scan holds: the
// CLI's, planck's and datasphere's, the three M3b.11 changed.
var m3b11dShippedDirs = []string{"farsight/", "planck/", "datasphere/"}

// m3b11dShippedFiles lists the module's shipped Go files under
// m3b11dShippedDirs, as slash paths from root, by planckScanFiles' rules: no
// test file, nothing under vendor/ or sdk/, a testdata/ or a directory whose
// own name starts with '.', and nothing in a directory holding a go.mod of
// its own.
func m3b11dShippedFiles(root string) ([]string, error) {
	var files []string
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
			if _, err := os.Lstat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, "_test.go") &&
			slices.ContainsFunc(m3b11dShippedDirs, func(dir string) bool { return strings.HasPrefix(rel, dir) }) {
			files = append(files, rel)
		}
		return nil
	})
	return files, err
}

// TestM3b11UsageSaysWhoReads (T17): the Usage of every command M3b.11
// changed says, word for word once its hard wrapping is collapsed, who makes
// its reads before consent, the instance's reader once 'farcast reader
// grant' has verified it and granted it the resource, and who after it, the
// writer: connect's, redeploy's and kernel deploy's registry lookups,
// build's and run's push-grant policy and the recorded project number,
// storage deploy's registry and bucket and its leaving the reader's grant
// to reader grant, reader grant's own grants and probes, the four pure
// reads, the three deletes, release's gate, and the storage and reader
// groups' help. No Usage, and no string any shipped file under farsight/,
// planck/ or datasphere/ holds (every msg* among them), says "until M3b.11"
// or "from M3b.11", reads "with the installer's key", or keeps a retired
// wording (m3b11dSays). The scan must parse at least 150 files and see
// storageReadUsage's reader clause, or it is not seeing the literals.
func TestM3b11UsageSaysWhoReads(t *testing.T) {
	const (
		pureRead   = "It reads the bucket as the instance's reader, once 'farcast reader grant' has verified it and granted it the bucket"
		pureWriter = "Where no reader may read the bucket it is refused, naming what remains; with --yes it reads as the instance's writer instead"
	)
	usages := map[string]string{}
	for _, c := range defaultRegistry().Commands() {
		m3b10eUsages(c, c.Name(), usages)
	}
	if len(usages) < 40 {
		t.Fatalf("the walk found %d Usages; it is not walking the command tree", len(usages))
	}
	for _, row := range []struct {
		path string
		says []string // each a reader or a writer clause, flat
	}{
		{"connect", []string{
			"their plan reads the registry the record names as the instance's reader, once 'farcast reader grant' has verified it and " +
				"granted it the registry, and otherwise looks nothing up there",
			"which the writer looks up only after the yes, stopping before anything is pushed if a kept build is gone; --yes reads it as the writer.",
		}},
		{"redeploy", []string{
			"reading the instance's recorded registry as the instance's reader, once 'farcast reader grant' has verified it and granted " +
				"it the registry; where no reader may, it looks nothing up there",
			"which the writer looks up only after the yes, stopping before anything is pushed if a kept build is gone. --yes reads it as the writer.",
		}},
		{"kernel deploy", []string{
			"It reads the instance's recorded registry as the instance's reader, once 'farcast reader grant' has verified it and granted " +
				"it the registry; where no reader may, the plan looks nothing up there",
			"--yes, and the yes on an instance with no reader route, read it as the writer.",
		}},
		{"build", []string{
			"Every build reads the grant's state from the repository's own IAM policy, as the instance's reader where 'farcast reader " +
				"grant' has granted it the registry",
			"(as the writer under --yes and after the yes on an instance with no reader route, and not at all otherwise, the state then unknown)",
			"The project number is the record's",
		}},
		{"run", []string{
			"The deploy plan also reads the repository's IAM policy, in every mode, as the instance's reader where 'farcast reader grant' " +
				"has granted it the registry",
			"as the writer under --yes and after the first yes on an instance with no reader route, and not at all otherwise, the push " +
				"grant's state then unknown; the project number is the record's",
		}},
		{"storage deploy", []string{
			"It reads the registry and the bucket as the instance's reader, once 'farcast reader grant' has verified it and granted it " +
				"them; where no reader may read one, the plan reads nothing there",
			"--yes, and the yes on an instance with no reader route, read them as the writer.",
			"The deploy grants the reader nothing: once it has created the bucket, 'farcast reader grant' grants the reader that bucket.",
		}},
		{"reader grant", []string{
			"Once the reader is verified and recorded, it grants the reader its reads at Google, as the instance's writer: " +
				"roles/artifactregistry.reader on the instance's image registry, and roles/storage.objectViewer and " +
				"roles/storage.legacyBucketReader on its storage bucket",
			"Then, as the reader, it reads each, retrying for up to 8 more minutes while IAM propagates, and records each only once the " +
				"reader has read it",
		}},
		{"storage ls", []string{pureRead, pureWriter}},
		{"storage usage", []string{pureRead, pureWriter}},
		{"secret ls", []string{pureRead, pureWriter}},
		{"storage cp", []string{
			"A download needs no consent: it reads the bucket as the instance's reader, once 'farcast reader grant' has verified it and " +
				"granted it the bucket",
			"Where no reader may read the bucket a download is refused, naming what remains; with --yes it reads as the instance's writer instead",
			"An upload writes to Google as the instance's writer, and only after its consent",
		}},
		{"storage rm", []string{
			"Otherwise, before it asks it reads the bucket as the instance's reader, where 'farcast reader grant' has verified it and " +
				"granted it the bucket; where no reader may, the bucket is read as the writer only after a first question",
			"With --yes it reads and deletes as the instance's writer, in one session.",
		}},
		{"secret rm", []string{
			"Otherwise, before it asks it reads whether the secret exists as the instance's reader, where 'farcast reader grant' has " +
				"verified it and granted it the bucket; where no reader may, the name is typed first",
			"With --yes it checks that the secret exists and deletes it as the instance's writer, in one session.",
		}},
		{"storage key rekey", []string{
			"Otherwise the listing is read first as the instance's reader, where 'farcast reader grant' has verified it and granted it the bucket",
			"With --yes it lists and rewrites as the instance's writer, in one session.",
			"--dry-run reads as the instance's reader alone and never opens the writer",
		}},
		{"release", []string{
			"Otherwise it is read before the question as the instance's reader, where 'farcast reader grant' has verified it and granted it the bucket",
			"With --yes, a recorded bucket's object count is read as the instance's writer before anything is deleted.",
			"where no reader may, or the reader's count fails, it is read after the retyped name, as the writer, before anything is deleted",
		}},
		{"storage", []string{
			"ls, usage, cp's downloads and rm's listing read the bucket as the instance's reader, once 'farcast reader grant' has " +
				"verified it and granted it the bucket",
			"and with --yes read as the instance's writer instead, and rm reads as the writer only after its consent",
		}},
		{"reader", []string{
			"The 'storage' and 'secret' reads, and the plans' Google reads, run as the reader once 'farcast reader grant' has verified it " +
				"and granted it the instance's registry and bucket; before that a read command refuses, or reads as the writer under --yes.",
			"and grants it read access to the instance's image registry and storage bucket at Google",
		}},
	} {
		t.Run(row.path, func(t *testing.T) {
			usage, ok := usages[row.path]
			if !ok {
				t.Fatalf("the CLI has no command %q", row.path)
			}
			flat := m3b10eFlat(usage)
			for _, says := range row.says {
				if !strings.Contains(flat, says) {
					t.Errorf("%s's Usage does not say, its wrapping collapsed:\n%s", row.path, says)
				}
			}
		})
	}
	for path, usage := range usages {
		for _, said := range m3b11dSays(usage) {
			t.Errorf("%s's Usage says %q", path, said)
		}
	}

	root := ambientScanRoot(t)
	files, err := m3b11dShippedFiles(root)
	if err != nil {
		t.Fatal("the walk of the module failed (its error, which names a path, is not quoted)")
	}
	if len(files) < 150 {
		t.Fatalf("the scan found %d shipped files under %q, want at least 150: it is not walking the tree", len(files), m3b11dShippedDirs)
	}
	sawRead := false
	fset := token.NewFileSet()
	for _, rel := range files {
		file, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s does not parse (its error, which names its absolute path, is not quoted)", rel)
		}
		for _, s := range m3b11dLiterals(file) {
			if rel == "farsight/cli/internal/cli/storage.go" && strings.Contains(m3b10eFlat(s), pureRead) {
				sawRead = true
			}
			for _, said := range m3b11dSays(s) {
				t.Errorf("%s holds a string that says %q: %q", rel, said, m3b10eFlat(s))
			}
		}
	}
	if !sawRead {
		t.Errorf("the scan did not see storageReadUsage's reader clause in storage.go: it is not seeing the literals")
	}
}

// The scan's self-test: m3b11dSays finds each retired thing, through a raw
// string's hard wrapping, and nothing in the texts that stay: a refusal of
// the writer's Google calls, which names the installer's key in a clause
// that reads nothing, and a writer clause that reads as the writer; and
// m3b11dLiterals folds a sum of literals, sees through parentheses, and
// holds no comment, no identifier and no sum with a name in it.
func TestM3b11UsageScanSeesEveryForm(t *testing.T) {
	for name, c := range map[string]struct {
		text string
		want []string
	}{
		"until M3b.11 across a wrap": {"It is refused until\nM3b.11, from which it reads", []string{"until M3b.11"}},
		"from M3b.11":                {"made as the reader from M3b.11; the installer's key was not read", []string{"from M3b.11"}},
		"a read with the installer's key": {"Before it asks it reads the bucket with the installer's key\nin credentials.yaml.",
			[]string{"a read with the installer's key"}},
		"a listing with the installer's key": {"The listing is read first, with the installer's key in credentials.yaml.",
			[]string{"a read with the installer's key"}},
		"a retired read clause":     {"The 'storage' and 'secret' reads use the installer's key, on the Google-made-key route only.", []string{"use the installer's key"}},
		"the stored credential":     {"The stored credential may not read the repository's IAM policy.", []string{"stored credential may not read"}},
		"a refusal of Google calls": {msgGoogleNoWriter, nil},
		"a writer clause":           {"Where no reader may read the bucket it is refused; with --yes it reads as the instance's writer instead: the installer's key in credentials.yaml.", nil},
		"a later step":              {"not made before M3b.17; the installer's key was not read", nil},
	} {
		if got := m3b11dSays(c.text); !slices.Equal(got, c.want) {
			t.Errorf("%s: m3b11dSays = %q; want %q", name, got, c.want)
		}
	}

	const src = `package x

// until M3b.11, from M3b.11: a comment holds no literal.
const a = "until " + "M3b.11"
var b = ("from " + ("M3b" + ".11"))
var c = ` + "`raw`" + `
var d = "x" + name
func f() { _ = 7; _ = 'r' }
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "planted.go", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	got := m3b11dLiterals(file)
	for _, want := range []string{"until M3b.11", "from M3b.11", "raw", "x"} {
		if !slices.Contains(got, want) {
			t.Errorf("m3b11dLiterals = %q; want it to hold %q", got, want)
		}
	}
	for _, s := range got {
		if strings.Contains(s, "comment") || strings.Contains(s, "name") || s == "x"+"name" {
			t.Errorf("m3b11dLiterals holds %q, which no literal of the file is", s)
		}
	}
}
