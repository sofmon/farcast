package setupblock

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Block is one rendered block: its text, which an Owner pastes whole, and the
// full lowercase hex of its text's SHA-256, which is shown beside it (ADR
// 0023:219). Like any value a block prints, the digest binds nothing about a
// block that came from elsewhere: the binding checks are the read-back and
// device ls (D4).
type Block struct {
	Text   string
	SHA256 string
}

// newBlock is text with its digest.
func newBlock(text string) Block {
	sum := sha256.Sum256([]byte(text))
	return Block{Text: text, SHA256: hex.EncodeToString(sum[:])}
}

// The terminal, as every block names it: each question is printed with
// TerminalOut and its answer read with TerminalIn, because the
// here-document is the shell's standard input; what was typed during a wait is
// dropped from TerminalIn too (dropTyped). No other byte of a block
// names a terminal, so a test harness may replace each of the two forms in
// a copy of a block (a prompt to standard error, an answer from a file
// descriptor it holds open); the product text keeps both.
const (
	TerminalOut = ">/dev/tty"
	TerminalIn  = "</dev/tty"
)

// The here-document tags, each neutral (D7): the block's own, a trust
// store's, and the storage condition's.
const (
	tagSetup     = "END_OF_SETUP"
	tagStep      = "END_OF_STEP"
	tagAnchor    = "END_OF_ANCHOR"
	tagCondition = "END_OF_CONDITION"
	tagNames     = "END_OF_NAMES" // ReturnAddress's hostnames
)

// hereDocTags are every tag a block uses.
var hereDocTags = []string{tagSetup, tagStep, tagAnchor, tagCondition, tagNames}

// quoteAlphabet is every byte a quoted value may hold. It cannot carry the
// storage condition's "()!|, which goes through a here-document file.
const quoteAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789 ._:/=&'@-"

// quote is a POSIX single-quoted word for s, each single quote in it closing
// the word, written escaped, and opening it again. It refuses
// an empty value and any byte outside quoteAlphabet, and its error never
// quotes the value (M3a's m3aQuote).
func quote(s string) (string, error) {
	if s == "" {
		return "", errors.New("setupblock: a block value is empty")
	}
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(quoteAlphabet, s[i]) < 0 {
			return "", fmt.Errorf("setupblock: a block value holds a byte outside the quoting alphabet, at offset %d", i)
		}
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'", nil
}

// retryFuncs are the blocks' bounded retries (M3a's, walked). retry makes 5
// tries, waiting 5·n s between them (50 s in all). retry_slow, for a grant
// or binding naming an account the same block may have just created, makes
// 7, waiting 10·n s (210 s in all): Google says a new service account may
// take 60 s or more before it can be used, and to retry with backoff. Each
// waits with sleep from PATH.
const retryFuncs = `retry() {
  n=0
  until "$@"; do
    n=$((n + 1))
    if [ "$n" -ge 5 ]; then
      return 1
    fi
    sleep $((n * 5))
  done
}
retry_slow() {
  n=0
  until "$@"; do
    n=$((n + 1))
    if [ "$n" -ge 7 ]; then
      return 1
    fi
    sleep $((n * 10))
  done
}`

// refusedFunc is a refusal's line: the label, then the policy the message
// names, each constraints/<name> it holds, and each customConstraints/<name>,
// as an organization's own constraint is named, and Domain Restricted Sharing's
// words for iam.allowedPolicyMemberDomains [inf: the words gcloud prints for
// it], or that it names none (D7's fallback 4); then whether it names
// billing, a limit, or a validity or lifetime (M3a's updateTrust's words, for
// a trust anchor Google will not take), and whether it says the ID exists
// already, which a deleted pool's or provider's ID does for about 30 days. It
// marks the block incomplete. It prints policy names and fixed words only,
// never the message.
const refusedFunc = `refused() {
  P="$(awk '{ while (match($0, /[cC]onstraints\/[A-Za-z0-9_.]+/)) { print substr($0, RSTART + 12, RLENGTH - 12); $0 = substr($0, RSTART + RLENGTH) } }' "$OUT" | sort -u | awk 'NR > 1 { printf " " } { printf "%s", $0 }')"
  if grep -qi -e 'permitted customer' "$OUT"; then
    P="${P:+$P }iam.allowedPolicyMemberDomains"
  fi
  if [ -n "$P" ]; then
    M="refused by policy: $P"
  else
    M='refused; the message names no policy'
  fi
  if grep -qi -e billing "$OUT"; then
    M="$M; the message names billing"
  fi
  if grep -qi -e limit "$OUT"; then
    M="$M; the message names a limit"
  fi
  if grep -qi -e validity -e lifetime "$OUT"; then
    M="$M; the message names a validity or lifetime"
  fi
  if grep -qi -e 'already exists' "$OUT"; then
    M="$M; the ID may be a deleted one, which Google keeps for about 30 days"
  fi
  echo "$1: $M"
  INCOMPLETE=yes
}`

// dropTyped is a program that throws away what a human typed at its standard
// input, a terminal, and that nothing has read. It leaves 20 characters or
// more: that is a paste, whose first line alone is longer, and every question
// takes that line for a no. Half a paste would run on in the human's own shell
// with no question before it.
const dropTyped = `import fcntl, struct, termios; struct.unpack("i", fcntl.ioctl(0, termios.FIONREAD, bytes(4)))[0] < 20 and termios.tcflush(0, termios.TCIFLUSH)`

