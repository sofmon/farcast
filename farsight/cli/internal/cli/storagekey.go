package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sofmon/farcast/datasphere"
	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
)

// `farcast storage key` — the instance's storage keyring.
//
// This is the CLI's only third level, and it earns it because the noun
// changes. ls/cp/rm/usage address objects in a bucket; these verbs address the
// file whose loss is the permanent loss of every one of them. Flattening them
// would seat a keyring verb next to `storage rm` in the same tab-completion
// neighbourhood, and `storage rotate` would read as though it rotated data.

// rotationScopeWarning is what `key rotate` and `key rekey` must say, because
// an operator who believes rotation undoes a compromise has been actively
// misled by a command that looked like it helped.
const rotationScopeWarning = `Rotation is nonce hygiene and keyring retirement, NOT compromise recovery:
  - data and names already stored under a compromised key stay exposed to
    whoever captured the ciphertext; no rotation or sweep recovers that
  - future data is protected once the cloud credentials are rotated too
  - names stay exposed until name-key rotation exists`

func newStorageKeyCommand() Command {
	subs := NewRegistry()
	subs.Register(&keyListCommand{})
	subs.Register(&keyExportCommand{})
	subs.Register(&keyImportCommand{})
	subs.Register(&keyRotateCommand{})
	subs.Register(&keyRekeyCommand{})
	subs.Register(&keyPinCommand{})
	return &group{
		name:     "key",
		synopsis: "Manage the instance's storage keyring",
		subs:     subs,
		usage: `
Usage: farcast storage key <list|export|import|rotate|rekey|pin> <instance> [flags]

The instance's storage keyring lives at <instance>/datasphere/keys.yaml, beside
the data-plane CA key. Losing it is the permanent, unrecoverable loss of every
object in the bucket — FarCast keeps no copy anywhere, by design.

Subcommands:
  list     Show the key ids the keyring holds
  export   Write a passphrase-armored copy
  import   Merge an armored copy into the live keyring
  rotate   Add a new key-encryption key and make it active
  rekey    Rewrite stored objects under the active key-encryption key
  pin      Write the in-cluster key pin from this keyring

The supported backup is the one you already owe the CA key: copy the instance
directory offline. export is for the case that does not cover — moving a
keyring between machines, where the file is in transit through somewhere
neither end controls.`,
	}
}

// keyringOf loads an instance's keyring without touching the cloud. The key
// verbs that do not need a bucket must not require one to be reachable.
func keyringOf(env *Env, instance string) (datasphere.Keyring, error) {
	k, _, err := keyringAndBytesOf(env, instance)
	return k, err
}

// instanceKeyringExists is config's InstanceKeyringExists for a command
// that refuses its error (ADR 0024 M3b.8): a stat of the instance's
// keys.yaml that failed for another reason than its absence is refused in
// fixed words naming the instance and the file relative to it, with the
// system's error alone (msgKeyringUnchecked), never os.Stat's own text,
// which quotes the absolute path and with it this machine's home
// directory. The kind is internal, as the stat's own error's was.
func instanceKeyringExists(env *Env, instance string) (bool, error) {
	exists, err := env.ConfigDir.InstanceKeyringExists(instance)
	if err == nil {
		return exists, nil
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return false, fmt.Errorf(msgKeyringUnchecked, instance, pe.Err)
	}
	return false, fmt.Errorf(msgKeyringUnchecked, instance, "an error that names no file")
}

// msgKeyringUnchecked is instanceKeyringExists's refusal: the instance and
// the system's error.
const msgKeyringUnchecked = "instance %q's datasphere/keys.yaml cannot be checked (%v)"

// keyringAndBytesOf is keyringOf for a command that will write the keyring
// back: it keeps the bytes it read, which the write must still find on disk.
func keyringAndBytesOf(env *Env, instance string) (datasphere.Keyring, []byte, error) {
	data, err := env.ConfigDir.LoadInstanceKeyring(instance)
	if err != nil {
		return datasphere.Keyring{}, nil, fmt.Errorf("read the storage keyring for %q: %w\n%s", instance, err, datasphere.KeyLossWarning)
	}
	k, err := datasphere.ParseKeyring(data)
	return k, data, err
}

func oneInstance(verb string, args []string) (string, error) {
	if len(args) != 1 {
		return "", usagef("storage key %s takes one instance name", verb)
	}
	return strings.TrimSuffix(args[0], ":"), nil
}

// ---------------------------------------------------------------- list

type keyListCommand struct{}

func (*keyListCommand) Name() string     { return "list" }
func (*keyListCommand) Synopsis() string { return "Show the key ids the keyring holds" }
func (*keyListCommand) Usage() string {
	return "Usage: farcast storage key list <instance>\n\nShow the keyring's key ids. No key material is ever printed."
}
func (*keyListCommand) SetFlags(*flag.FlagSet) {}

func (*keyListCommand) Run(_ context.Context, env *Env, args []string) error {
	instance, err := oneInstance("list", args)
	if err != nil {
		return err
	}
	keyring, err := keyringOf(env, instance)
	if err != nil {
		return err
	}
	result := keyListResult{Instance: instance}
	for i, e := range keyring.NameKeys() {
		result.NameKeys = append(result.NameKeys, keyInfo{ID: e.ID.String(), Created: stamp(e.Created), Active: i == 0})
	}
	for i, e := range keyring.KEKs() {
		result.Keys = append(result.Keys, keyInfo{ID: e.ID.String(), Created: stamp(e.Created), Active: i == 0})
	}
	// Every scope's keys too. Since ADR 0018 decision 5 each application has
	// its own scope, so the master keys are a small minority of what the
	// keyring holds — and a scope's NAME key is one of the unrotatable ones.
	// An operator deciding whether a rotation covered everything has to be
	// able to see them.
	for _, s := range keyring.Scopes() {
		sk := scopeKeys{Name: s.Name, Prefix: s.Prefix, Created: stamp(s.Created)}
		for i, e := range s.Keyring().NameKeys() {
			sk.NameKeys = append(sk.NameKeys, keyInfo{ID: e.ID.String(), Created: stamp(e.Created), Active: i == 0})
		}
		for i, e := range s.Keyring().KEKs() {
			sk.Keys = append(sk.Keys, keyInfo{ID: e.ID.String(), Created: stamp(e.Created), Active: i == 0})
		}
		result.Scopes = append(result.Scopes, sk)
	}
	return env.Printer.Print(result)
}

type keyInfo struct {
	ID      string `json:"id"`
	Created string `json:"created,omitempty"`
	Active  bool   `json:"active"`
}

// scopeKeys is one scope's key ids. A scope owns a subtree of the key space
// and has its own name key and KEK, so it is a separate listing rather than
// more rows under the instance's own.
type scopeKeys struct {
	Name     string    `json:"name"`
	Prefix   string    `json:"prefix"`
	Created  string    `json:"created,omitempty"`
	NameKeys []keyInfo `json:"name_keys"`
	Keys     []keyInfo `json:"keys"`
}

type keyListResult struct {
	Instance string      `json:"instance"`
	NameKeys []keyInfo   `json:"name_keys"`
	Keys     []keyInfo   `json:"keys"`
	Scopes   []scopeKeys `json:"scopes,omitempty"`
}

func (r keyListResult) Human(w io.Writer) error {
	fprintf(w, "keyring for %q\n", r.Instance)
	show := func(indent, label string, keys []keyInfo) {
		fprintf(w, "%s%s\n", indent, label)
		for _, k := range keys {
			marker := " "
			if k.Active {
				marker = "*"
			}
			fprintf(w, "%s %s %s  %s\n", indent, marker, k.ID, k.Created)
		}
	}
	show("  ", "name keys (stable — addressing cannot rotate)", r.NameKeys)
	show("  ", "key-encryption keys (* = wraps new writes)", r.Keys)
	for _, s := range r.Scopes {
		fprintf(w, "  scope %s  (%s)\n", s.Name, s.Prefix)
		show("    ", "name keys (stable — addressing cannot rotate)", s.NameKeys)
		show("    ", "key-encryption keys (* = wraps new writes)", s.Keys)
	}
	return nil
}

// ---------------------------------------------------------------- export

type keyExportCommand struct {
	out            string
	passphraseFile string
}

func (*keyExportCommand) Name() string     { return "export" }
func (*keyExportCommand) Synopsis() string { return "Write a passphrase-armored copy of the keyring" }

func (*keyExportCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast storage key export <instance> --out <path> --passphrase-file <path>

Write a passphrase-armored copy of the instance's keyring.

Flags:
      --out <path>               Where to write the export (required)
      --passphrase-file <path>   File holding the passphrase; "-" reads stdin

The passphrase is read from a file or stdin, never typed at a prompt: reading
one from a terminal portably would mean either a new dependency in the binary
that holds your cloud credentials or shelling out to stty, and neither is
worth it for one command. Use a mode-0600 file you delete afterwards, or pipe
it in.

The export is written 0600 and refuses to overwrite an existing file. It is
reported only once the disk has been told to keep all of it, and its name in
its directory where the disk can be asked for that; where one of these fails,
what was written of it is removed.`)
}

func (c *keyExportCommand) SetFlags(fs *flag.FlagSet) {
	fs.StringVar(&c.out, "out", "", "where to write the export")
	fs.StringVar(&c.passphraseFile, "passphrase-file", "", "file holding the passphrase")
}

func (c *keyExportCommand) Run(_ context.Context, env *Env, args []string) error {
	instance, err := oneInstance("export", args)
	if err != nil {
		return err
	}
	if c.out == "" {
		return usagef("storage key export requires --out")
	}
	passphrase, err := readPassphrase(env, c.passphraseFile)
	if err != nil {
		return err
	}
	keyring, err := keyringOf(env, instance)
	if err != nil {
		return err
	}
	armored, err := datasphere.ExportKeyring(keyring, passphrase)
	if err != nil {
		return err
	}
	file, err := createExport(c.out)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("%s already exists; refusing to overwrite it", c.out)
		}
		return err
	}
	// The copy is said to be there only once the disk was told to keep it, and
	// its name.
	if err := writeWhole(c.out, file, armored); err != nil {
		return err
	}
	fprintln(env.Err, "The passphrase is the only thing protecting this file.")
	warnKeyLoss(env.Err)
	return env.Printer.Print(keyExportResult{
		installDocument: installDocument{Schema: keyExportSchema, Kind: keyExportKind, FarCast: installStamp()},
		keySimpleResult: keySimpleResult{Instance: instance, Path: c.out, Status: "exported"},
	})
}

// wholeFile is what writeWhole asks of the file it writes.
type wholeFile interface {
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

// createExport makes the file of an export, and only where nothing is there:
// the file it would replace could be the only copy of another keyring. It is
// a variable so that a test can have a disk that fails at each step.
var createExport = func(path string) (wholeFile, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

// The refusals of an export that was not written whole. msgExportNotWhole
// takes the path and what failed; msgExportLeft those two, what kept the file
// from being removed, and the path again.
const (
	msgExportNotWhole = "the copy of the storage keys could not be written whole to %s (%w), and what was written of it is removed: " +
		"make room there, or choose another place, and export again"
	msgExportLeft = "the copy of the storage keys could not be written whole to %s (%w), and what was written of it could not be removed (%v): " +
		"a file at %s is no copy, so delete it, and export again to another place"
)

// writeWhole writes data to f, the new file at path, and returns nil only
// once the disk has all of it: written, synced and closed, each looked at,
// since a full or a network disk can say only at the last of them that it
// kept less; and its directory synced after it, since a new name can be lost
// in a power cut that the file's bytes outlive (keepName). On any failure it
// removes the file, which this run alone made (createExport), so that nothing
// is left there that looks like a copy.
//
// It writes in place, and under no other name first: neither a hard link nor
// a rename that replaces nothing works on every disk a copy is saved to. So a
// farcast that is killed half way leaves half a file, which 'key import'
// refuses. A Ctrl-C or a SIGTERM does not stop it.
func writeWhole(path string, f wholeFile, data []byte) error {
	n, err := f.Write(data)
	if err == nil && n < len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Sync()
	}
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = keepName(path)
	}
	if err == nil {
		return nil
	}
	if left := os.Remove(path); left != nil {
		return fmt.Errorf(msgExportLeft, path, withoutPath(err), withoutPath(left), path)
	}
	return fmt.Errorf(msgExportNotWhole, path, withoutPath(err))
}

// keepName has the disk keep the name of the new file at path, by a sync of the
// directory it is in. Where the disk cannot be asked (config's SyncDir), or
// this farcast may write into the directory and not read it, as macOS can
// decide of a folder of the person's, there is no more to do, and that is no
// failure: the file itself is synced.
func keepName(path string) error {
	err := config.SyncDir(filepath.Dir(path))
	if errors.Is(err, fs.ErrPermission) {
		return nil
	}
	return err
}

// withoutPath is err with no path before it, for a text that names the path
// itself.
func withoutPath(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}

// ---------------------------------------------------------------- import

type keyImportCommand struct {
	passphraseFile string
}

func (*keyImportCommand) Name() string     { return "import" }
func (*keyImportCommand) Synopsis() string { return "Merge an armored copy into the live keyring" }

func (*keyImportCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast storage key import <instance> <file> --passphrase-file <path>

Merge an armored keyring into the instance's live one.

Import is MERGE-ONLY and there is no flag to change that. It adds entries the
live keyring lacks and never overwrites or removes one, and it refuses
outright if a key id appears on both sides with different material.

That is a security control, not a convenience. A blob's key id is
cloud-writable, so a tampering cloud can make any object demand a key the
keyring lacks — and the natural "restore from backup", done as a replacement,
would destroy every key added since that backup.`)
}

