package setupblock

// The static tests of the block that makes its project (SetupNewProject): its
// head asks once before it changes anything, makes the calls written down for
// it and no other, and leaves the rest of Setup, and every other block, as
// they are. The rules every block is held to are in the shared tests, which
// render it as "setup-new" and "setup-new-reader". Nothing here runs a block.

import (
	"crypto/rand"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
)

// ---- What a block does before its question ----

// act is one gcloud call as a block reaches it: its verb, the line that makes
// it, whether every way there passed a gate, and the fewest and the most
// questions asked on the way.
type act struct {
	verb     string
	line     string
	gated    bool
	min, max int
}

// changes reports whether the call may change something: every verb does but
// a describe, a list and a policy's read.
func (a act) changes() bool {
	last := a.verb[strings.LastIndexByte(a.verb, ' ')+1:]
	return !slices.Contains([]string{"describe", "list", "get-iam-policy"}, last)
}

// The two gates a block may have: y alone, and, where a number is asked for,
// the account that number picks, which no other answer does.
var (
	yesGate  = regexp.MustCompile(`^\[ "\$ANSWER" = y \] \|\| \{ echo '[^']*' >&2; exit 1; \}$`)
	pickGate = regexp.MustCompile(`^\[ -n "\$BILLING" \] \|\| \{ echo '[^']*' >&2; exit 1; \}$`)
)

// pickLine takes the answer for one of the numbers shown, or for none.
const pickLine = `BILLING="$(ANSWER="$ANSWER" awk -F '\t' '(NR "") == ENVIRON["ANSWER"] { print $1 }' "$BILL")"`

var (
	gcloudVerb   = regexp.MustCompile(`(?:^|[^a-z])gcloud((?: [a-z][a-z0-9-]*)+)`)
	singleQuoted = regexp.MustCompile(`'[^']*'`)
	funcOpen     = regexp.MustCompile(`^([a-z_]+)\(\) \{`)
	shellName    = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
)

// way is what is certain on every way to a line: whether a gate was passed,
// and the fewest and the most questions asked.
type way struct {
	gated    bool
	min, max int
}

// walker follows a block's lines through its ifs, as the shell may take them.
type walker struct {
	lines    []string
	at       int
	calls    map[string][]string // each function's gcloud verbs, by its name
	acts     []act
	problems []string
}

// problem records what the walk found wrong.
func (w *walker) problem(format string, a ...any) {
	w.problems = append(w.problems, fmt.Sprintf(format, a...))
}

// verbsOf are the gcloud verbs a line calls, itself or through a function
// defined before it. Text inside single quotes calls nothing.
func (w *walker) verbsOf(line string) []string {
	bare := singleQuoted.ReplaceAllString(line, "''")
	var out []string
	for _, m := range gcloudVerb.FindAllStringSubmatch(bare, -1) {
		out = append(out, strings.TrimSpace(m[1]))
	}
	for _, n := range shellName.FindAllString(bare, -1) {
		out = append(out, w.calls[n]...)
	}
	return out
}

// run records the calls a line makes on way s.
func (w *walker) run(line string, s way) {
	for _, v := range w.verbsOf(line) {
		w.acts = append(w.acts, act{verb: v, line: line, gated: s.gated, min: s.min, max: s.max})
	}
}

// join is what is certain after either of two ways.
func join(a, b way) way {
	return way{gated: a.gated && b.gated, min: min(a.min, b.min), max: max(a.max, b.max)}
}

