package setupblock

// M3a's ten offline block tests (walkm3ablocks_test.go,
// TestWalkM3aBlocksNameNoProductOrInstance to TestWalkM3aLiteralsCoverEveryID),
// ported to the product generator. The probe's own stay as they were walked.

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
)

// R20: no block, and no line of the console guide, says farcast in any case
// outside the storage condition's bucket prefix, nor the instance's name:
// every farcast a text holds is the one in the condition, and with another
// prefix no text holds it at all. The instance's name cannot reach a text
// because no input carries it: the check of Instance's fields below holds
// that half, and a field added to Instance fails it until it is looked at.
// No block uses a here-document tag but the neutral ones, and an inner
// here-document whose body holds its own tag, or the block's, on a line of
// its own is refused.
func TestBlocksNameNoProductOrInstance(t *testing.T) {
	tb := newTestBlocks(t)
	cond := `resource.name.startsWith("projects/_/buckets/` + tb.inst.BucketPrefix + `")`
	texts := map[string]string{}
	for n, g := range tb.guides() {
		texts[n] = g.Block.Text
	}
	for n, b := range tb.blocks {
		texts[n] = b.Text
	}
	for name, text := range texts {
		lower := strings.ToLower(text)
		if got, want := strings.Count(lower, "farcast"), strings.Count(text, cond); got != want {
			t.Errorf("%s says farcast %d times, and %d of them in the storage condition", name, got, want)
		}
	}
	for _, name := range []string{"setup", "setup-new", "part", "google-made-key", "guide", "guide-new"} {
		if !strings.Contains(texts[name], cond) {
			t.Errorf("%s does not carry the storage condition, so the count above proves nothing for it", name)
		}
	}
	// Another prefix: no text says farcast at all.
	other := tb.inst
	other.BucketPrefix = "b7k2q9x4-"
	blocks, guides, err := renderAll(other, tb.dev, tb.other, tb.renewed, tb.reader)
	if err != nil {
		t.Fatal(err)
	}
	for name, g := range guides {
		blocks[name] = g.Block
	}
	for name, b := range blocks {
		if strings.Contains(strings.ToLower(b.Text), "farcast") {
			t.Errorf("%s says farcast with a prefix that does not", name)
		}
	}
	// No field of Instance holds a name, and none but these: R20's instance
	// half.
	var fields []string
	for i, it := 0, reflect.TypeFor[Instance](); i < it.NumField(); i++ {
		fields = append(fields, it.Field(i).Name)
	}
	if want := []string{"Project", "Pool", "ReaderAccount", "WriterAccount", "NodeAccount", "ConditionTitle", "BucketPrefix", "CertificateGrant"}; !slices.Equal(fields, want) {
		t.Errorf("Instance's fields are %v, want %v", fields, want)
	}
	anyTag := regexp.MustCompile(`<<-?\s*'?"?([A-Za-z_]+)`)
	for _, name := range shellBlockNames {
		text := tb.blocks[name].Text
		for _, m := range anyTag.FindAllStringSubmatch(text, -1) {
			if !slices.Contains(hereDocTags, m[1]) {
				t.Errorf("%s uses the here-document tag %q", name, m[1])
			}
		}
		p := parse(t, name, text)
		if p.tag != tagSetup && p.tag != tagStep {
			t.Errorf("%s's tag is %s", name, p.tag)
		}
	}
	for _, body := range []string{tagAnchor, "a\n" + tagAnchor + "\nb", "a\n" + tagAnchor, "a\n" + tagStep + "\n"} {
		s := &script{tag: tagStep}
		s.hereDoc("TRUST", tagAnchor, []byte(body))
		if _, err := s.block(); err == nil {
			t.Errorf("an inner here-document whose body holds a tag on a line was accepted (%d bytes)", len(body))
		}
	}
	s := &script{tag: tagStep}
	s.hereDoc("TRUST", tagAnchor, []byte("a END_OF_ANCHOR b\n END_OF_ANCHOR\nEND_OF_ANCHOR \n"))
	if _, err := s.block(); err != nil {
		t.Errorf("a body holding the tag only inside a line was refused: %v", err)
	}
	s = &script{tag: tagStep}
	s.line("echo x")
	s.line(tagStep)
	if _, err := s.block(); err == nil {
		t.Error("a line that would close the block early was accepted")
	}
}

