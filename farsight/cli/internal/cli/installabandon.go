package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
)

// install --abandon (ADR 0024 M3b.14; D7; R18c, R16): a pending install's
// teardown, printed before this machine's keys for it are erased and its
// entry removed. It imports neither devicekey nor setupblock: the store it
// erases is opened, and the block rendered, by installsetup.go.
//
// The order (C19): the checks; the block, rendered from pending.yaml and
// the anchors that read, whatever the mode (H7); the answer, a terminal's
// yes, --yes, or --confirm once the plan is still the one confirmed
// (installabandonplan.go), --plan ending here; the entry read again, so an
// abandon that waited at its question while another farcast handed the
// install off prints nothing (H5); the print, its error checked; the erase;
// the entry's removal; and a last look for a record, which another
// farcast's hand-off would have made while this one ran.
//
// The abandon holds the name's lock (holdRun) from its answer on, which under
// --yes and --confirm is before the checks. So no install that farcast is at
// work on is abandoned, and none is handed off between the entry's second
// reading and its removal. The last look stays for a system with no lock.

// The abandon's texts (§2.8). None names an ID, an email, a number, the
// project or an absolute path: the block alone names the setup's objects,
// and it goes to stdout alone, in the result.
const (
	msgAbandonNoPending = "instance %q has no pending install on this machine; nothing was removed"
	msgAbandonRecorded  = "instance %q is recorded on this machine, and --abandon acts on a pending install alone; nothing was removed: " +
		"'farcast release %s' releases it, and deletes nothing in the cloud where its install stopped before it asked for a cluster"
	msgAbandonDeviceAdd  = "instance %q's pending entry is a device add; 'farcast device add %s --abandon' removes it, from M3b.16; nothing was removed"
	msgAbandonUnreadable = "instance %q's pending install cannot be read (%v), so its teardown block cannot be printed; nothing was removed: " +
		"restore its pending.yaml, or remove pending/%s/ under the config directory by hand, and what its setup made in Google in the console"
	msgAbandonUnsafe     = "instance %q's pending install is not safe to read (%s); nothing was removed"
	msgAbandonUnrendered = "instance %q's teardown block could not be rendered from its pending install; nothing was removed"
	msgAbandonNeedsYes   = "refusing to abandon without confirmation; pass --yes" + consentSuffix
	msgAbandonRaced      = "instance %q's pending install changed while the question waited, in another farcast; nothing was printed or removed: " +
		"'farcast instances' shows what it is now, and 'farcast install --name %s --abandon' asks again"
	// msgAbandonMoved is msgAbandonRaced under --confirm, which asks nothing.
	msgAbandonMoved = "instance %q's pending install changed after its plan was compared, in another farcast; nothing was printed or removed: " +
		"'farcast instances' shows what it is now, and 'farcast install --name %s --abandon --plan' plans it again"
	msgAbandonNotPrinted = "instance %q's teardown block could not be written to standard output; nothing was removed: " +
		"run 'farcast install --name %s --abandon' again"
	msgAbandonRacedAfter = "instance %q's install was handed off to its record by another farcast while this abandon ran: " +
		"do not paste the block printed above, which deletes the accounts the record's instance uses; " +
		"'farcast release %s' releases the instance and prints its own block"
	msgAbandonLeft = "warning: pending install %q's teardown block was printed, and its files on this machine were not all removed (%s): " +
		"'farcast install --name %s --abandon' removes them; paste the block printed above"

	// The question, on stderr, then abandonPrompt: by whether a block is
	// printed after it, none because the setup was never shown, or none
	// because pending.yaml is gone.
	msgAbandonQuestion = "Abandon pending install %q: this erases this machine's keys for it and removes it. What its setup made in Google stays, " +
		"the service accounts holding their roles and any key made for them, until a paste of the block printed after this ends \"Teardown complete.\""
	// msgAbandonQuestionProject is added to msgAbandonQuestion where the
	// setup makes the project: that stays after the paste too.
	msgAbandonQuestionProject = " The project the setup makes stays even then: no block removes it."
	msgAbandonQuestionNoBlock = "Abandon pending install %q: this erases this machine's keys for it and removes it. " +
		"Its setup was never shown, so nothing of it is in Google."
	msgAbandonQuestionNoYaml = "Abandon pending install %q: this erases this machine's keys for it and removes it. " +
		"Its pending.yaml is gone, so no block can be printed."
	abandonPrompt = "Abandon it?"

	// The human result's lines.
	msgAbandonTeardown = "  teardown:    paste the block below into Cloud Shell as a project Owner (sha256 %s), and keep it until a paste of it " +
		"ends \"Teardown complete.\": the pending install is removed, so farcast cannot print it again"
	// msgAbandonProject is right above msgAbandonTeardown where the setup
	// makes the project (2026-12-24). A paste of it may have stopped before the
	// project, or before its billing, so it claims neither. The shutdown is
	// said to come after the block, which can read nothing in a project that is
	// shut down and so never ends complete there.
	msgAbandonProject = "  project:     the setup makes its own project, and the block below does not remove it: it stays, linked to billing if the setup linked it, " +
		"until you shut it down in the console, after you paste the block (IAM and admin, Settings, Shut down), which deletes it and everything in it after about 30 days. " +
		"If the setup never made it, or stopped before it enabled anything there, the block, pasted as the account that pasted the setup, " +
		"stops before it removes anything, because it has nothing to remove; a project that was made still stays until you shut it down"
	msgAbandonPartial = "  keys:        this machine's keys for it were not whole, so the block below may keep its pool and some of its providers " +
		"in Google; if an earlier abandon of it printed a block, paste that one instead"
	msgAbandonNoBlock    = "  teardown:    none: its setup was never shown, so nothing of it is in Google"
	msgAbandonNoYamlKeys = "  teardown:    none: its pending.yaml was gone, and with it the IDs a block needs; this machine's keys for it were erased, " +
		"and whatever its setup made in Google is removed in the console; if it was begun with --new-project, that may include a project of its own, " +
		"with a random ID and perhaps linked to billing, which you shut down there"
	// msgAbandonNoYaml is an entry with no pending.yaml and nothing else to
	// erase: an install that stopped as it began leaves one, and so does an
	// abandon that stopped after it printed its block (B87).
	msgAbandonNoYaml = "  teardown:    none: its pending.yaml was gone, and with it the IDs a block needs; if an earlier abandon of it printed a block, " +
		"paste that one, and otherwise remove in the console whatever its setup made in Google"
	msgAbandonKeyFile = "  key file:    if you made the writer account's key, delete the file you downloaded; the block deletes the account, and its keys with it"
)