// authorizedFunc is signed_in, whether Google answers for the human's
// account, and authorized, which waits until it does. Google asks to
// authorize Cloud Shell when a command first needs the account, so after the
// paste, and until the human presses Authorize every gcloud call fails. In
// the paid walk of 2026-12-27 two windows read nothing that way, and nothing
// said why.
//
// signed_in is one harmless read that needs no project and no role. Where it
// is refused for want of Google's terms, no wait helps, so the block goes on;
// only the block that makes its project then names them, at the create or at an
// API. Where it is refused for another cause, a project that reads is an
// answer as well. A project not made yet has no such second read: its block
// waits, and stops with a cause that is not the one [inf: no such refusal has
// been seen]. signed_in goes by no other word of gcloud's, since nobody has
// seen what it says in a window that is not authorized, and prints none.
//
// authorized makes 40 tries, 5 s apart: 195 s of waits and up to 80 gcloud
// calls, about 5 minutes if a refused call takes a second or so, which is not
// measured. The walk needed 18 waits. It prints nothing where the first try
// answers. After a wait it drops what was typed meanwhile (dropTyped), or a y
// typed to wake the block up would answer the next question before anybody has
// read it.
var authorizedFunc = `signed_in() {
  gcloud projects list --limit=1 --format='value(projectId)' --quiet </dev/null >"$OUT" 2>&1 && return 0
  grep -qiE -e '` + termsRefusal.pattern + `' "$OUT" && return 0
  gcloud projects describe "$PROJECT" --format='value(projectNumber)' --quiet </dev/null >"$OUT" 2>&1
}
authorized() {
  signed_in && return 0
  echo '` + askAuthorize + `'
  n=1
  while [ "$n" -lt 40 ]; do
    sleep 5
    if signed_in; then
      python3 -I -c '` + dropTyped + `' ` + TerminalIn + ` >/dev/null 2>&1 || :
      echo 'Cloud Shell: authorized'
      return 0
    fi
    n=$((n + 1))
  done
  return 1
}`

// askAuthorize is the line a block prints before it waits.
const askAuthorize = "Google does not let Cloud Shell act for this account yet. When this page asks to authorize Cloud Shell, press Authorize. This block then goes on by itself, so type nothing here. If no such question comes within a minute, press Ctrl-C, reload the page, and paste this block again."

// notAuthorized is the line a block prints when Google still does not answer
// for the account. It stands before the block's first change.
const notAuthorized = "Stopped: Google still does not let Cloud Shell act for this account. This paste changed nothing. Reload the page, paste this block again, and press Authorize when Google asks. If Google never asks, type: gcloud projects list. Its answer says why."

// stopLine is the line a block prints when a refusal stops it.
const stopLine = "Stopped: nothing after this line was created."

// principalPrefix is the principal:// form's prefix for a pool subject [X509]
// (devicekey.Principal's), built in the shell from the number the block
// reads.
const principalPrefix = "principal://iam.googleapis.com/projects/$NUMBER/locations/global/workloadIdentityPools/$POOL/subject"

// script builds one block (M3a's m3aScript). After the first account is
// created, a grant or binding uses retry_slow.
type script struct {
	b     strings.Builder
	err   error
	tag   string // the block's own here-document tag
	fresh bool   // a grant or binding may name an account this block just created
	made  bool   // the block makes its project (SetupNewProject): see here and patient
}

func (s *script) line(parts ...string) {
	for _, p := range parts {
		s.b.WriteString(p)
	}
	s.b.WriteByte('\n')
}

func (s *script) fail(err error) {
	if s.err == nil {
		s.err = err
	}
}

// here ends a line that says nothing was created: where the block makes its
// project, nothing was created in it.
func (s *script) here() string {
	if s.made {
		return " in the project"
	}
	return ""
}

// patient is the retry of a call that a project just made, or just linked to
// billing, may refuse for a while: retry_slow there, retry elsewhere.
func (s *script) patient() string {
	if s.made {
		return "retry_slow"
	}
	return "retry"
}

// q quotes v for the shell, or records why it cannot.
func (s *script) q(v string) string {
	out, err := quote(v)
	if err != nil {
		s.fail(err)
		return "''"
	}
	return out
}

// fixed checks a fixed text the block prints inside single quotes: no ',
// %, \ or control byte. It is the package's own text; a failure is a bug.
func (s *script) fixed(t string) string {
	for i := 0; i < len(t); i++ {
		if c := t[i]; c == '\'' || c == '%' || c == '\\' || c < ' ' || c == 0x7f {
			s.fail(errors.New("setupblock: a fixed text holds a byte a block cannot print"))
		}
	}
	return t
}

// block closes the here-document and gives the block, refusing any line
// inside it that would close it early.
func (s *script) block() (Block, error) {
	if s.err != nil {
		return Block{}, s.err
	}
	body := s.b.String()
	for i, l := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		if i > 0 && l == s.tag {
			return Block{}, errors.New("setupblock: a line inside a block is its own tag")
		}
	}
	return newBlock(body + s.tag + "\n"), nil
}

// open is every block's head: the here-document, set -eu, the y/N for the
// project, the temporary files (OUT always) and their removal, retry,
// retry_slow and refused, the wait until Google answers for the human's
// account (authorizedFunc), and the names the block uses: POOL when inst names
// one, and each account's email that inst names. With no question it asks
// none: the block's own head does, before it changes anything (newProject).
//
// The question, its read and its check are one { …; }, which a shell reads
// whole before it runs any of it. A block pasted a second time while the
// first paste waits at its question gives that question its first line for an
// answer, and the shell it was pasted into runs the rest line by line: were
// the check a line of its own, the read would take it for the answer and the
// block would go on with no yes.
func (s *script) open(inst Instance, tag, question string, temps ...string) {
	s.tag = tag
	s.line("sh -s <<'", tag, "'")
	s.line("set -eu")
	s.line("PROJECT=", s.q(inst.Project))
	if question != "" {
		s.line("{")
		s.ask("  ", question, nothingChanged)
		s.line("}")
	}
	rm := ""
	for _, v := range append([]string{"OUT"}, temps...) {
		s.line(v, `="$(mktemp)"`)
		rm += ` "$` + v + `"`
	}
	s.line("trap 'rm -f", rm, "' EXIT")
	s.line(retryFuncs)
	s.line(refusedFunc)
	s.line(authorizedFunc)
	s.line(`if ! authorized; then`)
	s.line(`  echo '`, s.fixed(notAuthorized), `'`)
	s.line(`  exit 1`)
	s.line(`fi`)
	s.line("INCOMPLETE=no")
	s.line(`TAB="$(printf '\t')"`)
	if inst.Pool != "" {
		s.line("POOL=", s.q(inst.Pool))
	}
	for _, a := range []account{readerAccount, writerAccount, nodeAccount} {
		if id := a.id(inst); id != "" {
			s.line(a.variable(), "=", s.q(email(id, inst.Project)))
		}
	}
}