// createdProviders checks each create-x509 line of p, as setup's are made,
// and returns each provider's line: a trust store here-document of its own
// just before its check, which skips a provider present and not DELETED
// (a DELETED one stops the block); the create as that check's elif; the
// condition naming one role ID, that of the role the provider is the
// device's; and a refusal that stops the block.
func createdProviders(t *testing.T, name string, p parsed, ids map[string]string) map[string]int {
	t.Helper()
	created := map[string]int{}
	used := map[int]bool{}
	for i, l := range p.lines {
		if !strings.Contains(l, " create-x509 ") {
			continue
		}
		words := mustWords(t, l)
		id := wordAfter(words, "create-x509")
		if _, ok := created[id]; ok {
			t.Errorf("%s: a provider is created twice", name)
		}
		created[id] = i
		doc := -1
		for j, d := range p.docs {
			if d.line < i && d.tag == tagAnchor {
				doc = j
			}
		}
		if doc < 0 || used[doc] {
			t.Errorf("%s: a provider has no trust store here-document of its own", name)
			continue
		}
		used[doc] = true
		check := p.docs[doc].line + 1
		if dw := mustWords(t, p.lines[check]); !strings.HasPrefix(p.lines[check], "if gcloud ") ||
			wordAfter(dw, "describe") != id || !strings.Contains(p.lines[check], `--format='value(state)'`) {
			t.Errorf("%s: a provider is not described right after its trust store is written", name)
		}
		between := strings.Join(p.lines[check+1:i], "\n")
		if !strings.Contains(between, `grep -qxF -e DELETED "$OUT"`) || !strings.Contains(between, "exit 1") ||
			!strings.HasSuffix(p.lines[i-1], `: exists'`) {
			t.Errorf("%s: a provider present is not skipped, or a DELETED one does not stop the block", name)
		}
		if !strings.HasPrefix(l, "elif retry gcloud ") {
			t.Errorf("%s: a provider is created other than as the elif of its check", name)
		}
		cond, _ := flag(words, "--attribute-condition")
		got, err := devicekey.RoleIDFromCondition(cond)
		if err != nil || got.Hex() != ids[id] {
			t.Errorf("%s: a provider's condition does not name its role's one ID", name)
		}
		stops := false
		for j := i + 1; j < len(p.lines) && p.lines[j] != "fi"; j++ {
			if strings.TrimSpace(p.lines[j]) == "exit 1" {
				stops = true
			}
		}
		if !stops {
			t.Errorf("%s: a provider's refusal does not stop the block", name)
		}
	}
	return created
}

// roleIDsOf maps each provider of the devices to its role ID's hex.
func roleIDsOf(devs ...Device) map[string]string {
	out := map[string]string{}
	for _, d := range devs {
		for _, a := range d.Roles {
			out[a.Provider] = a.RoleID.Hex()
		}
	}
	return out
}

// Setup opens with sh -s and then set -eu; asks y/N on the terminal before
// any gcloud, but where it makes its project, whose head asks by a rule of
// its own (TestEveryBlockAsksFirst); creates one X509 provider per role from a trust store of its
// own, each condition naming that role's one ID, a refusal stopping it; and
// ends with the setup line, printed only when nothing was refused.
func TestSetupBlockShape(t *testing.T) {
	tb := newTestBlocks(t)
	ids := roleIDsOf(tb.dev, tb.reader)
	for name, roles := range map[string][]Anchor{"setup": tb.dev.Roles, "setup-reader": tb.reader.Roles,
		"setup-new": tb.dev.Roles, "setup-new-reader": tb.reader.Roles} {
		p := parse(t, name, tb.blocks[name].Text)
		if p.tag != tagSetup || p.lines[0] != "set -eu" {
			t.Errorf("%s must open with sh -s <<'END_OF_SETUP' and then set -eu", name)
		}
		ask, first := slices.Index(p.lines, "  read -r ANSWER "+TerminalIn), index(p.lines, 0, "gcloud ")
		if !slices.Contains(newProjectBlockNames, name) && (ask < 0 || first < 0 || ask > first) {
			t.Errorf("%s: the y/N (line %d) must come before the first gcloud (line %d)", name, ask, first)
		}
		created := createdProviders(t, name, p, ids)
		if len(created) != len(roles) {
			t.Errorf("%s creates %d providers, want one per role, %d", name, len(created), len(roles))
		}
		for _, a := range roles {
			if _, ok := created[a.Provider]; !ok {
				t.Errorf("%s does not create the %s's provider", name, a.Role)
			}
		}
		writer := AbsentField
		if len(roles) == 2 {
			writer = roles[1].Provider
		}
		want := `printf '%s %s %s %s %s %s %s %s %s\n' ` + mustQuote(t, SetupLineTag) + ` "$PROJECT" "$NUMBER" "$POOL" ` +
			strings.Join([]string{mustQuote(t, roles[0].Provider), mustQuote(t, writer), mustQuote(t, tb.inst.ReaderAccount),
				mustQuote(t, tb.inst.WriterAccount), mustQuote(t, tb.inst.NodeAccount)}, " ")
		last := p.lines[len(p.lines)-1]
		if last != want {
			t.Errorf("%s's last line is %q, want the setup line", name, last)
		}
		checkCompletes(t, name, p, "Setup", 2)
		checkSlowAfterAccounts(t, name, p, len(roleTable)+len(roles))
		for _, l := range p.lines {
			if strings.Contains(l, "$NUMBER") && l != last && !strings.HasPrefix(l, "PRINCIPAL=") &&
				!strings.HasPrefix(l, "NUMBER=") && !strings.HasPrefix(l, `case "$NUMBER"`) {
				t.Errorf("%s uses the number before its last line: %.80s", name, l)
			}
		}
	}
}