func (c *keyImportCommand) SetFlags(fs *flag.FlagSet) {
	fs.StringVar(&c.passphraseFile, "passphrase-file", "", "file holding the passphrase")
}

func (c *keyImportCommand) Run(_ context.Context, env *Env, args []string) error {
	if len(args) != 2 {
		return usagef("storage key import takes an instance and a file")
	}
	instance, path := strings.TrimSuffix(args[0], ":"), args[1]
	passphrase, err := readPassphrase(env, c.passphraseFile)
	if err != nil {
		return err
	}
	armored, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	incoming, err := datasphere.ImportKeyring(armored, passphrase)
	if err != nil {
		return err
	}
	// An absent keyring is not an error here, and getting that wrong would be
	// actively dangerous. Merging into nothing is trivially safe — the result
	// is exactly what was imported — while refusing pushes the operator toward
	// the one path that loses data: running a storage command to mint a keyring
	// first, whose fresh NAME key then becomes the active one. Since a Store
	// addresses objects only under the active name key, every imported object
	// would afterwards be unlistable and unreadable while the keyring looked
	// perfectly healthy.
	var live datasphere.Keyring
	var raw []byte
	held, err := instanceKeyringExists(env, instance)
	if err != nil {
		return err
	}
	if held {
		if live, raw, err = keyringAndBytesOf(env, instance); err != nil {
			return err
		}
	}
	before := len(live.KEKs()) + len(live.NameKeys())
	merged, err := live.Merge(incoming)
	if err != nil {
		return err
	}
	data, err := merged.Marshal()
	if err != nil {
		return err
	}
	if held {
		if err := env.ConfigDir.SaveInstanceKeyring(instance, raw, data); err != nil {
			return err
		}
	} else if err := env.ConfigDir.CreateInstanceKeyring(instance, data); err != nil {
		return err
	}
	added := len(merged.KEKs()) + len(merged.NameKeys()) - before
	fprintln(env.Err, "removed: nothing — import is merge-only, by design.")
	return env.Printer.Print(keyImportResult{Instance: instance, Added: added, MergeOnly: true, Removed: []string{}, Status: "imported"})
}

type keyImportResult struct {
	Instance  string   `json:"instance"`
	Added     int      `json:"added"`
	Removed   []string `json:"removed"`
	MergeOnly bool     `json:"merge_only"`
	Status    string   `json:"status"`
}

func (r keyImportResult) Human(w io.Writer) error {
	fprintf(w, "✓ merged %d new key(s) into the keyring for %q\n", r.Added, r.Instance)
	return nil
}

// ---------------------------------------------------------------- rotate

type keyRotateCommand struct {
	assumeYes bool
	// consent is --plan and --confirm <digest> (ADR 0023 M2.6c).
	consent consentFlags
	// newKeyholder reaches the keyholder for the hand-over and the pin's
	// raise; nil is openKeyholderDefault, which dials it.
	newKeyholder keyholderOpener
	// newPinStore reaches the key pin as the instance's writer; nil reaches
	// the cluster.
	newPinStore pinStoreOpener
	// newPlanReader opens what the plan reads the pin and farcast-system's
	// uid through under --plan, --confirm and in a terminal (ADR 0024 M3b.8,
	// N1), when a keyholder is deployed: the instance's reader (ADR 0023
	// M2.6, A23-20), openPinPlanReader when unset, and never the writer.
	newPlanReader func(clusterRef) (pinPlanReader, error)
	// now is the clock a printed plan is dated by (generated_at), and the one
	// --confirm waits on before it mints (waitPastNewestKey), sleeping
	// through sleep: time.Now and sleepContext when unset.
	now   func() time.Time
	sleep func(context.Context, time.Duration) error
}