// ask is a y/N for the project, printed and read on the terminal; any answer
// but y prints stop on standard error and exits 1. Each line starts with
// indent. It stands inside a { …; } or an if, so that the check is read
// before the answer is (open).
func (s *script) ask(indent, question, stop string) {
	s.line(indent, "printf '", s.fixed(question), " (project %s) [y/N] ' \"$PROJECT\" ", TerminalOut)
	s.line(indent, "read -r ANSWER ", TerminalIn)
	s.line(indent, `[ "$ANSWER" = y ] || { echo '`, s.fixed(stop), `' >&2; exit 1; }`)
}

// number reads the project's number, which a principal names, and stops the
// block if it cannot; with a pool, it defines PRINCIPAL.
func (s *script) number(inst Instance) {
	s.line(`NUMBER="$(gcloud projects describe "$PROJECT" --format='value(projectNumber)' --quiet </dev/null 2>"$OUT")" || NUMBER=''`)
	s.line(`case "$NUMBER" in`)
	s.line(`  ''|*[!0-9]*) echo 'project number: not read. Stopped before creating or removing anything`, s.here(), `.'; exit 1 ;;`)
	s.line(`esac`)
	s.line(`echo 'project number: read'`)
	if inst.Pool != "" {
		s.line(`PRINCIPAL="`, principalPrefix, `"`)
	}
}

// hereDoc writes body into the temporary file named by the variable file,
// from a here-document with its own tag. A body holding a line equal to its
// tag, or to the block's, would end it early and run the rest as shell; it is
// refused.
func (s *script) hereDoc(file, tag string, body []byte) {
	text := string(body)
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	for _, l := range strings.Split(text, "\n") {
		if l == tag || l == s.tag {
			s.fail(errors.New("setupblock: a here-document's body holds a tag"))
		}
	}
	s.line(`cat >"$`, file, `" <<'`, tag, `'`)
	s.b.WriteString(text)
	s.line(tag)
}

// complete ends a block that creates or changes: done only when nothing above
// was refused or not read; otherwise a line saying so, and exit 1, so no line
// the installer takes back is printed after a refusal.
func (s *script) complete(what string, then ...string) {
	s.line(`if [ "$INCOMPLETE" = yes ]; then`)
	s.line(`  echo '`, s.fixed(what), ` not complete: a line above was refused or not read, and a refused line says whether a policy refused it. Unless a policy did, paste this block again.'`)
	s.line(`  exit 1`)
	s.line(`fi`)
	s.line(`echo '`, s.fixed(what), ` complete.'`)
	for _, l := range then {
		s.line(l)
	}
}

// ---- Creating ----

// enableAPIs enables setupAPIs, each that the project's enabled list does not
// name, after defaultAPIs in a project the block makes. A refusal stops the
// block: nothing has been created yet, but for that project.
func (s *script) enableAPIs() {
	if s.made {
		s.line(`echo 'APIs: each that is not on yet is being enabled, which takes some minutes in a new project'`)
		s.enable(append([]string{defaultAPIs}, setupAPIs...))
		return
	}
	s.enable(setupAPIs)
}

// enable enables each of apis that the project's enabled list does not name. A
// refusal stops the block.
func (s *script) enable(apis []string) {
	s.line(`gcloud services list --enabled --project="$PROJECT" --format='value(config.name)' --quiet </dev/null >"$APIS" 2>/dev/null || : >"$APIS"`)
	for _, api := range apis {
		label := s.fixed("API " + api)
		s.line(`if grep -qxF -e `, s.q(api), ` "$APIS"; then`)
		s.line(`  echo '`, label, `: already enabled'`)
		s.line(`elif `, s.patient(), ` gcloud services enable `, s.q(api), ` --project="$PROJECT" --quiet </dev/null >"$OUT" 2>&1; then`)
		s.line(`  echo '`, label, `: enabled'`)
		s.line(`else`)
		s.line(`  refused '`, label, `'`)
		if s.made {
			s.line(`  if grep -qiE -e '`, termsRefusal.pattern, `' "$OUT"; then`)
			s.line(`    echo '`, label, `: `, s.fixed(termsRefusal.says), `'`)
			s.line(`  fi`)
		}
		s.line(`  echo 'Stopped before creating anything`, s.here(), `.'`)
		s.line(`  exit 1`)
		s.line(`fi`)
	}
}

// createPool creates the pool if it is absent. A DELETED pool stops the
// block, since Google keeps its ID for about 30 days; so does a refusal.
// Nothing is created before the pool.
func (s *script) createPool() {
	s.line(`if gcloud iam workload-identity-pools describe "$POOL" --location=global --project="$PROJECT" --format='value(state)' --quiet </dev/null >"$OUT" 2>/dev/null; then`)
	s.line(`  if grep -qxF -e DELETED "$OUT"; then`)
	s.line(`    echo 'pool: DELETED. Google keeps a deleted pool for about 30 days, and this setup cannot use it. Stopped: nothing was created`, s.here(), `.'`)
	s.line(`    exit 1`)
	s.line(`  fi`)
	s.line(`  echo 'pool: exists'`)
	s.line(`elif `, s.patient(), ` gcloud iam workload-identity-pools create "$POOL" --location=global --project="$PROJECT" --quiet </dev/null >"$OUT" 2>&1; then`)
	s.line(`  echo 'pool: created'`)
	s.line(`else`)
	s.line(`  refused 'pool'`)
	s.line(`  echo 'Stopped: nothing was created`, s.here(), `.'`)
	s.line(`  exit 1`)
	s.line(`fi`)
}

