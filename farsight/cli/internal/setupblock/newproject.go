package setupblock

import "strings"

// A setup that makes its own project (install --new-project, 2026-12-24).
//
// SetupNewProject is Setup with another head. Before anything else it makes
// the project the instance names, whose ID farcast drew, and links it to a
// billing account the human picks there; then it goes on as Setup does. The
// billing account is never recorded: no line the installer takes back names
// it. What Google was found to do, from gcloud's own source (581.0.0) and
// Google's pages on 2026-12-24, and none of it run yet:
//
//   - "gcloud projects create" can exit non-zero with the project made: its
//     wait ends after 5 minutes, a read of its operation can fail, and it
//     sends a dropped request again and then meets its own project, which it
//     reports as "already in use by another project". So the block never
//     decides by that command's exit code or words: after a failure it reads
//     the project's state.
//   - "gcloud billing projects link" exits 0 whether or not billing is then
//     enabled, as it is not under a closed account. The block waits until
//     the project's billing reads True. By public reports, linking a project
//     again to the account it is already linked to is refused when that
//     account is full, so the block links only where a read just before says
//     another account, or none, or where this paste has just made the
//     project, which has none. A project whose billing is enabled by then
//     keeps its account, whatever was picked: the question was for a project
//     without billing, and a read that failed, or another paste, stood behind
//     it.
//   - "gcloud billing accounts list" names the accounts the human can see,
//     not those they may link. A refused link keeps the project, and the
//     block pasted again asks for the account again.
//   - A project that does not exist and one of another account are refused
//     in the same words, so a describe that fails is neither: the block goes
//     on to its question and its create.
//   - By gcloud's source, all of these run with no project of the human's
//     own: it sends no quota project for them, unless one is set by hand in
//     its configuration.
const newProjectFuncs = `project_active() {
  gcloud projects describe "$PROJECT" --format='value(lifecycleState)' --quiet </dev/null >"$STATE" 2>/dev/null && grep -qxF -e ACTIVE "$STATE"
}
billing_read() {
  gcloud billing projects describe "$PROJECT" --format='value(billingEnabled,billingAccountName)' --quiet </dev/null >"$STATE" 2>/dev/null
}
billing_on() {
  billing_read && grep -q -e "^True$TAB" "$STATE"
}
billing_linked() {
  billing_read && [ "$(cut -f 2 "$STATE")" = "billingAccounts/$BILLING" ]
}
link_billing() {
  : >"$OUT"
  billing_linked || grep -q -e "^True$TAB" "$STATE" || { { [ -s "$STATE" ] || [ "$NEW" = made ]; } && gcloud billing projects link "$PROJECT" --billing-account="$BILLING" --quiet </dev/null >"$OUT" 2>&1; }
}
accounts_read() {
  gcloud iam service-accounts list --project="$PROJECT" --format='value(email)' --quiet </dev/null >"$ACCTS" 2>/dev/null
}`

// The new head's questions: whether the project is still to be made, and
// whether one billing account is shown or several. With several the answer
// is a number, which picks the account; with one it is y.
const (
	newProjectQuestion     = "Make this new project, link it to the billing account above, and create a workload identity pool, its providers, three service accounts and their roles in it?"
	newProjectPickQuestion = "Make this new project, link it to the billing account whose number you type, and create a workload identity pool, its providers, three service accounts and their roles in it?"
	linkQuestion           = "Link this project to the billing account above, and create a workload identity pool, its providers, three service accounts and their roles in it?"
	linkPickQuestion       = "Link this project to the billing account whose number you type, and create a workload identity pool, its providers, three service accounts and their roles in it?"
)

// newProjectTemps are the new head's temporary files, beside setupTemps: the
// answer of the read that was last made, and the billing accounts shown.
var newProjectTemps = []string{"STATE", "BILL"}

// defaultAPIs is what Google turns on in every project its console makes. A
// project gcloud makes gets it from a second call inside its create, which
// can fail once the project is made; so the block's create leaves it out,
// and the block enables it with the other APIs, each retried.
const defaultAPIs = "cloudapis.googleapis.com"