// abandonAfterPrint is nil outside the package's tests, which set it to act
// between the abandon's print and its erase: another farcast's hand-off
// landing there (H5's post-removal check). abandonAfterCompare is as nil,
// and acts between --confirm's comparison and the entry's re-read.
var abandonAfterPrint, abandonAfterCompare func()

// installAbandonResult is install --abandon's result: the instance, that it
// was abandoned, the teardown block where one could have been shown, and
// whether this machine's keys for it were whole (Partial: the block keeps
// what the roles that did not read made). The block goes last in the human
// form, at column 0. Where there is none, NoTeardown says why in the plan's
// words (plan.TeardownNeverShown, plan.TeardownIDsGone), so a reader of the
// JSON tells "nothing is in Google" from "remove it in the console".
type installAbandonResult struct {
	installDocument
	Name      string           `json:"name"`
	Abandoned bool             `json:"abandoned"`
	Teardown  *releaseTeardown `json:"teardown,omitempty"`
	Partial   bool             `json:"partial,omitempty"`
	// NoTeardown is "" with a teardown.
	NoTeardown string `json:"no_teardown,omitempty"`
	// GoogleMadeKey is fallback 3's: the writer account's key may have been
	// downloaded, and that file is the human's to delete.
	GoogleMadeKey bool `json:"google_made_key,omitempty"`
	// noYamlKeys is an entry whose pending.yaml was gone beside keys or a
	// Google-made key, which were erased with no block.
	noYamlKeys bool
}