// requirePool stops a block that adds to the pool unless the pool is found
// and not DELETED: absent (DELETED, or gcloud's NOT_FOUND line, as a
// teardown reads it), it says so; not read, it says the read was refused,
// with what refused says of its message, never "absent". Its error goes to
// $ERR, which the block must have.
func (s *script) requirePool() {
	const absent = `  echo 'pool: absent or DELETED. Stopped: nothing was created.'`
	s.line(`if gcloud iam workload-identity-pools describe "$POOL" --location=global --project="$PROJECT" --format='value(state)' --quiet </dev/null >"$OUT" 2>"$ERR"; then`)
	s.line(`  if grep -qxF -e DELETED "$OUT"; then`)
	s.line(`  `, absent)
	s.line(`    exit 1`)
	s.line(`  fi`)
	s.line(`elif `, notFound, `; then`)
	s.line(absent)
	s.line(`  exit 1`)
	s.line(`else`)
	s.line(`  cat "$ERR" >"$OUT"`)
	s.line(`  refused 'pool'`)
	s.line(`  echo 'Stopped: nothing was created.'`)
	s.line(`  exit 1`)
	s.line(`fi`)
	s.line(`echo 'pool: exists'`)
}

// createX509 creates the role's X509 provider, unless it exists: its trust
// store from a here-document of its own holding the role's one anchor, D3's
// mapping, and the condition naming the role's one ID. A DELETED provider or
// a refusal stops the block.
func (s *script) createX509(r role) {
	trust, err := r.trustStore()
	if err != nil {
		s.fail(fmt.Errorf("setupblock: the %s's trust store: %w", r.label(), err))
		return
	}
	cond, err := r.condition()
	if err != nil {
		s.fail(err)
		return
	}
	label := r.label() + " provider"
	id := s.q(r.provider)
	s.hereDoc("TRUST", tagAnchor, trust)
	s.providerExists(label, id)
	s.line(`elif retry gcloud iam workload-identity-pools providers create-x509 `, id,
		` --location=global --workload-identity-pool="$POOL" --project="$PROJECT" --trust-store-config-path="$TRUST" --attribute-mapping=`,
		s.q(attributeMapping), ` --attribute-condition=`, s.q(cond), ` --quiet </dev/null >"$OUT" 2>&1; then`)
	s.line(`  echo '`, label, `: created'`)
	s.line(`else`)
	s.line(`  refused '`, label, `'`)
	s.line(`  echo '`, stopLine, `'`)
	s.line(`  exit 1`)
	s.line(`fi`)
}

// providerExists opens the if that skips a provider already there, whose ID
// is the shell word id: found, and not DELETED, it prints "<label>: exists",
// so a block can be pasted again after a failure that stopped it part way.
// Found DELETED, it stops the block: Google keeps a deleted provider's ID
// for about 30 days.
func (s *script) providerExists(label, id string) {
	s.line(`if gcloud iam workload-identity-pools providers describe `, id,
		` --workload-identity-pool="$POOL" --location=global --project="$PROJECT" --format='value(state)' --quiet </dev/null >"$OUT" 2>/dev/null; then`)
	s.line(`  if grep -qxF -e DELETED "$OUT"; then`)
	s.line(`    echo '`, label, `: DELETED. Google keeps a deleted provider for about 30 days, and this block cannot use it. `, stopLine, `'`)
	s.line(`    exit 1`)
	s.line(`  fi`)
	s.line(`  echo '`, label, `: exists'`)
}

// updateTrust replaces the role's provider's trust store with its new anchor
// alone (D4's renewal).
func (s *script) updateTrust(r role) {
	trust, err := r.trustStore()
	if err != nil {
		s.fail(fmt.Errorf("setupblock: the %s's trust store: %w", r.label(), err))
		return
	}
	label := r.label() + " provider"
	s.hereDoc("TRUST", tagAnchor, trust)
	s.line(`if retry gcloud iam workload-identity-pools providers update-x509 `, s.q(r.provider),
		` --location=global --workload-identity-pool="$POOL" --project="$PROJECT" --trust-store-config-path="$TRUST" --quiet </dev/null >"$OUT" 2>&1; then`)
	s.line(`  echo '`, label, `: updated'`)
	s.line(`else`)
	s.line(`  refused '`, label, `'`)
	s.line(`fi`)
}

// createSA creates an account if it is absent, with no display name and
// no description (D3). A refusal stops the block.
func (s *script) createSA(a account, inst Instance) {
	label := a.word() + " account"
	s.line(`if gcloud iam service-accounts describe "$`, a.variable(), `" --project="$PROJECT" --quiet </dev/null >"$OUT" 2>/dev/null; then`)
	s.line(`  echo '`, label, `: exists'`)
	s.line(`elif retry gcloud iam service-accounts create `, s.q(a.id(inst)), ` --project="$PROJECT" --quiet </dev/null >"$OUT" 2>&1; then`)
	s.line(`  echo '`, label, `: created'`)
	s.line(`else`)
	s.line(`  refused '`, label, `'`)
	s.line(`  echo '`, stopLine, `'`)
	s.line(`  exit 1`)
	s.line(`fi`)
	s.fresh = true
}

// retryFor is the retry a grant or binding uses: retry_slow once the block
// may have just created the account it names.
func (s *script) retryFor() string {
	if s.fresh {
		return "retry_slow"
	}
	return "retry"
}

// grantLabel is a grant's label in a block's lines.
func grantLabel(g grant) string {
	return g.member.word() + " grant " + g.role
}

// addGrant makes one grant of the role table (M3a's grantProject, which
// grants on the project, with the node account's grant beside it). A refusal marks the block
// incomplete. The storage grant takes its condition from a here-document
// file (--condition-from-file); every other grant is unconditional
// (--condition=None), the node account's on that account alone.
func (s *script) addGrant(inst Instance, g grant) {
	member := `--member="serviceAccount:$` + g.member.variable() + `"`
	cond := "--condition=None"
	if g.conditional {
		s.hereDoc("COND", tagCondition, storageCondition(inst))
		cond = `--condition-from-file="$COND"`
	}
	switch g.on {
	case onProject:
		s.line(`if `, s.retryFor(), ` gcloud projects add-iam-policy-binding "$PROJECT" `, member, ` --role=`, s.q(g.role),
			` `, cond, ` --quiet </dev/null >"$OUT" 2>&1; then`)
	case onNodeAccount:
		s.line(`if `, s.retryFor(), ` gcloud iam service-accounts add-iam-policy-binding "$NODE_SA" --project="$PROJECT" `, member,
			` --role=`, s.q(g.role), ` `, cond, ` --quiet </dev/null >"$OUT" 2>&1; then`)
	default:
		s.fail(errors.New("setupblock: a grant on nothing"))
	}
	s.line(`  echo '`, grantLabel(g), `: added'`)
	s.line(`else`)
	s.line(`  refused '`, grantLabel(g), `'`)
	s.line(`fi`)
}