// billingAwk keeps the lines of gcloud's list whose first field has a
// billing account ID's shape, three groups of six, and takes out of the name
// after it every control byte, C1's in UTF-8 included, and the characters that
// are not seen but reorder or hide others (U+200B to U+200F, U+2028 to U+202E,
// U+2060 to U+206F): another human chose it, and the block prints it on the
// terminal. A name's line break makes a line of its own, which is dropped,
// unless it reads as an account itself: the ID shown beside a number is the
// one that is linked, whatever the name says.
var billingAwk = `LC_ALL=C awk -F '\t' '{
  id = $1
  if (id !~ /^` + billingGroup + `-` + billingGroup + `-` + billingGroup + `$/) next
  sub(/^[^\t]*\t?/, "")
  gsub(/\302[\200-\237]/, "")
  gsub(/\342\200[\213-\217\250-\256]/, "")
  gsub(/\342\201[\240-\257]/, "")
  gsub(/[\001-\037\177]/, "")
  print id "\t" $0
}' "$STATE" >"$BILL"`

// billingGroup is one group of a billing account's ID. Google calls the ID
// alphanumeric; those seen are hexadecimal. It is written out because mawk,
// Cloud Shell's awk, reads no {6}.
var billingGroup = strings.Repeat("[0-9A-Z]", 6)

// SetupNewProject is Setup for a project the block makes itself: inst's
// project is an ID farcast drew, which no project has yet. It reads the
// project first, so a paste after one that stopped keeps what that one made:
//
//   - no such project: it shows the open billing accounts the human can see,
//     asks once, naming the project, its billing link and the setup, then
//     makes the project, links it, and waits until its billing is enabled;
//   - the project without billing: the same, but it is not made again;
//   - the project with billing: Setup's own question alone.
//
// Any other answer than y, or with several accounts one of their numbers,
// changes nothing. It then goes on as Setup does, waiting longer where a
// project just made may not be ready: its APIs, its first reads and its pool.
// Every other renderer is as it is for a project the human named: a teardown
// leaves the project.
func SetupNewProject(inst Instance, dev Device) (Block, error) {
	return setup(inst, dev, true)
}

// newProject is the new head, in place of open's question. Its question
// stays inside this one if: a shell reads a whole if before it runs any of it,
// so where the block is pasted once more while the first paste waits for its
// answer, no line of it can be taken for the answer and the rest then run.
func (s *script) newProject() {
	s.line(newProjectFuncs)
	s.line(`echo 'Reading the project and its billing. Type nothing until a question is asked.'`)
	s.line(`BILLING=''`)
	s.line(`NEW=yes`)
	s.line(`LINKED=no`)
	s.line(`if gcloud projects describe "$PROJECT" --format='value(lifecycleState)' --quiet </dev/null >"$STATE" 2>/dev/null; then`)
	s.line(`  if grep -qxF -e ACTIVE "$STATE"; then`)
	s.line(`    NEW=no`)
	s.line(`    echo 'project: exists'`)
	s.line(`  else`)
	s.line(`    echo 'project: shut down. For about 30 days its owner can restore it in the console, then paste this block again; otherwise remove this install and start another, which draws another ID. Nothing was changed.'`)
	s.line(`    exit 1`)
	s.line(`  fi`)
	s.line(`  if ! retry billing_read; then`)
	s.line(`    echo 'billing: not read. Nothing was changed: paste this block again.'`)
	s.line(`    exit 1`)
	s.line(`  fi`)
	s.line(`  if grep -q -e "^True$TAB" "$STATE"; then`)
	s.line(`    LINKED=yes`)
	s.line(`    echo 'billing: enabled'`)
	s.line(`  fi`)
	s.line(`fi`)
	s.line(`if [ "$LINKED" = yes ]; then`)
	s.ask("  ", setupQuestion, nothingChanged)
	s.line(`else`)
	s.pickBilling()
	s.makeProject()
	s.linkBilling()
	s.line(`fi`)
}

// nothingChanged is what a block's no prints before it has changed anything.
const nothingChanged = "Nothing was changed."