// checkCompletes: a block ends with complete: a check that exits 1 when a
// refusal marked it incomplete, then its done line, then extra more lines.
func checkCompletes(t *testing.T, name string, p parsed, what string, extra int) {
	t.Helper()
	k := len(p.lines) - extra
	want := []string{`if [ "$INCOMPLETE" = yes ]; then`, "", "  exit 1", "fi", "echo '" + what + " complete.'"}
	if k < len(want) {
		t.Fatalf("%s is too short", name)
	}
	tail := p.lines[k-len(want) : k]
	for i, w := range want {
		if w != "" && tail[i] != w {
			t.Errorf("%s: line %d before its end is %q, want %q", name, len(want)-i+extra, tail[i], w)
		}
	}
	if !strings.HasPrefix(tail[1], "  echo '"+what+" not complete") {
		t.Errorf("%s: an incomplete run does not say so: %q", name, tail[1])
	}
	if slices.Index(p.lines, "INCOMPLETE=no") < 0 || !strings.Contains(refusedFunc, "\n  INCOMPLETE=yes\n") {
		t.Errorf("%s: INCOMPLETE does not start no, or a refusal does not set it", name)
	}
}

// checkSlowAfterAccounts: each of the n grants and bindings, which follow
// the accounts' creation, uses retry_slow, which waits 180 s or more in all,
// and a refusal calls refused, which marks the block incomplete.
func checkSlowAfterAccounts(t *testing.T, name string, p parsed, n int) {
	t.Helper()
	created := index(p.lines, 0, "service-accounts create ")
	grants := 0
	for i, l := range p.lines {
		if !strings.Contains(l, "add-iam-policy-binding") {
			continue
		}
		grants++
		if i < created || !strings.HasPrefix(l, "if retry_slow gcloud ") {
			t.Errorf("%s: a grant or binding after the accounts' creation without retry_slow: %.80s", name, l)
		}
		var branch []string
		for j := i + 1; j < len(p.lines) && p.lines[j] != "fi"; j++ {
			branch = append(branch, strings.TrimSpace(p.lines[j]))
		}
		if e := slices.Index(branch, "else"); e < 0 || !slices.ContainsFunc(branch[e:], func(l string) bool { return strings.HasPrefix(l, "refused '") }) {
			t.Errorf("%s: a grant's or binding's refusal does not mark the block incomplete", name)
		}
	}
	if grants != n {
		t.Errorf("%s: %d grants and bindings, want %d", name, grants, n)
	}
	waits, tries := 0, 0
	for _, l := range strings.Split(retryFuncs, "\n") {
		if strings.Contains(l, "retry_slow() {") {
			tries = -1
		}
		if tries == -1 && strings.Contains(l, `if [ "$n" -ge `) {
			if _, err := fmt.Sscanf(strings.TrimSpace(l), `if [ "$n" -ge %d ]; then`, &tries); err != nil {
				t.Fatalf("retry_slow's bound does not read: %v", err)
			}
		}
		if tries > 0 && strings.Contains(l, "sleep $((n * ") {
			if _, err := fmt.Sscanf(strings.TrimSpace(l), "sleep $((n * %d))", &waits); err != nil {
				t.Fatalf("retry_slow's wait does not read: %v", err)
			}
			break
		}
	}
	if total := waits * tries * (tries - 1) / 2; total < 180 {
		t.Errorf("retry_slow waits %d s in all (%d tries, %d·n s), want 180 s or more", total, tries, waits)
	}
}

