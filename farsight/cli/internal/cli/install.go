package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/buildinfo"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
	_ "github.com/sofmon/farcast/planck/providers" // register cloud adapters (gke)
)

// install from the paste (ADR 0024 D7, M3b.14). install draws a pending
// install's IDs and makes this machine's keys in its pending entry, shows
// the setup a project Owner pastes, takes back the line the setup's block
// prints (or, on the console route, the project's number), verifies the
// enrolment at Google, reads the project's clusters as the instance's
// reader, asks the cost question, and only after its yes hands the pending
// entry off to the instance's record, the keys with it, and creates the
// cluster as the instance's writer. Fallback 3 (--google-made-key) takes a
// key Google made for the drawn writer account in place of the keys, asked
// for at a terminal and never under --yes. A pending install is resumed
// with --coordinates, shown again with --setup-only and removed with
// --abandon. On the certificate route a terminal is asked about the whole
// FarCast instead (installask.go), and a verified install is planned with
// --plan and gone on with, in the same hand-off and create, with --confirm
// (installplan.go). That yes and --confirm go on after the cluster and make
// the whole (installwholerun.go); --yes makes the cluster and its image
// registry alone. An instance whose create did not finish is gone on with in
// the same ways (installfinish.go).
//
// With --new-project (2026-12-24) the project is one of the drawn IDs, and
// the setup makes it. The pending entry and then the record keep the mark
// (config's ProjectFromSetup), so no later run needs the flag, and an abandon
// or a release can say that the project is left over.
//
// This file imports devicekey and names three of its watched functions,
// each at the one site the custody scan lists (devicekey/custody_scan_test.go's
// custodyCallers): Enrol, through the package-level seam enrolDevice, which
// makes a pending install's keys; and OpenForEnrolment for the reader and
// for the writer, in openPendingEnrolment, a resumed verification's one
// opening of the enrolling keys. The writer's keys open after the cost
// question only through openRole (identity.go), as every command's do. It
// renders nothing itself: the setup, the abandon's teardown and the check
// of the answer are installsetup.go's, the one cli file beside release.go
// that imports setupblock.

const (
	defaultProvider = "gke"
	defaultRegion   = "us-central1" // FarCast/GKE default (ADR 0003); per-provider later
	clusterPrefix   = "farcast-"
	costCurrency    = "USD"
	costPeriod      = "monthly"
	maxInstanceName = 32 // so clusterPrefix+name stays within GKE's 40-char limit
)

// enrolDevice makes a pending install's keys: devicekey.Enrol, which is
// local. It is a variable so the package's tests count the keys install
// makes (R19: none for a recorded or pending name).
var enrolDevice = devicekey.Enrol

// installSettleClock is the settle rule's clock for install's verification:
// the wall clock. It is a variable so the package's tests end a refused
// verification at once, rather than after the settle bound.
var installSettleClock = wallSettleClock

type installCommand struct {
	name     string
	provider string
	project  string
	region   string
	// newProject has the setup make the instance's project, under an ID drawn
	// with the others, in place of --project (2026-12-24).
	newProject bool
	// given says which of --name, --provider, --project, --region and
	// --cost-limit were on the command line, whatever their value: a
	// resume keeps the values its install began with, so --cost-limit 0 or
	// --project '' beside one is refused as any other value is, not taken
	// for a flag left out; and --check judges the inputs it was given.
	given installGiven
	// check says what an install could be given on this machine, and what
	// it makes of the inputs beside it: installcheck.go.
	check bool
	// setupOnly shows the setup and stops: a fresh install's, or a pending
	// install's again (H4).
	setupOnly bool
	// coordinates is the line the setup's block printed, or the bare
	// project number on the console route, or stdinAnswer, which reads
	// either from stdin; coordinatesGiven says the flag was given at all, so
	// --coordinates '' is an answer that is refused, not a fresh install.
	coordinates      string
	coordinatesGiven bool
	// verifyOnly verifies a pending install's setup and stops:
	// installverify.go.
	verifyOnly bool
	// abandon removes a pending install, printing its setup's teardown.
	abandon bool
	// googleMadeKey is fallback 3's key file, a key Google made for the
	// drawn writer account; googleMadeKeyGiven says the flag was given.
	googleMadeKey      string
	googleMadeKeyGiven bool
	costLimit          float64
	assumeYes          bool
	// consent is --plan and --confirm (the wizard's W4): install's own plan
	// of a verified pending install, and, with --abandon, the abandon's.
	consent consentFlags
	// workDone ends the hold of a run that asks nothing (atWork).
	workDone func()
	// connect, readerGrant, kernel and storage are the commands whose steps
	// make a whole FarCast after its cluster. ensureDefaults makes them for
	// the runs that plan the whole, a terminal's question among them, and for
	// a new install's look at whether this farcast can make it (canMake).
	connect     *connectCommand
	readerGrant *readerGrantCommand
	kernel      *kernelDeployCommand
	storage     *storageDeployCommand
	// nameRand is what --check draws its suggested name from: crypto/rand's
	// reader when nil, and a test's.
	nameRand io.Reader
}

// ensureDefaults makes the commands of the parts that a test left unset, with
// none of their flags given.
func (c *installCommand) ensureDefaults() {
	whole := newWholeCommands()
	if c.connect == nil {
		c.connect = whole.connect
	}
	if c.readerGrant == nil {
		c.readerGrant = whole.reader
	}
	if c.kernel == nil {
		c.kernel = whole.kernel
	}
	if c.storage == nil {
		c.storage = whole.storage
	}
}

// wholeCommands are the commands whose steps the whole is made of.
func (c *installCommand) wholeCommands() wholeCommands {
	c.ensureDefaults()
	return wholeCommands{connect: c.connect, reader: c.readerGrant, kernel: c.kernel, storage: c.storage}
}

// preparedParts are wholeCommands with their defaults, as every plan of the
// whole is made with them.
func (c *installCommand) preparedParts(env *Env) wholeCommands {
	parts := c.wholeCommands()
	parts.prepare(env)
	// Its steps are the install's, so the install's log tells them.
	parts.storage.deployer.events = env.Events
	return parts
}

// installGiven is the value flags a command line held.
type installGiven struct {
	name, provider, project, region, costLimit bool
}

func (*installCommand) Name() string     { return "install" }
func (*installCommand) Synopsis() string { return "Provision a new instance on a cloud provider" }