// ensureDefaults sets the seams a test left unset.
func (c *keyRotateCommand) ensureDefaults() {
	if c.newKeyholder == nil {
		c.newKeyholder = openKeyholderDefault
	}
	if c.newPlanReader == nil {
		c.newPlanReader = openPinPlanReader
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.sleep == nil {
		c.sleep = sleepContext
	}
}

func (*keyRotateCommand) Name() string     { return "rotate" }
func (*keyRotateCommand) Synopsis() string { return "Add new key-encryption keys and put them in use" }

func (*keyRotateCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast storage key rotate <instance> [-y] [--plan | --confirm <digest>]

Add a new key-encryption key to the instance's own key space AND to every
application's scope, and make each the one that wraps new writes. Every
existing key stays in the keyring, so every stored object stays readable.

A serving keyholder is handed the new keys in two steps. Every serving
replica first holds them with the old ones still in use; only once each has
confirmed is any told to use them — and only then does this machine's keyring
make them active too, since this machine writes to storage as well. A new key
in use on one replica and absent from another would leave the second unable to
read what the first writes. If a replica misses the first step — or every
replica is sealed, so none could stop a keeper re-seeding the old keys —
nothing changes for any application: the new keys stay held, unused, this
exits non-zero, and running it again once every replica is serving and
answers finishes a rotation with fresh ones. A sealed replica is left sealed and receives the
keys on the next 'farcast storage unseal'.

This is what retires what a lost keeper device holds: its bundle carries the
scope keys from before the rotation, and opens nothing written afterwards.

` + rotationScopeWarning + `

The in-cluster key pin follows the rotation: it requires the new keys as soon
as every replica is about to hold them, and retires the old ones once the new
ones are in use on some replica. From then on a replica that restarts refuses
any bundle from before the rotation — a keeper's included — even with no
serving replica left to compare it against. A rotation whose new keys no
replica uses retires nothing, in every run: the pin moves no further than
the one that holds them. The pin is written as the instance's writer.
` + writerUsage + `

With a keyholder deployed, an interactive run reads the pin as --plan does,
as the instance's reader, which 'farcast reader grant' must have verified,
before its question, so a keyring behind it is refused before anything is
asked; after the yes it opens the writer and rotates as --confirm does. With
no reader route, or a reader that is not verified or cannot read the pin, it
says the pin was not read, asks, and reads the pin as the writer after the
yes, refusing a keyring behind it before anything is minted. --yes is the
writer's consent: it reads the pin as the writer before anything else.
With a keyholder deployed, these are refused before anything is opened, in
every run but --plan and --confirm: a record with no endpoint, or an
endpoint the rule refuses; a record the writer refuses; a cluster-ca.crt
that cannot be read; a writer route this machine does not open; and a
writer key this machine does not hold (told by a stat, which reads no key).
Past those checks, under --yes, and in an interactive run whose pin no
reader read before its question, a pin that cannot be read or written does
not stop the rotation, a writer key present and unusable (found only when
the writer opens) included: the rotation still happens and, with an
application scope, this exits non-zero and 'farcast storage key pin' writes
it afterwards; with none, no pin moves. Under --confirm, and after an
interactive yes to a plan the reader read, a writer that will not open, or
that cannot read the cluster or, with an application scope, the pin,
refuses the rotation before anything is minted, and a hold pin it cannot
write stops the rotation with the new keys held and not in use; once the
new keys are in use, a final pin it cannot read or write leaves them in
use, this exits non-zero, and 'farcast storage key pin' writes it
afterwards (one another writer moved is plan_changed, below).
Without a terminal it is refused before anything is opened.

--plan prints what it would mint — a key for the instance's own key space
and one for each application's scope, named by what they are, since their
ids are drawn only when they are minted — and, with a keyholder deployed and
an application scope, both pins: the one that holds the new keys before any
replica uses them, and the one that retires the old keys after, with the
plan's digest. It changes nothing. It needs the instance's record. With a
keyholder deployed it reads the pin and the cluster as the instance's
reader, which 'farcast reader grant' must have verified read-only (there is
no fallback to the installer's account); without one it reads no cluster. A
keyring that lacks a key the pin requires is a block: the plan says so, and
its --confirm refuses it. Which keyholder replicas take the new keys is
decided when the rotation runs, outside the plan.
On the certificate route (ADR 0024) the reader's token is an mTLS
exchange at Google's STS presenting the reader's leaf certificate, then
IAM Credentials' generateAccessToken, before the API server; opening the
reader's keys may renew its leaf in this machine's identity store, which
changes nothing in the cloud or the cluster.

--confirm <digest> does exactly the plan with that digest, asking nothing,
and refuses, having minted nothing, if anything it binds has changed since:
it computes the plan again as the reader, opens the writer only after the
comparison and, with an application scope, checks that the pin is where the
plan read it, and waits, at most a second, until this machine's clock is
past the newest key. Each pin is written once, and only as the plan listed
it. A rotation the replicas did not take as planned writes no further pin,
reading none, and exits non-zero, as an interactive one does: the new keys
stay held, and in use on this machine only where it could not go back to the
old ones, which the result says.
A pin another writer moved before the hold is written is plan_changed, with
the keys held and not in use; one moved after it, once the new keys are in
use, is plan_changed with the final pin not written, which 'farcast storage
key pin' writes.

Once the new keys are in use, run 'farcast storage key rekey' to move existing
objects onto them. Then re-enrol every keeper: each one's bundle predates the
rotation.`)
}

func (c *keyRotateCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.assumeYes, "yes", false, "the writer's consent: skip the confirmation")
	fs.BoolVar(&c.assumeYes, "y", false, "the writer's consent: skip the confirmation")
	c.consent.register(fs)
}

// The texts of storage key rotate's refusals, notices and pin lines (ADR 0023
// M2.6c).
const (
	// msgRotateYes is the refusal of a run with no terminal and no --yes.
	msgRotateYes = "refusing to rotate without confirmation; pass --yes" + consentSuffix
	// msgRotatePinUnread is an interactive rotation's line before its
	// question when the pin was not read as the reader (ADR 0024 M3b.8,
	// A23-45's tolerance): why. A reader the gate refuses is told by its
	// state and remedy (msgRotateReaderState); a reader whose state could
	// not be told, that did not open or whose read failed, in that error's
	// words.
	msgRotatePinUnread = "The key pin was not read before this question (%s); after your yes it is read and written as the instance's writer, " +
		"and the rotation goes on without it if it cannot be."
	// msgRotateReaderState is why the pin was not read when the reader's
	// gate refuses the reader (requireGrantedReader): the instance, the
	// reader's state as 'instances' prints it, and what to do from there
	// (readerRemedy). It is the reader's state and remedy alone: the
	// rotation goes on past the gate, so it neither says the command reads
	// before it asks nor offers --yes, as the gate's own refusal does.
	msgRotateReaderState = "instance %q's reader is %s; %s"
	// msgRotateHandOver is the notice of a plan that hands the new keys
	// over (A23-45).
	msgRotateHandOver = "which keyholder replicas take the new keys is decided when the rotation runs, outside this plan"
	// msgRotateRecordChanged is --confirm's refusal of a record whose
	// keyholder changed while the rotation ran (A23-45, after A23-43's): the
	// instance, and what of it.
	msgRotateRecordChanged = "instance %q's record changed while the command ran (its %s is not what the plan read); " +
		"the new keys were minted and saved in keys.yaml, and no pin was written"
	// msgRotateRecordUnread is --confirm's refusal of a record it could not
	// read again once the new keys were saved.
	msgRotateRecordUnread = "re-read instance %q after minting its new keys: %w; the new keys were saved in keys.yaml, and no pin was written"
	// msgRotateHoldUnplanned is --confirm's refusal to write a pin that
	// holds the new keys other than the one its plan listed.
	msgRotateHoldUnplanned = "the key pin that would hold the new keys is not the one the plan listed, so it was not written"
	// msgRotateUnplanned is the pin line of a --confirm whose hand-over
	// ended in a state its plan did not describe (A23-11): the outcome, and
	// that storage key pin writes the pin once the keys settle, said by the
	// writer's route (pinStep, ADR 0024 M3b.8).
	msgRotateUnplanned = "not moved: the rotation ended in a state its plan did not describe (%s); %s"
	// msgRotateFinalPinChanged is the pin line of a --confirm whose final
	// pin another writer moved after the hold-stage write (A23-45 step 6):
	// the new keys are in use, and what is left is that pin, then the
	// rekey. The command that writes the pin, and the instance. The
	// command's error is still msgPinChanged, plan_changed.
	msgRotateFinalPinChanged = "not written: the instance's key pin changed after the hold-stage write, and nothing was written over it; " +
		"a replica that restarts may still admit a bundle from before this rotation. Run %s once the keys settle, then 'farcast storage key rekey %s'"
)

// The outcomes of a hand-over that left the new keys in use on no replica,
// as A23-11 names them, and the two it did not name (design §21): a push
// that put them in use on none, where this machine stays on them
// (outcomeStayed), and keys every replica held that this machine could not
// record as in use (outcomeUnrecorded), which A23-11 named a refusal.
// No run writes a further pin after one (unplannedOutcome).
const (
	outcomeNeverHeld = "the replicas never took the held keys"
	outcomePutBack   = "this machine was put back on its old keys"
	outcomeRefused   = "a replica refused the new keys"
	outcomeStayed    = "no replica writes under the new keys, and this machine stays on them"
	// outcomeUnrecorded is heldUnrecorded's: every replica held the new
	// keys, and this machine could not record them as in use (design §21).
	outcomeUnrecorded = "every replica held the new keys, and this machine could not record them as in use"
)

// msgRotateNotInUse is the pin line of an interactive or --yes rotation
// whose new keys no replica uses (finishPin; design §21): the outcome, and
// that storage key pin writes it once the keys settle, said by the writer's
// route (pinStep). --confirm's is msgRotateUnplanned.
const msgRotateNotInUse = "not moved: the new keys are in use on no replica (%s), so the old ones are not retired; %s"

func (c *keyRotateCommand) Run(ctx context.Context, env *Env, args []string) (err error) {
	// A 403 the writer met says whose it was, once (A20-9); one a plan's
	// reader met says so already (A23-22), and writerRefused leaves it.
	var meta *config.InstanceMetadata
	defer func() { err = writerRefused(err, meta) }()
	instance, err := oneInstance("rotate", args)
	if err != nil {
		return err
	}
	mode, digest, err := c.consent.mode(c.assumeYes)
	if err != nil {
		return err
	}
	c.ensureDefaults()
	if planAnswer(mode) {
		return c.planned(ctx, env, instance, mode, digest, &meta)
	}
	keyring, raw, err := keyringAndBytesOf(env, instance)
	if err != nil {
		return err
	}
	m, lerr := env.ConfigDir.LoadInstanceMetadata(instance)
	if lerr == nil {
		if err := recordNamed(m, instance); err != nil {
			return err
		}
	}
	// With a keyholder deployed the rotation reads and writes the pin as the
	// writer: one this machine could not open is refused first, in the words
	// its open would give (writerReadyHere: the recorded endpoint, the
	// record and cluster-ca.crt as the writer's open checks them, the
	// writer's route, and, by a stat, its key), before the reader's gate,
	// the question and anything opened, in every run but --plan and
	// --confirm, --yes included (ADR 0024 M3b.8), where until M3b.8 the
	// rotation went on without the pin it could not reach. Without a
	// keyholder no writer is opened, and nothing is refused.
	if lerr == nil && pinMeta(m) {
		if err := writerReadyHere(env, m); err != nil {
			return err
		}
	}
	// A run with no terminal and no --yes is refused here, after the keyring
	// and the record were read and, with a keyholder, writerReadyHere's
	// checks, and before any writer, reader or keyholder is opened (ADR 0024
	// M3b.8): the pin's writer opens only after a consent. The scope warning
	// still comes first, as it always has.
	if mode == consentAsk && !isInteractive(env) {
		fprintf(env.Err, "%s\n", rotationScopeWarning)
		return usagef(msgRotateYes)
	}
	// The pin is read before anything is minted, and before the question
	// (ADR 0023 M2.6c, A23-51 item 3). A keyring that lacks a key the pin
	// requires is behind the instance: rotating from it would put a
	// replica onto keys that omit another machine's, and every replica would
	// refuse them anyway. One that holds every required key and only writes
	// under a retired one — what an import leaves — is left to the hand-over:
	// with a replica serving the instance's current key, the hold keeps that
	// key in use and the rotation moves this keyring past it. It is not moved
	// onto "the newest key the pin does not retire" here: that can be a key an
	// unfinished rotation left held on one machine only, which no replica
	// holds — the randomized model found exactly that split.
	//
	// --yes reads it as the instance's writer (ADR 0023 M2.5), opened with
	// its consent. An interactive run reads it as the reader, as --plan does
	// (ADR 0024 M3b.8, N1; asked), and opens the writer only after its yes;
	// with no reader route, or a reader the gate refuses or that cannot read
	// it, the pin is read as the writer after the yes instead. On those two
	// paths, --yes and an interactive run whose pin no reader read, a writer
	// that cannot open — an installer key on this machine that does not
	// parse, say — is a pin not reached, and the rotation goes on without
	// it, as documented (A23-45). After a yes to a plan the reader read, the
	// run goes on as --confirm does, and such a writer refuses it before
	// anything is minted. The tolerance does not cover what writerReadyHere
	// refused above: a record with no endpoint, or an endpoint the rule
	// refuses, a record the writer refuses, a cluster-ca.crt that cannot be
	// read, a route this machine does not open and a key this machine does
	// not hold.
	if mode == consentAsk && lerr == nil && pinMeta(m) {
		return c.asked(ctx, env, m, keyring, raw, &meta)
	}
	var ps pinStore
	var pinErr error
	if lerr == nil && pinMeta(m) {
		ps, pinErr, err = c.writerPin(ctx, env, m, keyring, writerConsent(mode, true))
		if err != nil {
			return err
		}
	}
	// The scope warning goes before the confirmation, not after the result: a
	// warning printed once the deed is done is read by nobody who was already
	// sure they knew what rotation did.
	fprintf(env.Err, "%s\n", rotationScopeWarning)
	if mode == consentAsk {
		if ok, err := askRotate(env); err != nil || !ok {
			return err
		}
	}
	return c.rotate(ctx, env, instance, keyring, raw, ps, pinErr, nil, &meta)
}

// askRotate is rotate's question. A no prints "Aborted." and is no error.
func askRotate(env *Env) (bool, error) {
	ok, err := newPrompter(env.In, env.Err).yesNo("Add new key-encryption keys")
	if err == nil && !ok {
		fprintln(env.Err, "Aborted.")
	}
	return ok, err
}

// writerPin opens the pin as meta's writer, with consent, and reads it
// before anything is minted (A23-51 item 3): a keyring that lacks a key the
// pin requires is refused (rotateBehind), the returned error. A pin not
// reached, the writer refused or the read failed, is pinErr, which the
// rotation tolerates (A23-45).
func (c *keyRotateCommand) writerPin(ctx context.Context, env *Env, meta *config.InstanceMetadata, keyring datasphere.Keyring, consent roleConsent) (pinStore, error, error) {
	ref := clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Writer, Warn: env.Err, Consent: consent}
	ps, pinErr := pinStoreFor(c.newPinStore, ref, nil)
	if pinErr != nil {
		return ps, pinErr, nil
	}
	cur, present, _, invalid, err := readPin(ctx, ps)
	switch {
	case err != nil:
		return ps, err, nil
	case present && invalid == nil:
		if b := pinVerdict(cur, keyring); b != nil && len(b.Missing) > 0 {
			return nil, nil, rotateBehind(b, meta)
		}
	}
	return ps, nil, nil
}

// asked is an interactive rotation with a keyholder deployed (ADR 0024
// M3b.8, N1): the plan, then the question, then the writer.
//
// Its plan is read as the instance's reader, as --plan reads it, and a block
// is refused as the error it always was; the scope warning, then the
// question; then the writer (ConsentAnswered), whose farcast-system must be
// the plan's and whose pin must be where the plan read it; then, as
// --confirm does, the wait past the newest key and the rotation from the
// plan's decisions, each pin written once as the plan listed it, a change
// refused in an interactive run's words.
//
// Where no reader reads it — the instance has no reader route (askSummary),
// or the reader's gate refuses it, or its read fails — the pin is not read
// before the question (A23-45's tolerance): it says so (msgRotatePinUnread,
// a reader the gate refuses told by its state and remedy alone), or prints
// the summary, asks, and only after the yes reads the pin as the writer,
// which refuses a keyring behind it before anything is minted, and rotates
// as an interactive run always did, a pin it cannot reach tolerated.
func (c *keyRotateCommand) asked(ctx context.Context, env *Env, meta *config.InstanceMetadata, keyring datasphere.Keyring, raw []byte,
	metaOut **config.InstanceMetadata) error {
	instance := meta.Name
	*metaOut = meta
	// The reader's gate, as requireGrantedReader makes it for an
	// interactive run with a reader route: a reader it refuses is told by
	// its state and remedy (msgRotateReaderState); a state that could not
	// be told, a reader that does not open and a read that fails, by their
	// own words.
	var unread string
	if askSummary(meta) {
		saySummary(env, meta, rotationSummary(meta, keyring))
	} else if state, err := ungrantedReader(env.ConfigDir, meta); err != nil {
		unread = output.ErrorText(err.Error())
	} else if state != "" {
		unread = output.ErrorText(fmt.Sprintf(msgRotateReaderState, instance, strings.ReplaceAll(state, "_", " "), readerRemedy(state, meta)))
	} else {
		ref := clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Reader, Warn: env.Err}
		rd, err := c.newPlanReader(ref)
		if err == nil {
			var p preparedRotate
			var b plan.Bound
			if p, b, err = c.plan(ctx, meta, keyring, rd, kube.Reader); err == nil {
				return c.askedPlan(ctx, env, meta, keyring, raw, p, b, metaOut)
			}
		}
		unread = output.ErrorText(err.Error())
	}
	if unread != "" {
		fprintf(env.Err, msgRotatePinUnread+"\n", unread)
	}
	fprintf(env.Err, "%s\n", rotationScopeWarning)
	if ok, err := askRotate(env); err != nil || !ok {
		return err
	}
	ps, pinErr, err := c.writerPin(ctx, env, meta, keyring, writerConsent(consentAsk, true))
	if err != nil {
		return err
	}
	return c.rotate(ctx, env, instance, keyring, raw, ps, pinErr, nil, metaOut)
}

// askedPlan is asked with the plan read as the reader: a block refused, the
// warning and the question, then the writer and the checks --confirm makes,
// and the rotation from the plan (A23-45), in an interactive run's words.
func (c *keyRotateCommand) askedPlan(ctx context.Context, env *Env, meta *config.InstanceMetadata, keyring datasphere.Keyring, raw []byte,
	p preparedRotate, b plan.Bound, metaOut **config.InstanceMetadata) error {
	if len(b.Blocked) > 0 {
		return refuseBlocked(b)
	}
	fprintf(env.Err, "%s\n", rotationScopeWarning)
	if ok, err := askRotate(env); err != nil || !ok {
		return err
	}
	p.asked = true
	ps, err := c.confirmedPin(ctx, env, meta, keyring, p, b, consentAsk)
	if err != nil {
		return err
	}
	return inAskWords(consentAsk, c.rotate(ctx, env, meta.Name, keyring, raw, ps, nil, &p, metaOut))
}

// rotationSummary is what an interactive rotation on an instance with no
// reader route says it will do before its question (ADR 0024 M3b.8, N1;
// askSummary), from the record and this keyring alone: the rotation, a key
// minted for the instance's key space and for each scope, and the hand-over
// notice, the pin itself read only after the yes.
func rotationSummary(meta *config.InstanceMetadata, keys datasphere.Keyring) []plan.Fact {
	lists := kekLists(keys)
	handover := 0
	if len(lists) > 0 {
		handover = replicaCount(meta)
	}
	facts := []plan.Fact{
		plan.RotationFact{Type: plan.TypeRotation, NewKeys: 1 + len(lists), HandoverReplicas: handover},
		plan.MintFact{Type: plan.TypeMint, What: plan.MintKey, Subject: ""},
	}
	for _, s := range lists {
		facts = append(facts, plan.MintFact{Type: plan.TypeMint, What: plan.MintKey, Subject: s.Name})
	}
	if len(lists) > 0 {
		facts = append(facts, noticeFact(msgRotateHandOver))
	}
	return facts
}

// rotateBehind is the refusal of a keyring that lacks a key the pin of the
// instance meta records requires: nothing was rotated. Under --plan and
// --confirm it is the plan's block (A23-18). Its rotation from here is keyed
// on the writer's route (keyringBehindFor, ADR 0024 M3b.8).
func rotateBehind(b *pinBehind, meta *config.InstanceMetadata) error {
	return fmt.Errorf("%v, so nothing was rotated: %w", b,
		keyringBehindFor(0, behindKey, "is held to keys this machine's keyring lacks by the instance's key pin", meta))
}

// planned is a run under --plan or --confirm (ADR 0023 M2.6c, A23-45). It
// needs the instance's record, from which the plan's target is bound. With a
// keyholder deployed the plan reads the pin and farcast-system's uid as the
// instance's reader, which 'reader grant' must have verified (A23-21);
// without one it reads no cluster and needs no reader. --plan prints the plan.
// --confirm compares it, says what it says once, and then, with a keyholder,
// opens the writer — rotate applies nothing — whose
// farcast-system must be the plan's and whose pin must be where the plan read
// it (A23-23), and waits for the clock to pass the newest key (A23-32), before
// anything is minted, saved, opened or handed over.
func (c *keyRotateCommand) planned(ctx context.Context, env *Env, instance string, mode consentMode, digest string,
	metaOut **config.InstanceMetadata) error {
	meta, err := env.ConfigDir.LoadInstanceMetadata(instance)
	if err != nil {
		return fmt.Errorf("load instance %q: %w", instance, err)
	}
	if err := recordNamed(meta, instance); err != nil {
		return err
	}
	*metaOut = meta
	// The keyring, for its key ids and their times (A23-25); --confirm
	// mints from it, and saves only over the bytes read here.
	keyring, raw, err := keyringAndBytesOf(env, instance)
	if err != nil {
		return err
	}
	ref := clusterRef{Dir: env.ConfigDir, Meta: meta, Warn: env.Err}
	var rd pinPlanReader
	if pinMeta(meta) {
		if err := requireGrantedReader(env.ConfigDir, meta, "storage key rotate", mode); err != nil {
			return err
		}
		ref.Identity = kube.Reader
		if rd, err = c.newPlanReader(ref); err != nil {
			return err
		}
	}
	p, b, err := c.plan(ctx, meta, keyring, rd, kube.Reader)
	if err != nil {
		return err
	}
	if mode == consentPlan {
		return printPlan(env, b, c.now())
	}
	if err := confirmPlan(b, digest); err != nil {
		return err
	}
	// What the plan says, once, right after the comparison (A23-26).
	planNotice(env.Err, rotationScopeWarning)
	ps, err := c.confirmedPin(ctx, env, meta, keyring, p, b, mode)
	if err != nil {
		return err
	}
	return c.rotate(ctx, env, instance, keyring, raw, ps, nil, &p, metaOut)
}

// confirmedPin is what a rotation whose plan was confirmed (--confirm) or
// answered (an interactive run's yes, ADR 0024 M3b.8) does before anything
// is minted, saved, opened or handed over (A23-23, A23-45): with a
// keyholder (p.reads) the writer, opened with the consent m gives, whose
// farcast-system must be the plan's and, with the pins, whose pin must be
// where the plan read it; then, with the pins, the wait until this
// machine's clock is past the newest key (A23-32). It returns the pin store,
// nil with no keyholder. A change is refused in m's words.
func (c *keyRotateCommand) confirmedPin(ctx context.Context, env *Env, meta *config.InstanceMetadata, keyring datasphere.Keyring,
	p preparedRotate, b plan.Bound, m consentMode) (pinStore, error) {
	var ps pinStore
	if p.reads {
		ref := clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Writer, Warn: env.Err, Consent: writerConsent(m, true)}
		var err error
		if ps, err = pinStoreFor(c.newPinStore, ref, nil); err != nil {
			return nil, fmt.Errorf("the key pin could not be reached: %w", err)
		}
		uid, err := preflightUID(ctx, ps)
		if err != nil {
			return nil, err
		}
		if err := confirmedCluster(m, meta, b, uid); err != nil {
			return nil, err
		}
		if p.pins {
			if err := checkPlannedPin(ctx, ps, p.hold); err != nil {
				return nil, inAskWords(m, err)
			}
		}
	}
	if p.pins {
		if err := waitPastNewestKey(ctx, c.now, c.sleep, kekLists(keyring)); err != nil {
			return nil, err
		}
	}
	return ps, nil
}

// preparedRotate is every decision storage key rotate's --confirm executes,
// made once by its plan (design §9.4, A23-45).
type preparedRotate struct {
	// reads: a keyholder is deployed, so the plan read the pin and the
	// cluster, and --confirm checks the writer's cluster and pin.
	reads bool
	// keyholderDeployed and replicas are the keyholder the plan read in the
	// record, which the record read again after minting must still name.
	keyholderDeployed bool
	replicas          int
	// pins: the plan writes the pin twice, the hold and the final pin, for
	// it hands keys to a keyholder (reads, and an application scope).
	pins bool
	// cur, present and invalid are the pin the plan read; hold.rv is the
	// resourceVersion it was read at.
	cur     dskeyholder.Pin
	present bool
	invalid error
	// hold is the pin that holds the new keys, at the version read, and
	// final the pin that retires the old ones, a replace at the version the
	// hold-stage write produces: each over the placeholder ids of the new
	// keys.
	hold, final pinDecision
	// asked: the plan was shown in a terminal and answered (ADR 0024
	// M3b.8), not confirmed by its digest, so what changed after it is
	// refused in an interactive run's words (answer).
	asked bool
}

// answer is whose consent the plan was given: an interactive run's, or
// --confirm's, in whose words a change after it is refused.
func (p preparedRotate) answer() consentMode {
	if p.asked {
		return consentAsk
	}
	return consentConfirm
}

// plan is storage key rotate's plan (design §9.4, A23-45). With a keyholder
// deployed it reads the pin, then farcast-system's uid, through rd, as — the
// reader, its errors the reader's (planRead) — and binds that uid; a keyring
// that lacks a key the pin requires blocks it. Without one it reads no
// cluster, and its cluster_identity is none. Its facts are the rotation, a
// key minted for the instance's key space and for each scope, and, with a
// keyholder and a scope, the hold-stage pin and its write, at the version
// read, and the final pin and its write, at the version the hold-stage write
// produces, each decided over placeholder keys (placeholderEntry) as an
// interactive run's writes are (decidePin; A23-32), and a pin either of
// which no replica would take blocks it; then its notices. It reads no
// terminal, mints nothing, and reads no key material: the keyring's ids and
// times only (A23-25).
func (c *keyRotateCommand) plan(ctx context.Context, meta *config.InstanceMetadata, keys datasphere.Keyring, rd pinPlanReader, as kube.Identity) (preparedRotate, plan.Bound, error) {
	p := preparedRotate{reads: pinMeta(meta)}
	if meta.Keyholder != nil {
		p.keyholderDeployed, p.replicas = meta.Keyholder.Deployed, meta.Keyholder.Replicas
	}
	lists := kekLists(keys)
	b := newBound("storage key rotate", meta, "none", "")
	var rv string
	if p.reads {
		cur, present, read, invalid, err := readPin(ctx, rd)
		if err != nil {
			return p, plan.Bound{}, planRead(as, err, meta)
		}
		uid, err := rd.NamespaceUID(ctx, dsdeploy.DefaultNamespace)
		if err != nil {
			return p, plan.Bound{}, planRead(as, fmt.Errorf("read the uid of the instance's %s namespace: %w", dsdeploy.DefaultNamespace, err), meta)
		}
		b = newBound("storage key rotate", meta, "reader", uid)
		if present && invalid == nil {
			if behind := verdictOf(cur, lists); behind != nil && len(behind.Missing) > 0 {
				b.Blocked = []plan.Block{blockOf(rotateBehind(behind, meta))}
				return preparedRotate{}, b, nil
			}
		}
		p.cur, p.present, p.invalid, rv = cur, present, invalid, read
	}
	handover := 0
	if p.reads && len(lists) > 0 {
		handover = replicaCount(meta)
	}
	facts := []plan.Fact{
		plan.RotationFact{Type: plan.TypeRotation, NewKeys: 1 + len(lists), HandoverReplicas: handover},
		plan.MintFact{Type: plan.TypeMint, What: plan.MintKey, Subject: ""},
	}
	for _, s := range lists {
		facts = append(facts, plan.MintFact{Type: plan.TypeMint, What: plan.MintKey, Subject: s.Name})
	}
	if p.reads && len(lists) > 0 {
		p.pins = true
		// Each scope with its new key in use, as the rotation leaves it.
		rotated := make([]scopeKEKs, len(lists))
		for i, s := range lists {
			rotated[i] = scopeKEKs{Name: s.Name, KEKs: append([]datasphere.KeyEntry{placeholderEntry(s.Name, 1, s.KEKs)}, s.KEKs...)}
		}
		// The hold: every key required, the new ones with them, and nothing
		// retired that the pin does not retire already.
		hold, err := decidePin(p.cur, p.present, rv, p.invalid, rotated, false, false)
		if err != nil {
			b.Blocked = []plan.Block{blockOf(err)}
			return preparedRotate{}, b, nil
		}
		// The final pin: over the hold, every key older than a scope's new
		// one retired; a replace at the version the hold-stage write
		// produces, which no plan can know, so it binds none.
		final, err := decidePin(hold.pin, true, "", nil, rotated, true, false)
		if err != nil {
			b.Blocked = []plan.Block{blockOf(err)}
			return preparedRotate{}, b, nil
		}
		final.method, final.rv = plan.WriteReplace, ""
		for _, dec := range []pinDecision{hold, final} {
			pf, err := pinFacts(dec, nil)
			if err != nil {
				return p, plan.Bound{}, err
			}
			facts = append(facts, pf...)
		}
		p.hold, p.final = hold, final
	}
	facts = append(facts, noticeFact(rotationScopeWarning))
	if p.pins {
		facts = append(facts, noticeFact(msgRotateHandOver))
	}
	b.Facts = facts
	return p, withIdentityRoute(b, meta), nil
}

// sameRecord is --confirm's check of the record rotate reads again once its
// new keys are saved (A23-45): still this instance's, with the keyholder the
// plan read, or plan_changed, with no pin written and nothing handed over.
func (p preparedRotate) sameRecord(name string, fresh *config.InstanceMetadata) error {
	if err := recordNamed(fresh, name); err != nil {
		return err
	}
	deployed, replicas := false, 0
	if fresh.Keyholder != nil {
		deployed, replicas = fresh.Keyholder.Deployed, fresh.Keyholder.Replicas
	}
	if deployed != p.keyholderDeployed || replicas != p.replicas {
		return changedAfterPlan(p.answer(), fmt.Sprintf(msgRotateRecordChanged, name, "keyholder"))
	}
	return nil
}

// writeHold is --confirm's hold stage (A23-45 step 5): the pin that holds the
// keyring the hand-over pushed held, decided over the pin the plan read as an
// interactive run's write decides it, and written once, at the version the
// plan read (writePinOnce), only when it is — its new keys mapped back to
// their placeholders (planned) — the hold the plan listed. Otherwise nothing
// is written, and it is plan_changed (msgRotateHoldUnplanned).
func (p preparedRotate) writeHold(ctx context.Context, ps pinStore, held *datasphere.Keyring, planned map[datasphere.KeyID]datasphere.KeyID) (pinWrite, error) {
	if held == nil {
		return pinWrite{}, changedAfterPlan(p.answer(), msgRotateHoldUnplanned)
	}
	dec, err := decidePin(p.cur, p.present, p.hold.rv, p.invalid, kekLists(*held), false, false)
	if err != nil {
		return pinWrite{}, err
	}
	if !dec.writes() || !mappedBack(dec.pin, planned).Equal(p.hold.pin) {
		return pinWrite{}, changedAfterPlan(p.answer(), msgRotateHoldUnplanned)
	}
	w, err := writePinOnce(ctx, ps, dec.pin, dec.rv)
	return w, inAskWords(p.answer(), err)
}

// rotate mints the new keys, saves them, hands them to the keyholder and
// moves the pin: the rest of an interactive or --yes run, with ps the pin
// it reached as the writer (nil and pinErr when it could not), and of a
// --confirm, with conf the plan it confirmed. Under --confirm it records the
// placeholder each new key was planned as, writes each pin only as the plan
// listed it, and checks the record it reads again (A23-45). The record read
// again goes to *metaOut.
func (c *keyRotateCommand) rotate(ctx context.Context, env *Env, instance string, keyring datasphere.Keyring, raw []byte,
	ps pinStore, pinErr error, conf *preparedRotate, metaOut **config.InstanceMetadata) error {
	entry, err := datasphere.NewKey()
	if err != nil {
		return err
	}
	// The master AND every scope. Rotating the master alone — all this command
	// once did — reached nothing an application wrote and nothing a keeper's
	// bundle holds, since every application object lives under a scope.
	rotated, scopes, err := keyring.AddKEK(entry).RotateScopeKEKs()
	if err != nil {
		return err
	}
	previous := make(map[string]datasphere.KeyID, len(scopes))
	// planned is each scope's new key, by the placeholder id its plan listed
	// it as (A23-32): a pin --confirm would write is compared with the plan's
	// over it.
	planned := make(map[datasphere.KeyID]datasphere.KeyID, len(scopes))
	for _, r := range scopes {
		previous[r.Scope] = r.Previous
		planned[r.Active] = placeholderKeyID(r.Scope, 1)
	}
	held, err := rotated.WithScopeActive(previous)
	if err != nil {
		return err
	}
	// Every save is a replace of exactly the file this command last read or
	// wrote. Rotate holds its keyring across a prompt and a network round
	// trip, and a 'farcast run' or 'key import' in between writes keys.yaml
	// too: written over, the scope run just minted — and handed to the
	// keyholder — would exist only in the replicas' memory.
	last, lastK := raw, keyring
	checked := false
	save := func(k datasphere.Keyring) error {
		data, err := k.Marshal()
		if err != nil {
			return err
		}
		if err := env.ConfigDir.SaveInstanceKeyring(instance, last, data); err != nil {
			return err
		}
		last, lastK = data, k
		return nil
	}
	// Saved before any replica sees the new keys — they exist nowhere else
	// until this write lands — and saved HELD, not in use. This machine writes
	// to storage too ('secret set', 'storage cp'), under whatever its keyring
	// makes active, so it must not use an application's new key before every
	// replica can read it. It is saved again, with the keys in use, once they
	// all hold them. The instance's own key space is never in the keyholder,
	// so its new key is in use at once.
	if err := save(held); err != nil {
		if errors.Is(err, config.ErrKeyringChanged) {
			return fmt.Errorf("keys.yaml changed while rotate waited (another farcast command wrote it), so nothing was rotated — run it again: %w", err)
		}
		return err
	}

	result := keyRotateResult{
		Instance: instance, RotatedTo: entry.ID.String(),
		Next: fmt.Sprintf("farcast storage key rekey %s", instance), Status: "rotated", Active: true,
	}
	for _, r := range scopes {
		result.Scopes = append(result.Scopes, scopeRotated{Scope: r.Scope, Previous: r.Previous.String(), Active: r.Active.String()})
	}

	meta, merr := env.ConfigDir.LoadInstanceMetadata(instance)
	if merr == nil {
		*metaOut = meta
	}
	// Under --confirm the record read again must still name the keyholder
	// the plan read: a keyholder deployed or resized since would be handed
	// keys, and a pin written, that the plan never described (A23-45).
	if conf != nil {
		if merr != nil {
			return fmt.Errorf(msgRotateRecordUnread, instance, merr)
		}
		if err := conf.sameRecord(instance, meta); err != nil {
			return err
		}
	}
	// Under --confirm: the hold stage's failure, which the command returns
	// once the result is printed (A23-45 step 5), and the pin the hold stage
	// wrote. On every path: whether this machine was put back on its old
	// keys, and, when the hand-over leaves the new keys in use on no replica,
	// which way it ended (A23-11), which the pin line names.
	var holdErr error
	var holdPin *dskeyholder.Pin
	putBack := false
	outcome := outcomeNeverHeld
	switch {
	case len(scopes) == 0:
		// Nothing a keyholder holds changed.
	case merr != nil:
		result.Active = false
		result.Keyholder = fmt.Sprintf("not handed the new keys: the instance's metadata could not be read (%s)", output.ErrorText(merr.Error()))
	case meta.Keyholder == nil || !meta.Keyholder.Deployed:
		// No replica to split from: the keyholder receives these keys, in
		// use, when it is deployed and unsealed.
		if err := save(rotated); err != nil {
			return err
		}
		result.Keyholder = "none deployed; it receives the new keys when it is deployed and unsealed"
	default:
		var pushedHeld *datasphere.Keyring
		res := handOverKeys(ctx, env, meta, c.newKeyholder, rotated, handOverOptions{
			rotated: previous,
			beforeHold: func(k datasphere.Keyring) error {
				pushedHeld = &k
				// Checked before the save. The hold keeps in use a key every
				// serving replica has; if the pin retired it, a replica is
				// serving keys from before the instance's last rotation, every
				// replica enforcing the pin would refuse the push, and saved
				// first this machine would be left writing under a retired key.
				if ps != nil && pinErr == nil {
					if b := pinVerdictAt(ctx, ps, k); b != nil {
						return fmt.Errorf("%w — a serving replica lacks the key this machine writes under, and the key the hand-over would fall back to is one the pin retired. "+
							"'farcast storage unseal %s' brings that replica to this machine's keys; then rotate again", b, instance)
					}
				}
				return save(k)
			},
			// The pin moves here, and not before the hold: only now has every
			// serving replica confirmed — asked twice — that it holds the new
			// keys, so this keyring is behind none of them. Written earlier,
			// a pin from a keyring the fleet then refused as behind would lock
			// out the machine whose keys the fleet serves. It is handed to
			// every replica live before any is told to use the new keys, so a
			// sealed one cannot be re-seeded without them in between. It is
			// written from the keyring already saved — the held one, which
			// holds every key the active one does — and retires nothing yet:
			// the old keys may still be put back.
			beforeActivate: func(client sealStateClient) error {
				if conf != nil {
					// Under --confirm it is written once, and only as the
					// plan listed it (A23-45 step 5). A failure stops the
					// rotation here, the keys held and not in use, and is the
					// command's error, with its own kind: there is no going on
					// without the pin. The hand-over names it as the pin it is
					// (unwrittenHold), never as a keyring not saved.
					w, err := conf.writeHold(ctx, ps, pushedHeld, planned)
					if err != nil {
						holdErr = err
						return unwrittenHold{err}
					}
					holdPin = &w.Pin
					warnUnraised(env, raisePins(ctx, client, replicaCount(meta), w.Pin, false, meta, heldKeys(*pushedHeld)))
					return save(rotated)
				}
				if ps != nil && pinErr == nil && pushedHeld != nil {
					w, err := writePinLoop(ctx, ps, *pushedHeld, false, false)
					var behind *pinBehind
					switch {
					case errors.As(err, &behind):
						return behind
					case err != nil:
						pinErr = err
					default:
						warnUnraised(env, raisePins(ctx, client, replicaCount(meta), w.Pin, false, meta, heldKeys(*pushedHeld)))
					}
				}
				return save(rotated)
			},
		})
		// The pin follows only a hand-over that checked this keyring against
		// the fleet. One that never reached the replicas, or found this
		// keyring behind them, has nothing to say about what the instance's
		// keys are.
		checked = res.Problem == "" && res.Behind == ""
		// In use means some replica writes under the new keys. A push that
		// reached none leaves this machine alone on them — beside replicas
		// that may all restart into a keeper's older keys — so it goes back
		// to what the replicas use. Where it stays on them, stays says why,
		// and the keyholder line says so in place of the new keys being
		// unused here.
		result.Active = res.Activated && len(res.Loaded) > 0
		var stays string
		switch {
		case !res.Activated || len(res.Loaded) > 0 || pushedHeld == nil:
		case len(res.Unconfirmed) > 0:
			// A replica that refused may yet have taken them, and then not
			// said: putting this machine back could leave it behind its own
			// fleet. Every replica holds the new keys, so leaving it on them
			// splits nothing.
			stays = "No replica uses the applications' new keys, and this machine's keyring stays on them: a replica that refused them did not say afterwards what it holds"
		case ps != nil && pinVerdictAt(ctx, ps, *pushedHeld) != nil:
			// Another machine finished a rotation meanwhile and retired the
			// keys this one would go back to; the replicas would refuse them.
			stays = "No replica uses the applications' new keys, and this machine's keyring stays on them: the instance's key pin has retired the ones it would go back to"
		default:
			if err := save(*pushedHeld); err != nil {
				stays = fmt.Sprintf("This machine's keyring could NOT be put back (%s): it writes under the applications' new keys, which no replica uses", output.ErrorText(err.Error()))
			} else {
				putBack = true
			}
		}
		result.Keyholder = describeRotation(res, instance, stays)
		outcome = unplannedOutcome(res, putBack)
		switch {
		case !result.Active && res.Cause == heldNoneServing:
			// Two steps: the unseal hands over the keys held, and only a
			// rotation puts new ones in use.
			result.Next = fmt.Sprintf("farcast storage unseal %s, then farcast storage key rotate %s", instance, instance)
			result.Unfinished = fmt.Sprintf("every replica is sealed, so the applications' new keys are not in use: run 'farcast storage unseal %s', then 'farcast storage key rotate %s' again", instance, instance)
		case res.Behind != "":
			result.Next = ""
			result.Unfinished = "this keyring is behind the instance's — a replica took another machine's keys while this rotation ran (above); " +
				"bring this keyring up to date, then rotate again"
			if result.Active {
				result.Status = "partial"
			}
		case !result.Active && res.ForeignCopy:
			result.Next = ""
			result.Unfinished = "a replica serves another machine's copy of a scope this machine minted too, so the applications' new keys are not in use: " +
				"rotate from the machine that deployed it"
		case !result.Active && res.Problem != "":
			result.Unfinished = fmt.Sprintf("the hand-over did not happen (above), so the applications' new keys are not in use: once what it names is fixed, 'farcast storage key rotate %s' again", instance)
		case result.Active && (len(res.HeldOnly) > 0 || len(res.Unreached)+len(res.Refused) > 0):
			result.Status = "partial"
			result.Next = fmt.Sprintf("farcast storage unseal %s", instance)
			result.Unfinished = fmt.Sprintf("not every replica writes under the new keys yet; 'farcast storage unseal %s' finishes it", instance)
		}
	}
	if !result.Active {
		result.Status = "held"
		if strings.HasPrefix(result.Next, "farcast storage key rekey") {
			result.Next = fmt.Sprintf("farcast storage key rotate %s", instance)
		}
		if result.Unfinished == "" {
			result.Unfinished = fmt.Sprintf("the applications' new keys are not in use yet; 'farcast storage key rotate %s' again, once every replica is serving and answers, finishes a rotation", instance)
		}
	}
	// Only a rotation that reached a scope changes what a keeper's bundle
	// must hold; the instance's own key space is never in one.
	if merr == nil && len(scopes) > 0 {
		result.Reenrol = keepersToReenrol(meta)
	}
	// The final pin, which retires the old keys, needs a replica writing
	// under the new ones (the operator's rule of 2026-12-05, design §21):
	// with the new keys in use on none, this machine put back on its old
	// keys or not, no run writes it, and nothing of it is read. With them in
	// use it follows what this machine now writes under.
	var pinUnwritten error
	switch {
	case merr != nil || !pinMeta(meta) || len(scopes) == 0:
	case !checked:
		result.Pin = "not moved: the hand-over did not check this keyring against the replicas, so it says nothing about the instance's keys"
	case conf != nil && holdErr != nil:
		result.Pin = "not written: " + terminalText(holdErr.Error())
	case conf != nil:
		result.Pin, pinUnwritten = c.finishPlannedPin(ctx, env, meta, ps, *conf, holdPin, result.Active, lastK, planned, outcome)
	default:
		result.Pin, pinUnwritten = c.finishPin(ctx, env, meta, ps, pinErr, lastK, result.Active, outcome)
	}
	if err := env.Printer.Print(result); err != nil {
		return err
	}
	// Under --confirm the hold stage's failure, whatever Unfinished says,
	// and a pin another writer moved after the comparison, are the
	// command's error, with their own kinds: plan_changed is never an
	// unfinished rotation (A23-45).
	if holdErr != nil {
		return holdErr
	}
	if conf != nil && pinUnwritten != nil && kindOf(pinUnwritten) == kindPlanChanged {
		return pinUnwritten
	}
	if pinUnwritten != nil && result.Unfinished == "" {
		return pinUnwritten
	}
	if result.Unfinished != "" {
		// Not success: what an operator rotates for — retiring what a lost
		// keeper holds — has not happened everywhere, and a 'rotate && rekey'
		// must stop here.
		return rotationUnfinished(result.Unfinished)
	}
	return nil
}

// unplannedOutcome is which of A23-11's outcomes a hand-over that left the
// new keys in use on no replica ended in: this machine went back to its old
// keys (putBack, set only where that save landed); no replica took the push
// that would put them in use, and this machine stays on them; every replica
// held them and this machine could not record them as in use
// (heldUnrecorded); a replica refused the held push; or the replicas never
// took the held keys. An activated hand-over is not a put-back for having
// been activated: putting this machine back is a save of its own, which a
// replica that refused and then did not answer, or a pin that retired the
// old keys, or a failed save, leaves undone. Nor is heldUnrecorded a
// refusal: until 2026-12-05 a written hold that was not activated, which is
// only ever that, was named a replica's refusal (design §21).
func unplannedOutcome(res handOverResult, putBack bool) string {
	switch {
	case putBack:
		return outcomePutBack
	case res.Activated:
		return outcomeStayed
	case res.Cause == heldUnrecorded:
		return outcomeUnrecorded
	case res.Held != nil && len(res.Held.Refused) > 0:
		return outcomeRefused
	}
	return outcomeNeverHeld
}

// warnUnraised prints a warning for each replica that did not take a pin
// live.
func warnUnraised(env *Env, rows []pinRaise) {
	for _, row := range rows {
		if !row.Raised {
			fprintf(env.Err, "warning: keyholder replica %d %s\n", row.Ordinal, row.Note)
		}
	}
}

// finishPin writes the pin from the keyring this rotation left saved, retiring
// what it replaced, and hands it to every replica now, once some replica
// writes under the new keys (inUse). With them in use on none it writes and
// reads nothing, and the line says so, naming the outcome (unplannedOutcome)
// and storage key pin for once the keys settle (msgRotateNotInUse): a final
// pin then would retire the keys every replica still writes under. It never
// blocks the rotation: the keys moved whether or not the pin did, and the
// error it returns is printed after the result.
func (c *keyRotateCommand) finishPin(ctx context.Context, env *Env, meta *config.InstanceMetadata, ps pinStore, pinErr error, k datasphere.Keyring,
	inUse bool, outcome string) (string, error) {
	if !inUse {
		return fmt.Sprintf(msgRotateNotInUse, outcome, pinStep(meta, "writes it once the keys settle")),
			rotationUnfinished("the key pin was not moved: the new keys are in use on no replica; " + pinStep(meta, "writes it once the keys settle"))
	}
	unwritten := func(err error) (string, error) {
		var behind *pinBehind
		if errors.As(err, &behind) {
			// Ahead, not behind: the pin already refuses what this rotation
			// would have it refuse, and this keyring is what it is ahead of.
			line := fmt.Sprintf("NOT moved: %v. %s", behind, behindRemedyFor(behind, meta))
			return line, rotationUnfinished("the key pin is ahead of this keyring; " + behindRemedyFor(behind, meta))
		}
		return pinNotWrittenLine(err, meta), rotationUnfinished("the key pin was not written; " + pinStep(meta, "writes it"))
	}
	if ps == nil || pinErr != nil {
		if pinErr == nil {
			pinErr = errors.New("the pin was not reached")
		}
		return unwritten(pinErr)
	}
	w, err := writePinLoop(ctx, ps, k, true, false)
	if err != nil {
		return unwritten(err)
	}
	return c.handPin(ctx, env, meta, w.Pin, k), nil
}

// pinNotWrittenLine is the result's pin line when the pin could not be
// written, quoting why as it is built (A21-7), then what is left to run:
// storage key pin, said by the writer's route (ADR 0024 M3b.8, pinStep),
// then the rekey.
func pinNotWrittenLine(err error, meta *config.InstanceMetadata) string {
	name := meta.Name
	next := fmt.Sprintf("Run %s, then 'farcast storage key rekey %s'", pinRemedy(name), name)
	if !writerOpensHere(meta) {
		next = fmt.Sprintf("%s; then 'farcast storage key rekey %s'", pinStep(meta, "writes it"), name)
	}
	return fmt.Sprintf("NOT written (%s): a replica that restarts may still admit a bundle from before this rotation. %s", terminalText(err.Error()), next)
}

// finishPlannedPin is finishPin under --confirm (ADR 0023 M2.6, A23-45 step
// 6, A23-11). After a hand-over that put the new keys in use on some replica
// (inUse), with the hold written, it reads the pin again, which must be
// exactly the hold-stage pin — another writer since, or a conflict on the
// write, is plan_changed, nothing is written over it, and the line names the
// pin and the rekey still to do (msgRotateFinalPinChanged), the keys being in
// use — and writes the pin from the keyring this rotation left saved, k,
// once, at the version just read, only when it is, its new keys mapped back
// to their placeholders, the final pin the plan listed. After any other
// ending (outcome) it reads and writes no pin: the keys stay as the hand-over
// left them, the line says so, and the rotation is unfinished, internal, as
// an interactive one's is. That includes every ending whose new keys no
// replica uses, this machine put back on its old keys or not, so a pin
// unread or moved after a put-back is never NOT written or plan_changed.
// Any other failure to read or write keeps its own kind.
func (c *keyRotateCommand) finishPlannedPin(ctx context.Context, env *Env, meta *config.InstanceMetadata, ps pinStore, p preparedRotate,
	hold *dskeyholder.Pin, inUse bool, k datasphere.Keyring, planned map[datasphere.KeyID]datasphere.KeyID, outcome string) (string, error) {
	name := meta.Name
	unplanned := func() (string, error) {
		return fmt.Sprintf(msgRotateUnplanned, outcome, pinStep(meta, "writes it once the keys settle")),
			rotationUnfinished("the key pin was not moved: the rotation ended in a state its plan did not describe; " + pinStep(meta, "writes it once the keys settle"))
	}
	if hold == nil || !inUse {
		return unplanned()
	}
	cur, present, rv, invalid, err := readPin(ctx, ps)
	if err != nil {
		return pinNotWrittenLine(err, meta), err
	}
	if !present || invalid != nil || !cur.Equal(*hold) {
		return fmt.Sprintf(msgRotateFinalPinChanged, pinRemedy(terminalText(name)), terminalText(name)), inAskWords(p.answer(), withKind(kindPlanChanged, errors.New(msgPinChanged)))
	}
	dec, err := decidePin(cur, present, rv, invalid, kekLists(k), true, false)
	if err != nil || !dec.writes() || !mappedBack(dec.pin, planned).Equal(p.final.pin) {
		return unplanned()
	}
	w, err := writePinOnce(ctx, ps, dec.pin, dec.rv)
	if err != nil {
		if kindOf(err) == kindPlanChanged {
			return fmt.Sprintf(msgRotateFinalPinChanged, pinRemedy(terminalText(name)), terminalText(name)), inAskWords(p.answer(), err)
		}
		return pinNotWrittenLine(err, meta), err
	}
	return c.handPin(ctx, env, meta, w.Pin, k), nil
}

// handPin hands the pin a rotation wrote to every replica now, and is the
// result's pin line: what the pin holds, and how many replicas enforce it.
func (c *keyRotateCommand) handPin(ctx context.Context, env *Env, meta *config.InstanceMetadata, pin dskeyholder.Pin, k datasphere.Keyring) string {
	line := fmt.Sprintf("requires %s, retires %s", plural(len(pin.Require), "key", "keys"), plural(len(pin.Retired), "key", "keys"))
	client, done, err := c.newKeyholder(ctx, env, meta.Name)
	if err != nil {
		return line + fmt.Sprintf("; not handed to the replicas live (%s) — each loads it when it next restarts", output.ErrorText(err.Error()))
	}
	defer done()
	raised := 0
	for _, row := range raisePins(ctx, client, replicaCount(meta), pin, false, meta, heldKeys(k)) {
		if row.Raised {
			raised++
		} else {
			fprintf(env.Err, "warning: keyholder replica %d %s\n", row.Ordinal, row.Note)
		}
	}
	return line + fmt.Sprintf("; %d of %d replicas enforce it now", raised, replicaCount(meta))
}

// pinVerdictAt reads the instance's pin and checks a keyring against it. No
// pin, or one that cannot be read, has nothing to say, so it reads as nil.
func pinVerdictAt(ctx context.Context, ps pinStore, k datasphere.Keyring) *pinBehind {
	cur, present, _, invalid, err := readPin(ctx, ps)
	if err != nil || !present || invalid != nil {
		return nil
	}
	return pinVerdict(cur, k)
}

// rotationUnfinished is a rotation that did not reach every serving replica,
// saying what finishes it.
type rotationUnfinished string

func (r rotationUnfinished) Error() string { return string(r) }

// keepersToReenrol names every keeper device that has not been revoked — each one
// holding a bundle a rotation or a new application has just made stale.
func keepersToReenrol(meta *config.InstanceMetadata) []string {
	var out []string
	for _, k := range meta.Keepers {
		if !k.Revoked {
			out = append(out, k.Device)
		}
	}
	return out
}

// describeRotation says, in one line, where the new keys are and what is left.
// stays is why this machine stays on the new keys after a push that put them
// in use on no replica, and "" when it is not on them; it then takes the
// place of their being unused here.
func describeRotation(res handOverResult, instance, stays string) string {
	again := fmt.Sprintf("'farcast storage key rotate %s'", instance)
	unused := "The applications' new keys are held and unused everywhere, this machine included (the instance key space's new key is in use here already)"
	switch {
	case res.Problem != "" && res.ForeignCopy:
		return fmt.Sprintf("not handed the new keys: %s. %s", res.Problem, unused)
	case res.Problem != "":
		return fmt.Sprintf("not handed the new keys: %s. %s. Run %s again once that is fixed", res.Problem, unused, again)
	case res.Behind != "" && len(res.Loaded) == 0:
		return fmt.Sprintf("not handed the new keys: %s. %s", res.Behind, unused)
	case res.Behind != "":
		return fmt.Sprintf("%d of %d replicas write under the new keys (generation %d); then %s", len(res.Loaded), res.Total, res.Generation, res.Behind)
	case !res.Activated && res.Cause == heldNoneServing:
		return fmt.Sprintf("%s: %s, and with none serving nothing would stop a keeper re-seeding the keys from before. "+
			"Run 'farcast storage unseal %s', then %s again", unused, res.Reason, instance, again)
	case !res.Activated && res.Cause == heldUnrecorded:
		return fmt.Sprintf("every replica took the new keys to hold, but %s. %s. Run %s again once keys.yaml can be written; "+
			"the keys minted now stay held and unused", res.Reason, unused, again)
	case !res.Activated && res.Cause == heldChanged:
		return fmt.Sprintf("every replica took the new keys to hold, but %s (see 'farcast storage state %s'). %s. Run %s again; "+
			"the keys minted now stay held and unused", res.Reason, instance, unused, again)
	case !res.Activated && res.Cause == heldUnpinned:
		return fmt.Sprintf("every replica took the new keys to hold, but %s. %s. Run %s again once the key pin can be written; "+
			"the keys minted now stay held and unused", res.Reason, unused, again)
	case !res.Activated:
		return fmt.Sprintf("the new keys are held by %d of %d replicas and in use on none, because %s (see 'farcast storage state %s'). %s. "+
			"Run %s again once every replica is serving and answers; the keys minted now stay held and unused",
			len(res.Loaded), res.Total, res.Reason, instance, unused, again)
	case len(res.Loaded) == 0:
		if stays != "" {
			unused = stays
		}
		return fmt.Sprintf("every replica that answered took the new keys to hold, but the push that would have them use the keys reached none "+
			"(see 'farcast storage state %s'). %s. Run %s again once every replica is serving and answers", instance, unused, again)
	case res.Complete():
		return fmt.Sprintf("all %d replicas hold the new keys and write under them (generation %d)", res.Total, res.Generation)
	default:
		line := fmt.Sprintf("%d of %d replicas write under the new keys (generation %d)", len(res.Loaded), res.Total, res.Generation)
		if n := len(res.HeldOnly); n > 0 {
			line += fmt.Sprintf("; %d hold them without using them yet, and still read everything — 'farcast storage unseal %s' finishes it", n, instance)
		}
		if n := len(res.Unreached) + len(res.Refused) - len(res.HeldOnly); n > 0 {
			line += fmt.Sprintf("; %d took them to hold and then did not answer — 'farcast storage state %s' says what each holds, and 'farcast storage unseal %s' brings it to the new keys", n, instance, instance)
		}
		if len(res.Waiting) > 0 {
			line += fmt.Sprintf("; %d sealed, and receive them on the next 'farcast storage unseal %s'", len(res.Waiting), instance)
		}
		return line
	}
}

type scopeRotated struct {
	Scope    string `json:"scope"`
	Previous string `json:"previous"`
	Active   string `json:"active"`
}

type keyRotateResult struct {
	Instance  string         `json:"instance"`
	RotatedTo string         `json:"rotated_to"`
	Scopes    []scopeRotated `json:"scopes,omitempty"`
	// Active reports whether the applications' new keys are in use. When it
	// is false they are held, by this machine and by whichever replicas took
	// them, and wrap nothing yet.
	Active    bool   `json:"active"`
	Keyholder string `json:"keyholder,omitempty"`
	// Unfinished says what is left, when the rotation is not in use on
	// every replica that serves.
	Unfinished string   `json:"unfinished,omitempty"`
	Reenrol    []string `json:"reenrol,omitempty"`
	// Pin says what the instance's key pin now holds, or that it could not be
	// written.
	Pin    string `json:"pin,omitempty"`
	Next   string `json:"next"`
	Status string `json:"status"`
}

func (r keyRotateResult) Human(w io.Writer) error {
	if r.Active {
		fprintf(w, "✓ %q now wraps new writes under new keys\n", r.Instance)
	} else {
		fprintf(w, "! %q holds new application keys that are NOT in use yet\n", r.Instance)
	}
	fprintf(w, "  instance key space   %s\n", r.RotatedTo)
	for _, sc := range r.Scopes {
		fprintf(w, "  scope %-14s %s -> %s\n", sc.Scope, sc.Previous, sc.Active)
	}
	if r.Keyholder != "" {
		fprintf(w, "  keyholder: %s\n", r.Keyholder)
	}
	if r.Pin != "" {
		fprintf(w, "  key pin:   %s\n", r.Pin)
	}
	if r.Active && r.Unfinished == "" {
		fprintf(w, "  existing objects still read under their original keys; move them with:\n      %s\n", r.Next)
	}
	if len(r.Reenrol) > 0 {
		if r.Active {
			fprintf(w, "\nEvery keeper's bundle predates this rotation. Re-enrol each device — until\n")
			fprintf(w, "you do, it refuses to re-seed, and a restarted replica waits for an unseal:\n")
		} else {
			fprintf(w, "\nA keeper refuses to re-seed once a serving replica holds a key its bundle lacks,\n")
			fprintf(w, "so the ones enrolled before this may already refuse. Re-enrol each device once a\n")
			fprintf(w, "rotation has finished:\n")
		}
		// Each line names a keeper device as the record holds it.
		for _, line := range reenrolLines(r.Instance, r.Reenrol) {
			fprintf(w, "      %s\n", terminalText(line))
		}
	}
	if len(r.Scopes) > 0 {
		fprintf(w, "\nNames stay where they were: a scope's name key cannot rotate, so anything that\n")
		fprintf(w, "held an old bundle can still compute where that scope's objects are stored.\n")
	}
	return nil
}

// ---------------------------------------------------------------- rekey

type keyRekeyCommand struct {
	assumeYes bool
	dryRun    bool
	// newKeyholder reaches the keyholder for the gate; nil dials it.
	newKeyholder keyholderOpener
}

func (*keyRekeyCommand) Name() string { return "rekey" }
func (*keyRekeyCommand) Synopsis() string {
	return "Rewrite objects under the active key-encryption keys"
}

func (*keyRekeyCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast storage key rekey <instance>[:<prefix>] [--dry-run] [-y]

Rewrite each stored object's header so its data key is wrapped under the
active key-encryption key of the key space it lives in — the instance's own,
or its application's scope. The encrypted body is not touched.

This is the most expensive command in the CLI: a cloud object cannot be
patched in place, so changing 68 bytes of header costs a full download and a
full upload of every object. --dry-run reports what it would move first.

It refuses to move an application's objects until every keyholder replica is
serving and holds that application's current key. A replica without it could
not read a single object rekey moved. 'farcast storage unseal' brings every
replica up to the current keys.

It is resumable and safe to interrupt — every object stays readable throughout,
because the old keys remain in the keyring.

With --yes it lists and rewrites as the instance's writer, in one session.
Otherwise the listing is read first as the instance's reader, where 'farcast
reader grant' has verified it and granted it the bucket; where no reader may,
the bucket is read as the writer only after a first question, then listed and
counted before 'Proceed'. With a keyholder deployed, its check is made through
FatLine over the keyring that listed. A machine that cannot open the writer is
refused before anything is read. The rewrites are made as the instance's
writer only after 'Proceed' or --yes. --dry-run reads as the instance's reader
alone and never opens the writer: with no reader that may read the bucket it
is refused, --yes or not. With nothing to rewrite it asks nothing more.

` + rotationScopeWarning)
}

func (c *keyRekeyCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.assumeYes, "yes", false, "skip the confirmation")
	fs.BoolVar(&c.assumeYes, "y", false, "skip the confirmation")
	fs.BoolVar(&c.dryRun, "dry-run", false, "report what would move, change nothing")
}