// seq follows lines from w.at until one that closes the block it is in, which
// it leaves for its caller, and gives the way there, or false when no way
// leaves it.
func (w *walker) seq(s way) (way, bool) {
	open := true
	for ; w.at < len(w.lines); w.at++ {
		l := strings.TrimSpace(w.lines[w.at])
		prev := ""
		if w.at > 0 {
			prev = strings.TrimSpace(w.lines[w.at-1])
		}
		fn := funcOpen.FindStringSubmatch(w.lines[w.at])
		switch {
		case l == "else" || l == "fi" || strings.HasPrefix(l, "elif ") || strings.HasPrefix(l, "done"):
			return s, open
		case fn != nil:
			var verbs []string
			for end := w.at; ; w.at++ {
				verbs = append(verbs, w.verbsOf(w.lines[w.at])...)
				if w.at == end && strings.HasSuffix(l, "}") || w.lines[w.at] == "}" {
					break
				}
			}
			w.calls[fn[1]] = verbs
		case strings.HasPrefix(l, "if ") && strings.HasSuffix(l, "; then"):
			var left bool
			if s, left = w.branches(s); !left {
				open = false
			}
		case strings.HasPrefix(l, "while ") && strings.HasSuffix(l, "; do"):
			w.run(l, s)
			w.at++
			if in, ok := w.seq(s); ok {
				s = join(s, in)
			}
		case l == "exit 1":
			open = false
		case strings.Contains(l, TerminalOut):
			s.min, s.max = s.min+1, s.max+1
		case yesGate.MatchString(l):
			if prev != "read -r ANSWER "+TerminalIn {
				w.problem("a y/N gate is not the line after its read: %.80s", prev)
			}
			s.gated = true
		case pickGate.MatchString(l):
			if prev != pickLine || s.min == 0 {
				w.problem("the gate of a number is not the line after the one that takes it, or a way there asked nothing: %.80s", prev)
			}
			s.gated = true
		case strings.HasPrefix(l, "ANSWER="):
			if !s.gated {
				w.problem("the block answers its own question: %.80s", l)
			}
		case strings.HasPrefix(l, "BILLING=") && l != "BILLING=''" && l != pickLine:
			w.problem("the billing account is taken other than from the answer: %.80s", l)
		default:
			w.run(l, s)
		}
	}
	return s, open
}

// branches follows an if from its line to its fi, and gives the way after it,
// or false when no branch leaves it.
func (w *walker) branches(s way) (way, bool) {
	var out []way
	hasElse := false
	for {
		w.run(strings.TrimSpace(w.lines[w.at]), s)
		w.at++
		if after, ok := w.seq(s); ok {
			out = append(out, after)
		}
		if w.at >= len(w.lines) {
			w.problem("an if has no fi")
			return s, false
		}
		l := strings.TrimSpace(w.lines[w.at])
		if l == "fi" {
			break
		}
		hasElse = hasElse || l == "else"
	}
	if !hasElse {
		out = append(out, s)
	}
	if len(out) == 0 {
		return s, false
	}
	after := out[0]
	for _, o := range out[1:] {
		after = join(after, o)
	}
	return after, true
}

// walk follows a block's lines and gives every gcloud call it may make.
func walk(p parsed) *walker {
	w := &walker{lines: p.lines, calls: map[string][]string{}}
	w.seq(way{})
	if w.at != len(w.lines) {
		w.problem("the walk stopped at line %d of %d", w.at, len(w.lines))
	}
	return w
}

// headReads are the reads a block that makes its project makes before its
// question, and all it does there but for its temporary files: the wait's
// (authorizedFunc), then its own.
var headReads = []string{"billing accounts list", "billing projects describe", "projects describe", "projects list"}

// askProblems is what is wrong with how a block asks: a call that changes
// something on a way that passed no gate; a first change after other than one
// question; and a call before any gate that is not one of headReads, or, in a
// block that does not read first, any call at all.
func askProblems(p parsed, readsFirst bool) []string {
	w := walk(p)
	out := w.problems
	changes := 0
	for _, a := range w.acts {
		switch {
		case a.changes() && !a.gated:
			out = append(out, fmt.Sprintf("it changes something with no gate before it: %.100s", a.line))
		case !a.gated && (!readsFirst || !slices.Contains(headReads, a.verb)):
			out = append(out, fmt.Sprintf("it calls %q before its question", a.verb))
		}
		if a.changes() {
			if changes++; changes == 1 && (a.min != 1 || a.max != 1) {
				out = append(out, fmt.Sprintf("it asks %d to %d questions before its first change, want one", a.min, a.max))
			}
		}
	}
	if changes == 0 {
		out = append(out, "it changes nothing; the walk is not reading it")
	}
	return out
}