// Split by POSIX rules, every --attribute-condition and --attribute-mapping
// of every block is exactly devicekey's for its provider; the storage
// condition's file parses as YAML holding exactly its expression and title;
// and quote round-trips what it takes and refuses a byte outside its
// alphabet.
func TestConditionsSurviveTheShell(t *testing.T) {
	tb := newTestBlocks(t)
	ids := roleIDsOf(tb.dev, tb.other, tb.reader)
	seen := map[string]int{}
	conds := 0
	for _, name := range shellBlockNames {
		p := parse(t, name, tb.blocks[name].Text)
		for _, l := range gcloudLines(p) {
			words := mustWords(t, l)
			cond, hasCond := flag(words, "--attribute-condition")
			mapping, hasMap := flag(words, "--attribute-mapping")
			if !hasCond && !hasMap {
				continue
			}
			id := wordAfter(words, "create-x509")
			want, ok := ids[id]
			if !ok {
				t.Errorf("%s: a condition or mapping for a provider no device has", name)
				continue
			}
			rid, err := devicekey.ParseRoleID(want)
			if err != nil {
				t.Fatal(err)
			}
			if cond != devicekey.AttributeCondition(rid) || mapping != devicekey.AttributeMapping {
				t.Errorf("%s: a provider's condition or mapping does not survive the shell:\n got %q / %q", name, cond, mapping)
			}
			seen[id]++
		}
		for _, d := range p.docs {
			if d.tag != tagCondition {
				continue
			}
			conds++
			var doc map[string]any
			if err := yaml.Unmarshal([]byte(d.body), &doc); err != nil {
				t.Errorf("%s: the storage condition does not parse as YAML: %v", name, err)
				continue
			}
			if len(doc) != 2 || doc["expression"] != storageExpression(testPrefix) || doc["title"] != tb.inst.ConditionTitle {
				t.Errorf("%s: the storage condition is not its expression and its title alone: %v", name, sortedKeys(doc))
			}
			next := p.lines[d.line+1]
			if !strings.Contains(next, `--condition-from-file="$COND"`) || !strings.Contains(next, `--role='roles/storage.admin'`) {
				t.Errorf("%s: the storage condition's file is not the storage grant's", name)
			}
		}
	}
	if want := sortedKeys(ids); !slices.Equal(sortedKeys(seen), want) {
		t.Errorf("the blocks give conditions for %d providers, want %d", len(seen), len(want))
	}
	if conds != 6 { // setup, setup-reader, setup-new, setup-new-reader, part, google-made-key
		t.Errorf("%d storage conditions in the blocks, want 6", conds)
	}
	if !strings.Contains(storageExpression(testPrefix), `"projects/_/buckets/farcast-"`) {
		t.Error("the storage expression does not name the prefix")
	}
	for _, s := range []string{"a'b", "''", "x == 'y' && z == 'w'", "google.subject='abc'", "a b"} {
		q := mustQuote(t, s)
		if words, err := splitWords("x " + q + " y"); err != nil || len(words) != 3 || words[1] != s {
			t.Errorf("quote(%q) = %s, which splits to %q", s, q, words)
		}
	}
	for _, bad := range []string{"", "a$b", "a\"b", "a`b", `a\b`, "a\nb", "a;b", "a|b", "a(b", "é", "a\tb", "a,b", "a#b", "a!b"} {
		if _, err := quote(bad); err == nil {
			t.Errorf("quote(%q) was accepted", bad)
		} else if bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("quote's refusal quotes its value: %v", err)
		}
	}
}

// Every gcloud line reads /dev/null and is --quiet, so no prompt reads the
// rest of the here-document; every binding line names its condition:
// --condition=None, the storage condition's file, or --all for a removal
// whose condition the block does not know.
func TestGcloudLinesReadNoStdin(t *testing.T) {
	tb := newTestBlocks(t)
	total := 0
	for _, name := range shellBlockNames {
		lines := gcloudLines(parse(t, name, tb.blocks[name].Text))
		if len(lines) == 0 {
			t.Errorf("%s runs no gcloud", name)
		}
		for _, l := range lines {
			total++
			if !strings.Contains(l, "</dev/null") || !strings.Contains(l, " --quiet ") {
				t.Errorf("%s: a gcloud line without </dev/null or --quiet: %.120s", name, l)
			}
			if strings.Contains(l, "-iam-policy-binding") && !strings.Contains(l, " --condition=None ") &&
				!strings.Contains(l, ` --condition-from-file="$COND" `) && !strings.Contains(l, " --all ") {
				t.Errorf("%s: a binding line naming no condition: %.120s", name, l)
			}
		}
	}
	if total < 200 {
		t.Errorf("%d gcloud lines in all; the blocks were not read", total)
	}
}

// Every block asks y/N for its project on the terminal and stops unless the
// answer is y, and that gate is the line after the read and comes before the
// block's first gcloud or mktemp. A block whose read stayed but whose gate
// went would change IAM without the Owner's yes. The question, the read and
// the gate are the whole of one { …; }, without which a second paste of the
// block goes on with no yes (TestABlockPastedTwiceChangesNothing). A block that makes its
// project reads first, to know what to ask: before its gate it makes its
// temporary files and those reads alone (askProblems), which every other
// block is held to as well.
func TestEveryBlockAsksFirst(t *testing.T) {
	tb := newTestBlocks(t)
	read := "  read -r ANSWER " + TerminalIn
	const gate = `  [ "$ANSWER" = y ] || { echo 'Nothing was changed.' >&2; exit 1; }`
	for _, name := range shellBlockNames {
		p := parse(t, name, tb.blocks[name].Text)
		for _, problem := range askProblems(p, slices.Contains(newProjectBlockNames, name)) {
			t.Errorf("%s: %s", name, problem)
		}
		if slices.Contains(newProjectBlockNames, name) {
			continue
		}
		r, g := slices.Index(p.lines, read), slices.Index(p.lines, gate)
		act := slices.IndexFunc(p.lines, func(l string) bool { return strings.Contains(l, "gcloud ") || strings.Contains(l, "mktemp") })
		switch {
		case r < 2 || g < 0:
			t.Errorf("%s does not ask y/N and stop unless the answer is y", name)
		case g != r+1:
			t.Errorf("%s: the gate is not the line after the read", name)
		case act < 0 || act < g:
			t.Errorf("%s acts before its y/N gate", name)
		case p.lines[r-2] != "{" || g+1 >= len(p.lines) || p.lines[g+1] != "}":
			t.Errorf("%s: the question, its read and its gate are not one { …; }", name)
		case !strings.HasPrefix(p.lines[r-1], "  printf '") || !strings.HasSuffix(p.lines[r-1], `(project %s) [y/N] ' "$PROJECT" `+TerminalOut):
			t.Errorf("%s does not ask its question, naming the project, on the terminal", name)
		}
	}
}