func (*installCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast install [flags]
       farcast install --name <name> [--abandon] [--plan | --confirm <digest>]

Install a new FarCast instance from a setup you make in the cloud, or go on
with one that an earlier run left unfinished ('farcast install --name <name>'):

  1. install draws the instance's IDs and makes this machine's keys, then
     shows the setup: a block to paste into Cloud Shell as a project Owner,
     or with --new-project as an account that may make projects and use a
     billing account; the same setup as console steps; and the keys' public
     certificates;
  2. the block prints a line, which install takes back at its prompt or
     with --coordinates (on the console route, the project's number the
     console steps end with);
  3. install verifies the setup: each key's exchange and token, and each
     provider read back, waiting up to 10 minutes for Google's IAM;
  4. at a terminal it shows the whole FarCast, every part and what they
     cost a month, and asks once;
  5. only after the yes it records the instance, its keys moved into it,
     and makes the parts in turn, as the instance's writer.

Nothing billable is made before the question. A yes at a terminal, and
--confirm, make the whole FarCast: the cluster with its image registry, FatLine
with its load balancer, the instance's reader, TechnoCore, and DataSphere, whose
storage they open: the working keys go from this machine into the keyholder's
memory in the cluster, and the master keys stay here. --yes makes the cluster
and its image registry alone, and so does --google-made-key.

Modes:
  (none)                 At a terminal, with a name that is free: a new
                         install, which shows the setup, waits for the line
                         its block prints, and asks. With the --name of an
                         install that was verified, that stopped, or that
                         lacks a part: it asks about what is still missing.
  --check                Say what an install can be given, and make nothing:
                         whether this farcast can make FarCast's parts, the
                         regions farcast knows, what an instance costs
                         standing still, cost limits and a name to choose,
                         and what it makes of the --name, --project or
                         --new-project, --region or --cost-limit beside it.
                         It reads this machine's files alone and sends
                         nothing.
  --setup-only           Show the setup and stop: with no terminal, or with
                         --output json. On a pending install it shows the
                         same setup again, and makes nothing.
  --coordinates <line>   Resume a pending install with the line its block
                         printed, quoted as one argument, or on the console
                         route the bare project number. A line that a narrow
                         window broke into pieces is joined. With - for <line>
                         it is read from a pipe or a file on stdin, and never
                         sits in the process list; nothing can be asked then,
                         so it goes with --verify-only or --yes. It also
                         finishes an instance whose create did not finish. At
                         a terminal it then asks about the whole FarCast; with
                         --yes it makes the cluster alone, or takes the one an
                         earlier run made.
  --verify-only          With --coordinates, take the line, verify the setup
                         and stop: nothing is created, and nothing is asked.
                         Alone, verify it from the line that came back
                         before; one verified before is only said to be. It
                         takes the block's line, not a bare project number.
  --plan                 Say what is left to make of a whole FarCast, and
                         change nothing: for a verified pending install, for
                         one that stopped while it was handed off to its
                         record, for an instance whose create did not finish,
                         and for one whose cluster is up and that lacks
                         another part. It gives the cost, while the cluster
                         is missing the setup it was verified with, what it
                         makes in the cloud and in the cluster, and the
                         digest --confirm takes. What is there already is
                         read as the instance's reader, and not at all before
                         that one is granted. It needs --name, no line and no
                         terminal.
  --confirm <digest>     Do exactly what the plan with this digest said, and
                         nothing where it has changed: record the instance,
                         create its cluster, and make each other part in
                         turn, as the instance's writer. It asks nothing. A
                         part that fails, or a cluster that is not ready
                         after 30 minutes, ends the run and undoes nothing:
                         --plan then says what is left. Last it waits up to
                         15 minutes for DataSphere to answer, and opens the
                         storage with the keys on this machine. One that is
                         late, or that somebody sealed on purpose, is a
                         warning, and 'farcast storage unseal <name>' opens it.
  --abandon              Remove a pending install: print the block that
                         tears down what its setup made, but never a
                         project, then erase this machine's keys for it and
                         remove it. --plan and --confirm go with it too.

Flags:
  --name <name>             Instance name (DNS label, not beginning with farcast-); basis for
                            the cluster name farcast-<name>
  --provider <id>           Cloud provider (default: gke)
  --project <id>            Cloud project (GCP project ID); this or --new-project is
                            required without a terminal
  --new-project             Have the setup make a new project for this instance, with a
                            drawn ID, and link it to a billing account you pick there
  --region <region>         Cloud region (default: us-central1)
  --cost-limit <amount>     Monthly spend ceiling in USD (REQUIRED, > 0; no default, no "unlimited")
  --google-made-key <file>  Fallback 3: the writer account's key, which Google made and which
                            does not expire, used as the writer only after a yes at a
                            terminal; never under --yes, never with --output json
  -y, --yes                 The writer's consent, as a script gives it: makes the cluster and
                            its image registry alone, and asks nothing; never taken with
                            --google-made-key

An instance whose create failed, was stopped or reached its bound stays
recorded, and its cluster may be there and bill. 'farcast install --name <name>'
goes on with it at a terminal, and --plan and --confirm do without one;
'farcast release <name>' removes it. Where
another farcast on this machine is still waiting for that cluster, let that
one finish.

A resume keeps the values its install began with: --new-project, and
--project, --region, --provider and --cost-limit whatever their value, are
refused with --coordinates, --verify-only, --plan, --confirm, --abandon and
a second --setup-only.

The keys are made in pending/<name>/identity under the config directory and
move to instances/<name>/identity with the record. They are kept private by
their mode bits, which farcast checks; an ACL is not checked, so
'ls -led' there should show no "+".`)
}

// installNewProjectUsage is install's --new-project, as its Usage says it.
const installNewProjectUsage = "have the setup make a new project for this instance, with a drawn ID, and link it to a billing account you pick there"

// installYesUsage is install's --yes (ADR 0024 M3b.14, C23): the writer's
// consent, which never chooses fallback 3.
const installYesUsage = "the writer's consent, as a script gives it: makes the cluster and its image registry alone, and asks nothing; never taken with --google-made-key"

func (c *installCommand) SetFlags(fs *flag.FlagSet) {
	c.name, c.provider, c.project, c.region, c.costLimit = "", "", "", "", 0
	c.given = installGiven{}
	text := func(name, usage string, to *string, given *bool) {
		fs.Func(name, usage, func(v string) error {
			*to, *given = v, true
			return nil
		})
	}
	text("name", "instance `name`", &c.name, &c.given.name)
	text("provider", "cloud provider's `id` (default gke)", &c.provider, &c.given.provider)
	text("project", "cloud project / GCP project `ID`", &c.project, &c.given.project)
	fs.BoolVar(&c.newProject, "new-project", false, installNewProjectUsage)
	text("region", "cloud `region` (default us-central1)", &c.region, &c.given.region)
	fs.Func("cost-limit", "monthly spend ceiling in `USD` (required, > 0)", func(v string) error {
		n, err := parseAmount(v)
		if err != nil {
			return err
		}
		c.costLimit, c.given.costLimit = n, true
		return nil
	})
	fs.BoolVar(&c.check, "check", false, "say what an install can be given and what is wrong with the inputs beside it; makes and sends nothing")
	fs.BoolVar(&c.setupOnly, "setup-only", false, "show the setup to paste, and stop")
	c.coordinates, c.coordinatesGiven = "", false
	fs.Func("coordinates", "the line the setup's block printed, or on the console route the project number, or - to read it from stdin: resume a pending install", func(v string) error {
		c.coordinates, c.coordinatesGiven = v, true
		return nil
	})
	fs.BoolVar(&c.verifyOnly, "verify-only", false, "verify a pending install's setup, with --coordinates or once its line came back, and stop; creates nothing")
	fs.BoolVar(&c.abandon, "abandon", false, "remove a pending install, printing the block that tears down its setup")
	c.googleMadeKey, c.googleMadeKeyGiven = "", false
	fs.Func("google-made-key", "fallback 3: the writer account's key file, a key Google made; asked at a terminal, never under --yes", func(v string) error {
		c.googleMadeKey, c.googleMadeKeyGiven = v, true
		return nil
	})
	fs.BoolVar(&c.assumeYes, "yes", false, installYesUsage)
	fs.BoolVar(&c.assumeYes, "y", false, installYesUsage)
	c.consent.register(fs)
}

// parseAmount reads a flag's amount in the flag package's words for a
// number it cannot read, as its own float flag gives them: flag.Func passes
// its error on as it is.
func parseAmount(v string) (float64, error) {
	n, err := strconv.ParseFloat(v, 64)
	switch {
	case errors.Is(err, strconv.ErrRange):
		return 0, errors.New("value out of range")
	case err != nil:
		return 0, errors.New("parse error")
	}
	return n, nil
}

// The value flags given: on the command line, whatever their value, or set
// in the struct.
func (c *installCommand) hasName() bool      { return c.given.name || c.name != "" }
func (c *installCommand) hasProvider() bool  { return c.given.provider || c.provider != "" }
func (c *installCommand) hasProject() bool   { return c.given.project || c.project != "" }
func (c *installCommand) hasRegion() bool    { return c.given.region || c.region != "" }
func (c *installCommand) hasCostLimit() bool { return c.given.costLimit || c.costLimit != 0 }

// hasCoordinates reports whether --coordinates was given.
func (c *installCommand) hasCoordinates() bool { return c.coordinatesGiven || c.coordinates != "" }

// readsStdin reports whether --coordinates reads its answer from stdin.
func (c *installCommand) readsStdin() bool { return c.coordinates == stdinAnswer }

// hasKey reports whether --google-made-key was given.
func (c *installCommand) hasKey() bool { return c.googleMadeKeyGiven || c.googleMadeKey != "" }

// install's texts (ADR 0024 M3b.14, §2.8), exit 1 unless a usage error. The
// kind is the error's own where it is given one (kinds.go), else a wrapped
// cause's, else internal. None names an email, a project number, a pool, a provider, an
// account or role ID, a principal, a key ID, a token or an absolute path:
// those are in the setup alone, which goes to stdout.
const (
	msgInstallNeedsTerminal = "install shows a setup to paste, waits for the line it prints, and asks before it makes anything, which needs a terminal. " +
		"Without one, or with --output json: 'farcast install --name <name> … --setup-only' shows the setup, " +
		"'farcast install --name <name> --coordinates <line> --verify-only' verifies it, " +
		"and 'farcast install --name <name> --plan', then --confirm, makes the whole FarCast, or what an install already begun still lacks"
	msgFlagsConflict              = "--%s does not go with --%s"
	msgResumeKeepsValues          = "--%s is not given with --%s: the pending install keeps the values it began with"
	msgInstallKeepsValues         = "--%s is not given for %q, whose install keeps the values it began with: 'farcast install --name %s' goes on with it, and another name begins another"
	msgUnknownProvider            = "--provider %q is not a provider this farcast has"
	msgGoogleMadeKeyNeverYes      = "--google-made-key is never taken under --yes: Google made that key, it does not expire, and only a yes at a terminal chooses it"
	msgGoogleMadeKeyNeedsTerminal = "--google-made-key asks its question at a terminal, never with --output json or --setup-only"
	msgPlanNeedsName              = "--%s needs --name: a plan is of one pending install, and is confirmed by the command it prints"
	msgProvisionNeedsYes          = "refusing to make anything without an answer: --yes makes the cluster and its image registry alone; " +
		"for the whole FarCast, --verify-only in the place of --yes verifies the setup, and then --plan and --confirm make it"
	msgCostLimitNotFinite = `--cost-limit must be a finite amount in USD, > 0 (no default, no "unlimited")`

	msgInstallRecorded = "instance %q already exists; choose another name or run 'farcast release %s' first"
	// msgInstallWhole is msgInstallRecorded of an instance that lacks no part.
	msgInstallWhole = "instance %q already exists, and no part of it is missing: if its storage is locked, 'farcast storage unseal %s' opens it; " +
		"for another instance choose another name, and 'farcast release %s' deletes this one"
	// msgInstallPartsMissing is msgInstallRecorded of an instance that install
	// can finish.
	msgInstallPartsMissing = "instance %q already exists and is not finished: %s; " +
		"for another instance choose another name, and 'farcast release %s' deletes this one"
	msgInstallPending = "instance %q has a pending install on this machine: 'farcast install --name %s --coordinates <line>' resumes it, " +
		"'farcast install --name %s --setup-only' shows its setup again, and 'farcast install --name %s --abandon' removes it; nothing was made"
	msgInstallPendingDeviceAdd = "instance %q has a pending device add on this machine, which 'farcast instances' lists: " +
		"'farcast device add %s --abandon' removes it, from M3b.16; nothing was made"
	msgInstallPendingEmpty = "instance %q has a pending entry on this machine with no pending.yaml, which an install that stopped as it began leaves; " +
		"nothing was made: 'farcast install --name %s --abandon' removes it"
	msgInstallPendingUnreadable = "instance %q has a pending entry on this machine whose pending.yaml cannot be read (%v); nothing was made: " +
		"it holds the only copy of the IDs its setup's teardown needs, so farcast neither resumes nor removes it; " +
		"restore it, or remove pending/%s/ under the config directory by hand, and what its setup made in Google in the console"
	// msgInstallPendingVerified is msgInstallPending of one that is asked
	// about, or planned, as it is.
	msgInstallPendingVerified = "instance %q has a pending install on this machine, and it is verified: " + createWayOnPlan +
		"; 'farcast install --name %s --abandon' removes it; nothing was made"
	msgInstallHandOffUnfinished = "instance %q's install stopped while it handed off to its record: %s; nothing was made"
	msgNoPendingInstall         = "instance %q has no pending install on this machine; 'farcast install --name %s' begins one"
	// msgInstallDirUnsafe and msgInstallPendingUnsafe are the name's state
	// that cannot be read safely (§3.1 step 2): its instance directory or
	// record file, in localWords; its pending entry, in pendingStoreWords.
	msgInstallDirUnsafe     = "instance %q's directory on this machine cannot be read safely (%s); nothing was made"
	msgInstallPendingUnsafe = "instance %q's pending entry on this machine cannot be read safely (%s); nothing was made"
	// msgPendingRouteNotResumed is a pending entry on a route install does
	// not make (fallbacks 1 and 2, not built), which it never resumes.
	msgPendingRouteNotResumed = "instance %q's pending install is on the %s route, which install does not resume; nothing was sent: " +
		"'farcast install --name %s --abandon' removes it"

	msgInstallRaced    = "instance %q's install began in another farcast at the same time; nothing was made here"
	msgPendingNotBegun = "instance %q's pending install could not be begun (%s); nothing was made"
	msgKeysNotMade     = "instance %q's keys could not be made on this machine (%s); nothing was shown or sent: " +
		"'farcast install --name %s --abandon' removes the pending install"
	msgSetupNotPrinted = "instance %q's setup could not be written to standard output; nothing was sent: " +
		"'farcast install --name %s --setup-only' shows it again"

	// installResumes is the resume clause R (§2.8): the pending install's
	// resume and its abandon.
	installResumes     = "'farcast install --name %s --coordinates <line>' resumes it and 'farcast install --name %s --abandon' removes it"
	msgPendingNotSaved = "instance %q's pending install could not record that %s (%s); " + installResumes
	msgLineNotGiven    = "no line was given; instance %q's install is pending: " + installResumes

	// The line's prompt and its refusal, on stderr.
	msgLinePrompt     = "Paste the line the block printed, or the project number the console steps end with"
	msgLinePromptKey  = "Paste the line the block printed"
	msgLineRefused    = "Refused: %v. Paste the line the block printed, or the project number (1 to 20 digits)."
	msgLineRefusedKey = "Refused: %v. Paste the line the block printed."
	msgAnswerRefused  = "instance %q's --coordinates is refused: %v; nothing was sent"
	msgStdinTerminal  = "--coordinates - reads the line from a pipe or a file on stdin, and stdin is neither here: " +
		"pipe the line to it, or give it as --coordinates '<the line>'"
	msgStdinUnread  = "instance %q's --coordinates could not be read from stdin; nothing was sent"
	msgStdinStopped = "instance %q's --coordinates was not taken: the run was stopped while it read stdin; nothing was sent: %w"
	// msgPendingChanged is an entry another farcast went on with, removed or
	// began again while this run waited, for its line or for Google.
	msgPendingChanged = "instance %q's pending install changed on this machine while this run waited, so this run saved nothing and created nothing: " +
		"'farcast instances' shows what is there now"

	errPendingDraw = "instance %q's pending install's drawn IDs are refused; nothing was sent: 'farcast install --name %s --abandon' removes it"
	msgNeverShown  = "instance %q's pending install holds no whole keys, so its setup was never shown; nothing was sent: " +
		"'farcast install --name %s --abandon' removes it"
	msgEnrolmentClosed = "instance %q's pending install's enrolment closed before its verification was recorded, which farcast never does; " +
		"nothing was sent: 'farcast install --name %s --abandon' removes it"
	msgPendingKeys = "instance %q's pending keys could not be opened on this machine (%s); nothing was sent"
	// pendingKeysAbsent is msgPendingKeys' cause where the pending entry
	// holds no keys past its setup's show.
	pendingKeysAbsent = "this machine holds no keys for it"

	msgVerifying   = "Verifying the setup: each role's token, then each provider read back; Google's IAM can take up to 10 minutes to settle…"
	msgVerified    = "Verified: both roles' tokens after %s, both providers read back after %s."
	msgNotVerified = "instance %q's setup did not verify: %w; nothing was created: correct the setup " +
		"(paste the block again, or finish the console steps), then " + installResumes
	msgReaderNotValidated = "instance %q's reader could not read the project's clusters: %w; nothing was created: " + installResumes
	msgWriterNotValidated = "instance %q's Google-made writer key could not read the project's clusters: %w; nothing was created: " +
		"correct the setup, then 'farcast install --name %s --coordinates <line> --google-made-key <file>', " +
		"or 'farcast install --name %s --abandon' removes it"
	msgStillPending = "instance %q's install is pending and verified: " + installResumes
	// msgHandOffAborted, msgProvisionUnopened, msgProvisioningFailed and
	// msgCreateUnfinished name the way on (createWayOn) and then release;
	// msgHandOffStopped the way on alone.
	msgHandOffAborted = "instance %q is recorded, and its cluster was not asked for: %s, " +
		"and 'farcast release %s' releases it and prints the block that removes its setup"
	msgHandOffStopped = "instance %q's hand-off to its record stopped (%v); nothing was created: " +
		"%s"
	msgProvisionUnopened = "%w; this run asked for no cluster: once that is put right, %s, " +
		"and 'farcast release %s' releases the instance and prints the block that removes its setup"
	msgProvisioningFailed = "provisioning failed: %w; its cluster may be there all the same, and bill: %s, " +
		"and 'farcast release %s' deletes what was created and prints the block that removes the instance's setup"
	// msgCreateUnfinished is a run of the whole's bound on its wait for the cluster
	// (confirmCreateWait): the wait, the way on, and release. The create is
	// not undone, so it claims neither a failure nor a cluster.
	msgCreateUnfinished = "instance %q's cluster was not ready %s after this run asked for it, so it stopped waiting: " +
		"Google may still finish the cluster, which bills once it runs. The instance stays recorded as provisioning: " +
		"%s, and 'farcast release %s' deletes what was created and prints the block that removes the instance's setup"
	msgInstallUnreachable = "instance %q provisioned but its control plane is not reachable (recorded 'unreachable' at instances/%s/)"
	// msgUnreachableLeft is what follows it where nothing else does: the way
	// on, and release.
	msgUnreachableLeft = "; its cluster bills: %s, and 'farcast release %s' deletes what was created"

	// Fallback 3's texts (--google-made-key).
	msgGoogleMadeKeyQuestion = "Google made the key --google-made-key names: it does not expire, and it acts as this instance's writer account " +
		"until it is deleted. Once that key file is downloaded, use it as the writer?"
	// msgGoogleMadeKeyDeclined is R with --google-made-key, after a "no" at
	// msgGoogleMadeKeyQuestion.
	msgGoogleMadeKeyDeclined = "instance %q's install is pending: 'farcast install --name %s --coordinates <line> --google-made-key <file>' resumes it " +
		"and 'farcast install --name %s --abandon' removes it"
	msgGoogleMadeKeyUnreadable = "--google-made-key names no file that can be read (%v); nothing was sent: download the writer account's key " +
		"as the block's last steps say, then 'farcast install --name %s --coordinates <line> --google-made-key <file>'"
	msgGoogleMadeKeyEmpty    = "--google-made-key names an empty file; nothing was sent"
	msgGoogleMadeKeyUnusable = "--google-made-key does not hold a key the instance's writer could open, so nothing was sent: %v; " +
		"it must be a JSON key of the writer account the block's last steps name, with its RSA private key, " +
		"Google's token endpoint and Google's universe"
	msgGoogleMadeKeyNotTheWriter = "--google-made-key holds a key of another account than this install's writer account, " +
		"which the block's last steps name; nothing was sent"
	msgGoogleMadeKeyFlagNeeded = "instance %q's pending install takes its writer from a Google-made key it does not hold yet: " +
		"resume it at a terminal with --google-made-key <file>"
	msgGoogleMadeKeyHeld       = "instance %q's pending install holds its Google-made key already: resume it without --google-made-key"
	msgGoogleMadeKeyHeldRecord = "instance %q's record holds its Google-made key already: resume it without --google-made-key"
	// msgGoogleMadeKeyRecordRoute is --google-made-key on a stopped hand-off
	// whose record is on the certificate route.
	msgGoogleMadeKeyRecordRoute = "instance %q's record is on the certificate route, which --google-made-key does not change: resume it without --google-made-key"
	msgGoogleMadeKeyWrongRoute  = "instance %q's pending install is on the certificate route, which --google-made-key does not change: " +
		"'farcast install --name %s --abandon' removes it"
	msgNumberNotProjects = "instance %q's setup line gives a project number that is not project %s's; nothing was created: " +
		"paste the line the block printed in 'farcast install --name %s --coordinates <line> --google-made-key <file>', " +
		"or 'farcast install --name %s --abandon' removes it"
	msgNumberUnread = "instance %q's writer could not read the project's number: %w; nothing was created: " +
		"'farcast install --name %s --coordinates <line> --google-made-key <file>' tries again, and 'farcast install --name %s --abandon' removes it"
	// msgNoGrantReader is a provider whose adapter cannot read its project's
	// number, which fallback 3 holds the line's number to.
	msgNoGrantReader = "provider %q cannot read its project's number"

	// The result's lines (human).
	msgResultRest    = "  the rest:    'farcast install --name %s' shows it at a terminal, with what it costs, and asks; without one, --plan and --confirm"
	msgResultRestKey = "  the rest:    'farcast connect %s', then 'farcast reader init %s' with the steps it prints, 'farcast kernel deploy %s' and 'farcast storage deploy %s'"
	msgResultUnseal  = "  next:        'farcast storage unseal %s' opens the storage, with the keys on this machine"
	msgResultLater   = "  next:        'farcast storage unseal %s' opens what is still locked, once DataSphere answers; 'farcast storage state %s' says whether it does"
	msgResultRun     = "  next:        'farcast run %s <repository>' reads an application and shows what it asks for"
	msgResultKeyFile = "  writer key:  farcast keeps its own copy in this instance's credentials.yaml; delete the file you downloaded"
)

// flagConflicts is §3.1's step 0b: --abandon goes only with --name and
// --yes; --coordinates goes with neither --setup-only nor --abandon;
// --setup-only with neither --yes nor --google-made-key; --check, which
// makes nothing, with no mode, no key and no consent; --verify-only, which
// creates nothing, with no mode but --coordinates, no key (fallback 3 has no
// certificate to verify) and no consent; and --new-project not
// with --project, whose place it takes, nor with --google-made-key, whose
// setup makes no project, nor with the two modes that never begin an install.
// --plan and --confirm, m where one was given, go with --abandon alone.
func (c *installCommand) flagConflicts(m consentMode) error {
	planned, answer := planAnswer(m), planAnswerFlag(m)
	for _, r := range []struct {
		conflict bool
		a, b     string
	}{
		{c.abandon && c.setupOnly, "abandon", "setup-only"},
		{c.abandon && c.hasCoordinates(), "coordinates", "abandon"},
		{c.abandon && c.hasKey(), "abandon", "google-made-key"},
		{c.hasCoordinates() && c.setupOnly, "coordinates", "setup-only"},
		{c.setupOnly && c.assumeYes, "setup-only", "yes"},
		{c.setupOnly && c.hasKey(), "setup-only", "google-made-key"},
		{c.check && c.setupOnly, "check", "setup-only"},
		{c.check && c.hasCoordinates(), "check", "coordinates"},
		{c.check && c.abandon, "check", "abandon"},
		{c.check && c.hasKey(), "check", "google-made-key"},
		{c.check && c.assumeYes, "check", "yes"},
		{c.verifyOnly && c.check, "verify-only", "check"},
		{c.verifyOnly && c.setupOnly, "verify-only", "setup-only"},
		{c.verifyOnly && c.abandon, "verify-only", "abandon"},
		{c.verifyOnly && c.hasKey(), "verify-only", "google-made-key"},
		{c.verifyOnly && c.assumeYes, "verify-only", "yes"},
		{c.verifyOnly && c.newProject, "verify-only", "new-project"},
		{c.newProject && c.hasProject(), "new-project", "project"},
		{c.newProject && c.hasKey(), "new-project", "google-made-key"},
		{c.newProject && c.hasCoordinates(), "new-project", "coordinates"},
		{c.newProject && c.abandon, "new-project", "abandon"},
		{planned && c.check, answer, "check"},
		{planned && c.setupOnly, answer, "setup-only"},
		{planned && c.verifyOnly, answer, "verify-only"},
		{planned && c.hasCoordinates(), answer, "coordinates"},
		{planned && c.hasKey(), answer, "google-made-key"},
		{planned && c.newProject, answer, "new-project"},
	} {
		if r.conflict {
			return usagef(msgFlagsConflict, r.a, r.b)
		}
	}
	return nil
}

// keptValues refuses, with mode's name, a value a pending install keeps
// from its beginning (C5), given at all, whatever it is: --project,
// --region, --provider and --cost-limit; and --new-project, which its entry
// keeps too.
func (c *installCommand) keptValues(mode string) error {
	if value := c.keptValue(); value != "" {
		return usagef(msgResumeKeepsValues, value, mode)
	}
	return nil
}

// keptValue is the first of those values that was given, and "" for none.
func (c *installCommand) keptValue() string {
	for _, f := range []struct {
		name  string
		given bool
	}{
		{"project", c.hasProject()},
		{"new-project", c.newProject},
		{"region", c.hasRegion()},
		{"provider", c.hasProvider()},
		{"cost-limit", c.hasCostLimit()},
	} {
		if f.given {
			return f.name
		}
	}
	return ""
}

// resumeMode is the flag a run that keeps a pending install's values was
// given: --abandon, --plan or --confirm (m), --verify-only or --coordinates.
func (c *installCommand) resumeMode(m consentMode) string {
	switch {
	case c.abandon:
		return "abandon"
	case planAnswer(m):
		return planAnswerFlag(m)
	case c.verifyOnly:
		return "verify-only"
	}
	return "coordinates"
}

func (c *installCommand) Run(ctx context.Context, env *Env, args []string) error {
	// 0a.
	if len(args) > 0 {
		return usagef("install takes no positional arguments; got %q", args[0])
	}
	mode, digest, err := c.consent.mode(c.assumeYes)
	if err != nil {
		return err
	}
	// 0b.
	if err := c.flagConflicts(mode); err != nil {
		return err
	}
	// A plan and its confirm never ask, and the command the plan names to
	// confirm it is run as it is printed, so the name is on the command line:
	// --name '' is none, which resolveName would ask for at a terminal.
	if planAnswer(mode) && c.name == "" {
		return usagef(msgPlanNeedsName, planAnswerFlag(mode))
	}
	// --check asks nothing and makes nothing, so it needs no terminal, no
	// prompt and none of the steps below.
	if c.check {
		return c.runCheck(env)
	}
	// A line on stdin is a pipe's or a file's: at a terminal it would be
	// waited for with no word, and nothing could be asked there after it.
	if c.readsStdin() && isTerminal(env.In) {
		return usagef("%s", msgStdinTerminal)
	}
	// 0c: fallback 3 is chosen at a terminal alone (Q24).
	interactive := isInteractive(env)
	if c.hasKey() {
		switch {
		case c.assumeYes:
			return usagef("%s", msgGoogleMadeKeyNeverYes)
		case env.Printer.Mode != output.ModeHuman || c.setupOnly || !interactive:
			return usagef("%s", msgGoogleMadeKeyNeedsTerminal)
		}
	}
	// 0d: no silent pending install (C2).
	if !c.abandon && !c.setupOnly && !c.verifyOnly && !c.hasCoordinates() && !planAnswer(mode) && !interactive {
		return usagef("%s", msgInstallNeedsTerminal)
	}
	// 0e: a resume, a verification, a plan and an abandon keep the pending
	// install's values (C5); a re-show is known only once the name's state is
	// read.
	if c.abandon || c.verifyOnly || c.hasCoordinates() || planAnswer(mode) {
		if err := c.keptValues(c.resumeMode(mode)); err != nil {
			return err
		}
	}
	prompt := newPrompter(env.In, env.Err).until(ctx)
	// 1: the name, before every other input (C3).
	if err := c.resolveName(interactive, prompt); err != nil {
		return err
	}
	// 3, its first row: abandon reads its entry whatever its mode (H7).
	if c.abandon {
		return runAbandon(ctx, env, c.name, mode, digest)
	}
	// A run that asks nothing more has its answer: from here on it is at work
	// on the name, and no other farcast is (holdRun). One whose line is still
	// to come on stdin is so once it has read it (checkCoordinates).
	c.workDone = func() {}
	defer func() { c.workDone() }()
	if mode == consentConfirm || c.hasCoordinates() && c.assumeYes && !c.readsStdin() {
		if err := c.atWork(env); err != nil {
			return err
		}
	}
	// 2: the name's state.
	st, err := readNameState(env.ConfigDir, c.name)
	if err != nil {
		return err
	}
	if planAnswer(mode) {
		return c.planned(ctx, env, mode, digest, st)
	}
	return c.dispatch(ctx, env, interactive, prompt, st)
}

// atWork has the run hold the name until its end (Run lets go).
func (c *installCommand) atWork(env *Env) error {
	done, err := env.holdRun(c.name)
	if err == nil {
		c.workDone = done
	}
	return err
}

// resolveName is §3.1's step 1: --name, or its prompt at a terminal, then
// validateInstanceName.
func (c *installCommand) resolveName(interactive bool, p *prompter) error {
	if c.name == "" {
		if !interactive {
			return usagef("--name is required")
		}
		v, err := p.line("Instance name")
		if err != nil {
			return err
		}
		c.name = strings.TrimSpace(v)
	}
	if err := validateInstanceName(c.name); err != nil {
		return usagef("%v", err)
	}
	return nil
}

// installEntry is what a name's pending entry is.
type installEntry int

const (
	entryNone      installEntry = iota // no pending entry
	entryInstall                       // a readable pending install
	entryDeviceAdd                     // a readable pending device add
	entryNoYaml                        // an entry with no pending.yaml
	entryRefused                       // an entry whose pending.yaml is refused
)

// nameState is a name's state on this machine (§3.1 step 2), from local
// stats and one read of pending.yaml.
type nameState struct {
	dirHere, recorded bool
	entry             installEntry
	p                 *config.Pending
	loadErr           error
	// unfinished is the record, where it says that its create did not finish
	// and no pending entry is beside it (withUnfinished).
	unfinished *config.InstanceMetadata
}

// installState is what a name is on this machine, in one of a closed set
// of words, which --check's document carries (check.name.state).
//
// A verified install at statePending, and one at stateHandOffUnfinished or
// stateCreateUnfinished, is gone on with by its name alone at a terminal, by
// --plan and --confirm, and by --coordinates, the one way on a Google-made
// key. --abandon gives up the first, and release the other two.
type installState string

const (
	stateFree              installState = "free"                // nothing here: an install can begin
	statePending           installState = "pending"             // a pending install
	stateRecorded          installState = "recorded"            // an instance, or its directory
	stateHandOffUnfinished installState = "hand_off_unfinished" // a record beside its pending entry
	stateNoPendingYaml     installState = "no_pending_yaml"     // a pending entry with no pending.yaml, which --abandon removes
	statePendingUnreadable installState = "pending_unreadable"  // a pending entry whose pending.yaml is refused
	stateDeviceAdd         installState = "device_add"          // a pending device add

	// stateCreateUnfinished is an instance whose create did not finish.
	// --check's document says recorded for it: its set of words is closed, and
	// its reader refuses a new one.
	stateCreateUnfinished installState = "create_unfinished"
)

// state is what st comes to: the one place it is decided, so an install's
// dispatch and --check's answer cannot differ. A pending.yaml that is
// refused comes first, because it may hold the only copy of its setup's
// IDs, record beside it or not; then a record beside an install's entry,
// or beside one with no pending.yaml, which is a hand-off that stopped;
// then a record alone whose create did not finish; then any other instance
// directory.
func (st nameState) state() installState {
	switch {
	case st.entry == entryRefused:
		return statePendingUnreadable
	case st.recorded && (st.entry == entryInstall || st.entry == entryNoYaml):
		return stateHandOffUnfinished
	case st.unfinished != nil:
		return stateCreateUnfinished
	case st.dirHere && (st.entry == entryNone || st.entry == entryDeviceAdd):
		return stateRecorded
	case st.entry == entryNoYaml:
		return stateNoPendingYaml
	case st.entry == entryDeviceAdd:
		return stateDeviceAdd
	case st.entry == entryInstall:
		return statePending
	}
	return stateFree
}

// readNameState reads name's state: its instance directory (a stat), its
// record (metadata.yaml, a plain file, present), and its pending entry
// (PendingExists, which refuses a widened or linked path, then LoadPending).
// It reads nothing but pending.yaml and, where there is no entry, the record,
// for its status, and quotes nothing either holds.
func readNameState(dir config.Dir, name string) (nameState, error) {
	var st nameState
	var err error
	if st.dirHere, err = dir.InstanceExists(name); err != nil {
		return st, withKind(kindRecordUnreadable, fmt.Errorf(msgInstallDirUnsafe, name, localWords(err)))
	}
	if st.dirHere {
		if err := dir.CheckInstanceRecordFile(name); err != nil {
			return st, withKind(kindRecordUnreadable, fmt.Errorf(msgInstallDirUnsafe, name, localWords(err)))
		}
		_, err := os.Lstat(filepath.Join(dir.InstancePath(name), "metadata.yaml"))
		switch {
		case err == nil:
			st.recorded = true
		case !errors.Is(err, fs.ErrNotExist):
			return st, withKind(kindRecordUnreadable, fmt.Errorf(msgInstallDirUnsafe, name, localWords(err)))
		}
	}
	exists, err := dir.PendingExists(name)
	if err != nil {
		return st, withKind(kindRecordUnreadable, fmt.Errorf(msgInstallPendingUnsafe, name, pendingStoreWords(name, err)))
	}
	if !exists {
		return st.withUnfinished(dir, name), nil
	}
	p, err := dir.LoadPending(name)
	switch {
	case err == nil:
		st.p, st.entry = p, entryInstall
		if p.Kind != config.PendingInstall {
			st.entry = entryDeviceAdd
		}
	case errors.Is(err, config.ErrNoPending):
		// Gone since the stat: no entry.
		st = st.withUnfinished(dir, name)
	case pendingUnrecorded(err):
		st.entry = entryNoYaml
	default:
		st.entry, st.loadErr = entryRefused, err
	}
	return st, nil
}

// dispatch is §3.1's step 3, by the name's state (nameState.state). Nothing
// is drawn, made or written before it passes.
func (c *installCommand) dispatch(ctx context.Context, env *Env, interactive bool, prompt *prompter, st nameState) error {
	name := c.name
	if c.goesOn(env.ConfigDir, st, interactive) {
		if value := c.keptValue(); value != "" {
			return usagef(msgInstallKeepsValues, value, name, name)
		}
		return c.askWhole(ctx, env, prompt)
	}
	if err := nameRefused(name, st); err != nil {
		return namePartsMissing(env.ConfigDir, name, st, err)
	}
	switch st.state() {
	case stateHandOffUnfinished:
		// Past its verification: --verify-only has nothing left to do.
		if c.hasCoordinates() && !c.verifyOnly {
			return c.resumeHandOff(ctx, env, interactive, prompt)
		}
		w, err := planOf(env.ConfigDir, name, st)
		if err != nil {
			return err
		}
		return withKind(kindInstallState, fmt.Errorf(msgInstallHandOffUnfinished, name, createWayOn(w.meta)))
	case stateCreateUnfinished:
		if c.hasCoordinates() && !c.verifyOnly {
			return c.finishCreate(ctx, env, interactive, prompt, st)
		}
		return c.createUnfinished(st.unfinished)
	case statePending:
		switch {
		case c.verifyOnly:
			return c.verifySetup(ctx, env, st.p)
		case c.hasCoordinates():
			return c.resume(ctx, env, interactive, prompt, st.p)
		case c.setupOnly:
			if err := c.keptValues("setup-only"); err != nil {
				return err
			}
			return c.reshow(env, st.p)
		}
		if st.p.State == config.PendingVerified && st.p.Route == config.RouteCertificate {
			return withKind(kindInstallPending, fmt.Errorf(msgInstallPendingVerified, name, name, name))
		}
		return withKind(kindInstallPending, fmt.Errorf(msgInstallPending, name, name, name, name))
	}
	if c.verifyOnly || c.hasCoordinates() {
		return noPendingInstall(name)
	}
	route := config.RouteCertificate
	if c.hasKey() {
		route = config.RouteGoogleMadeKey
	}
	return c.fresh(ctx, env, interactive, prompt, route)
}

// goesOn reports whether a run with no flag that says how goes on with name,
// whose state is st, by asking about what it still lacks (askWhole): a setup
// that is verified, or an instance that is not finished, on the certificate
// route. Every other state is what dispatch says of it.
func (c *installCommand) goesOn(dir config.Dir, st nameState, interactive bool) bool {
	if c.setupOnly || c.verifyOnly || c.hasCoordinates() || c.hasKey() {
		return false
	}
	if p := st.p; st.state() == statePending {
		return p.State == config.PendingVerified && c.asksWhole(interactive, p.Route)
	}
	w, err := wholeOf(dir, c.name, st)
	return err == nil && certificateRoutes(w.meta) && c.asksWhole(interactive, config.RouteCertificate)
}

// nameRefused is install's refusal of a name in a state no run of it goes
// on from: an instance, a pending entry that cannot be read or has no
// pending.yaml, or a device add. It is nil for any other.
func nameRefused(name string, st nameState) error {
	switch st.state() {
	case stateRecorded:
		return withKind(kindNameTaken, fmt.Errorf(msgInstallRecorded, name, name))
	case stateNoPendingYaml:
		return withKind(kindPendingUnrecorded, fmt.Errorf(msgInstallPendingEmpty, name, name))
	case statePendingUnreadable:
		return withKind(kindRecordUnreadable, fmt.Errorf(msgInstallPendingUnreadable, name, pendingError(name, st.loadErr), name))
	case stateDeviceAdd:
		return withKind(kindNameTaken, fmt.Errorf(msgInstallPendingDeviceAdd, name, name))
	}
	return nil
}

// namePartsMissing is refused, nameRefused's of name, with the way to the rest
// where name is an instance that install can finish, and wholeOf's where
// name lacks nothing.
func namePartsMissing(dir config.Dir, name string, st nameState, refused error) error {
	if st.state() != stateRecorded {
		return refused
	}
	w, err := wholeOf(dir, name, st)
	switch {
	case err != nil:
		return err
	case !certificateRoutes(w.meta):
		return refused
	}
	return withKind(kindNameTaken, fmt.Errorf(msgInstallPartsMissing, name, createWayOn(w.meta), name))
}

// noPendingInstall refuses a run that goes on with a pending install of
// name, where there is none.
func noPendingInstall(name string) error {
	return withKind(kindNotFound, fmt.Errorf(msgNoPendingInstall, name, name))
}

// resolveInputs is §3.2's step F1: the provider, which must be registered;
// the project, prompted at a terminal and checked at once (C3), but under
// --new-project, whose project is drawn once every input is good; the
// region, prompted at a terminal; and the cost limit, mandatory, never
// defaulted, and a finite amount: "NaN" and "Inf" parse as numbers, and a
// limit that is neither is one spending never reaches.
func (c *installCommand) resolveInputs(interactive bool, p *prompter) error {
	if c.provider == "" {
		c.provider = defaultProviderName()
	}
	if !slices.Contains(planck.Providers(), c.provider) {
		return usagef(msgUnknownProvider, c.provider)
	}
	if !c.newProject {
		if err := c.resolveProject(interactive, p); err != nil {
			return err
		}
	}
	if c.region == "" && interactive {
		v, err := p.lineDefault("Region", defaultRegion)
		if err != nil {
			return err
		}
		c.region = strings.TrimSpace(v)
	}
	if c.region == "" {
		c.region = defaultRegion
	}
	switch {
	case c.costLimit <= 0 && !interactive:
		return usagef(`--cost-limit is required and must be > 0 (no default, no "unlimited")`)
	case !finite(c.costLimit):
		return usagef("%s", msgCostLimitNotFinite)
	case c.costLimit <= 0:
		v, err := p.positiveFloat("Monthly cost limit in USD (required, > 0)")
		if err != nil {
			return err
		}
		c.costLimit = v
	}
	return nil
}

// resolveProject is resolveInputs' project: --project, or its prompt at a
// terminal, in the shape of a project's ID.
func (c *installCommand) resolveProject(interactive bool, p *prompter) error {
	if c.project == "" {
		if !interactive {
			return usagef("--project or --new-project is required for the %q provider", c.provider)
		}
		v, err := p.line("GCP project ID")
		if err != nil {
			return err
		}
		c.project = strings.TrimSpace(v)
	}
	if err := config.CheckProjectID(c.project); err != nil {
		return usagef("--project %v", err)
	}
	return nil
}

// finite reports whether v is an amount: neither infinite nor NaN.
func finite(v float64) bool { return !math.IsInf(v, 0) && !math.IsNaN(v) }

// warnFloor is install's floor check (C4): on stderr, on every path, before
// the confirmation gate and whatever --yes says. It lived inside
// printSummary until the 2026-09-01 runbook walk, which is to say it ran
// only when a human was watching; information about money is not a prompt
// decoration. A fresh run warns after its inputs, before any key; a resume
// right before the cost question.
func warnFloor(w io.Writer, amount float64) {
	warnIfBelowFloor(w, config.CostLimit{Amount: amount, Currency: costCurrency, Period: costPeriod},
		floorFull(&config.InstanceMetadata{}), "a fully provisioned instance")
}

// fresh is a fresh install on route (§3.2, and §3.5's G1 to G4 on
// fallback 3): its inputs, the floor and the region's warnings; the draw,
// under --new-project the project's ID too, and the entry's plan key; the
// pending entry, which keeps whose the project is; on the certificate route
// this machine's keys; the setup shown; and, unless --setup-only, the line
// at the prompt.
func (c *installCommand) fresh(ctx context.Context, env *Env, interactive bool, prompt *prompter, route config.Route) error {
	dir, name := env.ConfigDir, c.name
	// F1, F2.
	if err := c.resolveInputs(interactive, prompt); err != nil {
		return err
	}
	whole := c.asksWhole(interactive, route)
	if whole && !c.setupOnly {
		if err := c.preparedParts(env).canMake(ctx); err != nil {
			return err
		}
	}
	warnFloor(env.Err, c.costLimit)
	warnRegion(env.Err, c.name, c.provider, c.region)
	// F3, F4.
	draw, err := drawInstall(rand.Reader, route)
	if err != nil {
		return err
	}
	project, origin := c.project, config.ProjectOrigin("")
	if c.newProject {
		if project, err = drawProject(rand.Reader); err != nil {
			return err
		}
		origin = config.ProjectFromSetup
	}
	planKey, err := config.NewPlanKey(rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	p := &config.Pending{Kind: config.PendingInstall, Name: name, Provider: c.provider, Project: project, ProjectOrigin: origin, Region: c.region,
		CostLimit: config.CostLimit{Amount: c.costLimit, Currency: costCurrency, Period: costPeriod},
		CreatedAt: now, State: config.PendingKeysMade, Draw: draw, Route: route, PlanKey: planKey}
	if err := dir.CreatePending(name, p); err != nil {
		switch {
		case errors.Is(err, config.ErrPendingExists):
			return withKind(kindInstallPending, fmt.Errorf(msgInstallRaced, name))
		case errors.Is(err, config.ErrInstanceRecorded):
			return nameRecorded(dir, name)
		}
		return fmt.Errorf(msgPendingNotBegun, name, localWords(err))
	}
	// F5.
	var store *devicekey.Store
	var ids []devicekey.Identity
	if route == config.RouteCertificate {
		idDir, err := dir.PendingIdentityDir(name)
		if err != nil {
			return fmt.Errorf(msgKeysNotMade, name, pendingStoreWords(name, err), name)
		}
		if store, ids, err = enrolDevice(rand.Reader, idDir, []devicekey.Role{devicekey.Reader, devicekey.Writer}, now); err != nil {
			return fmt.Errorf(msgKeysNotMade, name, pendingStoreWords(name, err), name)
		}
	}
	// F6 to F9.
	if err := c.show(env, p, rolesOfIdentities(ids)); err != nil {
		return err
	}
	if c.setupOnly {
		return nil
	}
	// F10, F11.
	number, err := askLine(env, prompt, p)
	if err != nil {
		return err
	}
	if c.assumeYes { // the line was the last thing it asked for
		done, err := env.holdRun(name)
		if err != nil {
			return err
		}
		defer done()
	}
	if err := stillPending(dir, p); err != nil {
		return err
	}
	p.State, p.ProjectNumber = config.PendingCoordinatesReceived, number
	if err := dir.SavePending(name, p); err != nil {
		return pendingNotSaved(name, "its line came back", err)
	}
	if route == config.RouteGoogleMadeKey {
		return c.googleMadeKeyFromLine(ctx, env, interactive, prompt, p, false)
	}
	// F12 to F14.
	v, err := verifyPending(ctx, env, interactive, p, enrolmentIDs{
		reader: enrolmentRole{identity: ids[0], provider: p.Draw.ReaderProvider},
		writer: &enrolmentRole{identity: ids[1], provider: p.Draw.WriterProvider},
	})
	if err != nil {
		return err
	}
	if err := markVerified(env, interactive, p, store, v); err != nil {
		return err
	}
	if whole {
		return c.askWhole(ctx, env, prompt)
	}
	return c.finishCertificate(ctx, env, interactive, p, store, v.reader, false)
}

// show renders p's setup from roles, prints it (stdout; JSON with -o
// json), and only then records that it was shown (F6 to F8).
func (c *installCommand) show(env *Env, p *config.Pending, roles []setupRole) error {
	doc, err := renderSetup(p, roles)
	if err != nil {
		return err
	}
	doc.setupOnly = c.setupOnly
	if err := env.Printer.Print(doc); err != nil {
		return fmt.Errorf(msgSetupNotPrinted, p.Name, p.Name)
	}
	if p.State == config.PendingKeysMade {
		p.State = config.PendingSetupShown
		if err := env.ConfigDir.SavePending(p.Name, p); err != nil {
			return pendingNotSaved(p.Name, "its setup was shown", err)
		}
	}
	return nil
}

// pendingNotSaved is msgPendingNotSaved for p's name: what could not be
// recorded, and why in localWords.
func pendingNotSaved(name, what string, err error) error {
	return fmt.Errorf(msgPendingNotSaved, name, what, localWords(err), name, name)
}

// stillPending is msgPendingChanged where p's entry on this machine is no
// longer the one this run read or last saved: looked at after each wait,
// for a line or for Google, and before the entry is saved. Without it a run
// that waited would put its old copy over an entry another farcast had since
// verified, whose enrolment is closed, or over a new install's of the same
// name, whose IDs this machine alone holds. It is a look, and it stays beside
// the lock of a run that is at work (holdRun): nobody holds that while a line
// or a question is waited for.
func stillPending(dir config.Dir, p *config.Pending) error {
	now, err := dir.LoadPending(p.Name)
	if err != nil || !sameEntry(now, p) {
		return withKind(kindInstallState, fmt.Errorf(msgPendingChanged, p.Name))
	}
	return nil
}

// sameEntry reports whether a and b are one pending entry in one state:
// every field alike, the creation time by its instant.
func sameEntry(a, b *config.Pending) bool {
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return false
	}
	x := *a
	x.CreatedAt = b.CreatedAt
	return reflect.DeepEqual(x, *b)
}

// askLine is F10: the prompt, on stderr, until an answer checkAnswer takes
// (C8), or the input closes (msgLineNotGiven). A refusal says why in fixed
// words and never quotes the answer.
//
// It joins a setup line the terminal broke (the install walk of 2026-12-21:
// Cloud Shell's copy broke the line across two lines at the window's edge,
// inside the writer's account, and a second copy elsewhere). An answer
// checkAnswer refuses that begins with the setup line's tag as a word
// (brokenLine.starts) is read on, without asking again, while the text of
// the lines read after the tag, every white space removed, is a proper
// prefix of a line this install takes, up to maxLinePieces lines in all
// (brokenLine.join): wantOfPending's values as the line renders them, and
// any digits for the number. A whole such line is rebuilt with single spaces
// and checked as an answer is. A line that makes the text neither ends the
// join with checkAnswer's refusal of the lines read, and the bound ends it
// with errLineManyPieces; the prompt then asks again, and no line after it is
// read. The input closing mid-join is
// msgLineNotGiven. A bare number is checked as before, and --coordinates
// never comes here.
func askLine(env *Env, prompt *prompter, p *config.Pending) (string, error) {
	label, refused := msgLinePrompt, msgLineRefused
	if p.Route != config.RouteCertificate {
		label, refused = msgLinePromptKey, msgLineRefusedKey
	}
	want := wantOfPending(p)
	broken := brokenLineOf(want)
	for {
		answer, err := prompt.line(label)
		if err != nil {
			return "", fmt.Errorf(msgLineNotGiven, p.Name, p.Name, p.Name)
		}
		number, err := checkAnswer(answer, want)
		if err != nil && broken.starts(answer) {
			var closed bool
			if number, closed, err = broken.join(prompt, answer, want); closed {
				return "", fmt.Errorf(msgLineNotGiven, p.Name, p.Name, p.Name)
			}
		}
		if err == nil {
			return number, nil
		}
		fprintf(env.Err, refused+"\n", err)
	}
}

// verifyPending is F12: the enrolment of ids verified at Google
// (verifyEnrolment), through newFederation, under installSettleClock's
// settle rule, msgVerifying said first at a terminal or with -v.
func verifyPending(ctx context.Context, env *Env, interactive bool, p *config.Pending, ids enrolmentIDs) (enrolmentVerified, error) {
	name := p.Name
	fed, err := newFederation()
	if err != nil {
		return enrolmentVerified{}, fmt.Errorf(msgNotVerified, name, err, name, name)
	}
	if interactive || env.Verbose {
		fprintln(env.Err, msgVerifying)
	}
	v, err := verifyEnrolment(ctx, enrolmentDeps{federation: fed, events: env.Events}, ids, enrolmentCoordinates{
		project: p.Project, number: p.ProjectNumber, pool: p.Draw.Pool,
		readerAccount: p.Draw.ReaderAccount, writerAccount: p.Draw.WriterAccount,
	}, installSettleClock())
	if err != nil {
		return enrolmentVerified{}, fmt.Errorf(msgNotVerified, name, err, name, name)
	}
	return v, nil
}

// markVerified is F13 and F14: verified recorded first, if the entry is
// still this run's (stillPending), then each role's enrolment window closed,
// then msgVerified at a terminal or with -v. A resume that finds verified
// closes the windows again.
func markVerified(env *Env, interactive bool, p *config.Pending, store *devicekey.Store, v enrolmentVerified) error {
	if err := stillPending(env.ConfigDir, p); err != nil {
		return err
	}
	p.State = config.PendingVerified
	if err := env.ConfigDir.SavePending(p.Name, p); err != nil {
		return pendingNotSaved(p.Name, "it was verified", err)
	}
	if err := closeEnrolment(p.Name, store); err != nil {
		return err
	}
	if interactive || env.Verbose {
		fprintf(env.Err, msgVerified+"\n", v.tokens.Round(time.Second), v.readBack.Round(time.Second))
	}
	return nil
}

// closeEnrolment closes both roles' enrolment windows in store, each already
// closed being no error (EnrolmentVerified).
func closeEnrolment(name string, store *devicekey.Store) error {
	for _, r := range []devicekey.Role{devicekey.Reader, devicekey.Writer} {
		if err := store.EnrolmentVerified(r); err != nil {
			return fmt.Errorf(msgPendingKeys, name, pendingStoreWords(name, err))
		}
	}
	return nil
}

// finishCertificate is §3.2's F15 to F18 on the certificate route under
// --yes, from a verified entry: the project's clusters read as the reader
// (Validate), the floor warning on a resume, the hand-off and the cluster
// alone. A terminal is asked about the whole instead (askWhole).
func (c *installCommand) finishCertificate(ctx context.Context, env *Env, interactive bool,
	p *config.Pending, store *devicekey.Store, reader kube.Credential, resume bool) error {
	name := p.Name
	if !c.assumeYes { // no caller comes here without it
		return usagef("%s", msgProvisionNeedsYes)
	}
	// F15.
	prov, _, err := providerAs(reader, p.Provider, p.Project, p.Region)
	if err != nil {
		return fmt.Errorf(msgReaderNotValidated, name, err, name, name)
	}
	if err := prov.Validate(ctx); err != nil {
		return fmt.Errorf(msgReaderNotValidated, name, err, name, name)
	}
	// The anchors' ends the record keeps, read from their certificates,
	// which opens no key.
	ends, err := pendingAnchorEnds(name, store)
	if err != nil {
		return err
	}
	if resume {
		warnFloor(env.Err, p.CostLimit.Amount)
	}
	// F16.
	return handOff(ctx, env, interactive, p, ends, writerConsent(consentYes, true), printInstalled(env))
}

// providerAs is a provider opened as reader, the instance's reader, for
// project and region, with the token source it reads with.
func providerAs(reader kube.Credential, provider, project, region string) (planck.Provider, *kube.RoleTokens, error) {
	tokens, err := kube.TokenSourceFor(reader, kube.ScopesRegistry)
	if err != nil {
		return nil, nil, err
	}
	prov, err := planck.Open(provider, planck.Config{Project: project, Location: region, Tokens: tokens})
	if err != nil {
		return nil, nil, err
	}
	return prov, tokens, nil
}

// handOff is what follows the consent on a verified entry, whichever of its
// ways gave it, a terminal's yes, --yes or --confirm: F17, the entry handed
// off to the instance's record with its keys (ends is their anchors' ends,
// nil on fallback 3), and F18, the cluster and next (provision).
func handOff(ctx context.Context, env *Env, interactive bool, p *config.Pending, ends map[string]time.Time, consent roleConsent, next afterCluster) error {
	// F17.
	handedOff := env.Events.step(phaseHandOff, "")
	meta, err := handOffMeta(p, ends, time.Now().UTC())
	if err != nil {
		return err
	}
	if err := handedOff(env.ConfigDir.AdoptPending(p.Name, meta)); err != nil {
		return handOffStopped(meta, err)
	}
	// F18.
	return provision(ctx, env, interactive, meta, consent, next)
}

// handOffStopped is msgHandOffStopped for err, config's refusal of the
// hand-off to meta. A metadata.yaml that does not parse is told in recordError's
// words: config's error is then the YAML library's, whose text quotes the
// lines around the fault, and those hold the project's number and the
// accounts. A pending.yaml that does not parse is in config's own words
// already, which quote nothing.
func handOffStopped(meta *config.InstanceMetadata, err error) error {
	if config.QuotesRecord(err) {
		err = recordError(meta.Name, err)
	}
	return fmt.Errorf(msgHandOffStopped, meta.Name, err, createWayOn(meta))
}

// pendingAnchorEnds is each role's anchor's NotAfter, from the pending
// store's certificates (CurrentCertificates), which opens no key.
func pendingAnchorEnds(name string, store *devicekey.Store) (map[string]time.Time, error) {
	ends := map[string]time.Time{}
	for r, role := range map[devicekey.Role]string{devicekey.Reader: config.RoleReader, devicekey.Writer: config.RoleWriter} {
		certs, err := store.CurrentCertificates(r)
		if err != nil {
			return nil, fmt.Errorf(msgPendingKeys, name, pendingStoreWords(name, err))
		}
		ends[role] = certs.AnchorNotAfter().UTC()
	}
	return ends, nil
}

// installSummary is what the cost question's summary names. Only fallback 3
// is asked it: the certificate route is asked about the whole (askWhole).
type installSummary struct {
	name, provider, project, region, cluster string
	costLimit                                float64
}

// summaryOfPending is p's summary.
func summaryOfPending(p *config.Pending) installSummary {
	return installSummary{name: p.Name, provider: p.Provider, project: p.Project, region: p.Region,
		cluster: clusterPrefix + p.Name, costLimit: p.CostLimit.Amount}
}

// summaryOfRecord is meta's summary, a stopped hand-off's.
func summaryOfRecord(meta *config.InstanceMetadata) installSummary {
	return installSummary{name: meta.Name, provider: meta.Provider, project: meta.Project, region: meta.Region,
		cluster: meta.Cluster, costLimit: meta.CostLimit.Amount}
}

// costGate is the cost question (F16): under --yes no question, the
// writer's consent being --yes; otherwise, at a terminal, the summary on
// stderr and the question, whose yes is the writer's consent and whose "no"
// prints "Aborted." and is no error (ok false); with neither, refused. The
// floor warning is its caller's, before it.
func (c *installCommand) costGate(env *Env, interactive bool, prompt *prompter, s installSummary) (roleConsent, bool, error) {
	if !c.assumeYes {
		if !interactive {
			return roleConsent{}, false, usagef("%s", msgProvisionNeedsYes)
		}
		c.printSummary(env.Err, s)
		ok, err := prompt.yesNo("Proceed with installation?")
		if err != nil {
			return roleConsent{}, false, err
		}
		if !ok {
			fprintln(env.Err, "Aborted.")
			return roleConsent{}, false, nil
		}
		return writerConsent(consentAsk, true), true, nil
	}
	return writerConsent(consentYes, false), true, nil
}

func (c *installCommand) printSummary(w io.Writer, s installSummary) {
	fprintln(w, "About to install a FarCast instance:")
	fprintf(w, "  name:        %s\n", s.name)
	fprintf(w, "  provider:    %s\n", s.provider)
	fprintf(w, "  project:     %s\n", s.project)
	fprintf(w, "  region:      %s\n", s.region)
	if pricedElsewhere(s.region) {
		// Beside the limit it bears on, and before the yes: the floor and
		// the limit's check are figures of another region.
		fprintf(w, "  prices:      %s\n", regionCaveat(s.region))
	}
	fprintf(w, "  cluster:     %s\n", s.cluster)
	fprintf(w, "  cost limit:  %s %.2f / %s\n", costCurrency, s.costLimit, costPeriod)
	fprintln(w, "  writer:      a key Google made (fallback 3)")
	fprintln(w, "This creates billable cloud resources.")
}

// handOffMeta is the record the hand-off writes (§3.6): today's fields from
// p and now, at provisioning, the mark of a project its setup made among
// them, and the identity p drew with its number. On
// the certificate route both roles are on it, each with its provider and
// its anchor's NotAfter (ends), the reader recorded under its account's
// email and not yet granted (C11), and EnrolledAt now; on fallback 3 the
// writer is on google_made_key and the reader on none (N14), with all five
// of H8's values. config.CheckedIdentity passes it; AdoptPending holds every
// drawn value, the project with its mark and the number to the entry's.
func handOffMeta(p *config.Pending, ends map[string]time.Time, now time.Time) (*config.InstanceMetadata, error) {
	meta := &config.InstanceMetadata{
		Name: p.Name, Provider: p.Provider, Project: p.Project, ProjectOrigin: p.ProjectOrigin, Region: p.Region, Cluster: clusterPrefix + p.Name,
		Status: config.InstanceProvisioning, CostLimit: p.CostLimit, Version: buildinfo.Get().Version,
		CreatedAt: now, UpdatedAt: now,
	}
	id := &config.Identity{ProjectNumber: p.ProjectNumber, ReaderAccount: p.Draw.ReaderAccount, WriterAccount: p.Draw.WriterAccount,
		NodeAccount: p.Draw.NodeAccount, ConditionTitle: p.Draw.ConditionTitle}
	switch p.Route {
	case config.RouteCertificate:
		email, err := config.ServiceAccountEmail(p.Draw.ReaderAccount, p.Project)
		if err != nil {
			return nil, fmt.Errorf(errPendingDraw, p.Name, p.Name)
		}
		id.Pool, id.EnrolledAt = p.Draw.Pool, now
		id.Roles = []config.DeviceRole{
			{Role: config.RoleWriter, Route: config.RouteCertificate, Provider: p.Draw.WriterProvider, AnchorNotAfter: ends[config.RoleWriter]},
			{Role: config.RoleReader, Route: config.RouteCertificate, Provider: p.Draw.ReaderProvider, AnchorNotAfter: ends[config.RoleReader]},
		}
		meta.Reader = &config.Reader{Email: email}
	case config.RouteGoogleMadeKey:
		id.Roles = []config.DeviceRole{
			{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey},
			{Role: config.RoleReader, Route: config.RouteNone},
		}
	default:
		return nil, withKind(kindInstallState, fmt.Errorf(msgPendingRouteNotResumed, p.Name, p.Route, p.Name))
	}
	meta.Identity = id
	return meta, nil
}

// afterCluster is what a run does once its instance's cluster answers and its
// record says so: do is handed the result of the cluster alone, and its error
// is the run's. A run that ends before that never calls it. whole says that
// the parts after the cluster are made too (wholeRun).
type afterCluster struct {
	whole bool
	do    func(context.Context, installResult) error
}

// printInstalled is the afterCluster of a run that makes the cluster and
// nothing more: it prints the result.
func printInstalled(env *Env) afterCluster {
	return afterCluster{do: func(_ context.Context, r installResult) error { return env.Printer.Print(r) }}
}

// openProviderAsWriter opens the provider of the instance meta records with
// its writer's token source, which it returns beside it.
func openProviderAsWriter(env *Env, meta *config.InstanceMetadata, consent roleConsent) (planck.Provider, roleSource, error) {
	opened := env.Events.step(phaseWriterOpen, "")
	src, err := writerSource(env.ConfigDir, meta, consent)
	if err != nil {
		return nil, src, err
	}
	p, err := defaultProviderOpener(meta, src)
	return p, src, opened(err)
}

// provision is §3.7, after the hand-off, on both routes: the writer opened
// with the cost question's consent, the cluster created as it with the
// instance's node account, the registry ensured through ensureRegistryAs,
// the health check, and next with the result. Every refusal before the create
// names release, which prints the block that removes the instance's setup.
//
// Before the writer is opened, a release's mark is refused (ADR 0024
// M3b.14, fix round 2), as ensureRegistryAs refuses it (M3b.13, the
// operator's decision of 2026-12-18, "Re-check on disk"): meta at status
// deleting by releasingRefused, and then the record as it is on disk, one
// that no longer loads as loadRecord refuses it, not_found when it is
// gone, and one at status deleting by releasingRefused. A release can mark
// or remove the record while a question waits, or while a plan is made again;
// so every caller is held to the record on disk at the point of creation, and
// creates no cluster for an instance being released. These refusals are
// returned as they are: no cluster was created, and release is already what
// they name, or there is no record to release.
//
// So is a record whose status is no longer the one meta was read with: another
// farcast has gone on with it, and a second create is not asked for
// (createMoved).
//
// A run of the whole bounds the wait for the cluster (confirmCreateWait),
// since nobody may be at it to stop it; one that makes the cluster alone,
// after a terminal's yes or --yes, leaves it unbounded.
func provision(ctx context.Context, env *Env, interactive bool, meta *config.InstanceMetadata, consent roleConsent, next afterCluster) error {
	return provisionAsked(ctx, env, interactive, meta, consent, false, next)
}

// provisionAsked is provision, told whether an earlier run asked for the
// cluster already (asked), as the record can say too (ClusterAsked): one that
// is there is then taken for that run's, and not warned of as one farcast
// knows nothing of. The record says that it is asked for before it is, and the
// disk has that (recordAsked), on every way of install that comes here, which
// is every one that creates a cluster.
func provisionAsked(ctx context.Context, env *Env, interactive bool, meta *config.InstanceMetadata, consent roleConsent, asked bool, next afterCluster) error {
	dir, name := env.ConfigDir, meta.Name
	wayOn := createWayOn(meta)
	// P1.
	spec, err := clusterSpec(meta)
	if err != nil {
		return fmt.Errorf(msgRecordNotWhole, err, name)
	}
	if err := releasingRefused(name, meta); err != nil {
		return err
	}
	onDisk, err := loadRecord(dir, name)
	if err != nil {
		return err
	}
	if err := releasingRefused(name, onDisk); err != nil {
		return err
	}
	if onDisk.Status != meta.Status {
		return createMoved(name, consent)
	}
	p, src, err := openProviderAsWriter(env, meta, consent)
	if err != nil {
		return fmt.Errorf(msgProvisionUnopened, err, wayOn, name)
	}
	// An earlier run asked where the record says so, whichever way led here.
	asked = asked || meta.ClusterAsked
	if err := recordAsked(dir, meta, consent); err != nil {
		return err
	}
	// P2, P3.
	if (interactive || env.Verbose) && env.Events == nil { // its phases say it instead
		fprintf(env.Err, "Provisioning %s in %s — this can take several minutes…\n", meta.Cluster, meta.Region)
	}
	wait := time.Duration(0)
	if next.whole {
		wait = confirmCreateWait
	}
	created := env.Events.creating(&spec, wait)
	cluster, err := createWithin(ctx, p, spec, wait)
	created(err)
	// A cluster that was there before a create is not this install's either
	// where no run of it asked for one, whatever account its nodes run as.
	foreign := errors.Is(err, planck.ErrClusterForeign) || !asked && errors.Is(err, planck.ErrClusterFound)
	if err != nil {
		// The words below name commands that know the instance no more once
		// a release has it.
		text := msgAskedReleased
		if foreign {
			text = msgForeignReleased
		}
		if released := releasedMeanwhile(dir, meta, nil, text); released != nil {
			return released
		}
	}
	if errors.Is(err, errCreateWait) {
		// The record stays at provisioning, as it is on disk: the create
		// may still finish.
		if foreign {
			return withKind(kindClusterForeign, fmt.Errorf(msgForeignUnfinished, meta.Cluster, waitWords(wait), wayOn))
		}
		return withKind(kindCreateUnfinished, fmt.Errorf(msgCreateUnfinished, name, waitWords(wait), wayOn, name))
	}
	if err != nil {
		meta.Status = config.InstanceError
		meta.UpdatedAt = time.Now().UTC()
		_ = dir.SaveInstanceMetadata(name, meta)
		if foreign {
			return withKind(kindClusterForeign, fmt.Errorf(msgCreateForeign, err, wayOn))
		}
		return fmt.Errorf(msgProvisioningFailed, err, wayOn, name)
	}
	// P4: the endpoint, and the logging the provider read back (ADR 0019:
	// the GKE adapter fails CreateCluster otherwise, so an instance that
	// exports its applications' logs is never installed).
	meta.Region = cluster.Ref.Location
	meta.Endpoint = cluster.Endpoint
	if cluster.SystemLogsOnly {
		meta.CloudLogging = config.CloudLoggingSystem
	}
	meta.UpdatedAt = time.Now().UTC()
	// P5: the instance's own image registry (ADR 0007), through the one
	// ensure every command makes (C14), with the writer's provider already
	// open. A failure is a warning: the cluster is created and billable,
	// and an instance without a registry is still usable. One being released,
	// or whose record is gone, is not: that ends the run (createReleased).
	registered := env.Events.step(phaseRegistry, "")
	_, err = ensureRegistryAs(ctx, env, name, meta, src, func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
		return p, nil
	})
	if released := createReleased(dir, meta, err); released != nil {
		return released
	}
	switch {
	case err == nil || errors.Is(err, planck.ErrRegistryUnsupported):
		_ = registered(nil)
	case env.Events != nil:
		env.Events.warn(warnRegistryNot, warningOf{})
	default:
		fprintf(env.Err, "Warning: the instance's image registry could not be created: %v\n", err)
		again := fmt.Sprintf("The instance is usable; 'farcast connect %s' will try again.", name)
		if next.whole {
			again = "This run tries again when it comes to FatLine."
		}
		fprintln(env.Err, again)
	}
	// P6.
	healthy, err := recordHealth(ctx, env, p, meta)
	if err != nil {
		if released := createReleased(dir, meta, err); released != nil {
			return released
		}
		return err
	}
	// A cluster the provider found under the name, which is the instance's
	// own, was not made by this call (ADR 0023 M2.7, M2.9a): install says so
	// once, and goes on.
	switch {
	case cluster.Created:
	case asked && env.Events != nil: // it is no foreign one
	case asked:
		fprintf(env.Err, msgAskedCluster, meta.Cluster)
	case env.Events != nil:
		env.Events.warn(warnClusterAdopted, warningOf{})
	default:
		fprintf(env.Err, msgAdoptedCluster, meta.Cluster)
	}
	if !healthy {
		// The cluster is kept (it is billable and the failure may be
		// transient); recorded as unreachable, surfaced as an error.
		unreachable := fmt.Errorf(msgInstallUnreachable, name, name)
		if certificateRoutes(meta) {
			unreachable = fmt.Errorf("%w"+msgUnreachableLeft, unreachable, wayOn, name)
		}
		return withKind(kindClusterUnreachable, unreachable)
	}
	// P7.
	return next.do(ctx, installResultOf(dir, meta, nil))
}

// installResultOf is the result of a run of install that left meta. seen holds
// the state of each part of which the run learned more than the record says.
func installResultOf(dir config.Dir, meta *config.InstanceMetadata, seen map[string]string) installResult {
	r := installResult{
		installDocument: installDocumentOf(installResultKind),

		Name:          meta.Name,
		Provider:      meta.Provider,
		Region:        meta.Region,
		Cluster:       meta.Cluster,
		Endpoint:      meta.Endpoint,
		Registry:      registryPrefix(meta),
		Status:        meta.Status,
		CostLimit:     costLimitResult(meta.CostLimit),
		CloudLogging:  cloudLoggingResult(meta.CloudLogging),
		IdentityRoute: string(routeOf(meta, config.RoleWriter)),
		Roles:         routesOf(meta),
		ConfigPath:    dir.InstancePath(meta.Name),
		Pricing:       pricingElsewhere(meta.Region),
		Missing:       missingParts(meta),
	}
	if meta.Carrier != nil {
		r.Address = meta.Carrier.Endpoint
	}
	for _, name := range wholeParts {
		state := partUp
		switch {
		case slices.Contains(r.Missing, name):
			state = partNotMade
		case seen[name] != "":
			state = seen[name]
		}
		r.Parts = append(r.Parts, installPart{Name: name, State: state})
	}
	return r
}

// clusterSpec is the cluster of the instance meta records, as a create asks
// for it and as a plan asks what a create of it would meet.
func clusterSpec(meta *config.InstanceMetadata) (planck.ClusterSpec, error) {
	id, err := config.CheckedIdentity(meta)
	if err != nil {
		return planck.ClusterSpec{}, identityRecordRefused(meta.Name, err)
	}
	nodeEmail, err := config.ServiceAccountEmail(id.NodeAccount, meta.Project)
	if err != nil {
		return planck.ClusterSpec{}, identityRecordRefused(meta.Name, err)
	}
	return planck.ClusterSpec{
		Name:               meta.Cluster,
		Location:           meta.Region,
		Labels:             instanceLabels(meta.Name),
		NodeServiceAccount: nodeEmail,
	}, nil
}

// confirmCreateWait is how long a run of the whole waits for the cluster it
// asked for (docs/design/install-wizard-design.md §5.6). It is a variable for the
// package's tests.
var confirmCreateWait = 30 * time.Minute

// errCreateWait is a create that its bound ended: the cause its context was
// cancelled with, and the error createWithin gives back for it.
var errCreateWait = errors.New("cli: the wait for the cluster reached its bound")

// createWithin is p's CreateCluster of spec, ended with errCreateWait once
// wait has passed; 0 is no bound. A timer cancels the call's own context,
// rather than a deadline on it, which the client would take for the bound of
// each of its calls. A failure once the timer has fired is errCreateWait
// whatever it says: a client reports a cancelled call in more words than one,
// and to read one as a failed create would be to record a cluster as lost
// that may still finish. It keeps planck's mark of a cluster that is not this
// spec's (planck.ErrClusterForeign). ctx's own end stays the caller's.
func createWithin(ctx context.Context, p planck.Provider, spec planck.ClusterSpec, wait time.Duration) (*planck.Cluster, error) {
	if wait <= 0 {
		return p.CreateCluster(ctx, spec)
	}
	bounded, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(wait, func() { cancel(errCreateWait) })
	defer timer.Stop()
	cluster, err := p.CreateCluster(bounded, spec)
	if err != nil && ctx.Err() == nil && errors.Is(context.Cause(bounded), errCreateWait) {
		if errors.Is(err, planck.ErrClusterForeign) {
			return nil, fmt.Errorf("%w: %w", errCreateWait, planck.ErrClusterForeign)
		}
		return nil, errCreateWait
	}
	return cluster, err
}

// waitWords is d in words: "30 minutes", or, where it is not whole minutes,
// as Go prints it.
func waitWords(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		return fmt.Sprintf("%d minutes", d/time.Minute)
	}
	return d.String()
}

// reshow is R (H4): a pending install's own setup again, from pending.yaml
// and, on the certificate route, the store's certificates, which open no
// key. It draws nothing, makes no key, and writes setup_shown alone, where
// the entry was at keys_made.
func (c *installCommand) reshow(env *Env, p *config.Pending) error {
	var roles []setupRole
	if p.Route == config.RouteCertificate {
		var err error
		if roles, err = wholeRoles(env.ConfigDir, p.Name); err != nil {
			return err
		}
	}
	return c.show(env, p, roles)
}

// wholeRoles is a pending certificate install's two roles, from its store's
// certificates (CurrentCertificates), which open no key: msgPendingKeys
// where the store cannot be opened; msgNeverShown where it is absent, or
// where both roles' certificates do not read, whose setup was then never
// shown (C9: Enrol makes the store whole or absent, and the setup is shown
// only after it).
func wholeRoles(dir config.Dir, name string) ([]setupRole, error) {
	store, present, err := openPendingStore(dir, name)
	if err != nil {
		return nil, fmt.Errorf(msgPendingKeys, name, pendingStoreWords(name, err))
	}
	if !present {
		return nil, withKind(kindInstallState, fmt.Errorf(msgNeverShown, name, name))
	}
	roles, err := pendingRoles(store)
	if err != nil || len(roles) != 2 {
		return nil, withKind(kindInstallState, fmt.Errorf(msgNeverShown, name, name))
	}
	return roles, nil
}

// resume is §3.3: a pending install resumed with --coordinates, on the
// certificate route; fallback 3's is resumeGoogleMadeKey.
func (c *installCommand) resume(ctx context.Context, env *Env, interactive bool, prompt *prompter, p *config.Pending) error {
	dir, name := env.ConfigDir, p.Name
	switch p.Route {
	case config.RouteGoogleMadeKey:
		return c.resumeGoogleMadeKey(ctx, env, interactive, prompt, p)
	case config.RouteCertificate:
	default:
		return withKind(kindInstallState, fmt.Errorf(msgPendingRouteNotResumed, name, p.Route, name))
	}
	// R1, R2.
	if c.hasKey() {
		return usagef(msgGoogleMadeKeyWrongRoute, name, name)
	}
	if !interactive && !c.assumeYes {
		return usagef("%s", msgProvisionNeedsYes)
	}
	// R3.
	number, err := c.checkCoordinates(ctx, env, wantOfPending(p))
	if err != nil {
		return err
	}
	whole := c.asksWhole(interactive, p.Route)
	if whole && p.State == config.PendingVerified {
		return c.askWhole(ctx, env, prompt)
	}
	var reader kube.Credential
	var store *devicekey.Store
	if p.State != config.PendingVerified {
		// R4, R5.
		var v enrolmentVerified
		if store, v, err = verifyAnswered(ctx, env, interactive, interactive, p, number); err != nil {
			return err
		}
		if whole {
			return c.askWhole(ctx, env, prompt)
		}
		reader = v.reader
	} else {
		// R6. The line can have waited on stdin.
		if err := stillPending(dir, p); err != nil {
			return err
		}
		if store, err = verifiedStore(dir, name); err != nil {
			return err
		}
		if reader, err = pendingReaderCredential(dir, p); err != nil {
			return err
		}
	}
	// R7.
	return c.finishCertificate(ctx, env, interactive, p, store, reader, true)
}

// verifyAnswered is §3.3's R4 and R5, from an entry that is not verified
// yet and the number its answer gave: at keys_made a whole store goes on as
// setup_shown; the number saved first, so a run that ends here is verified
// again from it; then the enrolling keys opened, the setup verified at
// Google, and verified recorded. says is whether msgVerifying is said, and
// done whether msgVerified is, each also with -v.
func verifyAnswered(ctx context.Context, env *Env, says, done bool, p *config.Pending, number string) (*devicekey.Store, enrolmentVerified, error) {
	dir, name := env.ConfigDir, p.Name
	if p.State == config.PendingKeysMade {
		if _, err := wholeRoles(dir, name); err != nil {
			return nil, enrolmentVerified{}, err
		}
	}
	if err := stillPending(dir, p); err != nil {
		return nil, enrolmentVerified{}, err
	}
	p.State, p.ProjectNumber = config.PendingCoordinatesReceived, number
	if err := dir.SavePending(name, p); err != nil {
		return nil, enrolmentVerified{}, pendingNotSaved(name, "its line came back", err)
	}
	store, err := openStoreOf(dir, name)
	if err != nil {
		return nil, enrolmentVerified{}, err
	}
	ids, err := openPendingEnrolment(store, p, time.Now())
	if errors.Is(err, devicekey.ErrNotEnrolling) {
		return nil, enrolmentVerified{}, withKind(kindInstallState, fmt.Errorf(msgEnrolmentClosed, name, name))
	}
	if err != nil {
		return nil, enrolmentVerified{}, fmt.Errorf(msgPendingKeys, name, pendingStoreWords(name, err))
	}
	v, err := verifyPending(ctx, env, says, p, ids)
	if err != nil {
		return nil, enrolmentVerified{}, err
	}
	if err := markVerified(env, done, p, store, v); err != nil {
		return nil, enrolmentVerified{}, err
	}
	return store, v, nil
}

// openStoreOf is name's pending store, opened by a stat (openPendingStore),
// in msgPendingKeys' words where it cannot be, or is not there.
func openStoreOf(dir config.Dir, name string) (*devicekey.Store, error) {
	store, present, err := openPendingStore(dir, name)
	if err != nil {
		return nil, fmt.Errorf(msgPendingKeys, name, pendingStoreWords(name, err))
	}
	if !present {
		return nil, fmt.Errorf(msgPendingKeys, name, pendingKeysAbsent)
	}
	return store, nil
}

// verifiedStore is openStoreOf for an entry at verified, with its roles'
// enrolment windows closed again, in case the run that verified it ended
// before it closed them.
func verifiedStore(dir config.Dir, name string) (*devicekey.Store, error) {
	store, err := openStoreOf(dir, name)
	if err != nil {
		return nil, err
	}
	if err := closeEnrolment(name, store); err != nil {
		return nil, err
	}
	return store, nil
}

// openPendingEnrolment opens both roles' enrolling keys of a pending store,
// for a verification resumed in a later process (§3.3 R5): the one
// OpenForEnrolment site, the reader's and the writer's, which devicekey
// opens only while each role's enrolment window is open (ErrNotEnrolling
// otherwise), each with the provider p drew for it.
func openPendingEnrolment(store *devicekey.Store, p *config.Pending, now time.Time) (enrolmentIDs, error) {
	reader, err := store.OpenForEnrolment(devicekey.Reader, rand.Reader, now)
	if err != nil {
		return enrolmentIDs{}, err
	}
	writer, err := store.OpenForEnrolment(devicekey.Writer, rand.Reader, now)
	if err != nil {
		return enrolmentIDs{}, err
	}
	return enrolmentIDs{
		reader: enrolmentRole{identity: reader, provider: p.Draw.ReaderProvider},
		writer: &enrolmentRole{identity: writer, provider: p.Draw.WriterProvider},
	}, nil
}

// pendingReaderCredential is a verified pending install's reader (C7): its
// account's email, its provider's audience, and its keys in the pending
// store opened for a read (OpenForRead, unwatched), exchanged at STS
// through newFederation. A drawn ID the email or the audience refuses is
// errPendingDraw; the store's refusals are msgPendingKeys'.
func pendingReaderCredential(dir config.Dir, p *config.Pending) (kube.Credential, error) {
	name := p.Name
	email, err := config.ServiceAccountEmail(p.Draw.ReaderAccount, p.Project)
	if err != nil {
		return kube.Credential{}, fmt.Errorf(errPendingDraw, name, name)
	}
	aud, err := kube.Audience(p.ProjectNumber, p.Draw.Pool, p.Draw.ReaderProvider)
	if err != nil {
		return kube.Credential{}, fmt.Errorf(errPendingDraw, name, name)
	}
	fed, err := newFederation()
	if err != nil {
		return kube.Credential{}, err
	}
	store, err := openStoreOf(dir, name)
	if err != nil {
		return kube.Credential{}, err
	}
	ident, err := store.OpenForRead(rand.Reader, time.Now())
	if err != nil {
		return kube.Credential{}, fmt.Errorf(msgPendingKeys, name, pendingStoreWords(name, err))
	}
	return federatedReader(fed, aud, ident, email)
}

// installKeys are the keys of an install that --plan reads, and opens none of
// but the reader's: in the pending entry's store or, where a hand-off stopped
// after it moved them, in the instance's. refused is a refusal of role's keys
// in the words of the store they are in, with the kind a plan's block names.
type installKeys struct {
	store   *devicekey.Store
	refused func(role, step string, err error) error
}

// openInstallKeys finds name's keys by stats: its pending entry's while the
// entry holds them, as a hand-off moves both roles' in one rename; or, with a
// record, the instance's.
func openInstallKeys(dir config.Dir, name string, recorded bool) (installKeys, error) {
	pending := func(role, _ string, err error) error { return pendingKeysRefused(name, role, err) }
	store, present, err := openPendingStore(dir, name)
	switch {
	case err != nil:
		return installKeys{}, pending(config.RoleReader, stepStoreOpen, err)
	case present:
		return installKeys{store: store, refused: pending}, nil
	case !recorded:
		return installKeys{}, pending(config.RoleReader, stepStoreOpen, devicekey.ErrNoRole)
	}
	instance := func(role, step string, err error) error { return identityStoreRefused(name, role, step, err) }
	idDir, err := dir.InstanceIdentityDir(name)
	if err != nil {
		return installKeys{}, instance(config.RoleReader, stepIdentityDir, err)
	}
	store, present, err = openStoreAt(idDir, devicekey.Open)
	if err == nil && !present {
		err = devicekey.ErrNoRole
	}
	if err != nil {
		return installKeys{}, instance(config.RoleReader, stepStoreOpen, err)
	}
	return installKeys{store: store, refused: instance}, nil
}

// pendingKeysRefused is err, a refusal of role's keys in name's pending
// store, in msgPendingKeys' words and with the kind identityStoreRefused
// gives the same refusal of an instance's store.
func pendingKeysRefused(name, role string, err error) error {
	why := ""
	switch {
	case errors.Is(err, devicekey.ErrNoRole):
		why = "this machine holds no " + role + " keys for it"
	case errors.Is(err, devicekey.ErrInconsistent):
		why = "its " + role + "'s keys and certificates do not belong together"
	default:
		why = pendingStoreWords(name, err)
	}
	text := fmt.Sprintf(msgPendingKeys, name, why)
	for _, sentinel := range []error{errCredentialExpired, errCredentialMissing} {
		if errors.Is(identityStoreRefused(name, role, stepKeysOpen, err), sentinel) {
			return refuse(sentinel, "%s", text)
		}
	}
	return errors.New(text)
}

// anchorEnds is each role's anchor's NotAfter, read from the certificates,
// which opens no key; a role whose keys are not here, or whose anchor has
// ended by now, is refused, the writer first: its keys open only after a
// consent, and a consent to a plan it could not carry out is worth nothing.
func (k installKeys) anchorEnds(now time.Time) (map[string]time.Time, error) {
	ends := map[string]time.Time{}
	for _, r := range []struct {
		role devicekey.Role
		name string
	}{{devicekey.Writer, config.RoleWriter}, {devicekey.Reader, config.RoleReader}} {
		end, err := k.anchorEnd(r.role, r.name, now)
		if err != nil {
			return nil, err
		}
		ends[r.name] = end
	}
	return ends, nil
}

// anchorEnd is anchorEnds of one role, called name.
func (k installKeys) anchorEnd(role devicekey.Role, name string, now time.Time) (time.Time, error) {
	certs, err := k.store.CurrentCertificates(role)
	if err == nil && devicekey.AnchorExpiredAt(certs.AnchorNotAfter(), now) {
		err = devicekey.ErrAnchorExpired
	}
	if err != nil {
		return time.Time{}, k.refused(name, stepKeysOpen, err)
	}
	return certs.AnchorNotAfter().UTC(), nil
}

// writerHere refuses an instance's writer that this machine could not open,
// told without opening a key: writerKeyHere's look, and on the certificate
// route its anchor's end, read from the certificate.
func writerHere(dir config.Dir, meta *config.InstanceMetadata) error {
	if err := writerRouteRefused(meta); err != nil {
		return err
	}
	if err := writerKeyHere(dir, meta.Name, meta); err != nil || routeOf(meta, config.RoleWriter) != config.RouteCertificate {
		return err
	}
	keys, err := openInstallKeys(dir, meta.Name, true)
	if err != nil {
		return err
	}
	_, err = keys.anchorEnd(devicekey.Writer, config.RoleWriter, time.Now())
	return err
}

// reader is the reader of the instance meta records, its keys opened for a
// read (OpenForRead, unwatched), which may renew its leaf and changes nothing
// else. It is what openRole refuses to give before 'reader grant': an install
// has nothing to be granted yet, and its setup lets the reader list the
// project's clusters. A drawn ID its email or its audience refuses is the
// error of a record that is not whole.
func (k installKeys) reader(meta *config.InstanceMetadata) (kube.Credential, error) {
	id, err := config.CheckedIdentity(meta)
	if err != nil {
		return kube.Credential{}, identityRecordRefused(meta.Name, err)
	}
	email, err := config.ServiceAccountEmail(id.ReaderAccount, meta.Project)
	if err != nil {
		return kube.Credential{}, identityRecordRefused(meta.Name, err)
	}
	aud, err := kube.Audience(id.ProjectNumber, id.Pool, roleProvider(id, config.RoleReader))
	if err != nil {
		return kube.Credential{}, identityRecordRefused(meta.Name, err)
	}
	fed, err := newFederation()
	if err != nil {
		return kube.Credential{}, err
	}
	ident, err := k.store.OpenForRead(rand.Reader, time.Now())
	if err != nil {
		return kube.Credential{}, k.refused(config.RoleReader, stepKeysOpen, err)
	}
	return federatedReader(fed, aud, ident, email)
}

// federatedReader is a reader's credential from its opened keys, exchanged
// at STS through fed.
func federatedReader(fed *kube.Federation, aud string, ident devicekey.Identity, email string) (kube.Credential, error) {
	return kube.NewFederatedCredential(fed, aud, kube.NewClientIdentity([][]byte{ident.LeafDER()}, ident.Signer()), email, kube.Reader)
}

// resumeHandOff is §3.4: a record beside its pending entry, a hand-off that
// stopped, finished by --coordinates: the line checked against the record,
// and then, on the certificate route at a terminal, the question of the whole
// (askWhole). Otherwise ResumeAdoption, which is local, then the floor warning
// and the consent, then the writer: under --yes, or on fallback 3 after the
// cost question, whose "no" leaves the record without its entry, which
// finishCreate goes on with. There is no Validate: it passed before that
// hand-off began.
func (c *installCommand) resumeHandOff(ctx context.Context, env *Env, interactive bool, prompt *prompter) error {
	dir, name := env.ConfigDir, c.name
	// H1.
	meta, err := loadRecord(dir, name)
	if err != nil {
		return err
	}
	if err := recordNamed(meta, name); err != nil {
		return err
	}
	if meta.Status != config.InstanceProvisioning {
		return withKind(kindNameTaken, fmt.Errorf(msgInstallRecorded, name, name))
	}
	if err := c.keyNotTaken(meta); err != nil {
		return err
	}
	// H2, H3.
	if !interactive && !c.assumeYes {
		return usagef("%s", msgProvisionNeedsYes)
	}
	if _, err := c.checkCoordinates(ctx, env, wantOfRecord(meta, meta.Identity)); err != nil {
		return err
	}
	if c.asksWhole(interactive, routeOf(meta, config.RoleWriter)) {
		return c.askWhole(ctx, env, prompt)
	}
	// H4. It moves this machine's keys, so no other run is at work on them
	// then; the question after it holds nothing.
	done, err := env.holdRun(name)
	if err != nil {
		return err
	}
	err = env.Events.step(phaseHandOff, "")(dir.ResumeAdoption(name))
	done()
	if err != nil {
		return handOffStopped(meta, err)
	}
	// H5.
	warnFloor(env.Err, meta.CostLimit.Amount)
	consent, ok, err := c.costGate(env, interactive, prompt, summaryOfRecord(meta))
	if err != nil || !ok {
		if err == nil {
			fprintf(env.Err, msgHandOffAborted+"\n", name, createWayOn(meta), name)
		}
		return err
	}
	if done, err = env.holdRun(name); err != nil {
		return err
	}
	defer done()
	return provisionRecorded(ctx, env, interactive, name, consent, printInstalled(env))
}

// provisionRecorded is §3.4's H6, what follows the consent on a finished
// hand-off, whichever of its ways gave it: the record reloaded, and its
// cluster. A release may have marked the record since it was read: that is
// refused in releasingRefused's words, and any other status but provisioning as
// H1 refuses it, as the record is no longer this hand-off's (ADR 0024 M3b.14,
// fix round 2). provision holds the record on disk to the same once more,
// before the writer opens.
func provisionRecorded(ctx context.Context, env *Env, interactive bool, name string, consent roleConsent, next afterCluster) error {
	meta, err := loadRecord(env.ConfigDir, name)
	if err != nil {
		return err
	}
	if err := releasingRefused(name, meta); err != nil {
		return err
	}
	if meta.Status != config.InstanceProvisioning {
		return nameRecorded(env.ConfigDir, name)
	}
	return provision(ctx, env, interactive, meta, consent, next)
}

// resumeGoogleMadeKey is §3.5's resume of a fallback-3 entry: before
// verified it needs --google-made-key and a terminal, and runs R3, the
// number's save and G5 to G11; at verified it refuses --google-made-key,
// takes --yes, and runs R2, R3, the floor warning, the cost question, the
// hand-off and the cluster.
func (c *installCommand) resumeGoogleMadeKey(ctx context.Context, env *Env, interactive bool, prompt *prompter, p *config.Pending) error {
	dir, name := env.ConfigDir, p.Name
	if p.State != config.PendingVerified {
		if !c.hasKey() {
			return usagef(msgGoogleMadeKeyFlagNeeded, name)
		}
		number, err := c.checkCoordinates(ctx, env, wantOfPending(p))
		if err != nil {
			return err
		}
		if err := stillPending(dir, p); err != nil {
			return err
		}
		p.State, p.ProjectNumber = config.PendingCoordinatesReceived, number
		if err := dir.SavePending(name, p); err != nil {
			return pendingNotSaved(name, "its line came back", err)
		}
		return c.googleMadeKeyFromLine(ctx, env, interactive, prompt, p, true)
	}
	if c.hasKey() {
		return usagef(msgGoogleMadeKeyHeld, name)
	}
	if !interactive && !c.assumeYes {
		return usagef("%s", msgProvisionNeedsYes)
	}
	if _, err := c.checkCoordinates(ctx, env, wantOfPending(p)); err != nil {
		return err
	}
	warnFloor(env.Err, p.CostLimit.Amount)
	return c.handOffGoogleMadeKey(ctx, env, interactive, prompt, p)
}

// googleMadeKeyFromLine is §3.5's G5 to G11, from an entry at
// coordinates_received: the question, then the key file read and checked,
// then the writer's two reads, the number's and Validate, then the key
// staged and verified recorded, then (on a resume) the floor warning, the
// cost question, the hand-off and the cluster.
func (c *installCommand) googleMadeKeyFromLine(ctx context.Context, env *Env, interactive bool, prompt *prompter, p *config.Pending, resume bool) error {
	dir, name := env.ConfigDir, p.Name
	// G5: the question comes before the key file is read.
	ok, err := prompt.yesNo(msgGoogleMadeKeyQuestion)
	if err != nil {
		return err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
		fprintf(env.Err, msgGoogleMadeKeyDeclined+"\n", name, name, name)
		return nil
	}
	// G6.
	key, cred, err := readGoogleMadeKey(c.googleMadeKey, p)
	if err != nil {
		return err
	}
	// G7: as the key's writer, the project's number, held to the line's,
	// then the project's clusters.
	tokens, err := kube.TokenSourceFor(cred, kube.ScopesRegistry)
	if err != nil {
		return usagef(msgGoogleMadeKeyUnusable, err)
	}
	prov, err := planck.Open(p.Provider, planck.Config{Project: p.Project, Location: p.Region, Tokens: tokens})
	if err != nil {
		return fmt.Errorf(msgNumberUnread, name, err, name, name)
	}
	gr, ok := prov.(planck.GrantReader)
	if !ok {
		return fmt.Errorf(msgNumberUnread, name, fmt.Errorf(msgNoGrantReader, p.Provider), name, name)
	}
	num, err := gr.ProjectNumber(ctx)
	if err != nil {
		return fmt.Errorf(msgNumberUnread, name, err, name, name)
	}
	if strconv.FormatInt(num, 10) != p.ProjectNumber {
		return lineRefused(fmt.Errorf(msgNumberNotProjects, name, p.Project, name, name), errNumberNotVerified)
	}
	if err := prov.Validate(ctx); err != nil {
		return fmt.Errorf(msgWriterNotValidated, name, err, name, name)
	}
	// G8.
	if err := stillPending(dir, p); err != nil {
		return err
	}
	if err := stageGoogleMadeKey(dir, name, p.Provider, key); err != nil {
		return pendingNotSaved(name, "it was verified", err)
	}
	p.State = config.PendingVerified
	if err := dir.SavePending(name, p); err != nil {
		return pendingNotSaved(name, "it was verified", err)
	}
	if resume {
		warnFloor(env.Err, p.CostLimit.Amount)
	}
	return c.handOffGoogleMadeKey(ctx, env, interactive, prompt, p)
}

// handOffGoogleMadeKey is §3.5's G9 to G11 from a verified fallback-3
// entry: the cost question, the hand-off, which moves the staged key into
// the instance, and the cluster.
func (c *installCommand) handOffGoogleMadeKey(ctx context.Context, env *Env, interactive bool, prompt *prompter, p *config.Pending) error {
	name := p.Name
	// G9.
	consent, ok, err := c.costGate(env, interactive, prompt, summaryOfPending(p))
	if err != nil || !ok {
		if err == nil {
			fprintf(env.Err, msgStillPending+"\n", name, name, name)
		}
		return err
	}
	// The question can have waited, so the entry is looked at once more.
	done, err := env.holdRun(name)
	if err != nil {
		return err
	}
	defer done()
	if err := stillPending(env.ConfigDir, p); err != nil {
		return err
	}
	// G10, G11.
	return handOff(ctx, env, interactive, p, nil, consent, printInstalled(env))
}

// readGoogleMadeKey is §3.5's G6: the file --google-made-key names, read
// once its question was answered yes, and held to a service-account key the
// writer can open (kube's parse and the key route's checks) of the drawn
// writer account's email. No refusal quotes the file or its email.
func readGoogleMadeKey(path string, p *config.Pending) ([]byte, kube.Credential, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		var cause any = localWords(err)
		var pe *fs.PathError
		if errors.As(err, &pe) {
			cause = pe.Err
		}
		return nil, kube.Credential{}, fmt.Errorf(msgGoogleMadeKeyUnreadable, cause, p.Name)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, kube.Credential{}, usagef("%s", msgGoogleMadeKeyEmpty)
	}
	cred, err := kube.ParseServiceAccountJSON(data)
	if err != nil {
		return nil, kube.Credential{}, usagef(msgGoogleMadeKeyUnusable, err)
	}
	if err := kube.CheckServiceAccountKey(cred); err != nil {
		return nil, kube.Credential{}, usagef(msgGoogleMadeKeyUnusable, err)
	}
	want, err := config.ServiceAccountEmail(p.Draw.WriterAccount, p.Project)
	if err != nil {
		return nil, kube.Credential{}, fmt.Errorf(errPendingDraw, p.Name, p.Name)
	}
	if cred.Email != want {
		return nil, kube.Credential{}, usagef("%s", msgGoogleMadeKeyNotTheWriter)
	}
	return data, cred, nil
}

// stageGoogleMadeKey stages key, fallback 3's Google-made key, in name's
// pending entry (H2), from which the hand-off moves it into the instance:
// the one site install writes a service-account key.
func stageGoogleMadeKey(dir config.Dir, name, provider string, key []byte) error {
	return dir.SavePendingCredentials(name, &config.InstanceCredentials{Provider: provider, ServiceAccountKey: string(key)})
}

// instanceLabels are the cloud resource labels every resource an instance owns
// carries, so one instance reads as one recognisable group in a console and in
// a bill — which is what makes per-instance cost attribution possible at all.
func instanceLabels(name string) map[string]string {
	return map[string]string{"managed-by": "farcast", "farcast-instance": name}
}

// recordHealth is the health check of the cluster meta records, and what it
// found, saved as meta's status: running or unreachable. A cluster it did not
// find healthy is no error, and the phase then has no end. A save that failed
// is returned as it is. Where the cluster is as meta recorded it, a release
// that began meanwhile is no conflict for the save, which keeps its mark: that
// is refused in releasingRefused's words.
func recordHealth(ctx context.Context, env *Env, p planck.Provider, meta *config.InstanceMetadata) (healthy bool, err error) {
	env.Events.begin(phaseHealth, "")
	healthy = healthCheck(ctx, p, meta)
	if healthy {
		env.Events.end(phaseHealth, "")
		meta.Status = config.InstanceRunning
	} else {
		meta.Status = config.InstanceUnreachable
	}
	meta.UpdatedAt = time.Now().UTC()
	if err := env.ConfigDir.SaveInstanceMetadata(meta.Name, meta); err != nil {
		return healthy, err
	}
	return healthy, releasingRefused(meta.Name, meta)
}

// healthCheck confirms the instance is alive without assuming a public control-
// plane IP (ADR 0004): the install must have produced a DNS endpoint, and the
// management API must still report the cluster RUNNING (ClusterStatus). A
// deeper, in-cluster check arrives with TechnoCore.
func healthCheck(ctx context.Context, p planck.Provider, meta *config.InstanceMetadata) bool {
	if meta.Endpoint == "" {
		return false
	}
	st, err := p.ClusterStatus(ctx, planck.ClusterRef{Name: meta.Cluster, Location: meta.Region})
	return err == nil && st == planck.StatusRunning
}

// msgAdoptedCluster is install's warning, on stderr, about a cluster the
// provider found under the instance's name rather than created (ADR 0023
// M2.7; reworded at M2.9a, design A37-4): the cluster's name. Install still
// succeeds.
const msgAdoptedCluster = "Warning: cluster %q already existed under this instance's name, " +
	"so this farcast did not create it and cannot tell what else wrote to it.\n"

// defaultProviderName picks the provider when none is given: the sole
// registered one, else the GKE default.
func defaultProviderName() string {
	if provs := planck.Providers(); len(provs) == 1 {
		return provs[0]
	}
	return defaultProvider
}

// validateInstanceName enforces that the instance name yields a legal GKE
// cluster name (clusterPrefix + name): lowercase letters/digits/hyphens,
// starting with a letter, not ending with a hyphen, and short enough. It
// also refuses a name that begins with clusterPrefix (reservedName): FarCast
// puts that prefix on the instance's cluster and image registry names itself.
func validateInstanceName(name string) error {
	if err := instanceNameShape(name); err != nil {
		return err
	}
	if reservedName(name) {
		return fmt.Errorf("instance name %q must not begin with %q: FarCast puts that prefix on the instance's cluster and image registry names itself",
			name, clusterPrefix)
	}
	return nil
}

// instanceNameShape is validateInstanceName's rule but for the reserved
// prefix, which --check tells apart: the first is a name to write another
// way, the second one to change.
func instanceNameShape(name string) error {
	if name == "" {
		return errors.New("instance name is required")
	}
	if len(name) > maxInstanceName {
		return fmt.Errorf("instance name %q is too long (max %d characters)", name, maxInstanceName)
	}
	if name[0] < 'a' || name[0] > 'z' {
		return fmt.Errorf("instance name %q must start with a lowercase letter", name)
	}
	if name[len(name)-1] == '-' {
		return fmt.Errorf("instance name %q must not end with a hyphen", name)
	}
	for i := 0; i < len(name); i++ {
		ch := name[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9', ch == '-':
		default:
			return fmt.Errorf("instance name %q has an invalid character %q (use lowercase letters, digits, hyphens)", name, string(ch))
		}
	}
	return nil
}

// reservedName reports whether name begins with clusterPrefix, which no
// instance name does (validateInstanceName; config.ReservedInstancePrefix is
// config's copy). planck names the instance's image registry clusterPrefix
// and the name, but keeps a name that already begins with it whole, and
// reads the instance back from the registry by trimming the prefix: for such
// a name release's ownership check expects a shorter name than the
// registry's label carries and refuses to delete it, stranding the registry
// and the bucket after the cluster is gone (the install walk of 2026-12-21).
func reservedName(name string) bool {
	return strings.HasPrefix(name, clusterPrefix)
}

type installResult struct {
	installDocument
	Name      string          `json:"name"`
	Provider  string          `json:"provider"`
	Region    string          `json:"region"`
	Cluster   string          `json:"cluster"`
	Endpoint  string          `json:"endpoint"`
	Registry  string          `json:"registry,omitempty"`
	Status    string          `json:"status"`
	CostLimit costLimitResult `json:"cost_limit"`
	// CloudLogging is the provider's logging configuration as it read the
	// cluster back: "system" (configured to collect its mandatory system logs
	// and Events only — the provider's word, honoured in M2's walk; ADR 0019) or
	// "unverified".
	CloudLogging string `json:"cloud_logging"`
	// IdentityRoute is the writer's route, and Roles each role's (ADR 0024
	// M3b.14, C24): routes alone, never an ID.
	IdentityRoute string         `json:"identity_route"`
	Roles         identityRoutes `json:"roles"`
	ConfigPath    string         `json:"config_path"`
	// Parts are a whole FarCast's six, in wholeParts' order, Missing those the
	// record does not show up, and Address the load balancer's.
	Parts   []installPart `json:"parts"`
	Address string        `json:"address,omitempty"`
	Missing []string      `json:"missing"`
	// Pricing is the region and the day FarCast's prices are for, said only
	// where the instance is in another region (pricedElsewhere), as the
	// human form's caveat is.
	Pricing *pricingBasis `json:"pricing,omitempty"`
}

// installPart is one part of a whole FarCast in install's result.
type installPart struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// The states of a part. A part is up once its record says so. TechnoCore can
// be recorded while its Pod still starts. A keyholder is up once it is open,
// and sealed where it answers and none of its replicas is open. It is
// starting while it was not seen to answer, or only a part of it is open.
const (
	partUp       = "up"
	partStarting = "starting"
	partSealed   = "sealed"
	partNotMade  = "missing"
)

// installSchema is the schema of install's JSON documents: the check, the
// setup, the verification, the result and the abandon's. It is 2 because
// they carried no schema until 2026-12-23, which a reader takes for 1.
const installSchema = 2

// The kinds of install's documents, by which a reader tells them apart.
const (
	installCheckKind    = "install_check"
	installSetupKind    = "install_setup"
	installVerifiedKind = "install_verified"
	installResultKind   = "install_result"
	installAbandonKind  = "install_abandon"
)

// installDocument is what each of install's documents begins with: its
// schema, its kind, and the farcast that wrote it.
type installDocument struct {
	Schema  int        `json:"schema"`
	Kind    string     `json:"kind"`
	FarCast buildStamp `json:"farcast"`
}

// installStamp is the farcast install's documents name. It is a variable so
// a vector does not change with the build that checks it, as planStamp is.
var installStamp = currentStamp

// installDocumentOf is kind's beginning.
func installDocumentOf(kind string) installDocument {
	return installDocument{Schema: installSchema, Kind: kind, FarCast: installStamp()}
}

// cloudLoggingResult reports an instance's recorded CloudLogging, naming the
// empty value for what it is rather than leaving it blank.
func cloudLoggingResult(v string) string {
	if v == config.CloudLoggingSystem {
		return v
	}
	return "unverified"
}

type costLimitResult struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
	Period   string  `json:"period"`
}

func (r installResult) Human(w io.Writer) error {
	fprintf(w, "✓ instance %q installed\n", r.Name)
	fprintf(w, "  provider:    %s\n", r.Provider)
	fprintf(w, "  region:      %s\n", r.Region)
	fprintf(w, "  cluster:     %s\n", r.Cluster)
	fprintf(w, "  endpoint:    %s\n", r.Endpoint)
	if r.Registry != "" {
		// Stated plainly, with no confirmation gate: image storage at this
		// scale is effectively free (ADR 0007 decision 8), and the operator
		// should still see every cloud resource their instance owns.
		fprintf(w, "  registry:    %s (instance images, %s/mo)\n", r.Registry, registryMonthlyCost)
	}
	fprintf(w, "  cost limit:  %s %.2f / %s\n", r.CostLimit.Currency, r.CostLimit.Amount, r.CostLimit.Period)
	fprintf(w, "  identity:    writer %s, reader %s\n", r.Roles.Writer, r.Roles.Reader)
	if config.Route(r.IdentityRoute) == config.RouteGoogleMadeKey {
		fprintln(w, msgResultKeyFile)
	}
	if r.CloudLogging == config.CloudLoggingSystem {
		// Said at install because it is a property of the cluster, fixed at
		// creation (ADR 0019).
		// "Configured": the read-back is the provider's word about this
		// cluster's configuration. That Autopilot honours it is from M2's walk,
		// which counted no container entry at the provider (ADR 0019).
		fprintln(w, "  app logs:    kept on the cluster's nodes, configured not to be sent to the provider's logging")
		fprintln(w, "               (the provider's read-back; a walk on 2026-11-24 found it honoured, ADR 0019)")
		fprintln(w, "               (the provider still keeps its system logs, events, audit log and metrics)")
	} else {
		fprintln(w, "  app logs:    NOT verified as kept from the provider's logging")
	}
	fprintf(w, "  state:       %s\n", r.Status)
	fprintf(w, "  config:      %s\n", r.ConfigPath)
	r.humanParts(w)
	// Said where the region is CHOSEN and the limit is set, which is the one
	// moment an operator can still act on it.
	writeRegionCaveat(w, r.Region)
	return nil
}

// humanParts prints r's parts, the address, and the one step that comes next:
// the parts that are missing, the storage where it is not open, or an
// application.
func (r installResult) humanParts(w io.Writer) {
	said := map[string]string{floorCluster: "the cluster", floorCarrier: "the load balancer", floorFatLine: "FatLine and Shrike", partReader: "the reader",
		floorTechnoCore: "TechnoCore", floorKeyholder: "DataSphere's keyholder"}
	label, keyholder := "parts:", ""
	for _, p := range r.Parts {
		fprintf(w, "  %-12s %s: %s\n", label, said[p.Name], p.State)
		label = ""
		if p.Name == floorKeyholder {
			keyholder = p.State
		}
	}
	if r.Address != "" {
		fprintf(w, "  address:     %s\n", r.Address)
	}
	n := r.Name
	switch {
	case len(r.Parts) == 0:
	case len(r.Missing) > 0 && config.Route(r.IdentityRoute) == config.RouteCertificate:
		fprintf(w, msgResultRest+"\n", n)
	case len(r.Missing) > 0:
		fprintf(w, msgResultRestKey+"\n", n, n, n, n)
	case keyholder == partSealed:
		fprintf(w, msgResultUnseal+"\n", n)
	case keyholder == partStarting:
		fprintf(w, msgResultLater+"\n", n, n)
	default:
		fprintf(w, msgResultRun+"\n", n)
	}
}