// The new head's question comes after its reads, so the line rule every other
// block is held to does not fit it; the walk of askProblems does. This test
// holds the walk itself: it finds each call of the head where it is, and it
// refuses a block whose gate is gone, moved, answered by the block itself, or
// passed by one of two ways only.
func TestTheAskRuleOfTheNewHeadBites(t *testing.T) {
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	w := walk(parse(t, "setup-new", text))
	ungated, changes := map[string]bool{}, []string{}
	for _, a := range w.acts {
		if !a.gated {
			ungated[a.verb] = true
		}
		if a.changes() && !slices.Contains(changes, a.verb) {
			changes = append(changes, a.verb)
		}
	}
	if got := sortedKeys(ungated); !slices.Equal(got, headReads) {
		t.Errorf("before its question the block calls %v, want %v", got, headReads)
	}
	want := []string{"projects create", "billing projects link", "services enable", "iam workload-identity-pools create",
		"iam workload-identity-pools providers create-x509", "iam service-accounts create",
		"projects add-iam-policy-binding", "iam service-accounts add-iam-policy-binding"}
	if !slices.Equal(changes, want) {
		t.Errorf("the block's changes are %q, want %q in that order", changes, want)
	}

	stop := `{ echo '` + nothingChanged + `' >&2; exit 1; }`
	gate, pick := `[ "$ANSWER" = y ] || `+stop, `[ -n "$BILLING" ] || `+stop
	if strings.Count(text, gate) != 3 || strings.Count(text, pick) != 1 {
		t.Fatalf("the head has %d y/N gates and %d of a number, want 3 and 1", strings.Count(text, gate), strings.Count(text, pick))
	}
	create := `gcloud projects create "$PROJECT"`
	for name, edit := range map[string]func(string) string{
		"the first y/N gate is gone":     func(s string) string { return strings.Replace(s, gate, ":", 1) },
		"a gate that prints and goes on": func(s string) string { return strings.Replace(s, gate, strings.Replace(gate, "exit 1", ":", 1), 1) },
		"a gate that takes any answer":   func(s string) string { return strings.Replace(s, gate, strings.Replace(gate, "= y", "!= n", 1), 1) },
		"the gate of a number is gone":   func(s string) string { return strings.Replace(s, pick, ":", 1) },
		"an answer the block gives itself": func(s string) string {
			return strings.Replace(s, "    echo 'The billing account:'\n", "    echo 'The billing account:'\n    ANSWER=1\n", 1)
		},
		"a create before the question": func(s string) string { return strings.Replace(s, "BILLING=''\n", create+"\nBILLING=''\n", 1) },
		"an API enabled before the question": func(s string) string {
			return strings.Replace(s, "NEW=yes\n", "gcloud services enable 'x'\nNEW=yes\n", 1)
		},
		"a link before the question":       func(s string) string { return strings.Replace(s, "LINKED=no\n", "retry link_billing\nLINKED=no\n", 1) },
		"another read before the question": func(s string) string { return strings.Replace(s, "NEW=yes\n", "accounts_read || :\nNEW=yes\n", 1) },
		"a link in the branch that asked nothing": func(s string) string {
			return strings.Replace(s, "    LINKED=yes\n", "    LINKED=yes\n    link_billing\n", 1)
		},
		"a second question": func(s string) string {
			return strings.Replace(s, "  ANSWER=1\n", "  printf 'Sure?' "+TerminalOut+"\n", 1)
		},
	} {
		edited := edit(text)
		if edited == text {
			t.Errorf("%s: the edit changed nothing", name)
			continue
		}
		if len(askProblems(parse(t, name, edited), true)) == 0 {
			t.Errorf("%s: the ask rule finds nothing wrong", name)
		}
	}
	if problems := askProblems(parse(t, "setup-new", text), false); len(problems) == 0 {
		t.Error("the rule of the blocks that ask first takes the one that reads first")
	}
}