// bindingsOf is every workloadIdentityUser binding a block adds: the
// account's variable and the principal's subject.
func bindingsOf(t *testing.T, name string, p parsed) map[[2]string]int {
	t.Helper()
	got := map[[2]string]int{}
	for _, l := range p.lines {
		if !strings.Contains(l, "service-accounts add-iam-policy-binding") || !strings.Contains(l, bindingRole) {
			continue
		}
		words := mustWords(t, l)
		member, _ := flag(words, "--member")
		subject, ok := strings.CutPrefix(member, "$PRINCIPAL/")
		if !ok {
			t.Errorf("%s: a binding whose member is not a pool subject's principal: %q", name, member)
		}
		got[[2]string{wordAfter(words, "add-iam-policy-binding"), subject}]++
	}
	return got
}

// In every block that binds, each role's principal is bound exactly once,
// on its own role's account and no other, and no other principal is bound;
// the principal the shell builds is devicekey's.
func TestEveryPrincipalIsBoundOnce(t *testing.T) {
	tb := newTestBlocks(t)
	want := func(roles ...Anchor) map[[2]string]int {
		out := map[[2]string]int{}
		for _, a := range roles {
			sa := "$READER_SA"
			if a.Role == devicekey.Writer {
				sa = "$WRITER_SA"
			}
			out[[2]string{sa, a.RoleID.Hex()}] = 1
		}
		return out
	}
	for name, w := range map[string]map[[2]string]int{
		"setup":             want(tb.dev.Roles...),
		"setup-reader":      want(tb.reader.Roles...),
		"setup-new":         want(tb.dev.Roles...),
		"setup-new-reader":  want(tb.reader.Roles...),
		"add-device":        want(tb.other.Roles...),
		"add-device-reader": want(tb.reader.Roles...),
		"add-writer":        want(tb.other.Roles[1]),
	} {
		p := parse(t, name, tb.blocks[name].Text)
		if got := bindingsOf(t, name, p); !reflect.DeepEqual(got, w) {
			t.Errorf("%s binds %v, want %v", name, got, w)
		}
		if !slices.Contains(p.lines, `PRINCIPAL="`+principalPrefix+`"`) {
			t.Errorf("%s does not define PRINCIPAL", name)
		}
	}
	for _, name := range []string{"part", "google-made-key", "renew"} {
		if got := bindingsOf(t, name, parse(t, name, tb.blocks[name].Text)); len(got) != 0 {
			t.Errorf("%s binds a principal", name)
		}
	}
	const number = "123456789012"
	id := tb.dev.Roles[0].RoleID
	p, err := devicekey.Principal(number, tb.inst.Pool, id)
	if err != nil {
		t.Fatal(err)
	}
	built := strings.NewReplacer("$NUMBER", number, "$POOL", tb.inst.Pool).Replace(principalPrefix) + "/" + id.Hex()
	if built != p {
		t.Errorf("the blocks build the principal %q, devicekey %q", built, p)
	}
}

// R13: every trust store in every block parses as the YAML Google reads,
// with trustAnchors alone and exactly one anchor, no intermediateCas, and its
// pemCertificate decoding, byte for byte, to the DER of the anchor of the
// provider the next create-x509 or update-x509 names.
func TestTrustStoresInBlocksParse(t *testing.T) {
	tb := newTestBlocks(t)
	anchors := map[string][]byte{}
	for _, d := range []Device{tb.dev, tb.other, tb.reader} {
		for _, a := range d.Roles {
			anchors[a.Provider] = a.AnchorDER
		}
	}
	renewed := map[string][]byte{}
	for _, a := range tb.renewed.Roles {
		renewed[a.Provider] = a.AnchorDER
	}
	stores := map[string]int{}
	for _, name := range shellBlockNames {
		p := parse(t, name, tb.blocks[name].Text)
		for _, d := range p.docs {
			if d.tag != tagAnchor {
				continue
			}
			stores[name]++
			var id string
			for _, l := range p.lines[d.line+1:] {
				if strings.Contains(l, "--trust-store-config-path") {
					words := mustWords(t, l)
					if id = wordAfter(words, "create-x509"); id == "" {
						id = wordAfter(words, "update-x509")
					}
					break
				}
			}
			want := anchors[id]
			if name == "renew" {
				want = renewed[id]
			}
			if len(want) == 0 {
				t.Errorf("%s: a trust store for no known provider", name)
				continue
			}
			checkTrustStore(t, name, d.body, want)
		}
	}
	if w := map[string]int{"setup": 2, "setup-reader": 1, "setup-new": 2, "setup-new-reader": 1, "add-device": 2, "add-device-reader": 1, "add-writer": 1, "renew": 2}; !reflect.DeepEqual(stores, w) {
		t.Errorf("trust stores by block: %v, want %v", stores, w)
	}
}