// pickBilling shows the open billing accounts and asks the head's one
// question, which leaves the account in $BILLING. It changes nothing.
func (s *script) pickBilling() {
	s.line(`  if ! gcloud billing accounts list --filter=open=true --format='value(name.basename(),displayName)' --quiet </dev/null >"$STATE" 2>/dev/null; then`)
	s.line(`    echo 'billing accounts: not read. Nothing was changed: check the account Cloud Shell is signed in with, allow Cloud Shell if it asks, then paste this block again.'`)
	s.line(`    exit 1`)
	s.line(`  fi`)
	s.line(`  `, billingAwk)
	s.line(`  COUNT="$(awk 'END { print NR }' "$BILL")"`)
	s.line(`  if [ "$COUNT" = 0 ] && [ -s "$STATE" ]; then`)
	s.line(`    echo 'billing accounts: the list was not understood. Nothing was changed: remove this install and start another in a project you already have.'`)
	s.line(`    exit 1`)
	s.line(`  fi`)
	s.line(`  if [ "$COUNT" = 0 ]; then`)
	s.line(`    echo 'billing accounts: no open one that this account can see. Nothing was changed: check the account Cloud Shell is signed in with. If it is the right one, set up billing in the console, or in a company ask whoever runs its billing. Then paste this block again.'`)
	s.line(`    exit 1`)
	s.line(`  fi`)
	s.line(`  echo`)
	s.line(`  if [ "$COUNT" = 1 ]; then`)
	s.line(`    echo 'The billing account:'`)
	s.line(`    awk -F '\t' '{ printf "  %s (%s)\n", ($2 == "" ? "no name" : $2), $1 }' "$BILL"`)
	s.line(`    if [ "$NEW" = yes ]; then`)
	s.ask("      ", newProjectQuestion, nothingChanged)
	s.line(`    else`)
	s.ask("      ", linkQuestion, nothingChanged)
	s.line(`    fi`)
	s.line(`    ANSWER=1`)
	s.line(`  else`)
	s.line(`    echo 'The billing accounts:'`)
	s.line(`    awk -F '\t' '{ printf "  %d. %s (%s)\n", NR, ($2 == "" ? "no name" : $2), $1 }' "$BILL"`)
	s.line(`    if [ "$NEW" = yes ]; then`)
	s.askNumber("      ", newProjectPickQuestion)
	s.line(`    else`)
	s.askNumber("      ", linkPickQuestion)
	s.line(`    fi`)
	s.line(`  fi`)
	// The answer is compared with each line's number as text, so "01" and
	// "1e0" are no answers.
	s.line(`  BILLING="$(ANSWER="$ANSWER" awk -F '\t' '(NR "") == ENVIRON["ANSWER"] { print $1 }' "$BILL")"`)
	s.line(`  [ -n "$BILLING" ] || { echo '`, s.fixed(nothingChanged), `' >&2; exit 1; }`)
}

// askNumber is ask for a choice among $COUNT: it reads the answer, and the
// lines after it take it or stop the block.
func (s *script) askNumber(indent, question string) {
	s.line(indent, "printf '", s.fixed(question), " (project %s) [1-%s/N] ' \"$PROJECT\" \"$COUNT\" ", TerminalOut)
	s.line(indent, "read -r ANSWER ", TerminalIn)
}

// makeProject makes the project where there is none, with no name of its
// own, which is then its ID, no label and no parent: Google puts it in the
// organization of the human's account, if it has one. A failure is one only
// if the project does not read active in the next minute, and even then the
// project may still come: the block says what this paste did, not that there
// is no project.
func (s *script) makeProject() {
	s.line(`  if [ "$NEW" = yes ]; then`)
	s.line(`    echo 'project: being created'`)
	s.line(`    if gcloud projects create "$PROJECT" --no-enable-cloud-apis --quiet </dev/null >"$OUT" 2>&1; then`)
	s.line(`      echo 'project: created'`)
	s.line(`      NEW=made`)
	s.line(`    elif echo 'project: its create reported a failure; looking for it, for about a minute' && retry project_active; then`)
	s.line(`      echo 'project: found'`)
	s.line(`    else`)
	s.refusedFor("      ", "project", projectRefusals,
		"its create failed, and the message names no cause this block knows. Google may still be making it: paste this block again in a few minutes")
	s.line(`      [ -z "$P" ] || echo 'Ask an administrator about that policy, or remove this install and start another in a project you already have.'`)
	s.line(`      echo 'Stopped: this account does not find the project. This paste linked nothing to billing and set nothing up.'`)
	s.line(`      exit 1`)
	s.line(`    fi`)
	s.line(`  fi`)
}

// refusal is words a refusal's message may hold, and what the block says of
// them: what is wrong and what to do, never the message, which names the
// human's account.
type refusal struct{ pattern, says string }