// msgRekeyKeyringChanged refuses a rekey whose writer's keyring is not the
// one its listing and its keyholder gate read (ADR 0024 M3b.10, departure
// 15). Its values are the instance and the operand as given, prefix and
// all, so a run over a prefix is told to rekey that prefix again, never the
// whole bucket.
const msgRekeyKeyringChanged = "instance %q's storage keyring changed between the listing and the writer's open; " +
	"nothing was rewritten; run 'farcast storage key rekey %s' again"

// rekeyKeyringChanged is msgRekeyKeyringChanged as the command answered in m
// refuses it: after a terminal's yes, whose question the listing answered,
// plan_changed; under --yes the message alone, internal, as toolchainMoved
// maps them.
func rekeyKeyringChanged(m consentMode, instance, operand string) error {
	err := fmt.Errorf(msgRekeyKeyringChanged, instance, operand)
	if m == consentAsk {
		return withKind(kindPlanChanged, err)
	}
	return err
}

// Run rekeys (ADR 0024 M3b.10, D4; M3b.11, E2). The record
// (storageRecord); then, but for --dry-run, the writer this machine opens,
// from the record and by a stat alone (googleWriterRefused,
// writerKeyHere), before anything is read. Then, in three paths:
//   - --yes, but for --dry-run: one session, the writer's, with --yes's
//     consent, lists, gates and rewrites; no reader is opened.
//   - a reader that may read the bucket (bucketReadable): it lists before
//     any consent (openStorageRead), a listing that cannot be opened
//     refusing the rekey (readerReadFailed); the keyholder gate, with a
//     keyholder deployed, is read through FatLine over the reader's keyring;
//     --dry-run reports and returns; only after "Proceed" is the writer
//     opened, its keyring the one the gate decided over, byte for byte.
//   - no usable reader: --dry-run, which never opens the writer, is refused
//     (msgDryRunNeedsReader); with no terminal it is refused before
//     anything is read (msgDeleteNeedsAnswer); in a terminal a first
//     question asks to read the bucket as the writer
//     (msgReadAsWriterQuestion), and only after its yes the writer opens,
//     lists and gates, and "Proceed" is asked over that listing, the
//     rewrites made in the same session.
//
// With nothing to rewrite it says so and returns, asking nothing more.
// Each object is rewritten through the writer's store of the key space
// that named it.
func (c *keyRekeyCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) != 1 {
		return usagef("storage key rekey takes one <instance>[:<prefix>] argument")
	}
	// The bare instance is what this command's own usage, and rotate's next
	// step, have always printed. parseLocator reads a colon-less operand as a
	// local path, so the form the CLI told operators to type was refused.
	loc, err := instanceLocator(env.ConfigDir, "storage key rekey", args[0])
	if err != nil {
		return err
	}
	meta, err := storageRecord(env.ConfigDir, loc.Instance)
	if err != nil {
		return err
	}
	if !c.dryRun {
		if err := googleWriterRefused(loc.Instance, meta); err != nil {
			return err
		}
		if err := writerKeyHere(env.ConfigDir, loc.Instance, meta); err != nil {
			return err
		}
	}
	if c.assumeYes && !c.dryRun {
		session, err := openStorageWriter(ctx, env, meta, writerConsent(consentYes, true), storage.Options{})
		if err != nil {
			return err
		}
		return c.rekeyIn(ctx, env, loc, args[0], session, nil, consentYes)
	}
	state, err := bucketReadable(env, meta)
	if err != nil {
		return err
	}
	if state != "" {
		if c.dryRun {
			return dryRunNeedsReader(meta, state)
		}
		if !isInteractive(env) {
			return usagef(msgDeleteNeedsAnswer, loc.Instance, shownState(state))
		}
		p := newPrompter(env.In, env.Err)
		ok, err := p.yesNo(fmt.Sprintf(msgReadAsWriterQuestion, loc.Instance, shownState(state), "storage key rekey"))
		if err != nil {
			return err
		}
		if !ok {
			fprintln(env.Err, "Aborted.")
			return nil
		}
		session, err := openStorageWriter(ctx, env, meta, writerConsent(consentAsk, true), storage.Options{})
		if err != nil {
			return err
		}
		return c.rekeyIn(ctx, env, loc, args[0], session, p, consentAsk)
	}

	read, err := openStorageRead(ctx, env, meta, false, false)
	if err != nil {
		return readerReadFailed(meta, err)
	}
	entries, bytes, touched := rekeyListing(ctx, env, read, loc.Key)
	gateErr := c.gate(ctx, env, loc.Instance, read.Keyring, touched)
	if c.dryRun {
		res := keyRekeyResult{
			Instance: loc.Instance, Candidates: len(entries), Bytes: bytes, Scopes: len(touched),
			DryRun: true, Status: "would rekey",
		}
		if gateErr != nil {
			res.Blocked = gateErr.Error()
		}
		return env.Printer.Print(res)
	}
	if gateErr != nil {
		return gateErr
	}
	// Nothing to rewrite: no question, and no writer opened for it, as rm
	// opens none for nothing to delete.
	if len(entries) == 0 {
		return env.Printer.Print(keyRekeyResult{Instance: loc.Instance, Status: "nothing to rekey"})
	}
	fprintf(env.Err, "%s\n", rotationScopeWarning)
	if !isInteractive(env) {
		return usagef("refusing to rekey %d object(s) without confirmation; pass --yes", len(entries))
	}
	ok, err := rekeyProceed(env, newPrompter(env.In, env.Err), len(entries), bytes)
	if err != nil || !ok {
		return err
	}
	session, err := openStorageWriter(ctx, env, meta, writerConsent(consentAsk, true), storage.Options{})
	if err != nil {
		return err
	}
	// The gate decided over the listing's keyring which keys the replicas
	// hold. A rotation landing between the two sessions would move objects
	// onto a key no replica holds, the failure the gate exists to prevent, so
	// the writer's keyring must be that one.
	same, err := sameKeyring(read.Keyring, session.Keyring)
	if err != nil {
		return err
	}
	if !same {
		return rekeyKeyringChanged(consentAsk, loc.Instance, terminalText(args[0]))
	}
	return rekeyEntries(ctx, env, loc.Instance, session, entries, bytes, touched)
}