// bind grants bindingRole on the role's own account to its role ID's
// principal (D3). A refusal marks the block incomplete.
func (s *script) bind(r role) {
	label := r.label() + " binding"
	s.line(`if `, s.retryFor(), ` gcloud iam service-accounts add-iam-policy-binding "$`, accountOf(r).variable(),
		`" --project="$PROJECT" --role=`, s.q(bindingRole), ` --member="$PRINCIPAL/"`, s.q(r.idHex),
		` --condition=None --quiet </dev/null >"$OUT" 2>&1; then`)
	s.line(`  echo '`, label, `: added'`)
	s.line(`else`)
	s.line(`  refused '`, label, `'`)
	s.line(`fi`)
}

// ---- Removing ----
//
// Every removal reads its object first, and the read gives one of three
// answers (D7):
//   - found: the read succeeded and, for the pool or a provider, the state
//     it printed is not DELETED. The object is removed.
//   - absent: the read succeeded with the state exactly DELETED, which
//     Google keeps for about 30 days after a delete, or it failed and its
//     error is gcloud's NOT_FOUND line (notFound). A provider is absent too
//     once the pool is. An account is absent on gcloud's NOT_FOUND line, or
//     on two answers together: gcloud's PERMISSION_DENIED line that says it
//     may not exist, which the install walk of 2026-12-21 met for every read
//     of a deleted account, and a list of the project's accounts, read once
//     a run, that succeeded and does not name it (accountAbsentFunc). That
//     refusal alone is never absent. The line says "absent" and removes
//     nothing.
//   - not read: any other failure, such as a refusal, a quota or an outage.
//     The line says "not read; kept", keeps the object, and marks the block
//     incomplete. In Release a provider not read by its ID says "not read"
//     alone: the listing after it may still delete it, or the pool may take
//     it with it.
//
// Before any of them, a teardown reads the project's number (number) and
// then its enabled APIs (iamEnabled): with the IAM API not enabled, every
// read below of a pool, a provider, an account or an account's policy would
// be refused, and no paste would complete, so the block stops there and says
// why. The project's policy is read through another API.
//
// A read's error goes to $ERR, which no line prints. A read is never
// retried: an absent object would cost the retry's waits, and a paste again
// is the retry. So a teardown can run after any prefix of the setup, and
// again after any prefix of itself (R16), and never says "absent", nor
// "complete", of an object it could not read. A policy that cannot be read
// keeps its grants or bindings, and a listing of the pool's providers that
// fails deletes none of them; each marks the block incomplete. A refused
// removal marks the block incomplete too, and the block goes on, but Abandon
// and Release delete the three accounts only when nothing above was
// incomplete: an account deleted while a grant or binding naming it stays
// leaves that grant in the policy as a deleted principal, which no paste can
// then remove by its account's name.

// notFound is the test that a read's error, in $ERR, is gcloud's error line
// with the status NOT_FOUND: a line that starts "ERROR: (gcloud.<command>)
// NOT_FOUND: ". [inf] gcloud prints that line for a pool or a provider that
// does not exist. NOT_FOUND anywhere else in the error, such as in the words
// of another status, is not read: the narrower test can only keep an object,
// never call one absent. An account's read takes it as absent too, but
// gcloud did not print it for one in the install walk of 2026-12-21
// (accountAbsentFunc).
const notFound = `grep -qE -e '^ERROR: \(gcloud\.[a-z0-9.-]+\) NOT_FOUND: ' "$ERR"`

// mayNotExist is the test that a read's error, in $ERR, is gcloud's error
// line for a service-accounts command with the status PERMISSION_DENIED and
// the words "(or it may not exist)" after it. In the install walk of
// 2026-12-21, gcloud 595.0.0 in Cloud Shell, as the project's Owner,
// answered a describe and a get-iam-policy of an account deleted minutes
// earlier with that line, its first of six (exit 1), and never NOT_FOUND. A
// refusal of an account that is there says the same: alone it is never
// absent (accountAbsentFunc).
const mayNotExist = `grep -qE -e '^ERROR: \(gcloud\.iam\.service-accounts\.[a-z-]+\) PERMISSION_DENIED: .*\(or it may not exist\)' "$ERR"`

// accountAbsentFunc is account_absent, which an account's read that failed
// calls with the account's email, its error in $ERR: it reports the account
// absent when the error is gcloud's NOT_FOUND line (notFound); or when it is
// gcloud's PERMISSION_DENIED line that says the account may not exist
// (mayNotExist) and a list of the project's accounts succeeded and does not
// name it, two answers that do not rest on each other. The list is read once
// a run, at the first such refusal, into $ACCTS, and ACCTS_LISTED keeps its
// answer: a list that failed is not read again, and calls no account absent.
// Any other error, a list that failed, or an account the list names, is not
// absent: the caller then says "not read", keeps the account and marks the
// block incomplete. The email is matched as a whole line, and a grep that
// fails other than by finding no line (exit 2) is not absent either.
const accountAbsentFunc = `ACCTS_LISTED=pending
account_absent() {
  if ` + notFound + `; then
    return 0
  fi
  ` + mayNotExist + ` || return 1
  if [ "$ACCTS_LISTED" = pending ]; then
    if gcloud iam service-accounts list --project="$PROJECT" --format='value(email)' --quiet </dev/null >"$ACCTS" 2>/dev/null; then
      ACCTS_LISTED=yes
    else
      ACCTS_LISTED=no
    fi
  fi
  [ "$ACCTS_LISTED" = yes ] || return 1
  grep -qxF -e "$1" "$ACCTS" && return 1
  [ "$?" -eq 1 ]
}`

// accountReads defines account_absent for a teardown, whose temporaries
// must hold ACCTS and ERR (teardownTemps).
func (s *script) accountReads() {
	s.line(accountAbsentFunc)
}