// Each question of the head is asked where it is true: Setup's own where the
// project is there and its billing on; "Make this new project" where no
// project was read, and "Link this project" where one was; each naming the
// account above it where one is shown, and a number where several are, the
// highest of which the prompt gives.
func TestTheNewHeadAsksWhatItIsAboutToDo(t *testing.T) {
	tb := newTestBlocks(t)
	p := parse(t, "setup-new", tb.blocks["setup-new"].Text)
	const one, several = `if [ "$COUNT" = 1 ]; then`, "else"
	for _, c := range []struct {
		question, options string
		before            []string // the line before the question, then the nearest line one level out of it
	}{
		{setupQuestion, `[y/N] ' "$PROJECT" `, []string{`if [ "$LINKED" = yes ]; then`}},
		{newProjectQuestion, `[y/N] ' "$PROJECT" `, []string{`if [ "$NEW" = yes ]; then`, one}},
		{linkQuestion, `[y/N] ' "$PROJECT" `, []string{"else", one}},
		{newProjectPickQuestion, `[1-%s/N] ' "$PROJECT" "$COUNT" `, []string{`if [ "$NEW" = yes ]; then`, several}},
		{linkPickQuestion, `[1-%s/N] ' "$PROJECT" "$COUNT" `, []string{"else", several}},
	} {
		i := index(p.lines, 0, "printf '"+c.question+" (project %s) "+c.options+TerminalOut)
		if i < 1 {
			t.Errorf("the head does not ask, on the terminal and naming the project: %.60s", c.question)
			continue
		}
		if got := strings.TrimSpace(p.lines[i-1]); got != c.before[0] {
			t.Errorf("%.60s: asked after %q, want %q", c.question, got, c.before[0])
		}
		if len(c.before) == 1 {
			continue
		}
		// The if of $COUNT, whose branches are two spaces out of $NEW's.
		at := func(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }
		out := i
		for out > 0 && at(p.lines[out]) != at(p.lines[i])-4 {
			out--
		}
		if got := strings.TrimSpace(p.lines[out]); got != c.before[1] {
			t.Errorf("%.60s: asked under %q, want %q", c.question, got, c.before[1])
		}
	}
	for _, q := range []string{newProjectQuestion, newProjectPickQuestion, linkQuestion, linkPickQuestion} {
		if _, does, ok := strings.Cut(q, " and create "); !ok || !strings.HasPrefix(setupQuestion, "Create "+strings.TrimSuffix(does, "in it?")) {
			t.Errorf("a question of the head does not name what Setup's does: %q", q)
		}
	}
}

// ---- What the head calls, and that no other block does ----

// gcloudCalls are a block's gcloud calls as written, each from its gcloud to
// its --quiet, once each.
func gcloudCalls(t *testing.T, name string, p parsed) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, l := range gcloudLines(p) {
		for _, c := range strings.Split(l, "gcloud ")[1:] {
			call, _, ok := strings.Cut(c, " --quiet </dev/null")
			if !ok {
				t.Errorf("%s: a gcloud call without --quiet </dev/null: %.100s", name, c)
			}
			out["gcloud "+call] = true
		}
	}
	return out
}

// newHeadCalls are the calls the head adds to Setup's, to the byte: what
// Google's own source was read for on 2026-12-24.
var newHeadCalls = []string{
	`gcloud billing accounts list --filter=open=true --format='value(name.basename(),displayName)'`,
	`gcloud billing projects describe "$PROJECT" --format='value(billingEnabled,billingAccountName)'`,
	`gcloud billing projects link "$PROJECT" --billing-account="$BILLING"`,
	`gcloud projects create "$PROJECT" --no-enable-cloud-apis`,
	`gcloud projects describe "$PROJECT" --format='value(lifecycleState)'`,
	`gcloud services enable 'cloudapis.googleapis.com' --project="$PROJECT"`,
}