// Human writes the result into a buffer and then to w at once, and returns
// that write's error: a block that did not reach w is not one the abandon
// may erase the keys after.
func (r installAbandonResult) Human(w io.Writer) error {
	b := &strings.Builder{}
	fprintf(b, "✓ pending install %q abandoned\n", r.Name)
	switch {
	case r.Teardown != nil:
		if r.Partial {
			fprintln(b, msgAbandonPartial)
		}
		if r.GoogleMadeKey {
			fprintln(b, msgAbandonKeyFile)
		}
		if r.Teardown.ownProject {
			fprintln(b, msgAbandonProject)
		}
		fprintf(b, msgAbandonTeardown+"\n", r.Teardown.SHA256)
		b.WriteString(r.Teardown.Block)
	case r.noYamlKeys:
		fprintln(b, msgAbandonNoYamlKeys)
	case r.NoTeardown == plan.TeardownIDsGone:
		fprintln(b, msgAbandonNoYaml)
	default:
		fprintln(b, msgAbandonNoBlock)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// runAbandon abandons instance name's pending install (§2.5): install's
// Run calls it for --abandon, with the run's answer m and, under --confirm,
// its digest. It acts on a pending install alone, never on a record
// (release's) or a device add (device add's), and asks first: a terminal's
// yes, or --yes. --plan prints what it would do and changes nothing, and
// --confirm does it, asking nothing, only if the plan computed again from
// the entry it holds has that digest (installabandonplan.go); neither needs
// a terminal. -o json needs one of the three.
// It prints the setup's teardown, the exact block of what its setup made,
// read whatever the mode (H7), before it erases this machine's keys for the
// install and removes its entry, and prints none where the setup was never
// shown. An entry whose pending.yaml is gone is erased and removed with no
// block; one whose pending.yaml cannot be read is refused with nothing
// removed, as it holds the only copy of the IDs a block needs. A failure
// after the print is a warning, exit 0, but another farcast's hand-off
// found after a failed erase or after the removal, which is an error naming
// release. The store it erases is opened in the entry through a root the
// abandon holds from its checks on, so the erase never follows a symbolic
// link put at pending/<name> after them, and the entry's removal is handed
// that root (RemovePendingIn), so it removes that entry or nothing, never
// another directory renamed to pending/<name> after them.
func runAbandon(ctx context.Context, env *Env, name string, m consentMode, digest string) error {
	dir := env.ConfigDir
	if m == consentYes || m == consentConfirm {
		done, err := env.holdRun(name)
		if err != nil {
			return err
		}
		defer done()
	}
	// 1. The checks.
	if err := dir.PendingOnly(name); err != nil {
		return abandonCheckRefused(name, err)
	}
	// The entry, opened once, through handles on the real pending/ and
	// pending/<name>/ (H7): the store's anchors and its erase act on the
	// directory these checks saw, whatever another account that can write a
	// widened pending/ puts at pending/<name> later.
	entry, err := dir.OpenPendingEntryToRemove(name)
	if err != nil {
		return abandonCheckRefused(name, err)
	}
	defer func() { _ = entry.Close() }()
	// 2. The read.
	p, err := dir.LoadPendingToRemove(name)
	noYaml := false
	switch {
	case err == nil:
		if p.Kind != config.PendingInstall {
			return withKind(kindInstallState, fmt.Errorf(msgAbandonDeviceAdd, name, name))
		}
	case errors.Is(err, config.ErrNoPending):
		return withKind(kindNotFound, fmt.Errorf(msgAbandonNoPending, name))
	case pendingUnrecorded(err):
		noYaml = true
	default:
		return withKind(kindRecordUnreadable, fmt.Errorf(msgAbandonUnreadable, name, pendingError(name, err), name))
	}
	store, present, err := openPendingStoreToRemove(dir, name, entry)
	if err != nil {
		return withKind(kindRecordUnreadable, fmt.Errorf(msgAbandonUnsafe, name, localWords(err)))
	}
	keyFile, err := dir.PendingCredentialsExist(name)
	if err != nil {
		return withKind(kindRecordUnreadable, fmt.Errorf(msgAbandonUnsafe, name, localWords(err)))
	}

	// 3. The block (C19, H7): always on fallback 3, and on the certificate
	// route unless the entry is at keys_made with no store, whose setup was
	// never printed.
	res := installAbandonResult{installDocument: installDocumentOf(installAbandonKind), Name: name, Abandoned: true}
	question := msgAbandonQuestion
	switch {
	case noYaml:
		res.NoTeardown, res.noYamlKeys = plan.TeardownIDsGone, present || keyFile
		question = msgAbandonQuestionNoYaml
	case p.Route == config.RouteCertificate && !present && p.State == config.PendingKeysMade:
		res.NoTeardown = plan.TeardownNeverShown
		question = msgAbandonQuestionNoBlock
	case p.Route == config.RouteCertificate:
		roles := removalRoles(store)
		res.Partial = len(roles) < 2
		if res.Teardown, err = renderAbandon(p, roles); err != nil {
			return err
		}
		if res.Teardown.ownProject {
			question += msgAbandonQuestionProject
		}
	default:
		res.GoogleMadeKey = p.Route == config.RouteGoogleMadeKey
		if res.Teardown, err = renderAbandon(p, nil); err != nil {
			return err
		}
	}

	// 4. The answer: the plan, printed or compared with the one confirmed;
	// or --yes; or the question.
	switch m {
	case consentPlan, consentConfirm:
		b := abandonPlan(name, p, res, abandonErases(store, keyFile))
		if m == consentPlan {
			return printPlan(env, b, abandonNow())
		}
		if err := confirmPlan(b, digest); err != nil {
			return err
		}
		if abandonAfterCompare != nil {
			abandonAfterCompare()
		}
	case consentYes:
	default:
		if !isInteractive(env) {
			return usagef(msgAbandonNeedsYes)
		}
		fprintf(env.Err, question+"\n", name)
		ok, err := newPrompter(env.In, env.Err).until(ctx).yesNo(abandonPrompt)
		if err != nil {
			return err
		}
		if !ok {
			fprintln(env.Err, "Aborted.")
			return nil
		}
		done, err := env.holdRun(name)
		if err != nil {
			return err
		}
		defer done()
	}

	// 5. The entry read again (H5): a record, no entry, or an entry that is
	// not the one the block was rendered from, is another farcast's, and
	// nothing is printed or removed; and so is a pending/<name> that is no
	// longer the directory the abandon holds, another put in its place.
	if !sameAbandonEntry(dir, name, p, noYaml, entry) {
		raced := msgAbandonRaced
		if m == consentConfirm {
			raced = msgAbandonMoved
		}
		return withKind(kindInstallState, fmt.Errorf(raced, name, name))
	}

	// 6. The print, before anything is removed, so a rerun prints the same.
	if err := env.Printer.Print(res); err != nil {
		return fmt.Errorf(msgAbandonNotPrinted, name, name)
	}
	if abandonAfterPrint != nil {
		abandonAfterPrint()
	}

	// 7. The erase, then the entry's removal. An erase that failed keeps
	// pending.yaml, so a rerun prints the block of the anchors left; but it
	// meets step 8's look first: a hand-off's rename of identity/ inside the
	// erase fails it with the record already saved and the keys whole. The
	// removal acts on the entry the abandon holds alone (RemovePendingIn):
	// another directory put at pending/<name> since step 5, another pending
	// entry renamed there included, is refused with nothing of it removed,
	// and what is left of the held entry stays, a warning.
	if present {
		if err := store.Erase(); err != nil {
			if handedOffAfterPrint(dir, name) {
				return withKind(kindInstallState, fmt.Errorf(msgAbandonRacedAfter, name, name))
			}
			sayAbandonLeft(env, name, leftKeysAndEntry, err)
			return nil
		}
	}
	rmErr := dir.RemovePendingIn(name, entry)

	// 8. A record now, or an entry already gone, is another farcast's
	// hand-off, whose instance the printed block would tear down.
	if errors.Is(rmErr, config.ErrNoPending) || recordOnDisk(dir, name) {
		return withKind(kindInstallState, fmt.Errorf(msgAbandonRacedAfter, name, name))
	}
	if rmErr != nil {
		sayAbandonLeft(env, name, leftEntry, rmErr)
	}
	return nil
}

// What a command that printed its block left on this machine, as its
// warning's left says it: of an abandon, the keys, whole or in part, and the
// entry they were kept for (B213), or the entry alone, its keys erased; of a
// release, the instance's record, everything else erased.
const (
	leftKeysAndEntry = "keys_and_entry"
	leftEntry        = "entry"
	leftRecord       = "record"
)

// sayAbandonLeft warns that err kept left on this machine: in words, or
// under --events by its code.
func sayAbandonLeft(env *Env, name, left string, err error) {
	if env.Events != nil {
		env.Events.warn(warnFilesLeft, warningOf{left: left})
		return
	}
	fprintf(env.Err, msgAbandonLeft+"\n", name, localWords(err), name)
}

// abandonCheckRefused is PendingOnly's refusal of name as the abandon says
// it: no pending install, a record (release's, or a hand-off's that
// --coordinates finishes), or a pending path that is a symbolic link or not
// a directory, in fixed words (localWords). A caller reads which by its
// kind: not_found, install_state or record_unreadable.
func abandonCheckRefused(name string, err error) error {
	switch {
	case errors.Is(err, config.ErrNoPending):
		return withKind(kindNotFound, fmt.Errorf(msgAbandonNoPending, name))
	case errors.Is(err, config.ErrInstanceRecorded):
		return withKind(kindInstallState, fmt.Errorf(msgAbandonRecorded, name, name))
	}
	return withKind(kindRecordUnreadable, fmt.Errorf(msgAbandonUnsafe, name, localWords(err)))
}

// sameAbandonEntry reports whether name's pending entry is still the one
// the abandon read before its answer (H5): no record beside it,
// pending.yaml as it was, field for field, or still gone where it was gone,
// and, looked at last, pending/<name> still the directory entry, the
// abandon's root, is on (heldEntryHere; ADR 0024 M3b.14, fix round 2). On a
// pending/ other accounts can write (H7), another directory put in its
// place, a copy of the entry's pending.yaml in it or not, is not the entry
// whose keys the abandon erases and whose block it prints.
func sameAbandonEntry(dir config.Dir, name string, before *config.Pending, noYaml bool, entry *os.Root) bool {
	if dir.PendingOnly(name) != nil {
		return false
	}
	now, err := dir.LoadPendingToRemove(name)
	switch {
	case noYaml:
		if !pendingUnrecorded(err) {
			return false
		}
	case err != nil || !sameEntry(now, before):
		return false
	}
	return heldEntryHere(dir, name, entry)
}

// heldEntryHere reports whether pending/<name>, read by Lstat, is a real
// directory and the one entry, the abandon's root on its entry, is on
// (os.SameFile). A symbolic link there, anything but a directory, nothing,
// and a root that cannot be read are false.
func heldEntryHere(dir config.Dir, name string, entry *os.Root) bool {
	fi, err := os.Lstat(filepath.Join(dir.PendingDir(), name))
	if err != nil || !fi.IsDir() {
		return false
	}
	held, err := entry.Stat(".")
	return err == nil && os.SameFile(fi, held)
}

// handedOffAfterPrint is step 8's look made after an erase that failed
// (§2.5; H5): name has a record on this machine now (recordOnDisk), or its
// pending entry is gone (PendingOnly's ErrNoPending). Either is another
// farcast's work since the print, and its instance is what the printed block
// would tear down. AdoptPending saves the record before it moves identity/,
// so a hand-off whose move broke the erase has saved it already.
func handedOffAfterPrint(dir config.Dir, name string) bool {
	return recordOnDisk(dir, name) || errors.Is(dir.PendingOnly(name), config.ErrNoPending)
}

// recordOnDisk reports whether name has a record on this machine now:
// anything at instances/<name>/metadata.yaml, a file CheckInstanceRecordFile
// passes or anything it refuses. A stat that fails otherwise is taken as a
// record: the abandon then says not to paste its block.
func recordOnDisk(dir config.Dir, name string) bool {
	if dir.CheckInstanceRecordFile(name) != nil {
		return true
	}
	_, err := os.Lstat(filepath.Join(dir.InstancePath(name), "metadata.yaml"))
	return !errors.Is(err, fs.ErrNotExist)
}