// checkTrustStore is R13's check of one trust store.
func checkTrustStore(t *testing.T, name, body string, want []byte) {
	t.Helper()
	var doc map[string]map[string]any
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		t.Errorf("%s: a trust store does not parse as YAML: %v", name, err)
		return
	}
	ts := doc["trustStore"]
	if _, ok := ts["intermediateCas"]; ok || len(ts) != 1 || len(doc) != 1 {
		t.Errorf("%s: the trust store holds %d keys (intermediateCas: %v), want trustAnchors alone", name, len(ts), ok)
	}
	list, _ := ts["trustAnchors"].([]any)
	if len(list) != 1 {
		t.Errorf("%s: %d trust anchors, want exactly one", name, len(list))
		return
	}
	m, _ := list[0].(map[string]any)
	pemText, _ := m["pemCertificate"].(string)
	blk, rest := pem.Decode([]byte(pemText))
	switch {
	case blk == nil || blk.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 || len(m) != 1:
		t.Errorf("%s: the trust anchor is not one PEM certificate", name)
	case !bytes.Equal(blk.Bytes, want):
		t.Errorf("%s: the trust anchor is not its anchor's DER", name)
	}
}

// In every teardown, each delete and removal is guarded: by a describe, a
// policy read and check, the pool's presence, or a listing of what is there;
// and the full teardowns remove every binding, then the grants, before any
// account is deleted, the providers before the pool, the pool before the
// accounts, and the node account last. Every read whose failure may mean
// absent writes its error to $ERR and gives three answers: found, absent
// only when the error is gcloud's NOT_FOUND line, or for an account when
// account_absent says so, and otherwise not read, which marks the block
// incomplete. The full teardowns delete the accounts only when nothing above
// was incomplete, and otherwise say they kept them.
func TestTeardownSkipsAbsent(t *testing.T) {
	tb := newTestBlocks(t)
	guards := []string{" describe ", "get-iam-policy", "held ", `"$POOL_PRESENT" = yes`, `[ -s "$LIST" ]`, `read -r P`, `"$LISTED" = yes`}
	isGuard := func(l string) bool {
		for _, g := range guards {
			if strings.Contains(l, g) {
				return true
			}
		}
		return false
	}
	for _, name := range []string{"device-rm", "abandon", "abandon-no-pool", "abandon-device-add", "release", "release-no-pool"} {
		p := parse(t, name, tb.blocks[name].Text)
		at := map[string][]int{}
		for i, l := range p.lines {
			if !strings.Contains(l, "gcloud ") {
				continue
			}
			var kind string
			switch {
			case strings.Contains(l, "service-accounts remove-iam-policy-binding") && strings.Contains(l, `--member="$M"`):
				kind = "unbind"
			case strings.Contains(l, "remove-iam-policy-binding"):
				kind = "grant"
			case strings.Contains(l, "providers delete"):
				kind = "provider"
			case strings.Contains(l, "workload-identity-pools delete"):
				kind = "pool"
			case strings.Contains(l, "service-accounts delete"):
				kind = "sa"
			case strings.Contains(l, " create") || strings.Contains(l, "add-iam-policy-binding") || strings.Contains(l, " enable "):
				t.Errorf("%s creates or grants: %.100s", name, l)
				continue
			default:
				continue
			}
			at[kind] = append(at[kind], i)
			if !slices.ContainsFunc(enclosing(p.lines, i), isGuard) {
				t.Errorf("%s: an unguarded %s: %.100s", name, kind, l)
			}
		}
		last := func(k string) int { return slices.Max(append([]int{-1}, at[k]...)) }
		first := func(k string) int { return slices.Min(append([]int{len(p.lines)}, at[k]...)) }
		if last("unbind") > first("grant") || last("grant") > first("sa") || last("unbind") > first("provider") ||
			last("provider") > first("pool") || last("pool") > first("sa") {
			t.Errorf("%s: the order is not bindings, grants, providers, the pool, then the accounts", name)
		}
		if n := len(at["sa"]); n > 0 && !strings.Contains(p.lines[at["sa"][n-1]], `"$NODE_SA"`) {
			t.Errorf("%s: the node account is not deleted last", name)
		}
		full := !strings.HasPrefix(name, "device-rm") && !strings.HasPrefix(name, "abandon-device-add")
		if full != (len(at["sa"]) == 3) {
			t.Errorf("%s deletes %d accounts", name, len(at["sa"]))
		}
		for _, i := range at["sa"] {
			if encl := enclosing(p.lines, i); len(encl) == 0 || encl[len(encl)-1] != `if [ "$INCOMPLETE" = no ]; then` {
				t.Errorf("%s deletes an account other than when nothing above was incomplete", name)
			}
		}
		if kept := slices.Index(p.lines, "  echo '"+accountsKept+"'"); full && (kept < 1 || p.lines[kept-1] != "else" || kept < slices.Max(append([]int{-1}, at["sa"]...))) {
			t.Errorf("%s does not say it kept the accounts when it does not delete them", name)
		}
		checkThreeAnswers(t, name, p)
	}
}