// The block that makes its project calls what Setup calls, and newHeadCalls
// alone beside it; it never unlinks billing, deletes or renames a project, or
// names one other than its own. No other block makes any of those calls, or
// holds a name, a file or a question of the head: a project the human named is
// never made, linked or asked for its billing.
func TestTheNewHeadCallsAreItsOwn(t *testing.T) {
	tb := newTestBlocks(t)
	for name, base := range map[string]string{"setup-new": "setup", "setup-new-reader": "setup-reader"} {
		calls := gcloudCalls(t, name, parse(t, name, tb.blocks[name].Text))
		for c := range gcloudCalls(t, base, parse(t, base, tb.blocks[base].Text)) {
			if !calls[c] {
				t.Errorf("%s does not make a call of %s's: %.100s", name, base, c)
			}
			delete(calls, c)
		}
		if got := sortedKeys(calls); !slices.Equal(got, newHeadCalls) {
			t.Errorf("%s calls, beside %s's, %q\nwant %q", name, base, got, newHeadCalls)
		}
	}

	own := []string{"gcloud billing ", "gcloud projects create ", "gcloud projects delete ", "--billing-account", "billingEnabled", "lifecycleState", defaultAPIs,
		"BILLING", "$NEW", "$LINKED", "$COUNT", newProjectFuncs, newProjectQuestion, newProjectPickQuestion, linkQuestion, linkPickQuestion, countsStopMade}
	for _, l := range strings.Split(newProjectFuncs, "\n") {
		if m := funcOpen.FindStringSubmatch(l); m != nil {
			own = append(own, m[1])
		}
	}
	for _, v := range newProjectTemps {
		own = append(own, "$"+v, v+`="$(mktemp)"`)
	}
	for _, name := range shellBlockNames {
		if slices.Contains(newProjectBlockNames, name) {
			continue
		}
		for _, s := range own {
			if strings.Contains(tb.blocks[name].Text, s) {
				t.Errorf("%s holds %q, which only the block that makes its project may", name, s)
			}
		}
	}
	for _, name := range newProjectBlockNames {
		for _, s := range []string{"projects delete", "unlink", "undelete", "--name=", "--labels", "--folder", "--set-as-default"} {
			if strings.Contains(tb.blocks[name].Text, s) {
				t.Errorf("%s holds %q", name, s)
			}
		}
	}
}

// After its head the block is Setup, line for line, but for what a project
// just made needs: one more API, which the console turns on itself; Google's
// terms named where an API is refused over them; longer waits for the APIs and
// the pool; two reads waited for before the number and
// the counts; and "in the project" where a line says that nothing was made,
// since the project was.
func TestTheNewBlockIsSetupAfterItsHead(t *testing.T) {
	tb := newTestBlocks(t)
	const start = "gcloud services list --enabled "
	for name, base := range map[string]string{"setup-new": "setup", "setup-new-reader": "setup-reader"} {
		p, s := parse(t, name, tb.blocks[name].Text), parse(t, base, tb.blocks[base].Text)
		tail, want := p.lines[index(p.lines, 0, start):], s.lines[index(s.lines, 0, start):]
		if !strings.HasPrefix(p.lines[index(p.lines, 0, start)-1], "echo 'APIs: ") {
			t.Errorf("%s: the head does not end just before the APIs", name)
		}

		// The terms, after each API's refusal, and no other.
		tail = slices.Clone(tail)
		terms := 0
		for i := 0; i+3 < len(tail); i++ {
			api, ok := strings.CutPrefix(strings.TrimSpace(tail[i]), "refused 'API ")
			if !ok {
				continue
			}
			got := []string{strings.TrimSpace(tail[i+1]), strings.TrimSpace(tail[i+2]), strings.TrimSpace(tail[i+3])}
			if !slices.Equal(got, []string{"if grep -qiE -e '" + termsRefusal.pattern + `' "$OUT"; then`, "echo 'API " + strings.TrimSuffix(api, "'") + ": " + termsRefusal.says + "'", "fi"}) {
				t.Errorf("%s: after %q it does not look for Google's terms:\n%s", name, tail[i], strings.Join(got, "\n"))
				continue
			}
			terms++
			tail = slices.Delete(tail, i+1, i+4)
		}
		if terms != len(setupAPIs)+1 {
			t.Errorf("%s names the terms after %d refusals, want each API's of %d", name, terms, len(setupAPIs)+1)
		}

		// The API of its own: first, and as every other is enabled.
		api := index(tail, 0, "'"+defaultAPIs+"'")
		if api != 1 || tail[api+8] != "fi" {
			t.Fatalf("%s: %s is not the first API, or not enabled as the others are", name, defaultAPIs)
		}
		own, next := strings.Join(tail[api:api+9], "\n"), strings.Join(tail[api+9:api+18], "\n")
		if got := strings.ReplaceAll(own, defaultAPIs, setupAPIs[0]); got != next {
			t.Errorf("%s enables %s other than as the next:\n%s\nand\n%s", name, defaultAPIs, own, next)
		}
		tail = slices.Delete(tail, api, api+9)

		// The two reads it waits for, just before the number.
		number := index(tail, 0, "NUMBER=")
		reads := []string{"retry project_active || :", "retry accounts_read || :"}
		if number < 2 || !slices.Equal(tail[number-2:number], reads) {
			t.Fatalf("%s does not wait for the project and its accounts just before it reads the number", name)
		}
		tail = slices.Delete(tail, number-2, number)

		// The longer waits, and the words.
		slow, words := 0, 0
		for i, l := range tail {
			for _, c := range []string{"elif retry_slow gcloud services enable ", "elif retry_slow gcloud iam workload-identity-pools create "} {
				if strings.HasPrefix(l, c) {
					slow++
					tail[i] = strings.Replace(l, "retry_slow", "retry", 1)
				}
			}
			was := tail[i]
			if strings.Contains(l, countsStopMade) {
				tail[i] = strings.Replace(l, countsStopMade, countsStop, 1)
			} else if strings.Contains(l, "echo '") {
				tail[i] = strings.Replace(l, " in the project.'", ".'", 1)
			}
			if tail[i] != was {
				words++
			}
		}
		if slow != len(setupAPIs)+1 {
			t.Errorf("%s waits longer for %d of the APIs and the pool, want each of %d", name, slow, len(setupAPIs)+1)
		}
		// Each API's stop, the number's, the counts', and the pool's two.
		if words != len(setupAPIs)+4 {
			t.Errorf("%s says %d times that nothing was made in the project, want %d", name, words, len(setupAPIs)+4)
		}
		for i := range want {
			if i >= len(tail) || tail[i] != want[i] {
				got := "nothing"
				if i < len(tail) {
					got = tail[i]
				}
				t.Errorf("%s, after its head, is not %s's: line %d is\n%.160s\nwant\n%.160s", name, base, i, got, want[i])
				break
			}
		}
		if len(tail) != len(want) {
			t.Errorf("%s has %d lines after its head, %s %d", name, len(tail), base, len(want))
		}
	}
}