// rekeyIn is rekey in one session, the writer's (ADR 0024 M3b.11, E2): it
// lists, gates over the session's keyring, and, with something to rewrite,
// warns, asks "Proceed" on p in a terminal (m consentAsk), and rewrites in
// the same session; under --yes (m consentYes) it asks nothing.
func (c *keyRekeyCommand) rekeyIn(ctx context.Context, env *Env, loc locator, operand string, session *storage.Session, p *prompter, m consentMode) error {
	entries, bytes, touched := rekeyListing(ctx, env, session, loc.Key)
	if err := c.gate(ctx, env, loc.Instance, session.Keyring, touched); err != nil {
		return err
	}
	if len(entries) == 0 {
		return env.Printer.Print(keyRekeyResult{Instance: loc.Instance, Status: "nothing to rekey"})
	}
	fprintf(env.Err, "%s\n", rotationScopeWarning)
	if m == consentAsk {
		ok, err := rekeyProceed(env, p, len(entries), bytes)
		if err != nil || !ok {
			return err
		}
	}
	return rekeyEntries(ctx, env, loc.Instance, session, entries, bytes, touched)
}

// rekeyListing lists every key space under prefix through session
// (listKeySpaces), warning on stderr of each object it could not name, and
// returns the entries, their stored bytes and the application scopes they
// touch.
func rekeyListing(ctx context.Context, env *Env, session *storage.Session, prefix string) ([]spacedEntry, int64, map[string]bool) {
	// Every key space, not the master alone. Listing only the master used to
	// drop every application object as one this keyring did not write — so
	// rekey rewrote nothing, and said "rekeyed".
	entries, listErr := listKeySpaces(ctx, session, prefix)
	if listErr != nil {
		// One line per object a listing could not name, each naming it as
		// the bucket does: the lines stay, and nothing in them acts on the
		// terminal (ADR 0023 M2.6d, A28-3).
		fprintf(env.Err, "Warning: %s\n", output.ErrorText(listErr.Error()))
	}
	var bytes int64
	touched := map[string]bool{}
	for _, e := range entries {
		bytes += e.Size
		if e.Scope != "" {
			touched[e.Scope] = true
		}
	}
	return entries, bytes, touched
}