// accountAbsent is the test, after a's read failed, that a is absent
// (accountAbsentFunc).
func accountAbsent(a account) string {
	return `account_absent "$` + a.variable() + `"`
}

// heldFunc reports whether the flattened policy file $3 holds role $1 for
// member $2.
const heldFunc = `held() { R="$1" M="$2" awk -F '\t' '$1 == ENVIRON["R"] && $2 == ENVIRON["M"] { f = 1 } END { exit !f }' "$3"; }`

// readProjectPolicy reads the project's policy, one role and member a line,
// into $POLICY, and says when it cannot: its grants are then kept, and the
// block is incomplete.
func (s *script) readProjectPolicy() {
	s.line(heldFunc)
	s.line(`if gcloud projects get-iam-policy "$PROJECT" --flatten='bindings[].members' --format='value(bindings.role,bindings.members)' --quiet </dev/null >"$POLICY" 2>/dev/null; then`)
	s.line(`  POLICY_READ=yes`)
	s.line(`else`)
	s.line(`  POLICY_READ=no`)
	s.line(`  INCOMPLETE=yes`)
	s.line(`  echo 'project policy: not read; its grants below are kept'`)
	s.line(`fi`)
}

// removeGrant removes one grant of the role table when the policy holds it
// (M3a's ungrantProject, with the node account's grant beside it): a project
// grant when $POLICY shows it; the node account's when the node account's
// own policy, read here, does. That policy read gives the three answers: an
// account that is absent (accountAbsentFunc) holds no grant, and a read that
// fails otherwise keeps the grant and marks the block incomplete. The storage grant is
// removed whatever its condition (--all); the others are unconditional.
func (s *script) removeGrant(g grant) {
	label := grantLabel(g)
	member := `"serviceAccount:$` + g.member.variable() + `"`
	cond := "--condition=None"
	if g.conditional {
		cond = "--all"
	}
	switch g.on {
	case onProject:
		s.line(`if [ "$POLICY_READ" = yes ] && held `, s.q(g.role), ` `, member, ` "$POLICY"; then`)
		s.line(`  if retry gcloud projects remove-iam-policy-binding "$PROJECT" --member=`, member, ` --role=`, s.q(g.role),
			` `, cond, ` --quiet </dev/null >"$OUT" 2>&1; then`)
		s.line(`    echo '`, label, `: removed'`)
		s.line(`  else`)
		s.line(`    refused '`, label, `'`)
		s.line(`  fi`)
		s.line(`elif [ "$POLICY_READ" = yes ]; then`)
		s.line(`  echo '`, label, `: absent'`)
		s.line(`fi`)
	case onNodeAccount:
		s.line(`if gcloud iam service-accounts get-iam-policy "$NODE_SA" --project="$PROJECT" --flatten='bindings[].members' --format='value(bindings.role,bindings.members)' --quiet </dev/null >"$LIST" 2>"$ERR"; then`)
		s.line(`  if held `, s.q(g.role), ` `, member, ` "$LIST"; then`)
		s.line(`    if retry gcloud iam service-accounts remove-iam-policy-binding "$NODE_SA" --project="$PROJECT" --member=`, member,
			` --role=`, s.q(g.role), ` `, cond, ` --quiet </dev/null >"$OUT" 2>&1; then`)
		s.line(`      echo '`, label, `: removed'`)
		s.line(`    else`)
		s.line(`      refused '`, label, `'`)
		s.line(`    fi`)
		s.line(`  else`)
		s.line(`    echo '`, label, `: absent'`)
		s.line(`  fi`)
		s.line(`elif `, accountAbsent(nodeAccount), `; then`)
		s.line(`  echo '`, label, `: absent'`)
		s.line(`else`)
		s.line(`  INCOMPLETE=yes`)
		s.line(`  echo '`, label, `: not read; kept'`)
		s.line(`fi`)
	default:
		s.fail(errors.New("setupblock: a grant on nothing"))
	}
}

// unbind (M3a's, widened) removes, from account a's policy, every binding of
// the members the awk program filter prints from that policy (role, tab,
// member), whatever the role and its condition (--all): D4's "whatever each
// principal's role". The account is read first: absent (accountAbsentFunc), it
// has none; not read, its bindings are kept and the block is incomplete. Its policy is
// read once, into $POLICY; a policy that cannot be read keeps its bindings
// and marks the block incomplete.
func (s *script) unbind(a account, filter string) {
	label := a.word() + " account binding"
	v := `"$` + a.variable() + `"`
	s.line(`if gcloud iam service-accounts describe `, v, ` --project="$PROJECT" --quiet </dev/null >"$OUT" 2>"$ERR"; then`)
	s.line(`  if gcloud iam service-accounts get-iam-policy `, v, ` --project="$PROJECT" --flatten='bindings[].members' --format='value(bindings.role,bindings.members)' --quiet </dev/null >"$POLICY" 2>/dev/null; then`)
	s.line(`    `, filter, ` | sort -u >"$LIST"`)
	s.line(`    if [ -s "$LIST" ]; then`)
	s.line(`      while IFS="$TAB" read -r R M; do`)
	s.line(`        if retry gcloud iam service-accounts remove-iam-policy-binding `, v, ` --project="$PROJECT" --member="$M" --role="$R" --all --quiet </dev/null >"$OUT" 2>&1; then`)
	s.line(`          echo '`, label, `: removed'`)
	s.line(`        else`)
	s.line(`          refused '`, label, `'`)
	s.line(`        fi`)
	s.line(`      done <"$LIST"`)
	s.line(`    else`)
	s.line(`      echo '`, label, `: absent'`)
	s.line(`    fi`)
	s.line(`  else`)
	s.line(`    INCOMPLETE=yes`)
	s.line(`    echo '`, a.word(), ` account policy: not read; its bindings are kept'`)
	s.line(`  fi`)
	s.line(`elif `, accountAbsent(a), `; then`)
	s.line(`  echo '`, label, `: absent'`)
	s.line(`else`)
	s.line(`  INCOMPLETE=yes`)
	s.line(`  echo '`, a.word(), ` account: not read; its bindings are kept'`)
	s.line(`fi`)
}