// A failure in the head stops the block there: where the create is refused and
// the project does not read active, where the link is refused, and where the
// billing does not read as enabled, the last branch ends in exit 1, so that
// nothing of the setup is tried in a project that is not ready for it.
func TestTheNewHeadStopsWhereItFails(t *testing.T) {
	tb := newTestBlocks(t)
	p := parse(t, "setup-new", tb.blocks["setup-new"].Text)
	for _, open := range []string{"if gcloud projects create ", "if retry link_billing || billing_linked; then", "if retry_slow billing_on; then"} {
		i := index(p.lines, 0, open)
		if i < 0 {
			t.Errorf("the head has no line %q", open)
			continue
		}
		indent := p.lines[i][:strings.Index(p.lines[i], "if ")]
		end := i + slices.Index(p.lines[i:], indent+"fi")
		if end < i || strings.TrimSpace(p.lines[end-1]) != "exit 1" || slices.Index(p.lines[i:end], indent+"else") < 0 {
			t.Errorf("a failure at %q does not stop the block", open)
		}
	}
}

// The teardowns take the same Instance whichever way the project came to be,
// which has no field that says (TestBlocksNameNoProductOrInstance), and
// rendering the block and the guide that make a project leaves nothing behind:
// Abandon's and Release's blocks, and every other, are byte for byte what they
// were. Neither teardown removes the project, or its billing link.
func TestTheTeardownsAreTheSameForAProjectTheSetupMade(t *testing.T) {
	tb := newTestBlocks(t)
	inst := tb.inst
	id, err := devicekey.NewObjectID(devicekey.ProjectID, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	inst.Project = id
	render := func() map[string]Block {
		t.Helper()
		out := map[string]Block{}
		for name, f := range map[string]func() (Block, error){
			"setup":           func() (Block, error) { return Setup(inst, tb.dev) },
			"part":            func() (Block, error) { return InstancePart(inst) },
			"abandon":         func() (Block, error) { return Abandon(inst, tb.dev) },
			"release":         func() (Block, error) { return Release(inst, providerIDs(tb.dev)) },
			"abandon-no-pool": func() (Block, error) { i := inst; i.Pool = ""; return Abandon(i, Device{}) },
			"release-no-pool": func() (Block, error) { i := inst; i.Pool = ""; return Release(i, nil) },
			"guide":           func() (Block, error) { g, err := ConsoleGuide(inst, tb.dev); return g.Block, err },
		} {
			b, err := f()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			out[name] = b
		}
		return out
	}
	named := render()
	made, err := SetupNewProject(inst, tb.dev)
	if err != nil {
		t.Fatalf("a project ID as install draws it: %v", err)
	}
	if _, err := ConsoleGuideNewProject(inst, tb.dev); err != nil {
		t.Fatal(err)
	}
	if after := render(); !maps.Equal(after, named) {
		for name, b := range after {
			if b != named[name] {
				t.Errorf("%s is another block once a project's setup was rendered", name)
			}
		}
	}
	if made == named["setup"] {
		t.Error("SetupNewProject renders Setup's block")
	}
	for _, name := range []string{"abandon", "release", "abandon-no-pool", "release-no-pool"} {
		for _, s := range []string{"gcloud projects delete", "gcloud billing", "gcloud services disable"} {
			if strings.Contains(named[name].Text, s) {
				t.Errorf("%s holds %q", name, s)
			}
		}
	}
}

// ---- Rules for every block ----

// Every gcloud call names the project the block is for, or takes none: with
// --project, as the project a verb of projects or billing projects acts on, or
// not at all in the wait's list of projects, in the list of billing accounts and
// in a role's description, which no project holds. A call that named none would act on whatever project
// Cloud Shell has selected, or fail where it has none.
func TestEveryGcloudCallNamesItsProject(t *testing.T) {
	tb := newTestBlocks(t)
	positional := regexp.MustCompile(`^gcloud (?:projects|billing projects) [a-z-]+ "\$PROJECT"(?: |$)`)
	for _, name := range shellBlockNames {
		free := map[string]bool{}
		for c := range gcloudCalls(t, name, parse(t, name, tb.blocks[name].Text)) {
			flagged := strings.Count(c, ` --project="$PROJECT"`)
			switch {
			case strings.HasPrefix(c, "gcloud projects list --limit=1 ") || strings.HasPrefix(c, "gcloud billing accounts list ") ||
				strings.HasPrefix(c, `gcloud iam roles describe "$@" `):
				free[c] = true
				if flagged != 0 {
					t.Errorf("%s names a project where the verb has none: %.100s", name, c)
				}
			case positional.MatchString(c):
				if strings.Contains(c, "--project") {
					t.Errorf("%s names the project twice: %.100s", name, c)
				}
			case flagged != 1 || strings.Count(c, "--project") != 1:
				t.Errorf("%s: a call that does not name the block's project: %.100s", name, c)
			}
		}
		if len(free) > 3 {
			t.Errorf("%s makes %d calls that name no project, want at most three", name, len(free))
		}
	}
}

// Every temporary file a block makes is in the trap that removes it at its
// end, which is set before the block runs anything; and every file it writes
// is one of them.
func TestEveryTemporaryFileIsRemoved(t *testing.T) {
	tb := newTestBlocks(t)
	made := regexp.MustCompile(`^([A-Z]+)="\$\(mktemp\)"$`)
	written := regexp.MustCompile(`>+ ?"\$([A-Za-z_]+)"`)
	for _, name := range shellBlockNames {
		p := parse(t, name, tb.blocks[name].Text)
		var temps []string
		trap := -1
		for i, l := range p.lines {
			if m := made.FindStringSubmatch(l); m != nil {
				temps = append(temps, m[1])
				if trap >= 0 {
					t.Errorf("%s makes %s after its trap", name, m[1])
				}
			} else if strings.Contains(l, "mktemp") {
				t.Errorf("%s makes a file other than as a variable's: %.80s", name, l)
			}
			if strings.HasPrefix(l, "trap ") {
				trap = i
			}
		}
		if want := `trap 'rm -f "$` + strings.Join(temps, `" "$`) + `"' EXIT`; trap < 0 || p.lines[trap] != want {
			t.Errorf("%s: the trap does not remove every file it makes, %v", name, temps)
			continue
		}
		if first := index(p.lines, 0, "gcloud "); first < trap {
			t.Errorf("%s calls gcloud before its trap is set", name)
		}
		for _, l := range p.lines {
			for _, m := range written.FindAllStringSubmatch(l, -1) {
				if !slices.Contains(temps, m[1]) {
					t.Errorf("%s writes to $%s, which it did not make: %.100s", name, m[1], l)
				}
			}
		}
	}
	for _, name := range newProjectBlockNames {
		for _, v := range newProjectTemps {
			if !strings.Contains(tb.blocks[name].Text, "\n"+v+`="$(mktemp)"`+"\n") {
				t.Errorf("%s does not make $%s", name, v)
			}
		}
	}
}

// Every text a block prints with echo in single quotes is printed as it is
// written by each shell: no backslash, which dash's echo reads and bash's does
// not, no %, no control byte, and nothing outside ASCII.
func TestEchoedTextsPrintAsWritten(t *testing.T) {
	tb := newTestBlocks(t)
	for _, name := range shellBlockNames {
		texts := echoed(tb.blocks[name].Text)
		if len(texts) < 5 {
			t.Errorf("%s prints %d texts; they were not read", name, len(texts))
		}
		for _, s := range texts {
			for i := 0; i < len(s); i++ {
				if c := s[i]; c == '\\' || c == '%' || c < ' ' || c > '~' {
					t.Errorf("%s prints the byte %#x in %q", name, c, s)
					break
				}
			}
		}
	}
}

// echoed are the texts of a block's echo '…', in order.
func echoed(text string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`echo '([^']*)'`).FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

// The one line a block prints that the installer takes back is the setup line,
// at its end. No other text it prints and no line of the block itself reads as
// any of the installer's lines, or opens with the tag of one; and no billing
// account it shows reads as one: so a paste of the wrong line is refused. An
// account's name is another human's words, so it is tried with a whole setup
// line for a name.
func TestNoOtherLineIsTheInstallers(t *testing.T) {
	tb := newTestBlocks(t)
	tags := []string{SetupLineTag, DeviceCoordinatesTag, DeviceLineTag}
	taken := func(line string) bool {
		_, setup := ParseSetupLine(line)
		_, coordinates := ParseDeviceCoordinates(line)
		_, device := ParseDeviceLine(line)
		return setup == nil || coordinates == nil || device == nil
	}
	line := setupLineOf(tb.inst, tb.dev)
	if !taken(line) {
		t.Fatal("the setup line is not taken; the check reads nothing")
	}
	for _, name := range shellBlockNames {
		text := tb.blocks[name].Text
		for _, l := range append(strings.Split(text, "\n"), echoed(text)...) {
			if first, _, _ := strings.Cut(strings.TrimSpace(l), " "); taken(l) || slices.Contains(tags, first) {
				t.Errorf("%s holds or prints a line the installer would read as its own: %.80s", name, l)
			}
		}
		if n := strings.Count(text, " "+mustQuote(t, SetupLineTag)+" "); n > 1 {
			t.Errorf("%s prints the setup line's tag %d times", name, n)
		}
	}
	// The accounts, as the head prints them: each format is its own line of
	// awk, given the name and the ID, and with several the number first.
	formats := regexp.MustCompile(`printf "([^"]*)", (?:NR, )?\(\$2 == "" \? "no name" : \$2\), \$1 \}' "\$BILL"`)
	shown := formats.FindAllStringSubmatch(tb.blocks["setup-new"].Text, -1)
	if len(shown) != 2 {
		t.Fatalf("the head shows the billing accounts in %d ways, want two", len(shown))
	}
	const account = "01ABCD-2EF345-6789AB"
	for _, m := range shown {
		format, args := strings.ReplaceAll(m[1], `\n`, "\n"), []any{line, account}
		if strings.Contains(format, "%d") {
			args = append([]any{1}, args...)
		}
		got := fmt.Sprintf(format, args...)
		if !strings.Contains(got, line) || !strings.Contains(got, account) || strings.Contains(got, "%!") || strings.Count(got, "\n") != 1 {
			t.Errorf("the format %q does not print one line with the name and the ID", m[1])
		}
		if taken(got) || taken(strings.TrimSpace(got)) {
			t.Errorf("an account named as a setup line prints one with %q", m[1])
		}
	}
}