// rekeyProceed is rekey's question in a terminal, on p: what it reads and
// rewrites, then "Proceed". A no prints "Aborted." and is false with no
// error.
func rekeyProceed(env *Env, p *prompter, objects int, bytes int64) (bool, error) {
	fprintf(env.Err, "This reads and rewrites %d object(s), %s in total.\n", objects, humanBytes(bytes))
	ok, err := p.yesNo("Proceed")
	if err != nil {
		return false, err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
	}
	return ok, nil
}

// rekeyEntries rewrites each of entries through session, the writer's, and
// prints the result.
func rekeyEntries(ctx context.Context, env *Env, instance string, session *storage.Session, entries []spacedEntry, bytes int64, touched map[string]bool) error {
	spaces, err := session.KeySpaces()
	if err != nil {
		return err
	}
	byScope := make(map[string]*datasphere.Store, len(spaces))
	for _, space := range spaces {
		byScope[space.Scope] = space.Store
	}

	result := keyRekeyResult{Instance: instance, Candidates: len(entries), Bytes: bytes, Scopes: len(touched), Status: "rekeyed"}
	for _, e := range entries {
		// Each object through the writer's store of the key space that NAMED
		// it in the listing — its scope's, or the master's — and so under
		// that space's active KEK. Never by its key: an object the master
		// wrote under a scope's prefix is named by the master alone.
		store, ok := byScope[e.Scope]
		if !ok {
			return fmt.Errorf("rekey: the writer's keyring holds no key space %q, which the listing named", e.Scope)
		}
		moved, err := store.Rekey(ctx, e.Key)
		if err != nil {
			// Report where it stopped: every object is still readable, so a
			// re-run picks up from here rather than starting over.
			return fmt.Errorf("rekey stopped at %q after %d rewritten: %w; every object remains readable — re-run to continue", e.Key, result.Rewritten, err)
		}
		if moved {
			result.Rewritten++
		} else {
			result.Skipped++
		}
	}
	return env.Printer.Print(result)
}