// membersFile writes the principals of the roles' IDs, one a line, into
// $MEMBERS, for unbindMembers' filter.
func (s *script) membersFile(rs []role) {
	s.line(`: >"$MEMBERS"`)
	for _, r := range rs {
		s.line(`printf '%s\n' "$PRINCIPAL/"`, s.q(r.idHex), ` >>"$MEMBERS"`)
	}
}

// membersFilter prints the rows of $POLICY whose member is a line of
// $MEMBERS.
const membersFilter = `awk -F '\t' 'FILENAME == ARGV[1] { if ($0 != "") want[$0] = 1; next } $1 != "" && ($2 in want) { print $1 "\t" $2 }' "$MEMBERS" "$POLICY"`

// poolFilter prints the rows of $POLICY whose member is any principal or
// principal set of the instance's pool.
const poolFilter = `PFX="principal://iam.googleapis.com/projects/$NUMBER/locations/global/workloadIdentityPools/$POOL/" SFX="principalSet://iam.googleapis.com/projects/$NUMBER/locations/global/workloadIdentityPools/$POOL/" awk -F '\t' '$1 != "" && (index($2, ENVIRON["PFX"]) == 1 || index($2, ENVIRON["SFX"]) == 1) { print $1 "\t" $2 }' "$POLICY"`

// iamOff is the line Abandon and Release stop on when the project's enabled
// APIs are read and the IAM API is not among them. Each reads a pool, a
// provider, an account or an account's policy through that API, and the
// project's policy through another.
const iamOff = "API iam.googleapis.com: not enabled. Stopped before removing anything: this block reads Workload Identity objects or service accounts through that API, " +
	"so no paste of it would complete without it. " +
	"If the setup never ran in this project, or stopped before it created anything, nothing of it is here to remove; " +
	"otherwise enable that API and paste this block again."

// iamOffDevice is the line DeviceRm and AbandonDeviceAdd stop on where
// iamOff's would. Each reads the accounts, their policies, the pool and its
// providers through that API. Neither runs before a setup that enabled it,
// so it is off only where someone disabled it since; a device addition then
// stopped on iamOffChange, having changed nothing.
const iamOffDevice = "API iam.googleapis.com: not enabled. Stopped before removing anything: this block reads service accounts and Workload Identity objects through that API, " +
	"so no paste of it would complete without it. " +
	"If the addition of this device stopped because that API was not enabled, it changed nothing, and nothing of it is here to remove; " +
	"otherwise enable that API and paste this block again."

// iamOffChange is the line a block that adds to or renews the pool's
// providers stops on when the IAM API is not enabled. The setup enabled it
// before such a block can run, so it is off only where someone disabled it
// since.
const iamOffChange = "API iam.googleapis.com: not enabled. Stopped: nothing was changed. " +
	"This block changes the providers of the pool through that API, so no paste of it would complete without it. " +
	"Enable that API and paste this block again."

// iamEnabled reads the project's enabled APIs and stops the block, with
// stop, when the IAM API is not among them. [inf] Google refuses every read
// or change of a pool, a provider or an account, and of an account's policy,
// while that API is not enabled, in words that do not name NOT_FOUND, so
// each would be refused or not read on every paste. The setup enables it
// first, before it creates anything, and no block disables it: so it is off
// only where the setup never ran, or stopped at that first API, or where
// someone disabled it since. A list that cannot be read stops nothing: the
// lines below then answer for themselves.
func (s *script) iamEnabled(stop string) {
	s.line(`if gcloud services list --enabled --project="$PROJECT" --format='value(config.name)' --quiet </dev/null >"$OUT" 2>/dev/null &&`,
		` ! grep -qxF -e iam.googleapis.com "$OUT"; then`)
	s.line(`  echo '`, s.fixed(stop), `'`)
	s.line(`  exit 1`)
	s.line(`fi`)
}

// poolPresent reads the pool and sets POOL_PRESENT to its answer: yes when
// it is found and not DELETED; no when it is absent; unread when it was not
// read, which marks the block incomplete. It prints nothing: each line that
// acts on the pool or one of its providers then says what it kept. It also
// starts GONE, the providers this paste has seen gone (deleteProviderBy).
func (s *script) poolPresent() {
	s.line(`GONE=''`)
	s.line(`if gcloud iam workload-identity-pools describe "$POOL" --location=global --project="$PROJECT" --format='value(state)' --quiet </dev/null >"$OUT" 2>"$ERR"; then`)
	s.line(`  if grep -qxF -e DELETED "$OUT"; then`)
	s.line(`    POOL_PRESENT=no`)
	s.line(`  else`)
	s.line(`    POOL_PRESENT=yes`)
	s.line(`  fi`)
	s.line(`elif `, notFound, `; then`)
	s.line(`  POOL_PRESENT=no`)
	s.line(`else`)
	s.line(`  POOL_PRESENT=unread`)
	s.line(`  INCOMPLETE=yes`)
	s.line(`fi`)
}