// refusedFor says why label was refused, in one line: the policies the
// message in $OUT names, or else the first of causes it matches, or else
// unknown. refused is called for the policies' names alone ($P): of a cause
// it would say that the message names no policy, and of a billing link that
// it names billing, which gcloud's own command name always does.
func (s *script) refusedFor(indent, label string, causes []refusal, unknown string) {
	label = s.fixed(label)
	s.line(indent, `refused '`, label, `' >/dev/null`)
	s.line(indent, `if [ -n "$P" ]; then`)
	s.line(indent, `  echo "`, label, `: refused by policy: $P"`)
	for _, c := range causes {
		s.line(indent, `elif grep -qiE -e '`, c.pattern, `' "$OUT"; then`)
		s.line(indent, `  echo '`, label, `: refused; `, s.fixed(c.says), `'`)
	}
	s.line(indent, `else`)
	s.line(indent, `  echo '`, label, `: `, s.fixed(unknown), `'`)
	s.line(indent, `fi`)
}

// termsRefusal is Google's refusal of an account that has not accepted its
// terms. It may come at the project's create, or only at its first API
// (enableAPIs).
var termsRefusal = refusal{"terms of service|TOS_NOT_ACCEPTED", "the terms of Google Cloud are not accepted yet. Open the console once with this account, accept them, then paste this block again"}

// projectRefusals are the causes of a refused create that Google's message
// is known to tell apart, the first that matches said: the ID (gcloud's own
// words), the quota and the terms (public reports), a word in the ID that
// Google's list of examples does not name, and a permission, which a policy
// may be behind. A drawn ID meets no other project by chance: one that is
// taken is almost always this very project, made by a paste before.
var projectRefusals = []refusal{
	{"already in use|already exists", "the ID is taken. It may be this project, still being made, or made while Cloud Shell was signed in with another account of yours. Check the account, and paste this block again in a few minutes. If it stops here again, remove this install and start another, which draws another ID"},
	{"project quota", "this account has as many projects as Google allows it; one that is shut down still counts for about 30 days. Ask Google for more, or remove this install and start another in a project you already have"},
	termsRefusal,
	{"INVALID_ARGUMENT", "Google does not accept this ID. Remove this install and start another, which draws another ID"},
	{"PERMISSION_DENIED|does not have permission", "this account may not make a project where Google puts a new one, or a policy stops it. Ask an administrator to allow it, or remove this install and start another in a project you already have"},
}

// linkRefusals are the same for a refused billing link. Google's message
// for one names the project and not the billing account, and is the same where
// the project is what it does not know yet, so the second is said as likely.
var linkRefusals = []refusal{
	{"billing quota", "that billing account holds as many projects as Google allows it. Disable billing on a project you no longer use, or ask Google for more"},
	{"PERMISSION_DENIED|does not have permission", "most likely this account may not use that billing account. Whoever runs it can give this account the Billing Account User role. A project made a moment ago may also not be known everywhere at Google yet"},
}

// linkBilling links the project to $BILLING, unless it reads as linked to it
// or its billing is enabled already, and waits until its billing is enabled. A
// refusal keeps the project and the link it had, and the block pasted again
// asks again. Where every read of the billing fails, nothing may have been
// tried, or a link may stand unseen, and the line for an unknown cause says no
// more than that. The project may hold a whole setup by then, whose billing
// account was closed since, so what stops here says only that this paste put
// nothing of it there.
func (s *script) linkBilling() {
	s.line(`  echo 'billing link: being made'`)
	s.line(`  if retry link_billing || billing_linked; then`)
	s.line(`    if grep -q -e "^True$TAB" "$STATE" && [ "$(cut -f 2 "$STATE")" != "billingAccounts/$BILLING" ]; then`)
	s.line(`      echo 'billing link: not made. Billing is enabled already, with another billing account, which is kept: change it in the console if another is to pay'`)
	s.line(`    else`)
	s.line(`      echo 'billing link: made'`)
	s.line(`      echo 'billing: waiting for Google to enable it, for about 4 minutes at most'`)
	s.line(`    fi`)
	s.line(`  else`)
	s.refusedFor("    ", "billing link", linkRefusals,
		"not seen as made, and Google gave no cause this block knows. It may pass: paste this block again in a few minutes")
	s.line(`    echo 'Stopped: the project stays, and this paste put nothing of the setup in it. Paste this block again once that is put right, or to pick another billing account where several are listed.'`)
	s.line(`    exit 1`)
	s.line(`  fi`)
	s.line(`  if retry_slow billing_on; then`)
	s.line(`    echo 'billing: enabled'`)
	s.line(`  else`)
	s.line(`    echo 'billing: linked, but not seen as enabled. Google may need longer, or that billing account is closed or suspended.'`)
	s.line(`    echo 'Stopped: the project stays, and this paste put nothing of the setup in it. Paste this block again in a few minutes.'`)
	s.line(`    exit 1`)
	s.line(`  fi`)
}