// sameKeyring reports whether a and b are the same keyring, byte for byte
// as each marshals.
func sameKeyring(a, b datasphere.Keyring) (bool, error) {
	ab, err := a.Marshal()
	if err != nil {
		return false, err
	}
	bb, err := b.Marshal()
	if err != nil {
		return false, err
	}
	return string(ab) == string(bb), nil
}

// gate refuses to move any application's objects onto a key the keyholder
// does not hold — or onto a key that is not the one being rotated to.
//
// Rekey wraps each object's data key under its scope's ACTIVE KEK, in this
// machine's keyring. Three things have to be true for that to retire anything:
//
//   - That active key is the newest the scope holds. After a rotation that did
//     not finish, this machine's keyring holds the new key unused and the old
//     one active, so rekey would move nothing anywhere a lost keeper's bundle
//     cannot follow — and say "rekeyed".
//   - Every replica holds it, or the objects rekey moves become unreadable to
//     the applications that replica serves.
//   - Every replica writes under it, or each keeps writing new objects under
//     the old key, undoing the rotation one write at a time.
//
// A sealed replica blocks it too. It holds no keys now, and the keys it next
// holds depend on who unseals it: 'storage unseal' brings the current ones,
// but a keeper enrolled before the rotation would bring the old ones.
func (c *keyRekeyCommand) gate(ctx context.Context, env *Env, instance string, keyring datasphere.Keyring, touched map[string]bool) error {
	if len(touched) == 0 {
		return nil // the instance's own key space: no keyholder ever holds it
	}
	names := slices.Sorted(maps.Keys(touched))
	var problems, remedies []string
	remedy := func(r string) {
		if !slices.Contains(remedies, r) {
			remedies = append(remedies, r)
		}
	}
	for _, name := range names {
		if scope, ok := keyring.ScopeNamed(name); ok && unfinishedRotation(scope) {
			problems = append(problems, fmt.Sprintf("this machine's keyring holds a newer key for %s than the one it uses — a rotation that did not finish, "+
				"so rekey would move its objects onto the key being retired", name))
			remedy(fmt.Sprintf("farcast storage key rotate %s", instance))
		}
	}

	meta, err := env.ConfigDir.LoadInstanceMetadata(instance)
	if err != nil {
		return err
	}
	if meta.Keyholder != nil && meta.Keyholder.Deployed {
		open := c.newKeyholder
		if open == nil {
			open = openKeyholder
		}
		client, done, err := open(ctx, env, instance)
		if err != nil {
			return fmt.Errorf("rekey cannot confirm the keyholder holds the current keys, so it moves nothing: %w", err)
		}
		defer done()
		for i := range replicaCount(meta) {
			st, err := client.State(ctx, i)
			switch {
			// A problem is one bullet of a refusal a dry run prints as it is
			// and a real run returns as its error, which keeps its newlines:
			// what a replica said goes in quoted, so it cannot act on the
			// terminal or start a bullet of its own. The refusal itself is
			// several lines by design, and is not quoted whole.
			case err != nil:
				problems = append(problems, fmt.Sprintf("replica %d did not answer (%s)", i, terminalText(err.Error())))
				remedy(fmt.Sprintf("farcast storage state %s   (to see why it does not answer)", instance))
			case st.Sealed():
				problems = append(problems, fmt.Sprintf("replica %d is %s", i, terminalText(st.Phase)))
				remedy(fmt.Sprintf("farcast storage unseal %s", instance))
			case outdatedImage(st):
				problems = append(problems, fmt.Sprintf("replica %d runs a keyholder image older than this CLI and does not say which keys it holds", i))
				// deploy restarts the replicas sealed; the unseal after it is
				// the next remedy line.
				remedy(fmt.Sprintf("farcast storage deploy %s", instance))
				remedy(fmt.Sprintf("farcast storage unseal %s", instance))
			default:
				for _, name := range names {
					d, differs := scopeAgainst(name, st.Keys, keyring)
					if !differs {
						continue
					}
					problems = append(problems, fmt.Sprintf("replica %d %s", i, d.Note))
					switch d.Kind {
					case diffForeignCopy:
						remedy(fmt.Sprintf("(nothing on this machine: rekey %s from the machine that deployed it)", name))
					case diffBehind:
						remedy(fmt.Sprintf("farcast storage unseal %s   (it refuses, and says how to bring this keyring up to date)", instance))
					default:
						remedy(fmt.Sprintf("farcast storage unseal %s", instance))
					}
				}
			}
		}
	}
	if len(problems) == 0 {
		return nil
	}
	// The fleet first: a rotation run while a replica is sealed or silent
	// stops at the hold again.
	rotate := fmt.Sprintf("farcast storage key rotate %s", instance)
	if i := slices.Index(remedies, rotate); i >= 0 {
		remedies = append(append(remedies[:i:i], remedies[i+1:]...), rotate)
	}
	return fmt.Errorf("rekey moves nothing until this machine's newest keys are the ones every keyholder replica holds and uses:\n  - %s\n"+
		"Run:\n\n  %s\n\nthen rekey again",
		strings.Join(problems, "\n  - "), strings.Join(remedies, "\n  "))
}