// deleteProviderBy deletes the provider whose ID is the shell word id when
// it is found: the pool present, and the provider read and not DELETED. With
// the pool absent, the provider is absent; with the pool not read, it is
// kept. A provider that is not read marks the block incomplete, and its line
// ends in unread: "not read; kept" where nothing after it deletes it,
// "not read" alone in Release, whose listing or pool delete may.
//
// A provider it deleted or found gone is added to GONE, for listProviders.
// gcloud does not wait for the delete to be done, and Google's list may name
// the provider for a while after: in the walk of 2026-12-27 a third provider
// was refused where the setup had made two, most likely one of the two taken
// from the list again [inf: its message was not seen]. One that was refused or not
// read is not added.
func (s *script) deleteProviderBy(label, id, unread string) {
	gone := `      GONE="$GONE "` + id
	s.line(`if [ "$POOL_PRESENT" = yes ]; then`)
	s.line(`  if gcloud iam workload-identity-pools providers describe `, id,
		` --workload-identity-pool="$POOL" --location=global --project="$PROJECT" --format='value(state)' --quiet </dev/null >"$OUT" 2>"$ERR"; then`)
	s.line(`    if grep -qxF -e DELETED "$OUT"; then`)
	s.line(gone)
	s.line(`      echo '`, label, `: absent'`)
	s.line(`    elif retry gcloud iam workload-identity-pools providers delete `, id,
		` --workload-identity-pool="$POOL" --location=global --project="$PROJECT" --quiet </dev/null >"$OUT" 2>&1; then`)
	s.line(gone)
	s.line(`      echo '`, label, `: deleted'`)
	s.line(`    else`)
	s.line(`      refused '`, label, `'`)
	s.line(`    fi`)
	s.line(`  elif `, notFound, `; then`)
	s.line(strings.TrimPrefix(gone, "  "))
	s.line(`    echo '`, label, `: absent'`)
	s.line(`  else`)
	s.line(`    INCOMPLETE=yes`)
	s.line(`    echo '`, label, `: `, s.fixed(unread), `'`)
	s.line(`  fi`)
	s.line(`elif [ "$POOL_PRESENT" = no ]; then`)
	s.line(`  echo '`, label, `: absent'`)
	s.line(`else`)
	s.line(`  echo '`, label, `: not read; kept'`)
	s.line(`fi`)
}

// deleteProvider deletes the provider whose ID is provider, when it is found;
// unread is as deleteProviderBy's.
func (s *script) deleteProvider(label, provider, unread string) {
	s.deleteProviderBy(label, s.q(provider), unread)
}

// The ends of a provider's line when it was not read (deleteProviderBy).
const (
	unreadKept = "not read; kept"
	unreadOnly = "not read"
)

// listProviders lists the pool's providers that are neither DELETED nor in
// GONE, one ID a line, into $LIST, and sets LISTED to yes when it has the list: with the
// pool absent, the list is empty. With the pool not read, or a listing that
// fails, LISTED stays no; a listing that fails marks the block incomplete
// (a pool not read has already).
func (s *script) listProviders() {
	s.line(`LISTED=no`)
	s.line(`: >"$LIST"`)
	s.line(`if [ "$POOL_PRESENT" = no ]; then`)
	s.line(`  LISTED=yes`)
	s.line(`elif [ "$POOL_PRESENT" = yes ]; then`)
	s.line(`  if gcloud iam workload-identity-pools providers list --workload-identity-pool="$POOL" --location=global --project="$PROJECT" --format='value(name.basename(),state)' --quiet </dev/null >"$OUT" 2>/dev/null; then`)
	s.line(`    GONE="$GONE" awk -F '\t' '$1 != "" && $2 != "DELETED" && index(" " ENVIRON["GONE"] " ", " " $1 " ") == 0 { print $1 }' "$OUT" >"$LIST"`)
	s.line(`    LISTED=yes`)
	s.line(`  else`)
	s.line(`    INCOMPLETE=yes`)
	s.line(`  fi`)
	s.line(`fi`)
}

// deleteListed deletes each provider $LIST names.
func (s *script) deleteListed(label string) {
	s.line(`while IFS= read -r P; do`)
	s.line(`  [ -n "$P" ] || continue`)
	s.line(`  if retry gcloud iam workload-identity-pools providers delete "$P" --workload-identity-pool="$POOL" --location=global --project="$PROJECT" --quiet </dev/null >"$OUT" 2>&1; then`)
	s.line(`    echo '`, label, `: deleted'`)
	s.line(`  else`)
	s.line(`    refused '`, label, `'`)
	s.line(`  fi`)
	s.line(`done <"$LIST"`)
}

// deletePool deletes the pool when poolPresent found it; says it is absent
// when poolPresent found it absent; and says it is kept when poolPresent
// could not read it.
func (s *script) deletePool() {
	s.line(`if [ "$POOL_PRESENT" = yes ]; then`)
	s.line(`  if retry gcloud iam workload-identity-pools delete "$POOL" --location=global --project="$PROJECT" --quiet </dev/null >"$OUT" 2>&1; then`)
	s.line(`    echo 'pool: deleted'`)
	s.line(`  else`)
	s.line(`    refused 'pool'`)
	s.line(`  fi`)
	s.line(`elif [ "$POOL_PRESENT" = no ]; then`)
	s.line(`  echo 'pool: absent'`)
	s.line(`else`)
	s.line(`  echo 'pool: not read; kept'`)
	s.line(`fi`)
}

// accountsKept is the line Abandon and Release print, in place of deleting
// the accounts, when a line above was incomplete.
const accountsKept = "accounts: kept until a paste of this block completes"

// deleteAccounts deletes the three accounts, the node account last (D4:
// after the cluster), but only when nothing above was incomplete; otherwise
// it keeps all three and says so. A grant or binding kept above may name an
// account, and the account's delete would leave it behind as a deleted
// principal that no paste can remove by the account's name.
func (s *script) deleteAccounts() {
	s.line(`if [ "$INCOMPLETE" = no ]; then`)
	s.indent("  ", func() {
		for _, a := range deleteOrder {
			s.deleteSA(a)
		}
	})
	s.line(`else`)
	s.line(`  echo '`, accountsKept, `'`)
	s.line(`fi`)
}

// deleteSA deletes an account that is found, and says one that is absent
// (accountAbsentFunc) is. An account that is not read is kept, and marks the
// block incomplete.
func (s *script) deleteSA(a account) {
	label := a.word() + " account"
	s.line(`if gcloud iam service-accounts describe "$`, a.variable(), `" --project="$PROJECT" --quiet </dev/null >"$OUT" 2>"$ERR"; then`)
	s.line(`  if retry gcloud iam service-accounts delete "$`, a.variable(), `" --project="$PROJECT" --quiet </dev/null >"$OUT" 2>&1; then`)
	s.line(`    echo '`, label, `: deleted'`)
	s.line(`  else`)
	s.line(`    refused '`, label, `'`)
	s.line(`  fi`)
	s.line(`elif `, accountAbsent(a), `; then`)
	s.line(`  echo '`, label, `: absent'`)
	s.line(`else`)
	s.line(`  INCOMPLETE=yes`)
	s.line(`  echo '`, label, `: not read; kept'`)
	s.line(`fi`)
}