// checkThreeAnswers: in a teardown, every gcloud read that writes its error
// to $ERR is an if whose next branch at its indentation is the test for
// absent, and whose last is an else that marks the block incomplete: for a
// pool or a provider, gcloud's NOT_FOUND line; for an account,
// account_absent of the account the read names (accountAbsentFunc). Every
// describe of an account, a pool or a provider, and the node account's
// policy read, is one of them.
func checkThreeAnswers(t *testing.T, name string, p parsed) {
	t.Helper()
	indent := func(l string) string { return l[:len(l)-len(strings.TrimLeft(l, " "))] }
	reads := 0
	for i, l := range p.lines {
		tl := strings.TrimSpace(l)
		mustERR := strings.Contains(l, "gcloud ") && (strings.Contains(l, " describe ") && !strings.Contains(l, "projects describe") ||
			strings.Contains(l, `get-iam-policy "$NODE_SA"`) && strings.Contains(l, `>"$LIST"`))
		hasERR := strings.Contains(l, `2>"$ERR"`)
		switch {
		case mustERR && !hasERR:
			t.Errorf("%s: a read that may mean absent does not give its error to $ERR: %.100s", name, l)
			continue
		case !hasERR:
			continue
		case !strings.HasPrefix(tl, "if gcloud "):
			t.Errorf("%s: a line other than a read's if gives its error to $ERR: %.100s", name, l)
			continue
		}
		reads++
		var branches []int
		for j := i + 1; j < len(p.lines); j++ {
			lj := p.lines[j]
			if indent(lj) != indent(l) {
				continue
			}
			tj := strings.TrimSpace(lj)
			if strings.HasPrefix(tj, "elif ") || tj == "else" || tj == "fi" {
				branches = append(branches, j)
				if tj == "fi" {
					break
				}
			}
		}
		absent := `elif grep -qE -e '^ERROR: \(gcloud\.[a-z0-9.-]+\) NOT_FOUND: ' "$ERR"; then`
		if strings.HasPrefix(tl, "if gcloud iam service-accounts ") {
			words := mustWords(t, tl)
			v := wordAfter(words, "describe") + wordAfter(words, "get-iam-policy")
			absent = `elif account_absent "` + v + `"; then`
			if !slices.Contains([]string{"$READER_SA", "$WRITER_SA", "$NODE_SA"}, v) {
				t.Errorf("%s: an account read names no account of the instance's: %.100s", name, l)
			}
		}
		if len(branches) != 3 || strings.TrimSpace(p.lines[branches[0]]) != absent ||
			strings.TrimSpace(p.lines[branches[1]]) != "else" {
			t.Errorf("%s: a read does not give the three answers, absent only on NOT_FOUND or account_absent: %.100s", name, l)
			continue
		}
		var unread []string
		for _, b := range p.lines[branches[1]+1 : branches[2]] {
			unread = append(unread, strings.TrimSpace(b))
		}
		if !slices.Contains(unread, "INCOMPLETE=yes") || !slices.ContainsFunc(unread, func(b string) bool {
			return b == "POOL_PRESENT=unread" || strings.HasPrefix(b, "echo '") && strings.Contains(b, ": not read")
		}) {
			t.Errorf("%s: a read that is not read does not keep its object, say so and mark the block incomplete: %.100s", name, l)
		}
	}
	if reads == 0 {
		t.Errorf("%s makes no read", name)
	}
}

// reproAnchor and reproState are the blocks' inputs as a file: what a record
// and a device's store hold.
type reproAnchor struct {
	Role     int
	Provider string
	RoleID   string
	DER      []byte
}

type reproState struct {
	Instance                    Instance
	Dev, Other, Renewed, Reader []reproAnchor
}

func toRepro(d Device) []reproAnchor {
	var out []reproAnchor
	for _, a := range d.Roles {
		out = append(out, reproAnchor{Role: int(a.Role), Provider: a.Provider, RoleID: a.RoleID.Hex(), DER: a.AnchorDER})
	}
	return out
}

func fromRepro(rs []reproAnchor) (Device, error) {
	var d Device
	for _, r := range rs {
		id, err := devicekey.ParseRoleID(r.RoleID)
		if err != nil {
			return Device{}, err
		}
		d.Roles = append(d.Roles, Anchor{Role: devicekey.Role(r.Role), Provider: r.Provider, RoleID: id, AnchorDER: r.DER})
	}
	return d, nil
}