// unfinishedRotation reports whether a scope holds a key-encryption key minted
// after the one it uses: a rotation's key, held and never put in use.
func unfinishedRotation(s datasphere.Scope) bool {
	keks := s.Keyring().KEKs()
	for _, e := range keks[1:] {
		if e.Created.After(keks[0].Created) {
			return true
		}
	}
	return false
}

type keyRekeyResult struct {
	Instance   string `json:"instance"`
	Candidates int    `json:"candidates"`
	Rewritten  int    `json:"rewritten"`
	Skipped    int    `json:"skipped"`
	Bytes      int64  `json:"bytes"`
	// Scopes counts the application scopes the objects belong to.
	Scopes int  `json:"scopes"`
	DryRun bool `json:"dry_run,omitempty"`
	// Blocked is why a real run would refuse, reported by a dry run.
	Blocked string `json:"blocked,omitempty"`
	Status  string `json:"status"`
}

func (r keyRekeyResult) Human(w io.Writer) error {
	if r.DryRun {
		fprintf(w, "would rekey %d object(s) across %d application scope(s), reading and rewriting %s\n", r.Candidates, r.Scopes, humanBytes(r.Bytes))
		if r.Blocked != "" {
			// Several lines by design (gate): each keeps its line, and
			// anything else that does not print — an opener's error, say — is
			// escaped in place (ADR 0023 M2.6d, A28-3).
			fprintf(w, "\nbut a real run would refuse: %s\n", output.ErrorText(r.Blocked))
		}
		return nil
	}
	if r.Status == "nothing to rekey" {
		fprintln(w, "nothing to rekey")
		return nil
	}
	fprintf(w, "✓ rekeyed %q\n  rewritten: %d\n  already active: %d\n", r.Instance, r.Rewritten, r.Skipped)
	if r.Candidates > 0 && r.Rewritten == 0 {
		// Not an error: every object was already under its active key. It is
		// also exactly what rekey printed when it could not see a single
		// application object, so it says which it was.
		fprintf(w, "  every one of the %d object(s) was already under its key space's active KEK\n", r.Candidates)
	}
	return nil
}

type keySimpleResult struct {
	Instance string `json:"instance"`
	Path     string `json:"path,omitempty"`
	Status   string `json:"status"`
}

func (r keySimpleResult) Human(w io.Writer) error {
	fprintf(w, "✓ %s %q", r.Status, r.Instance)
	if r.Path != "" {
		fprintf(w, " to %s (mode 0600)", r.Path)
	}
	fprintln(w, "")
	return nil
}

// keyExportSchema and keyExportKind are the export's own, in the words
// install's documents begin with (installDocument), so that the FarSight app
// holds its result to the farcast it checked, as it does every document.
const (
	keyExportSchema = 1
	keyExportKind   = "storage_key_export"
)

// keyExportResult is key export's result: where the copy is, and which
// farcast wrote it.
type keyExportResult struct {
	installDocument
	keySimpleResult
}

// maxStdinPassphrase is the longest passphrase stdin may give, in bytes, its
// line's end not counted.
const maxStdinPassphrase = 4 << 10

// readPassphrase reads a passphrase from a file or stdin. One on stdin that is
// longer than farcast reads is refused, never cut: a copy made under the cut
// one would open with no passphrase its owner knows.
//
// Never from a terminal prompt: doing that portably means either a new
// dependency in the binary that holds the operator's cloud credentials and the
// instance's CA key, or shelling out to stty. Neither is worth it for one
// command when a mode-0600 file the operator already controls does the job and
// a pipeline can use "-".
func readPassphrase(env *Env, path string) (string, error) {
	if path == "" {
		return "", usagef("--passphrase-file is required (use \"-\" to read stdin)")
	}
	var (
		data []byte
		err  error
	)
	if path == "-" {
		data, err = io.ReadAll(io.LimitReader(env.In, maxStdinPassphrase+3)) // a line's end, and one byte that is too many
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return "", err
	}
	passphrase := strings.TrimRight(string(data), "\r\n")
	switch {
	case passphrase == "":
		return "", usagef("the passphrase is empty")
	case path == "-" && (len(passphrase) > maxStdinPassphrase || len(data) > maxStdinPassphrase+2):
		return "", usagef("the passphrase on stdin is longer than %d bytes, the most farcast reads there; '--passphrase-file <path>' reads a longer one from a file", maxStdinPassphrase)
	}
	return passphrase, nil
}