// digestsFrom renders every block and guide from the state at path, and
// gives their digests by name.
func digestsFrom(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var st reproState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	var devs [4]Device
	for i, rs := range [][]reproAnchor{st.Dev, st.Other, st.Renewed, st.Reader} {
		if devs[i], err = fromRepro(rs); err != nil {
			return nil, err
		}
	}
	blocks, guides, err := renderAll(st.Instance, devs[0], devs[1], devs[2], devs[3])
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for n, g := range guides {
		out[n] = g.Block.SHA256
	}
	for n, b := range blocks {
		out[n] = b.SHA256
	}
	return out, nil
}

// The environment that makes TestBlocksAreReproducibleFromState its own
// child: the state to render, and where to write the digests.
const (
	reproStateEnv   = "SETUPBLOCK_TEST_REPRO_STATE"
	reproDigestsEnv = "SETUPBLOCK_TEST_REPRO_DIGESTS"
)

// The same state, saved to a file and rendered again in this process and in
// another (the test binary run again), gives byte-identical blocks: the same
// full digests, each 64 hex characters.
func TestBlocksAreReproducibleFromState(t *testing.T) {
	if path := os.Getenv(reproStateEnv); path != "" {
		d, err := digestsFrom(path)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(os.Getenv(reproDigestsEnv), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	tb := newTestBlocks(t)
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	raw, err := json.Marshal(reproState{Instance: tb.inst, Dev: toRepro(tb.dev), Other: toRepro(tb.other), Renewed: toRepro(tb.renewed), Reader: toRepro(tb.reader)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	here := map[string]string{}
	for n, g := range tb.guides() {
		here[n] = g.Block.SHA256
	}
	for n, b := range tb.blocks {
		here[n] = b.SHA256
	}
	again, err := digestsFrom(state)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "digests.json")
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestBlocksAreReproducibleFromState$", "-test.count=1")
	cmd.Env = append(os.Environ(), reproStateEnv+"="+state, reproDigestsEnv+"="+out)
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the child process: %v\n%s", err, msg)
	}
	raw, err = os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var child map[string]string
	if err := json.Unmarshal(raw, &child); err != nil {
		t.Fatal(err)
	}
	hexDigest := regexp.MustCompile(`^[0-9a-f]{64}$`)
	if len(here) != len(shellBlockNames)+2 {
		t.Fatalf("%d digests, want every block and both guides", len(here))
	}
	for name, d := range here {
		if !hexDigest.MatchString(d) {
			t.Errorf("%s's digest is not 64 lowercase hex", name)
		}
		if again[name] != d || child[name] != d {
			t.Errorf("%s differs between generations from one state (this process %v, another %v)", name, again[name] == d, child[name] == d)
		}
	}
}

// Every value a block or a guide names that is an ID comes from its
// inputs: once the inputs' values are taken out, no line outside a trust
// store holds a 32-hex role ID or a run of 29 or more of a-z and 0-9; and
// every input value is in Setup's block, and in SetupNewProject's.
func TestBlocksNameOnlyTheirInputs(t *testing.T) {
	tb := newTestBlocks(t)
	var values []string
	add := func(vs ...string) { values = append(values, vs...) }
	add(tb.inst.Project, tb.inst.Pool, tb.inst.ReaderAccount, tb.inst.WriterAccount, tb.inst.NodeAccount, tb.inst.ConditionTitle)
	for _, d := range []Device{tb.dev, tb.other, tb.reader} {
		for _, a := range d.Roles {
			add(a.Provider, a.RoleID.Hex())
		}
	}
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	long := regexp.MustCompile(`[a-z0-9]{29,}`)
	scrub := func(s string) string {
		for _, v := range values {
			s = strings.ReplaceAll(s, v, "$V")
		}
		return s
	}
	for _, name := range shellBlockNames {
		for _, l := range parse(t, name, tb.blocks[name].Text).lines {
			if m := long.FindString(scrub(l)); m != "" {
				t.Errorf("%s names an ID that is not an input's: a run of %d", name, len(m))
			}
		}
	}
	for name, g := range tb.guides() {
		for _, st := range g.Steps {
			for _, v := range st.Values {
				if v.Label == "Trust anchor" {
					continue
				}
				if m := long.FindString(scrub(v.Value)); m != "" {
					t.Errorf("%s's %s names an ID that is not an input's", name, v.Label)
				}
			}
		}
	}
	for _, name := range []string{"setup", "setup-new"} {
		setup := tb.blocks[name].Text
		for _, v := range []string{tb.inst.Project, tb.inst.Pool, tb.inst.ReaderAccount, tb.inst.WriterAccount, tb.inst.NodeAccount,
			tb.inst.ConditionTitle, tb.dev.Roles[0].Provider, tb.dev.Roles[1].Provider, tb.dev.Roles[0].RoleID.Hex(), tb.dev.Roles[1].RoleID.Hex()} {
			if !strings.Contains(setup, v) {
				t.Errorf("%s does not name an input of %d characters", name, len(v))
			}
		}
	}
}
