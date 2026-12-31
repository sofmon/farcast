package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/keeper"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/planck"
	_ "github.com/sofmon/farcast/planck/providers" // register cloud adapters (gke)
)

type releaseCommand struct {
	assumeYes  bool
	deleteData bool
	// consent is --plan and --confirm <digest> (releaseplan.go).
	consent consentFlags

	// openProvider opens planck as the instance's writer, after the
	// retyped name or --yes (ADR 0024 M3b.10): openProviderDefault when
	// unset (ensureDefaults).
	openProvider providerOpener

	now func() time.Time // the clock the provider-log dates run from; nil = time.Now
}

// msgReleaseNothingDeleted wraps the refusals of the writer's sources, its
// storage token-source resolution, its open and its count of the bucket at the
// gate, and its provider open, after the question (ADR 0024 M3b.10, M3b.11).
// It says what was kept, the cluster that may still be billing and the
// instance's record, and keeps the refusal's words and its kind (%w).
// DeleteCluster's own refusals keep their texts, and a refusal met when a
// token is minted comes inside the gate's "inspect the storage" words, or
// inside DeleteCluster's after the status write (departure 11; O2). On a record an earlier release already marked
// deleting, msgReleaseNothingDeletedAgain wraps the same refusals instead
// (releaseNothingDeleted).
const msgReleaseNothingDeleted = "release of %q stopped before anything was deleted (%w); " +
	"cluster %q was not deleted and may still be running and billing; the instance is kept"

// msgReleaseNothingDeletedAgain is msgReleaseNothingDeleted on a record an
// earlier release already marked deleting (ADR 0024 M3b.10, fix round 1):
// that release began, and may have deleted the cluster before it stopped,
// so this one says only that it deleted nothing itself.
const msgReleaseNothingDeletedAgain = "release of %q stopped before this run deleted anything (%w); " +
	"an earlier release of it began, so cluster %q may already be deleted or may still be running and billing; the instance is kept"

// releaseNothingDeleted wraps err, a refusal release met before its first
// delete, in what was kept: msgReleaseNothingDeletedAgain when the record
// it loaded was already marked deleting by an earlier release, and
// msgReleaseNothingDeleted otherwise.
func releaseNothingDeleted(name string, meta *config.InstanceMetadata, err error) error {
	if meta.Status == config.InstanceDeleting {
		return fmt.Errorf(msgReleaseNothingDeletedAgain, name, err, meta.Cluster)
	}
	return fmt.Errorf(msgReleaseNothingDeleted, name, err, meta.Cluster)
}

func (*releaseCommand) Name() string     { return "release" }
func (*releaseCommand) Synopsis() string { return "Destroy an instance and clean up local state" }

func (*releaseCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast release <instance> [--delete-data] [--plan | --confirm <digest>]

Destroy a FarCast instance: tear down its cloud cluster through Planck and
remove its local state. Destructive and irreversible.

An install that stopped before it was done is given up here too, once it has
a record. Where it stopped while it handed off to that record, it never asked
for a cluster: release then deletes nothing in the cloud and opens no writer.
It finishes the hand-off on this machine, erases this machine's keys for the
instance, prints the teardown block and removes the record.

Provider, project and region come from the recorded instance — release
takes no cloud flags, only the instance name. It destroys as the instance's
writer, opened only after the retyped name or --yes: on an instance installed
with a Google-made key the installer's key in credentials.yaml, whose presence
is told by a stat before the question and which is read only after it; and on
the certificate route this machine's writer certificate, exchanged only after
the retyped name or --yes.

However release is answered, the writer counts a recorded bucket's objects
after the answer and before anything is deleted. Before the question the
instance's reader counts them, where 'farcast reader grant' has verified it and
granted it the bucket; where no reader may, or the reader's count fails, the
question says that the bucket was not counted. Where the question named no
stored data and the writer then finds some, or finds a bucket that was not
there, release stops with nothing deleted, with --delete-data too.

Flags:
  -y, --yes           Skip the confirmation prompt (without it or --confirm a
                      run with no terminal is refused)
      --delete-data   Also destroy the instance's stored data
      --plan          Print what this would destroy and erase, and change nothing
                      in the cloud
      --confirm <digest>
                      Do exactly what the plan with that digest says

release refuses while the instance's storage bucket still holds objects.
Stored data is the one thing in FarCast that derives from nothing — a cluster
is re-provisionable and every registry image rebuilds from Git — and soft
delete is disabled on the bucket by design, so its deletion is immediate and
final. Copy it out with 'farcast storage cp' first, or pass --delete-data.

--delete-data is a scope flag, not a consent flag: --yes never implies it, so
the confirmation you click through daily cannot destroy the irreplaceable
thing. A bucket with no objects needs neither.

Where the record names the workload identity pool or the service accounts
its setup made, release prints a teardown block, with its SHA-256, for a
project Owner to paste into Cloud Shell, once its cloud resources are
deleted. The block removes the pool, its providers, the three accounts and
their roles in the project, the node account last; the question says they
stay in Google until then. A failure before the cloud resources are deleted
keeps the record, and running release again prints the same block. A failure
on this machine afterwards keeps the record too: running release again calls
no cloud API, finishes, and prints it. This machine's keys for the instance
are erased after the cloud deletes. Once the record is removed, the printed
block, or the JSON result's teardown, is the only copy. release reads none
of the block's results: "Teardown not complete" asks for the same block
again, and a stop at the project number or the IAM API changes nothing.

--plan reads the bucket as the instance's reader, which 'farcast reader grant'
must have granted it: it says whether the bucket holds data and never how much,
opens no writer, and asks nothing. Where no reader may read the bucket, or its
count fails, the plan says that the bucket was not counted, and is not blocked by
it. It is blocked where the bucket holds data and --delete-data is not given,
and where this machine's writer keys are missing or have expired. It names the
teardown block by its SHA-256 alone: pasted before the deletes, the block would
remove the account that makes them. --confirm <digest> plans again and refuses
unless the digest is still the one given; it asks for no name. It counts the
bucket as the writer before anything is deleted, and stops if the instance's
record changed since the comparison.

Without --delete-data, release counts the bucket once more just before it
deletes it, and stops there if an object appeared: the cluster and the images
are gone by then, and the data and the record are kept. With --delete-data it
does so too where the question, or the plan, said that nothing was stored.

release waits until the cloud reports the cluster gone, up to 15 minutes.
Interrupting it, or the wait running out, once the cloud has accepted the
delete stops the waiting and not the delete: the cloud carries on, the
instance record is kept, and running release again waits for that same
delete. Stopped before the cloud confirmed a delete, it says so — the cluster
may still be running — and the record is kept just the same.

A keeper on this machine for the released instance — proven by its CA, not by
its name — has its bundle and leaf key wiped. Its ledger is kept: it is the
record of what that device did with key material. Keepers on other devices are
named; release cannot reach them, and 'farcast keeper uninstall' on each does
the same there.

release cannot remove what the cloud provider has already logged or measured
about the instance (ADR 0019). Its audit log keeps a record of writes to the
cluster's Kubernetes API — object names, times, callers, every Pod's spec from
its create, and each Service-backed Pod's address and readiness from the
Endpoints — for 400 days from each write. (A Pod's status updates go to Data
Access, off unless the project or a parent turned it on.) Its logging keeps the
cluster's system logs and events for the project's retention, 30 days by
default. Its monitoring keeps metrics about the instance's Pods — names,
states such as readiness, and resource use — for 24 months from each sample.
release names the dates and deletes nothing there: those records belong to
the project, not to the instance. An instance installed before ADR 0019 also
sent its applications' output to that logging.

With --output json the command prints one JSON result, or under --plan the plan,
and never prompts.`)
}

func (c *releaseCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.assumeYes, "yes", false, "skip the confirmation prompt")
	fs.BoolVar(&c.assumeYes, "y", false, "skip the confirmation prompt")
	fs.BoolVar(&c.deleteData, "delete-data", false, "also destroy the instance's stored data")
	c.consent.register(fs)
}

func (c *releaseCommand) ensureDefaults() {
	if c.openProvider == nil {
		c.openProvider = openProviderDefault
	}
}

// Run's order (ADR 0024 M3b.10, M3b.11, M3b.13), each step before anything
// the next one does: the record, its identity and its name; an install's
// hand-off that did not finish (handOffUnfinished); the writer's route,
// from the record alone; the writer's key, by a stat; the teardown block,
// rendered from the record (releaseTeardownOf), which reads no key and
// sends nothing; the gate before the question (gateOnStoredData), which,
// but under --yes, reads a recorded bucket's object count as the
// instance's reader where it may read the bucket (N11); but under --yes,
// the keeper's plan and the reader's line; the retyped name, or --yes,
// whose question names what stays in Google until the block is pasted;
// then, however it was answered, the gate as the writer (gateAsWriter), held
// to what the question or the plan said of the bucket (stillToldOf), and
// under --yes the keeper's plan and the reader's line after it; and only
// then the writer's source and planck opened as the writer, the status
// write, the cluster's, the registry's and the bucket's deletes, the last
// as the writer too, and the keeper's wipe. Then, on this machine
// (finishLocal): the record's cloud_deleted
// mark saved, this machine's keys erased, the instance's other files
// removed, the result written, its teardown block included, and only then
// the record removed, so the block is never printed before every cloud
// delete has returned and the record is never removed before the block is
// written.
//
// A record an earlier release marked deleting and cloud_deleted is one
// whose cloud resources are gone and whose finish on this machine stopped
// (branch F): release then asks its own question, or takes --yes, and
// finishes, with no writer, no token, no provider, no storage and no
// cloud call.
//
// So does the release of an install whose hand-off stopped (endHandOff). It
// never asked for anything in the cloud, so there is nothing there to delete,
// and a cluster of the instance's name would be another's.
//
// --plan and --confirm (the install wizard's design, §5.11) leave this
// order after the hand-off's check: planned makes the plan, and --confirm
// goes on with it in destroy, as an answered question does.
func (c *releaseCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) == 0 {
		return usagef("release requires an instance name")
	}
	if len(args) > 1 {
		return usagef("release takes one instance name; got %d arguments", len(args))
	}
	mode, digest, err := c.consent.mode(c.assumeYes)
	if err != nil {
		return err
	}
	name := args[0]
	c.ensureDefaults()

	exists, err := env.ConfigDir.InstanceExists(name)
	if err != nil {
		return fmt.Errorf("check instance %q: %w", name, err)
	}
	if !exists {
		return noSuchInstance(env.ConfigDir, name)
	}
	// --yes and --confirm are the answer already, so the run is at work on the
	// instance before it reads the record, and no other farcast is (holdRun).
	if mode == consentYes || mode == consentConfirm {
		done, err := env.holdRun(name)
		if err != nil {
			return err
		}
		defer done()
	}
	meta, err := env.ConfigDir.LoadInstanceMetadata(name)
	if err != nil {
		if clause := pendingClause(env.ConfigDir, name); clause != "" && errors.Is(err, config.ErrNoInstanceRecord) {
			return fmt.Errorf("load instance %q: %w; %s", name, err, clause)
		}
		return releaseRecordRefused(name, mode, err)
	}
	if err := checkRecordIdentity(name, meta); err != nil {
		return err
	}
	// The role sources open the files of the instance the record names
	// (meta.Name), and release builds its paths from the name given, so the
	// two must be the same (ADR 0024 M3b.10).
	if err := recordNamed(meta, name); err != nil {
		return err
	}
	// An install whose hand-off stopped after its record was written is
	// finished by this run, on this machine alone, once it is agreed to
	// (endHandOff). Where it cannot be, it is refused here, before anything is
	// opened, read or sent (ADR 0024 M3b.13, G4).
	//
	// An earlier release may have deleted the cloud resources and stopped on
	// this machine (ADR 0024 M3b.13, G2). This run then finishes, and, as for
	// a hand-off that stopped, opens nothing of the writer (local), so neither
	// its key nor the bucket is looked at.
	step, err := releaseStepOf(env.ConfigDir, name, meta)
	if err != nil {
		return err
	}
	if planAnswer(mode) {
		return c.planned(ctx, env, mode, digest, name, meta, step)
	}
	// release's Google calls are the writer's (ADR 0024 M3b.10): on the
	// Google-made-key route the installer's key, and on the certificate
	// route the federated writer, each after the retyped name or --yes. A
	// writer on any other route is refused now, in Google's words, from the
	// record alone (googleWriterRefused).
	if err := googleWriterRefused(name, meta); err != nil {
		return err
	}
	// The writer's key, told by a stat alone (writerKeyHere), in a terminal,
	// under --yes and with neither alike: on the Google-made-key route
	// credentials.yaml is stat'ed, not read; on the certificate route the
	// writer role's state is asked, and no key is opened. Not
	// writerReadyHere, whose first step needs a cluster endpoint: release
	// calls no Kubernetes API, and releases a record that names none.
	if !step.local() {
		if err := writerKeyHere(env.ConfigDir, name, meta); err != nil {
			return err
		}
	}
	// The teardown block, rendered from the record before the question
	// (ADR 0024 M3b.13): nothing but the gate line is shown of it before
	// every cloud delete has returned, and a record it cannot be rendered
	// from is refused here, before anything is read or deleted (G3).
	if step.teardown, err = releaseTeardownOf(name, meta); err != nil {
		return err
	}

	// The storage gate runs BEFORE the confirmation, so an operator is never
	// asked to confirm a teardown whose scope they have not been shown,
	// where its reader may count the bucket; otherwise the question says it
	// was not counted (N11). The writer counts it after the answer either way.
	if !step.local() {
		if step.stored, err = c.gateOnStoredData(ctx, env, name, meta); err != nil {
			return err
		}
	}

	// The keeper's plan and the reader's line are decided before anything is
	// deleted, and shown in the question. Under --yes, which asks nothing,
	// they are decided after the writer's gate (gateAsWriter), so a gate that
	// refuses still comes before the keeper's files are read, as it does in
	// a terminal (fix round 7, M3). A finish has no keeper to plan: the
	// earlier run wiped it. A hand-off that stopped has none yet.
	if !c.assumeYes {
		if !step.local() {
			step.plan = planKeeper(env, name, meta)
		}
		// The reader's account outlives the instance in Google, and what to
		// delete is decided before anything is.
		step.reader = releaseReaderOf(name, meta)
	}

	asked := c.askedOf(env, name, meta, step)
	interactive := isInteractive(env)
	ok, err := c.confirm(interactive, newPrompter(env.In, env.Err), env.Err, meta, step)
	if err != nil {
		return err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
		return nil
	}
	done, err := env.holdRun(name) // held already under --yes
	if err != nil {
		return err
	}
	defer done()
	if mode == consentAsk && !step.handOff { // endHandOff looks at that again
		if meta, err = c.stillAsked(env, name, asked); err != nil {
			return err
		}
		// And once more before the status write: the writer's count of a large
		// bucket takes its time.
		step.unchanged = func() error { _, err := c.stillAsked(env, name, asked); return err }
	}
	return c.destroy(ctx, env, mode, name, meta, step)
}

// msgReleaseMovedWhileAsked refuses a release whose instance changed while its
// question waited, or whose bucket did (stillToldOf). It speaks of this run
// alone: an earlier one may have deleted the cluster already.
const msgReleaseMovedWhileAsked = "what a release of instance %q deletes changed while the question waited, so this run deleted nothing"

// askedOf is what the question of a release is about, as far as the record and
// this machine's files say it: every word of it but the count of what is
// stored, and what those words leave unnamed, of the one instance that was made
// then: the project, the registry, the bucket and what the teardown block takes
// out. The count is no file's to say. The writer makes it again after the
// answer, before anything is deleted (gateAsWriter), and is held to what the
// question said of it (stillToldOf).
//
// It is not the release's plan. That names each thing that is erased on this
// machine too, and cannot be made where one of the instance's folders cannot be
// looked into. The question names none of them, and a release with --yes goes
// on past such a folder. So does one at a terminal: a cluster that is not
// deleted bills on.
func (c *releaseCommand) askedOf(env *Env, name string, meta *config.InstanceMetadata, step releaseStep) string {
	var b strings.Builder
	fprintf(&b, "%s %s %s %q %t\n", meta.CreatedAt.UTC(), meta.Project, registryTarget(meta), recordedBucket(meta),
		recordedBucket(meta) == "" && keyringHeld(env, name)) // warned of before the question
	if step.teardown != nil {
		fprintln(&b, step.teardown.SHA256)
	}
	step.stored, step.reader = releaseStorage{}, releaseReaderOf(name, meta)
	c.question(&b, meta, step)
	return b.String()
}

// stillAsked is the record that a release goes on with after its question,
// read again, since the question can have waited: a bucket that another
// command made meanwhile is in no question, and would bill on with no record
// of it. Where a release of it is no longer what was asked about, it is
// refused. A change of anything else is none of the question's.
func (c *releaseCommand) stillAsked(env *Env, name, asked string) (*config.InstanceMetadata, error) {
	moved := changedAfterPlan(consentAsk, fmt.Sprintf(msgReleaseMovedWhileAsked, name))
	now, err := loadRecord(env.ConfigDir, name)
	if err != nil {
		return nil, moved
	}
	step := releaseStep{finishing: releaseFinishing(now)}
	if step.teardown, err = releaseTeardownOf(name, now); err != nil {
		return nil, moved
	}
	if !step.local() {
		step.plan = planKeeper(env, name, now)
	}
	if c.askedOf(env, name, now, step) != asked {
		return nil, moved
	}
	return now, nil
}

// destroy is Run after its consent: the retyped name, --yes, or --confirm's
// digest (planned). What can still refuse comes first: the writer's count of
// the bucket, held to what the human was told of it, the writer's source,
// planck's open, and the status write. The deletes follow, then the finish on
// this machine. A step with no part in the cloud (local) has its finish alone,
// and opens and deletes nothing there.
func (c *releaseCommand) destroy(ctx context.Context, env *Env, mode consentMode, name string, meta *config.InstanceMetadata, step releaseStep) error {
	var err error
	told, plan, reader, teardown := step.stored, step.plan, step.reader, step.teardown
	if step.handOff {
		if err := endHandOff(env, mode, name, meta, step.unchanged); err != nil {
			return err
		}
	}
	if step.local() {
		if c.assumeYes {
			reader = releaseReaderOf(name, meta)
		}
		// The run that deleted the cloud resources wiped this machine's
		// keeper before it marked the record, so the keeper is not one that
		// still holds the bundle elsewhere.
		wiped := wipedKeeperHere(env, name, meta.Keepers)
		return finishLocal(env, name, meta, teardown, releaseResult{
			installDocument: installDocumentOf(releaseResultKind),

			Name:       name,
			Provider:   meta.Provider,
			Project:    meta.Project,
			Origin:     releaseProjectOrigin(meta),
			Cluster:    meta.Cluster,
			NeverAsked: meta.ClusterNeverAsked,
			Keeper:     wiped.wipedReport(),
			Elsewhere:  keepersElsewhere(meta.Keepers, wiped),
			CloudLogs:  cloudLogsAfterRelease(meta, c.clock()()),
			Reader:     reader,
			Teardown:   teardown,
			Status:     "released",
		})
	}

	// The writer, only now: the retyped name (ConsentAnswered) or --yes
	// (ConsentYes). planck is opened with the writer's token source for
	// cloud-platform's scopes, which serve the Container API's delete and
	// Artifact Registry's (writerSource). A refusal of either, the key's or
	// the identity store's, comes before the status write, so the record is
	// as it was, and says what was kept.
	consent := writerConsent(mode, true)
	var stored releaseStorage
	if recordedBucket(meta) != "" {
		// The writer counts the bucket before anything is deleted, however the
		// release was answered and whatever the reader found before it: a
		// question can wait for hours while the instance's applications write.
		if stored, err = c.gateAsWriter(ctx, env, name, meta, consent); err != nil {
			return err
		}
		if stored.gone && (mode != consentAsk || !told.gone) { // a question had the note before it
			noteBucketGone(env, meta)
		}
		if err := stillToldOf(mode, name, meta, told, stored); err != nil {
			return err
		}
	}
	if c.assumeYes {
		plan, reader = planKeeper(env, name, meta), releaseReaderOf(name, meta)
	}
	src, err := writerSource(env.ConfigDir, meta, consent)
	if err != nil {
		return releaseNothingDeleted(name, meta, err)
	}
	p, err := c.openProvider(meta, src)
	if err != nil {
		return releaseNothingDeleted(name, meta, err)
	}

	// Mark deleting so an interrupted release stays visible in local state.
	// A cloud_deleted mark a hand edit left on a record of another status
	// goes with it: only a run whose cloud deletes have all returned marks
	// the record (ADR 0024 M3b.13), so a failed delete never leaves a
	// record a rerun finishes without deleting. So does a mark that its
	// cluster was never asked for; and the mark that it may have been is saved,
	// so that a rerun deletes it by name, whatever is beside the record.
	//
	// Nothing is deleted on a record that could not be marked: a delete it
	// says nothing of, interrupted, would leave a cluster that reads as
	// running, and the finish could not save its own mark either.
	if step.unchanged != nil {
		if err := step.unchanged(); err != nil {
			return err
		}
	}
	before := *meta
	meta.Status = config.InstanceDeleting
	meta.CloudDeleted, meta.ClusterNeverAsked, meta.ClusterAsked = false, false, true
	meta.UpdatedAt = time.Now().UTC()
	if err := env.ConfigDir.SaveInstanceMetadata(name, meta); err != nil {
		if mode == consentConfirm && errors.Is(err, config.ErrMetadataConflict) {
			return changedAfterPlan(mode, fmt.Sprintf(msgReleaseRecordChanged, name))
		}
		return releaseNothingDeleted(name, &before, errors.New(statusNotSaved(err)))
	}
	// The save is merged onto what another command wrote since the record was
	// read, so a first upload's bucket can be in it that nobody has counted.
	if bucketSince(&before, meta) {
		if stored, err = c.gateBucketSince(ctx, env, mode, name, &before, meta, consent); err != nil {
			return err
		}
	}

	// Destroy the cloud resource BEFORE local state, so a failure never strands
	// a billable cluster with no record to find it again. DeleteCluster is
	// idempotent, so a re-run after a partial failure converges.
	//
	// Said in every human session, -y included: the 2026-11-10 walk sat six
	// minutes in front of a release that printed nothing at all.
	human := env.Printer.Mode == output.ModeHuman
	if human || env.Verbose {
		fprintf(env.Err, "Destroying %s — this can take several minutes…\n", meta.Cluster)
	}
	// DeleteCluster returns once the cluster is gone, and a re-run while the
	// cloud is still deleting waits on that delete rather than asking again.
	ref := planck.ClusterRef{Name: meta.Cluster, Location: meta.Region}
	dctx, cancel := context.WithTimeout(ctx, clusterDeleteTimeout)
	defer cancel()
	stopNotice := func() {}
	if human {
		stopNotice = waitNotice(dctx, env.Err, meta.Cluster, time.Now(), releaseProgressEvery, clusterDeleteTimeout)
	}
	deleted := env.Events.beating(phaseClusterDelete, "", clusterDeleteTimeout)
	err = p.DeleteCluster(dctx, ref)
	// Stopped before anything else writes to env.Err: the notice runs on its
	// own goroutine, and stopNotice returns only once that goroutine has.
	stopNotice()
	if err = deleted(err); err != nil {
		switch {
		case errors.Is(err, planck.ErrDeleteInProgress):
			return fmt.Errorf("cluster %q is still being deleted: %w; the cloud continues the delete without this command, "+
				"and the instance is kept — re-run 'farcast release %s' to wait for it to finish", meta.Cluster, err, name)
		case dctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
			// Stopped before the cloud confirmed a delete: it may never have
			// been sent, and the cluster may be running — and billing — as
			// before. Saying "the cloud continues" here would be a guess.
			return fmt.Errorf("release stopped before the cloud confirmed deleting cluster %q (%w); it may still be running and billing. "+
				"The instance is kept — re-run 'farcast release %s'", meta.Cluster, err, name)
		}
		return fmt.Errorf("destroying cluster %q failed: %w; the instance is kept — re-run 'farcast release %s'",
			meta.Cluster, err, name)
	}

	// The instance's image registry goes with it (ADR 0007). Nothing sovereign
	// is lost — every image in it is derivable from Git — while keeping it would
	// leave billable storage nobody is watching, which the cost pillar does not
	// tolerate. The cluster goes first because it is the expensive resource;
	// this delete follows the same discipline, before local state is removed, so
	// a failure leaves a record to re-run against. Both deletes are idempotent,
	// so a re-run converges.
	unregistered := env.Events.step(phaseRegistryDelete, "")
	registry, err := deleteRegistry(ctx, p, meta)
	if err = unregistered(err); err != nil {
		return fmt.Errorf("cluster destroyed but destroying the image registry %q failed: %w; the instance is kept — re-run 'farcast release %s'",
			registryRefFor(meta).Name, err, name)
	}

	// The bucket goes last of the cloud resources: it is the only one whose
	// contents cannot be rebuilt, so a failure anywhere earlier leaves the data
	// intact and the record in place for a re-run.
	emptied := func(err error) error { return err }
	if recordedBucket(meta) != "" {
		emptied = env.Events.beating(phaseBucketDelete, "", 0)
	}
	bucket, err := deleteBucket(ctx, env, name, meta, consent, stored, !c.deleteData || told.nothing)
	if err = emptied(err); err != nil {
		if _, kept := errors.AsType[*bucketKeptError](err); kept {
			return err
		}
		again := name
		if c.deleteData {
			again += " --delete-data"
		}
		return fmt.Errorf("cluster and registry destroyed but destroying the storage bucket failed: %w; the instance is kept — re-run 'farcast release %s'", err, again)
	}
	// Nor is anything erased here while the record names a bucket that this run
	// neither counted nor deleted: this machine's keys are the only ones to
	// what it holds. An upload that read the record before it was marked can
	// have put it there while the cluster was deleted. The mark's own save
	// below would take it into the record without a word. A record that cannot
	// be read again is refused by that save.
	if now, err := env.ConfigDir.LoadInstanceMetadata(name); err == nil && bucketSince(meta, now) && recordedBucket(now) != bucket {
		return fmt.Errorf(msgReleaseBucketAppeared, name, recordedBucket(now), name)
	}

	// After every cloud resource, before local state: a failure here leaves
	// the record a re-run proves the keeper against. Nothing billable rides
	// on it, so a failure is a warning.
	keeperDone := plan.execute(env)
	elsewhere := keepersElsewhere(meta.Keepers, plan)

	// Every cloud delete has returned: the record says so before anything
	// on this machine is erased (ADR 0024 M3b.13, G2), so a failure from here
	// on leaves a record a rerun finishes from, with no cloud call. A mark
	// that cannot be saved leaves everything else as it is.
	meta.CloudDeleted = true
	if err := env.ConfigDir.SaveInstanceMetadata(name, meta); err != nil {
		return releaseLocalFailure(name, meta, teardown, msgReleaseNotRecorded, msgReleaseNotRecordedNoBlock, err)
	}

	return finishLocal(env, name, meta, teardown, releaseResult{
		installDocument: installDocumentOf(releaseResultKind),

		Name:        name,
		Provider:    meta.Provider,
		Project:     meta.Project,
		Origin:      releaseProjectOrigin(meta),
		Cluster:     meta.Cluster,
		Registry:    registry,
		Bucket:      bucket,
		DeletedData: stored.Objects,
		Keeper:      keeperDone,
		Elsewhere:   elsewhere,
		CloudLogs:   cloudLogsAfterRelease(meta, c.clock()()),
		Reader:      reader,
		Teardown:    teardown,
		Status:      "released",
	})
}

// msgReleaseBucketAppeared is a release that stops once its cloud deletes are
// done, before it erases anything on this machine, because the record names a
// bucket by now that it knows nothing of: the instance, the bucket and the
// instance again.
const msgReleaseBucketAppeared = "release of %q deleted its cluster and its image registry, and stopped before it erased anything on this machine: " +
	"another farcast recorded the storage bucket %s for it meanwhile, and this run has not looked into it. " +
	"The bucket, this machine's keys and the instance's record are kept: run 'farcast release %s' again, which counts it first"

// bucketSince reports whether now names a bucket that was does not speak for:
// another one, or the same one made since, which was only a name then.
func bucketSince(was, now *config.InstanceMetadata) bool {
	return recordedBucket(now) != "" &&
		(recordedBucket(now) != recordedBucket(was) || storage.BucketCreated(now) && !storage.BucketCreated(was))
}

// gateBucketSince is the gate of a bucket that another command recorded, or
// made, after the writer's count and before the record was marked: marked is
// the record as it now is, which names it, and before the one without the mark.
// After a question, and under --confirm, it is refused as any bucket is that
// nobody was told of. Under --yes, where nobody is told of any, the writer
// counts it as it would have before (gateAsWriter). Nothing is deleted yet, so
// a refusal takes the mark back: with it, the instance could take no new data
// and no deploy until it is released.
func (c *releaseCommand) gateBucketSince(ctx context.Context, env *Env, mode consentMode, name string, before, marked *config.InstanceMetadata, consent roleConsent) (stored releaseStorage, err error) {
	unmarked := *marked
	unmarked.Status, unmarked.CloudDeleted = before.Status, before.CloudDeleted
	unmarked.ClusterNeverAsked, unmarked.ClusterAsked = before.ClusterNeverAsked, before.ClusterAsked
	switch mode {
	case consentAsk:
		err = changedAfterPlan(mode, fmt.Sprintf(msgReleaseMovedWhileAsked, name))
	case consentConfirm:
		err = changedAfterPlan(mode, fmt.Sprintf(msgReleaseRecordChanged, name))
	default:
		if stored, err = c.gateAsWriter(ctx, env, name, &unmarked, consent); stored.gone {
			noteBucketGone(env, &unmarked)
		}
	}
	if err != nil {
		_ = env.ConfigDir.SaveInstanceMetadata(name, &unmarked) // a mark that stays is one that a release goes on from
	}
	return stored, err
}

// clock is the clock the provider-log dates run from: c.now, or time.Now.
func (c *releaseCommand) clock() func() time.Time {
	if c.now != nil {
		return c.now
	}
	return time.Now
}

// finishLocal is release's finish on this machine (ADR 0024 M3b.13, G2),
// once every cloud delete has returned and the record says so, in this run
// or an earlier one: this machine's keys for the instance are erased
// (eraseInstanceKeys), then every other file of the instance's directory is
// removed but its record (config's RemoveInstanceState), then res is
// written, its teardown block included, and only then is the record
// removed. A failure before the write is an error, in fixed words that name
// no path (localWords), with the record kept and nothing written: a rerun
// calls no cloud API, finishes, and writes the same block. A failure to
// remove the record after the write is a warning on stderr, and release
// succeeds: its result is out.
func finishLocal(env *Env, name string, meta *config.InstanceMetadata, teardown *releaseTeardown, res releaseResult) error {
	erased := env.Events.step(phaseLocalErase, "")
	if err := eraseInstanceKeys(env.ConfigDir, name, meta); err != nil {
		return releaseLocalFailure(name, meta, teardown, msgReleaseKeysNotErased, msgReleaseKeysNotErased, err)
	}
	if err := env.ConfigDir.RemoveInstanceState(name); err != nil {
		return releaseLocalFailure(name, meta, teardown, msgReleaseStateNotRemoved, msgReleaseStateNotRemovedNoBlock, err)
	}
	if err := env.Printer.Print(res); err != nil {
		text := msgReleaseNotPrinted
		if teardown == nil {
			text = msgReleaseNotPrintedNoBlock
		}
		return fmt.Errorf(cloudWords(text, meta), name, name)
	}
	if err := env.ConfigDir.RemoveInstance(name); err != nil {
		text := msgReleaseRecordLeft
		if teardown == nil {
			text = msgReleaseRecordLeftNoBlock
		}
		if env.Events != nil {
			env.Events.warn(warnFilesLeft, warningOf{left: leftRecord})
		} else {
			fprintf(env.Err, cloudWords(text, meta)+"\n", name, name, localWords(err))
		}
	}
	return erased(nil)
}

// releaseTeardown is the teardown block of an instance whose record names
// what its setup made in Google (ADR 0024 M3b.13): setupblock.Release of the
// record's identity, its text, which an Owner pastes into Cloud Shell whole,
// and the full lowercase hex of its SHA-256. pool is whether the record
// names a workload identity pool, which picks the question's gate line.
// ownProject is whether the setup made the instance's project (install
// --new-project), which no block removes and the human result then names.
type releaseTeardown struct {
	Block            string `json:"block"`
	SHA256           string `json:"sha256"`
	pool, ownProject bool
}

// The teardown's texts (ADR 0024 M3b.13). None names an ID, an email or the
// project: the block alone does, and it goes to stdout alone, in the result.
//
// msgTeardownGatePool and msgTeardownGateNoPool are the question's gate
// line, by whether the record names a pool, said before the retype and
// never under --yes. msgTeardownResult is the human result's line above the
// block, naming its SHA-256, and msgTeardownProjectKept the line above that
// where the setup made the project. msgTeardownRefused is a record the block
// cannot be rendered from (G3), before the question, kind
// credential_missing: the instance, what is wrong in the record's own terms
// (one of the msgTeardown words below), the cluster and the instance again.
const (
	msgTeardownGatePool = "instance %q's workload identity pool, its providers and its three service accounts stay in Google, " +
		"every provider of the pool trusted and every account, the writer's among them, holding its roles in the project, " +
		"until a paste of the teardown block release prints" + teardownAfterCloud + " ends \"Teardown complete.\""
	msgTeardownGateNoPool = "instance %q's three service accounts stay in Google, each holding its roles in the project and any key made for it, " +
		"the writer's among them, until a paste of the teardown block release prints" + teardownAfterCloud + " ends \"Teardown complete.\""
	// teardownAfterCloud is left out of either where nothing is deleted in
	// the cloud, so that the line does not say that something is.
	teardownAfterCloud = " once the cloud resources are deleted"
	// msgTeardownGateProject is added to either where the setup made the
	// project, as the abandon's question adds msgAbandonQuestionProject.
	msgTeardownGateProject = ". The project its setup made stays even then: no block removes it"
	msgTeardownResult      = "  teardown:    paste the block below into Cloud Shell as a project Owner (sha256 %s), and keep it until a paste of it " +
		"ends \"Teardown complete.\": the instance's record is removed, so farcast cannot print it again"
	msgTeardownProjectKept = "  project:     this instance's setup made its project, and the block below does not remove it: it stays, with what the provider logged of this instance " +
		"and linked to billing unless you unlinked it, until you shut it down in the console, after you paste the block (IAM and admin, Settings, Shut down), " +
		"which deletes it and everything in it after about 30 days"
	msgTeardownRefused = "instance %q's record does not hold its teardown in a shape release can print (%s); release deleted nothing, " +
		"and cluster %q was not deleted and may still be running and billing: restore that field as farcast wrote it, then re-run 'farcast release %s'"
	// msgTeardownRefusedFinishing is msgTeardownRefused on a record an
	// earlier release marked cloud_deleted: the instance, what is wrong, and
	// the instance again. Its cluster is gone, so none is billing.
	msgTeardownRefusedFinishing = "instance %q's record does not hold its teardown in a shape release can print (%s); an earlier release deleted its " +
		"cloud resources, and this one erased nothing: restore that field as farcast wrote it, then re-run 'farcast release %s'"

	msgTeardownProject    = "project is not 6 to 30 of a-z, 0-9 and -, starting with a letter and not ending with -"
	msgTeardownAccounts   = "identity.reader_account, identity.writer_account or identity.node_account is empty while another of them or identity.pool is named"
	msgTeardownPool       = "identity.pool is empty while identity.roles[].provider or identity.known[].provider is named"
	msgTeardownUnrendered = "the record's identity is not one a teardown block is rendered from"
)

// gateLine is the question's line of what stays in Google until the block
// is pasted, for instance name. neverAsked is an instance whose install never
// asked for a cluster.
func (t *releaseTeardown) gateLine(name string, neverAsked bool) string {
	line := msgTeardownGateNoPool
	if t.pool {
		line = msgTeardownGatePool
	}
	if t.ownProject {
		line += msgTeardownGateProject
	}
	if neverAsked {
		line = strings.Replace(line, teardownAfterCloud, "", 1)
	}
	return fmt.Sprintf(line, name)
}

// statusNotSaved is why the record could not be saved at deleting, in fixed
// words: config's own name a path, and a parser's could quote the record.
func statusNotSaved(err error) string {
	if errors.Is(err, config.ErrMetadataConflict) {
		return "its record changed on this machine while release ran"
	}
	if _, ok := config.ParseFault(err); ok {
		return "its record on this machine no longer parses"
	}
	return "its record could not be marked as being released: " + localWords(err)
}

// releaseTeardownOf is meta's teardown block (ADR 0024 M3b.13), or nil when
// the record names nothing a setup made in Google: no pool, none of the
// three accounts and no provider, which is install's record and reader
// init's (C1). It is pure: it opens no file and no key, reads no clock and
// calls nothing. A record whose identity config refuses is refused as every
// command refuses it (checkRecordIdentity); one the block cannot be
// rendered from (teardownRecordRefused, then setupblock.Release) is refused
// in msgTeardownRefused's words, which never quote setupblock's: those name
// its inputs and the sorted providers' index, not the record's fields.
func releaseTeardownOf(name string, meta *config.InstanceMetadata) (*releaseTeardown, error) {
	id, err := config.CheckedIdentity(meta)
	if err != nil {
		return nil, identityRecordRefused(name, err)
	}
	providers := teardownProviders(id)
	if id.Pool == "" && id.ReaderAccount == "" && id.WriterAccount == "" && id.NodeAccount == "" && len(providers) == 0 {
		return nil, nil
	}
	if words := teardownRecordRefused(meta, id, providers); words != "" {
		return nil, teardownRefused(name, meta, words)
	}
	inst := setupblock.Instance{Project: meta.Project, Pool: id.Pool,
		ReaderAccount: id.ReaderAccount, WriterAccount: id.WriterAccount, NodeAccount: id.NodeAccount}
	b, err := setupblock.Release(inst, providers)
	if err != nil {
		return nil, teardownRefused(name, meta, msgTeardownUnrendered)
	}
	return &releaseTeardown{Block: b.Text, SHA256: b.SHA256, pool: inst.Pool != "", ownProject: meta.ProjectOrigin == config.ProjectFromSetup}, nil
}

// teardownRefused is the refusal of a record the block cannot be rendered
// from, words saying why: msgTeardownRefused, or msgTeardownRefusedFinishing
// where the cloud resources are gone already (releaseFinishing).
func teardownRefused(name string, meta *config.InstanceMetadata, words string) error {
	if releaseFinishing(meta) {
		return refuse(errCredentialMissing, cloudWords(msgTeardownRefusedFinishing, meta), name, words, name)
	}
	return refuse(errCredentialMissing, msgTeardownRefused, name, words, meta.Cluster, name)
}

// releaseFinishing reports whether an earlier release deleted meta's cloud
// resources and stopped before it finished on this machine (branch F of Run).
func releaseFinishing(meta *config.InstanceMetadata) bool {
	return meta.Status == config.InstanceDeleting && meta.CloudDeleted
}

// teardownProviders is every provider the record names, sorted (C2): each
// of this machine's roles' that names one, then each other device's
// ('device known'). Sorted, the block's bytes depend on the set alone, not
// on the order a merged record keeps them in. config refuses a provider
// named twice.
func teardownProviders(id *config.Identity) []string {
	var out []string
	for _, r := range id.Roles {
		if r.Provider != "" {
			out = append(out, r.Provider)
		}
	}
	for _, k := range id.Known {
		out = append(out, k.Provider)
	}
	slices.Sort(out)
	return out
}

// teardownRecordRefused is what keeps the block from being rendered from a
// record that names something it deletes, in the record's own terms and
// never a value, or "" (G3): a project out of Google's shape; some but not
// all of the three accounts, or a pool with none; and providers with no
// pool. Only a hand edit or a fixture makes such a record: config accepts
// the last two where no role is on the certificate route.
func teardownRecordRefused(meta *config.InstanceMetadata, id *config.Identity, providers []string) string {
	all := id.ReaderAccount != "" && id.WriterAccount != "" && id.NodeAccount != ""
	some := id.ReaderAccount != "" || id.WriterAccount != "" || id.NodeAccount != "" || id.Pool != ""
	switch {
	case !projectIDShape.MatchString(meta.Project):
		return msgTeardownProject
	case some && !all:
		return msgTeardownAccounts
	case id.Pool == "" && len(providers) > 0:
		return msgTeardownPool
	}
	return ""
}

// The failures on this machine after every cloud delete has returned (ADR
// 0024 M3b.13, G2), each kind internal: the cloud_deleted mark's save, the
// keys' erase, the removal of the instance's other files, and the result's
// write. Each keeps the record, says what a rerun does, and names no path:
// localWords gives the cause. Where the record has no teardown block,
// install's and reader init's, the NoBlock form says nothing of one.
// msgReleaseRecordLeft is a warning, on stderr alone, of a record that
// could not be removed after the result was written: release succeeds.
// None makes a billing claim: by then every cloud delete has returned.
const (
	msgReleaseNotRecorded = "release of %q deleted its cloud resources and could not record that on this machine (%s); the instance is kept, " +
		"its record holds the only copy of its teardown block, and this machine's keys for it are whole: re-run 'farcast release %s', " +
		"whose deletes find nothing, and it prints the block"
	msgReleaseNotRecordedNoBlock = "release of %q deleted its cloud resources and could not record that on this machine (%s); the instance is kept, " +
		"and this machine's keys for it are whole: re-run 'farcast release %s', whose deletes find nothing"
	msgReleaseKeysNotErased = "release of %q deleted its cloud resources, and this machine's keys for it were not erased (%s); the instance is kept, " +
		"and its record holds the only copy of its teardown block, so do not remove its directory by hand: correct that and re-run " +
		"'farcast release %s', which calls no cloud API, erases the keys and prints the block"
	msgReleaseStateNotRemoved = "release of %q deleted its cloud resources, and its local files were not all removed (%s); the instance is kept, " +
		"and its record holds the only copy of its teardown block, so do not remove its directory by hand: correct that and re-run " +
		"'farcast release %s', which calls no cloud API, removes them and prints the block"
	msgReleaseStateNotRemovedNoBlock = "release of %q deleted its cloud resources, and its local files were not all removed (%s); the instance is kept: " +
		"correct that and re-run 'farcast release %s', which calls no cloud API and removes them"
	msgReleaseNotPrinted = "release of %q deleted its cloud resources and could not write its result (the write to standard output failed); " +
		"the instance is kept, and its record holds the only copy of its teardown block, so do not remove its directory by hand: " +
		"re-run 'farcast release %s', which calls no cloud API and prints it"
	msgReleaseNotPrintedNoBlock = "release of %q deleted its cloud resources and could not write its result (the write to standard output failed); " +
		"the instance is kept: re-run 'farcast release %s', which calls no cloud API and prints it"
	msgReleaseRecordLeft = "warning: release of %q wrote its result, teardown included, and then could not remove instances/%s/ (%s); " +
		"its cloud resources and this machine's keys for it are gone, so that directory may be removed by hand"
	msgReleaseRecordLeftNoBlock = "warning: release of %q wrote its result, and then could not remove instances/%s/ (%s); " +
		"its cloud resources and this machine's keys for it are gone, so that directory may be removed by hand"
)

// msgReleaseFinishSummary is a finish's question's summary (branch F of
// Run), on stderr, in place of the release summary: what an earlier release
// did, and what this one does. msgReleaseFinishPrints is its %s where the
// record has a teardown block, and "" is where it has none.
const (
	msgReleaseFinishSummary = "An earlier release of %q deleted its cloud resources and stopped before it finished on this machine. " +
		"This erases this machine's keys for it, removes its record%s; it calls no cloud API."
	msgReleaseFinishPrints = " and prints its teardown block"

	// The same two questions of an install that stopped before it asked for a
	// cluster: msgReleaseHandOffSummary where its hand-off is still to be
	// finished, of the instance, the cluster and what is printed; and
	// msgReleaseNeverAskedSummary, of the instance and what is printed, where an
	// earlier release did that and stopped after it.
	msgReleaseHandOffSummary = "The install of %q stopped before it asked for a cluster, so nothing is deleted in the cloud: " +
		"a cluster named %s, if one is there, is not this instance's and stays. " +
		"This finishes the instance's record on this machine first, then erases this machine's keys for it, and removes its record%s."
	msgReleaseNeverAskedSummary = "An earlier release of %q stopped before it finished on this machine. The instance's install never asked for a cluster, " +
		"so nothing was deleted in the cloud. This erases this machine's keys for it, removes its record%s; it calls no cloud API."
)

// releaseLocalFailure is err, a failure on this machine after every cloud
// delete, as release says it: withBlock's words where the record has a
// teardown block and noBlock's where it has none, each with the instance,
// localWords of err, and the instance again. err's own text is never
// quoted.
func releaseLocalFailure(name string, meta *config.InstanceMetadata, teardown *releaseTeardown, withBlock, noBlock string, err error) error {
	text := withBlock
	if teardown == nil {
		text = noBlock
	}
	return fmt.Errorf(cloudWords(text, meta), name, localWords(err), name)
}

// cloudWords is text, one of the texts of a release whose cloud part is
// done, as it is true of meta: an instance whose cluster was never asked for
// had nothing there to delete, and no text says that it was deleted.
func cloudWords(text string, meta *config.InstanceMetadata) string {
	if !meta.ClusterNeverAsked {
		return text
	}
	return strings.NewReplacer(
		"deleted its cloud resources", "had nothing to delete in the cloud",
		"its cloud resources and this machine's keys for it are gone", "this machine's keys for it are gone",
	).Replace(text)
}

// localWords is the cause of a failure on this machine, in fixed words:
// config's, devicekey's and a write's own texts can name an absolute path
// (devicekey's store, /dev/stdout), so none is quoted.
func localWords(err error) string {
	switch {
	case errors.Is(err, config.ErrUnsafePath):
		return "a directory on its path is a symbolic link or not a directory"
	case unsafeKeyStore(err):
		return "the key store's directory is a symbolic link or not a directory"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.Is(err, config.ErrMetadataConflict):
		return "another farcast command changed the record at the same time"
	}
	return "the file system refused it"
}

// The clauses of a pending entry beside a name release was given (ADR 0024
// M3b.13, C9), in the router's words (warnings.go), each by its kind, and
// for an entry that cannot be read only that 'farcast instances' lists it.
// No clause quotes anything the entry holds.
const (
	msgPendingInstallHere = "a pending install of it is on this machine: 'farcast install --name %s --coordinates <line>' resumes it " +
		"and 'farcast install --name %s --abandon' removes it"
	msgPendingDeviceAddHere = "a pending device add of it is on this machine: 'farcast device add %s' resumes it " +
		"and 'farcast device add %s --abandon' removes it, from M3b.16"
	msgPendingEntryHere = "a pending entry of it is on this machine, which 'farcast instances' lists"
)

// The refusals of a record whose install's hand-off did not finish (ADR
// 0024 M3b.13, G4), before anything is opened, read or sent, kind install_state.
//
// msgHandOffInstall is a pending install beside a record it did not hand off
// to: the instance as a quoted name, the cluster, and the instance. No run of
// farcast leaves one, and neither 'install' nor its --abandon takes a name
// that has a record, so the way on is by hand. msgHandOffUnreadable is an
// entry that cannot be read beside a record at provisioning, which only an
// install's hand-off leaves. msgHandOffStuck is a hand-off that cannot be
// finished on this machine: the instance, why, and the instance again.
//
// Then what stops one after its consent. msgHandOffMoved is an instance that
// another farcast went on with, so that its cluster may be asked for by now:
// the instance. msgHandOffNotEnded is a failure on this machine: the instance,
// why, and the instance again.
const (
	msgHandOffInstall = "instance %[1]q's record has a pending install beside it that did not hand off to it, which no run of farcast leaves; " +
		"release deleted nothing, and cluster %[2]q, if an install created it, was not deleted and may be running and billing: " +
		"move pending/%[3]s/ out of farcast's configuration directory and keep it, and 'farcast release %[3]s' then releases the instance; " +
		"if release then misses the instance's keys, they are that entry's identity/ or credentials.yaml, which belong in instances/%[3]s/"
	msgHandOffUnreadable = "instance %q's record has a pending entry beside it, which 'farcast instances' lists, so its install's hand-off " +
		"did not finish; release deleted nothing, and cluster %q, if an install created it, was not deleted: " +
		"restore the entry's pending.yaml, and 'farcast release %s' then releases it"
	msgHandOffStuck = "instance %q's install stopped while it handed off to its record, and release cannot finish that on this machine (%w); " +
		"nothing was deleted or changed: correct that, and 'farcast release %s' then releases the instance"
	msgHandOffMoved = "release of %q stopped before this run deleted anything: another farcast went on with its install meanwhile, " +
		"so its cluster may be there and bill"
	msgHandOffNotEnded = "release of %q stopped on this machine before it was done (%w). Its install never asked for a cluster, and nothing was deleted " +
		"in the cloud; the instance is kept: correct that and re-run 'farcast release %s', which calls no cloud API"
)

// pendingHere is name's pending entry: ok when there is one, readable when
// config's LoadPending reads it, and then its kind. PendingExists, which
// refuses a name 'farcast install' would refuse and an unsafe pending/, and
// reads no file, failing is no entry; LoadPending refuses a pending.yaml
// that is not a plain file before it opens it. Nothing it holds is quoted.
func pendingHere(dir config.Dir, name string) (kind config.PendingKind, ok, readable bool) {
	exists, err := dir.PendingExists(name)
	if err != nil || !exists {
		return "", false, false
	}
	p, err := dir.LoadPending(name)
	if err != nil {
		return "", true, false
	}
	return p.Kind, true, true
}

// pendingClause is the clause release adds of name's pending entry, or ""
// when there is none.
func pendingClause(dir config.Dir, name string) string {
	kind, ok, readable := pendingHere(dir, name)
	switch {
	case !ok:
		return ""
	case readable && kind == config.PendingInstall:
		return fmt.Sprintf(msgPendingInstallHere, name, name)
	case readable && kind == config.PendingDeviceAdd:
		return fmt.Sprintf(msgPendingDeviceAddHere, name, name)
	}
	return msgPendingEntryHere
}

// noSuchInstance is release's refusal of a name with no instance directory:
// "no such instance" alone, and with a pending entry of the name on this
// machine, its clause (pendingClause). Its kind is not_found, as every other
// command's refusal of such a name is.
func noSuchInstance(dir config.Dir, name string) error {
	if clause := pendingClause(dir, name); clause != "" {
		return withKind(kindNotFound, fmt.Errorf("no such instance %q; %s", name, clause))
	}
	return withKind(kindNotFound, fmt.Errorf("no such instance %q", name))
}

// releaseRecordRefused is release's refusal of instance name's record that
// could not be loaded: not_found where there is none, and otherwise
// record_unreadable. A plan and its --confirm say it in recordError's fixed
// words, since a parser's own can quote the record's lines, which hold the
// project's number.
func releaseRecordRefused(name string, mode consentMode, err error) error {
	switch {
	case errors.Is(err, config.ErrNoInstanceRecord):
		return fmt.Errorf("load instance %q: %w", name, err)
	case planAnswer(mode):
		err = recordError(name, err)
	}
	return withKind(kindRecordUnreadable, fmt.Errorf("load instance %q: %w", name, err))
}

// handOffUnfinished reports whether the hand-off of the install that recorded
// name did not finish and a release finishes it (endHandOff): beside a record
// at provisioning, or at deleting where such a release stopped, a pending
// install that was verified and whose hand-off the record is, or an entry
// whose pending.yaml is gone, which is the hand-off's last step stopped inside
// RemovePending. It changes nothing.
//
// Such an install never asked for a cluster, for a registry or for a bucket.
// The entry is removed as the hand-off's last step, and every way of install
// ends its hand-off before it opens the writer, and then has the disk take the
// record's cluster_asked before it asks for anything (recordAsked). So an entry
// that is still there, beside a record without that mark, is a create that was
// never begun. The entry alone does not say so: a power cut can bring back one
// that was removed. A record with the mark, or one that names any of the
// three, is no such record, whatever is beside it (cloudRecorded). An ordinary
// release saves the mark too, before its first delete, so one that failed
// there is never followed by one that says that nothing was asked for.
//
// An entry beside a record with the mark that holds no key any more is such a
// removal that was undone, and stops nothing: the instance is released as any
// other, and 'install --abandon' removes the entry.
//
// It refuses what no release finishes (G4): any other pending install beside
// a record, an entry that cannot be read beside one at provisioning, and a
// hand-off this machine cannot finish. A pending device add, an unreadable
// entry beside a record in any other status, and no entry stop nothing: a
// device add's record is one whose cluster already runs and bills, and
// release's rule is that such state never keeps a billing cluster up.
func handOffUnfinished(dir config.Dir, name string, meta *config.InstanceMetadata) (bool, error) {
	kind, ok, readable := pendingHere(dir, name)
	if !ok {
		return false, nil
	}
	p, err := dir.LoadPending(name)
	handedOff := pendingUnrecorded(err) || err == nil && kind == config.PendingInstall && p.State == config.PendingVerified
	begun := meta.Status == config.InstanceProvisioning || meta.Status == config.InstanceDeleting
	if handedOff && begun && !cloudRecorded(meta) {
		switch err := dir.CheckAdoption(name); {
		case err == nil:
			return true, nil
		case config.QuotesRecord(err):
			return false, withKind(kindRecordUnreadable, fmt.Errorf(msgHandOffStuck, name, recordError(name, err), name))
		case !errors.Is(err, config.ErrAdoptionMismatch):
			return false, withKind(kindInstallState, fmt.Errorf(msgHandOffStuck, name, err, name))
		}
	}
	if handedOff && meta.ClusterAsked && dir.CheckAdoption(name) == nil {
		if keys, err := pendingKeysToErase(dir, name); err == nil && keys == (pendingKeys{}) {
			return false, nil
		}
	}
	switch {
	case readable && kind == config.PendingInstall:
		return false, withKind(kindInstallState, fmt.Errorf(msgHandOffInstall, name, meta.Cluster, name))
	case !readable && meta.Status == config.InstanceProvisioning:
		return false, withKind(kindInstallState, fmt.Errorf(msgHandOffUnreadable, name, meta.Cluster, name))
	}
	return false, nil
}

// clusterAsked reports whether instance name's cluster may have been asked for,
// for the listing: false only where a release takes its record meta for one of
// an install that asked for none, and says so. Of a record that release refuses
// nobody knows.
func clusterAsked(dir config.Dir, name string, meta *config.InstanceMetadata) bool {
	if recordNamed(meta, name) != nil {
		return true
	}
	step, err := releaseStepOf(dir, name, meta)
	return err != nil || !step.neverAsked(meta)
}

// cloudRecorded reports whether meta says that its cluster may have been asked
// for, or names something that only a create makes: the cluster's endpoint,
// the image registry or the storage bucket. A record a hand-off wrote does
// neither (handOffMeta).
func cloudRecorded(meta *config.InstanceMetadata) bool {
	return meta.ClusterAsked || meta.Endpoint != "" || meta.Registry != nil || meta.Storage != nil
}

// endHandOff is what a release of a hand-off that stopped does in place of
// every cloud delete, after its consent: it makes sure that no cluster was
// asked for and that none will be, says so in the record, and finishes the
// hand-off on this machine, so that finishLocal finds the keys where it erases
// them. It opens no writer and calls no cloud API.
//
// The order is what makes the record's word true. An install that goes on at
// the same time removes the entry first and reads the record after that, just
// before it asks for its cluster, and asks for none at deleting (provision). So
// the record is marked deleting first and the entry looked at after it: where
// the entry is still there, that install has yet to read the record. Where it
// is gone, the cluster may have been asked for, and the run stops at a record
// that says deleting and no more, whose release deletes as any other does.
//
// Only then is the record marked cloud_deleted, with cluster_never_asked, and
// only after that are the keys moved and the entry removed: a run that stops
// anywhere from here on is followed by one that calls no cloud API either, and
// never by one that would delete a cluster by its name.
func endHandOff(env *Env, mode consentMode, name string, meta *config.InstanceMetadata, unchanged func() error) error {
	dir := env.ConfigDir
	notEnded := func(err error) error { return fmt.Errorf(msgHandOffNotEnded, name, err, name) }

	// The question can have waited, and a plan can be old.
	if still, err := handOffUnfinished(dir, name, meta); err != nil {
		return err
	} else if !still {
		return handOffMoved(mode, name)
	}
	if unchanged != nil {
		if err := unchanged(); err != nil {
			return err
		}
	}
	ended := env.Events.step(phaseHandOff, "")
	if !releaseFinishing(meta) || !meta.ClusterNeverAsked { // an earlier run has not marked it yet
		meta.Status, meta.CloudDeleted, meta.UpdatedAt = config.InstanceDeleting, false, time.Now().UTC()
		switch err := dir.SaveInstanceMetadata(name, meta); {
		case errors.Is(err, config.ErrMetadataConflict):
			return handOffMoved(mode, name)
		case err != nil:
			return notEnded(errors.New(statusNotSaved(err)))
		}
		if handOffMarked != nil {
			handOffMarked()
		}
		if here, err := dir.PendingExists(name); err != nil || !here || cloudRecorded(meta) {
			return handOffMoved(mode, name)
		}
		meta.CloudDeleted, meta.ClusterNeverAsked = true, true
		if err := dir.SaveInstanceMetadata(name, meta); err != nil {
			return notEnded(errors.New(statusNotSaved(err)))
		}
	}
	if err := ended(dir.ResumeAdoption(name)); err != nil {
		if config.QuotesRecord(err) {
			err = recordError(name, err)
		}
		return notEnded(err)
	}
	return nil
}

// handOffMarked is nil outside the package's tests, which set it to change what
// is on this machine once the record says deleting and before the entry is
// looked at.
var handOffMarked func()

// handOffMoved refuses the release of a hand-off that another farcast went on
// with: whether its cluster was asked for is not known any more.
func handOffMoved(mode consentMode, name string) error {
	text := fmt.Sprintf(msgHandOffMoved, name)
	if planAnswer(mode) {
		return changedAfterPlan(mode, text)
	}
	return withKind(kindInstallState, fmt.Errorf("%s; 'farcast release %s' looks at it again", text, name))
}

// msgReleaseUnfinished refuses a command that can create the instance's
// storage bucket or image registry, or write into its bucket, on a record a
// release left at status deleting (ADR 0024 M3b.13, fix round 1, D-1, the
// operator's decision of 2026-12-18), and since ADR 0024 M3b.14's fix round
// 2 install's cluster on such a record: the instance as given, twice. A
// release that stopped after its cloud deletes leaves the record marked
// cloud_deleted, and its finish removes the record with no cloud call, so a
// bucket or a registry made again before it would be left billing with no
// record that finds it.
const msgReleaseUnfinished = "instance %q is being released, so farcast creates nothing for it in the cloud: run 'farcast release %s' to finish the release"

// errReleasing is what releasingRefused's refusal matches.
var errReleasing = errors.New("cli: the instance is being released")

// releasingRefused is msgReleaseUnfinished's refusal of a record at status
// deleting, marked cloud_deleted or not, told from the record alone, and nil
// for a record in any other status. It matches errReleasing, which names no
// kind, so its kind is internal, as connect's and redeploy's refusal of the
// same record is.
// Every command that can create a bucket or a registry calls it right after
// its record is loaded and its name checked, before anything is opened,
// read or asked, in every mode; openStorageWriter's mint and
// ensureRegistryAs call it again, before anything is opened, on the record
// they are handed and on the record as it is on disk at the point of
// creation (fix round 2), so a later caller is refused too, and so is a
// command whose record a release marked after the command loaded it.
// install's provision does the same before it opens the writer to create
// the cluster (ADR 0024 M3b.14, fix round 2), and a stopped hand-off's
// resume calls it on the record it reloads after its cost question. A
// read or a delete of the instance's bucket is not refused, so its data
// can still be copied out or removed before the release is finished; and
// release itself never mints or ensures.
func releasingRefused(name string, meta *config.InstanceMetadata) error {
	if meta == nil || meta.Status != config.InstanceDeleting {
		return nil
	}
	return refuse(errReleasing, msgReleaseUnfinished, name, name)
}

// msgReaderUnprintable is what release says of a reader record that
// checkedReader refuses, in place of the account and the lines that delete
// it: the instance name as given, and readerName of it, which is
// farcast-reader- and 8 hex characters and never a record value.
const msgReaderUnprintable = "the reader service account recorded for %q cannot be printed safely; in Cloud Shell, list the project's service accounts and delete %s, after removing its roles/container.clusterViewer binding"

// releaseReader is the reader service account a release leaves in Google
// (ADR 0023 M2.3, design §7.2): release deletes reader.key with the instance
// directory, but the account, its uploaded keys and its project-level
// clusterViewer binding stay until the human deletes them.
type releaseReader struct {
	// Email is the account, rebuilt by checkedReader from the record's checked
	// name and project, never the recorded email's bytes. Empty when the
	// record cannot be printed safely.
	Email string `json:"email,omitempty"`
	// CloudShell is the two commands that delete it, the binding first,
	// every value single-quoted.
	CloudShell []string `json:"cloud_shell,omitempty"`
	// Unprintable is said instead of Email and CloudShell when checkedReader
	// refuses the record. release never refuses on it.
	Unprintable string `json:"unprintable,omitempty"`

	project string // for the human rendering of the binding command
}

// releaseReaderOf is what release says about the instance's reader, or nil
// when none is recorded, and nil for a reader on the certificate route (ADR
// 0024 M3b.13): the teardown block removes its account, its pool and its
// providers (releaseTeardownOf), and M2's two Cloud Shell lines would name
// its drawn account and leave its pool and providers.
func releaseReaderOf(name string, meta *config.InstanceMetadata) *releaseReader {
	if routeOf(meta, config.RoleReader) == config.RouteCertificate {
		return nil
	}
	if meta.Reader == nil {
		return nil
	}
	project, email, _, err := checkedReader(meta)
	if err != nil {
		return &releaseReader{Unprintable: fmt.Sprintf(msgReaderUnprintable, name, readerName(name))}
	}
	return &releaseReader{
		Email: email,
		CloudShell: []string{
			fmt.Sprintf("gcloud projects remove-iam-policy-binding '%s' --condition=None --member 'serviceAccount:%s' --role 'roles/container.clusterViewer'", project, email),
			fmt.Sprintf("gcloud iam service-accounts delete '%s' --project '%s' --quiet", email, project),
		},
		project: project,
	}
}

// gateLine is the release gate's line for the reader.
func (r *releaseReader) gateLine() string {
	if r.Unprintable != "" {
		return r.Unprintable
	}
	return fmt.Sprintf("the reader service account %s, which stays in Google until you delete it", r.Email)
}

// human writes the result's reader lines: the account and, for Cloud Shell,
// the binding's removal (wrapped as design §7.2 prints it) and then the
// account's deletion.
func (r *releaseReader) human(w io.Writer) {
	if r.Unprintable != "" {
		fprintf(w, "  reader:      %s\n", r.Unprintable)
		return
	}
	fprintf(w, "  reader:      %s stays in Google; delete it from Cloud Shell, the binding first:\n", r.Email)
	fprintf(w, "                 gcloud projects remove-iam-policy-binding '%s' --condition=None \\\n", r.project)
	fprintf(w, "                   --member 'serviceAccount:%s' --role 'roles/container.clusterViewer'\n", r.Email)
	fprintf(w, "                 %s\n", r.CloudShell[1])
}

// logRetention is how long a provider keeps what it logged or measured about
// a cluster.
type logRetention struct {
	audit  time.Duration // the audit log of API writes; fixed by the provider
	system time.Duration // system logs and events; the provider's default
	// metricsMonths is how long metrics about the cluster's Pods are kept, in
	// calendar months because that is how the provider states it.
	metricsMonths int
}

// providerLogRetention is per Planck provider. GKE: Admin Activity audit logs
// sit in the _Required bucket for 400 days, which a project cannot change or
// empty; the _Default bucket keeps everything else 30 days unless the project
// configured otherwise. Cloud Monitoring keeps Managed Service for Prometheus
// data — GKE's default kube state and cAdvisor/Kubelet packages ride it — and
// most GKE system metrics for 24 months, and only deleting the project
// guarantees they go sooner (ADR 0019). A variable so tests can name their
// fake.
var providerLogRetention = map[string]logRetention{
	"gke": {audit: 400 * 24 * time.Hour, system: 30 * 24 * time.Hour, metricsMonths: 24},
}

// releaseCloudLogs is what outlives the instance in the provider's logging
// and monitoring.
type releaseCloudLogs struct {
	// AuditUntil, SystemUntil and MetricsUntil are dates (YYYY-MM-DD),
	// approximate: audit entries expire 400 days after each write, the
	// system-log date assumes the project's default retention, and metric
	// points expire 24 months after each sample. Empty when the provider's
	// retention is not known to FarCast.
	AuditUntil  string `json:"audit_log_until,omitempty"`
	SystemUntil string `json:"system_logs_until,omitempty"`
	// MetricsUntil covers the metrics about the instance's Pods: their names,
	// states such as readiness, and resource use.
	MetricsUntil string `json:"metrics_until,omitempty"`
	// WorkloadLogs is true when the instance was not recorded as configured to
	// keep its applications' output from the provider's logging (installed
	// before ADR 0019). False is that configuration, as the provider read it
	// back at install — its word, which M2's walk found honoured on Autopilot —
	// and not an observation that none of this instance's output reached it.
	WorkloadLogs bool `json:"workload_logs"`
}

// cloudLogsAfterRelease reports, and only reports: those logs are the
// project's, keyed by names every cluster in it shares, and deleting them —
// or installing a standing exclusion — is not release's to do.
//
// An instance whose cluster was never asked for has no logs of one, so no
// date is given: the project keeps only what it logged of the setup.
func cloudLogsAfterRelease(meta *config.InstanceMetadata, now time.Time) *releaseCloudLogs {
	if meta.ClusterNeverAsked {
		return &releaseCloudLogs{}
	}
	r := &releaseCloudLogs{WorkloadLogs: meta.CloudLogging != config.CloudLoggingSystem}
	if ret, ok := providerLogRetention[meta.Provider]; ok {
		const day = "2006-01-02"
		r.AuditUntil = now.Add(ret.audit).UTC().Format(day)
		r.SystemUntil = now.Add(ret.system).UTC().Format(day)
		if ret.metricsMonths > 0 {
			r.MetricsUntil = now.UTC().AddDate(0, ret.metricsMonths, 0).Format(day)
		}
	}
	return r
}

// releaseStorage is what release knows of a recorded bucket's contents: what
// the human is told when it asks (ADR 0024 M3b.11, N11), and then what the
// writer finds after the answer (gateAsWriter). uncounted is why a recorded
// bucket was not counted before the question, "" when it was, or under --yes,
// which asks nothing.
type releaseStorage struct {
	datasphere.Usage
	uncounted string
	// nothing is that the human was told that nothing is stored: the bucket
	// was counted and was empty, or was not there. A question says so by
	// naming no stored data, and a plan by its fact. It is what the writer's
	// counts are held to (stillToldOf, deleteBucket), and is never set of
	// what the writer found.
	nothing bool
	// gone is that no bucket was there. deleteBucket looks once more for one
	// the writer did not find.
	gone bool
	// writer is the writer's session gateAsWriter counted the bucket in,
	// which deleteBucket deletes it through, so the writer's storage is
	// opened once.
	writer *storage.Session
}

// release's texts of a bucket its reader did not count before the question
// (ADR 0024 M3b.11, N11). msgReleaseReaderFailed is the note of a reader the
// record shows may read the bucket whose open or count failed: the
// instance, the bucket and the failure, as the terminal shows it.
// msgReleaseStorageUncounted is confirm's storage line in place of the
// count: the bucket, why it was not counted (msgReleaseReaderMayNotRead,
// with the reader's state, or msgReleaseReaderCountFailed), and what
// happens after the answer (msgReleaseUncountedStops, or
// msgReleaseUncountedDestroyed under --delete-data).
//
// msgReleaseStorageCounted is that line with the count: the bucket, its objects
// and their size. An instance's applications write until its cluster is gone,
// so the number is of now, and what is lost is what is there at the delete:
// more than was named refuses nothing (stillToldOf).
const (
	msgReleaseReaderFailed       = "Note: instance %q's reader could not count gs://%s (%s); the writer counts it after your answer."
	msgReleaseStorageCounted     = "  storage:     %s (%d objects, %s, counted now) — whatever it holds when it is deleted is PERMANENTLY UNREADABLE after this"
	msgReleaseStorageUncounted   = "  storage:     %s — not counted before this question: %s; %s"
	msgReleaseReaderMayNotRead   = "its reader may not read it (%s)"
	msgReleaseReaderCountFailed  = "its reader's count failed"
	msgReleaseUncountedStops     = "after your answer the writer counts it, and release stops, deleting nothing, if it holds objects and --delete-data was not given"
	msgReleaseUncountedDestroyed = "after your answer it is destroyed whatever it holds — PERMANENTLY UNREADABLE after this"
)

// gateOnStoredData is the storage gate before the question: it refuses a
// release that would destroy data, unless the operator has explicitly
// scoped the release to include it.
//
// The gate is DATA-triggered, not configuration-triggered: a bucket with no
// objects produces no gate, no flag and no extra prompt, so a test instance
// that installed, connected and released without ever writing behaves exactly
// as it did before this existed.
//
// The count comes from the provider, with no keyring and nothing decrypted.
// That is deliberate: an operator who has lost keys.yaml cannot read a byte of
// their data but can still be billed for it, and a gate built on what the
// keyring can NAME would announce an empty bucket while billable ciphertext
// sat in it.
//
// It is a storage read made before any consent (ADR 0024 M3b.10, M3b.11,
// N11), and a reader never blocks the teardown, since a reader's state must
// not keep a billing cluster up:
//   - with no bucket recorded, it warns of a keyring that has none, and
//     reads nothing;
//   - under --yes it reads nothing: the writer's count after the confirm,
//     which returns at once, is the only one before the deletes (gateAsWriter);
//   - where the instance's reader may not read the bucket (bucketReadable,
//     or a state that cannot be told), it reads nothing, and the question
//     says the bucket was not counted;
//   - otherwise the reader counts it (storageReadSource). A bucket gone is
//     the note, and nothing to gate on; a count of objects with no
//     --delete-data refuses; any other failure of the reader's source, its
//     open or its count is a note (msgReleaseReaderFailed), and the question
//     says the bucket was not counted.
//
// Whatever it finds, the writer counts the bucket after the answer.
func (c *releaseCommand) gateOnStoredData(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata) (releaseStorage, error) {
	if meta.Storage == nil || meta.Storage.Bucket == "" {
		// Nothing was ever minted. If a keyring exists anyway, storage was used
		// and the record was lost — which is exactly what losing the record
		// costs, and saying so is more useful than pretending.
		if held, _ := env.ConfigDir.InstanceKeyringExists(name); held {
			fprintf(env.Err, "Warning: %q has a storage keyring but no recorded bucket, so its bucket cannot be found or deleted.\n"+
				"         Look for a bucket named farcast-%s-* in the cloud console.\n", name, name)
		}
		return releaseStorage{}, nil
	}
	if c.assumeYes {
		return releaseStorage{}, nil
	}
	state, err := bucketReadable(env, meta)
	if err != nil {
		state = err.Error()
	}
	if state != "" {
		return releaseStorage{uncounted: fmt.Sprintf(msgReleaseReaderMayNotRead, output.ErrorText(shownState(state)))}, nil
	}

	usage, err := c.countAsReader(ctx, env, name, meta)
	switch {
	case errors.Is(err, datasphere.ErrBucketNotFound):
		// The bucket is already gone — a partial earlier release, or someone
		// deleted it in the console. There is nothing to gate on, and refusing
		// here would let a free, absent bucket permanently block the teardown of
		// the billable cluster beside it.
		noteBucketGone(env, meta)
		return releaseStorage{gone: true, nothing: true}, nil
	case err != nil:
		fprintf(env.Err, msgReleaseReaderFailed+"\n", name, meta.Storage.Bucket, output.ErrorText(err.Error()))
		return releaseStorage{uncounted: msgReleaseReaderCountFailed}, nil
	}
	if err := c.refuseStoredData(name, meta, usage); err != nil {
		return releaseStorage{}, err
	}
	return releaseStorage{Usage: usage, nothing: usage.Objects == 0}, nil
}

// noteBucketGone says that meta's bucket is not there, once in a run.
func noteBucketGone(env *Env, meta *config.InstanceMetadata) {
	fprintf(env.Err, "Note: the recorded storage bucket %s no longer exists; nothing to delete.\n", meta.Storage.Bucket)
}

// countAsReader is the reader's count of meta's bucket, with no keyring: its
// source (storageReadSource), its token source (storageOptions), its open
// and BucketUsage, each failure returned as it is.
func (c *releaseCommand) countAsReader(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata) (datasphere.Usage, error) {
	src, err := storageReadSource(env.ConfigDir, meta)
	if err != nil {
		return datasphere.Usage{}, err
	}
	opt, err := storageOptions(env, meta, src, storage.Options{WithoutKeyring: true})
	if err != nil {
		return datasphere.Usage{}, err
	}
	session, err := storage.Open(ctx, opt)
	if err != nil {
		return datasphere.Usage{}, err
	}
	return datasphere.BucketUsage(ctx, session.Provider, session.Bucket)
}

// gateAsWriter is the storage gate after the answer (ADR 0024 M3b.11, N11),
// for every recorded bucket and every way to answer, made as the
// instance's writer with the release's consent, before the writer's source
// and planck are opened and before the status write, so a refusal here
// deletes nothing and leaves the record as it was: the writer's source and
// its token source; its open, with no keyring and no mint, a bucket gone
// being nothing to gate on; and its count, each refusal wrapped in what was
// kept (releaseNothingDeleted), since no answer gets past it and the cluster
// bills on; and a count of objects with no --delete-data, the usage refusal.
func (c *releaseCommand) gateAsWriter(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata, consent roleConsent) (releaseStorage, error) {
	src, err := storageWriterSource(env.ConfigDir, meta, consent)
	if err != nil {
		return releaseStorage{}, releaseNothingDeleted(name, meta, err)
	}
	opt, err := storageOptions(env, meta, src, storage.Options{WithoutKeyring: true})
	if err != nil {
		return releaseStorage{}, releaseNothingDeleted(name, meta, err)
	}
	session, err := storage.Open(ctx, opt)
	if errors.Is(err, datasphere.ErrBucketNotFound) {
		return releaseStorage{gone: true}, nil
	}
	if err != nil {
		return releaseStorage{}, releaseNothingDeleted(name, meta, fmt.Errorf("inspect the storage for %q: %w; re-run once it can be reached, or the bucket may be left behind", name, err))
	}
	usage, err := datasphere.BucketUsage(ctx, session.Provider, session.Bucket)
	if err != nil {
		return releaseStorage{}, releaseNothingDeleted(name, meta, fmt.Errorf("count the stored objects for %q: %w; re-run once it can be reached", name, err))
	}
	if err := c.refuseStoredData(name, meta, usage); err != nil {
		return releaseStorage{}, err
	}
	return releaseStorage{Usage: usage, writer: session}, nil
}

// stillToldOf refuses a release whose writer found in the bucket what the
// human was not told of, before anything is deleted: an object, where the
// question or the confirmed plan said that nothing is stored, or a bucket,
// empty or not, where it said that none is there. --delete-data does not
// answer for it: it was given over that word. More objects than were named
// refuse nothing, since the human was told that what the bucket holds is lost.
// Under --yes nobody was told anything, and the flags alone decide.
func stillToldOf(mode consentMode, name string, meta *config.InstanceMetadata, told, found releaseStorage) error {
	filled, back := told.nothing && found.Objects > 0, told.gone && !found.gone
	if !filled && !back {
		return nil
	}
	if mode == consentConfirm {
		return changedAfterPlan(mode, fmt.Sprintf(msgReleaseBucketChanged, name, meta.Storage.Bucket))
	}
	return changedAfterPlan(mode, fmt.Sprintf(msgReleaseMovedWhileAsked, name))
}

// refuseStoredData is the gate's refusal of a bucket that holds objects,
// without --delete-data: a usage error naming the count, the bytes and the
// bucket, and how to copy the data out. A bucket with none, or --delete-data,
// passes. Under --confirm the command line is the plan's own, so it is not a
// usage error, and carries the kind the plan's block has, bucket_holds_data.
func (c *releaseCommand) refuseStoredData(name string, meta *config.InstanceMetadata, usage datasphere.Usage) error {
	if usage.Objects == 0 || c.deleteData {
		return nil
	}
	err := usagef("%q still holds %d object(s) (%s) in storage bucket %s.\n"+
		"Stored data derives from nothing and soft delete is disabled on this bucket, so deleting it is immediate and final.\n"+
		"Copy it out first with 'farcast storage cp -r %s: <dir>', or pass --delete-data to destroy it with the instance.",
		name, usage.Objects, humanBytes(usage.StoredBytes), meta.Storage.Bucket, name)
	if c.consent.confirmGiven {
		return withKind(kindBucketHoldsData, errors.New(err.Error()))
	}
	return err
}

// deleteBucket destroys the instance's storage bucket. An instance that never
// had one has nothing to delete. One the writer's gate found gone is looked
// for once more: a 'storage cp' under way then can have made it while the
// cluster was deleted, and release is about to erase the only keys to what it
// holds, so such a bucket is deleted only if it is empty, under --delete-data
// too. The delete is the writer's (ADR 0024 M3b.10), through the session
// the writer's gate counted the bucket in (ADR 0024 M3b.11), or else opened
// with the release's consent for Cloud Storage's scopes
// (openStorageWriter), with no keyring. mustBeEmpty is a release that was not
// given --delete-data, or whose human was told that nothing is stored: its
// bucket is counted once more just before its delete (stillEmpty), and deleted
// only if the cloud finds it empty too (BucketRef.OnlyIfEmpty), so that an
// object written between the two is kept.
func deleteBucket(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata, consent roleConsent, stored releaseStorage, mustBeEmpty bool) (string, error) {
	if meta.Storage == nil || meta.Storage.Bucket == "" {
		return "", nil
	}
	session := stored.writer
	if session == nil {
		var err error
		session, err = openStorageWriter(ctx, env, meta, consent, storage.Options{WithoutKeyring: true})
		if errors.Is(err, datasphere.ErrBucketNotFound) {
			// Already gone. Teardown is idempotent by design, and a release must
			// always be safe to repeat.
			return "", nil
		}
		if err != nil {
			return "", err
		}
	}
	mustBeEmpty = mustBeEmpty || stored.gone
	if mustBeEmpty {
		if err := stillEmpty(ctx, name, session); err != nil {
			return "", err
		}
	}
	deleted, err := deleteBucketIn(ctx, env, name, session, mustBeEmpty)
	if errors.Is(err, datasphere.ErrBucketNotEmpty) {
		// Something was written since that count. Where the bucket is empty
		// again by now, the cloud's refusal is what there is to say.
		if filled := stillEmpty(ctx, name, session); filled != nil {
			return "", filled
		}
	}
	return deleted, err
}

// bucketKeptError is a release that stopped before its bucket's delete, the
// cluster and the registry gone (stillEmpty). Its words say so themselves,
// and the usual hint, to run it again with --delete-data, would destroy what
// it kept.
type bucketKeptError struct{ err error }

func (e *bucketKeptError) Error() string { return e.err.Error() }
func (e *bucketKeptError) Unwrap() error { return e.err }

// The refusals of a bucket counted once more just before its delete. The
// deletes before it take minutes, in which another device can still write,
// and an object it wrote has no other copy.
//
// msgReleaseBucketFilled is a bucket that held nothing at the first count, or
// was not there, and holds objects now: the instance, the bucket, the count, the bytes, and the
// instance twice more. msgReleaseNotRecounted is a count that failed: the
// instance, the failure and the instance again.
const (
	msgReleaseBucketFilled = "release of %q deleted its cluster and its image registry, and stopped before its storage bucket: " +
		"%s held nothing when release first looked, and now holds %d object(s) (%s). The bucket and the instance's record are kept.\n" +
		"Stored data derives from nothing and soft delete is disabled on this bucket, so deleting it is immediate and final.\n" +
		"Copy it out first with 'farcast storage cp -r %s: <dir>', and then run 'farcast release %s --delete-data' to destroy it with the instance."
	msgReleaseNotRecounted = "release of %q deleted its cluster and its image registry, and stopped before its storage bucket, " +
		"which could not be counted once more before its delete (%w). The bucket and the instance's record are kept: run 'farcast release %s' again"
)

// stillEmpty is the count of session's bucket just before its delete, where
// deleteBucket must find it empty: nil when it holds nothing. A bucket it could
// not count is not one it found empty.
func stillEmpty(ctx context.Context, name string, session *storage.Session) error {
	usage, err := datasphere.BucketUsage(ctx, session.Provider, session.Bucket)
	switch {
	case errors.Is(err, datasphere.ErrBucketNotFound):
		return nil // its delete finds nothing, which is success
	case err != nil:
		return &bucketKeptError{fmt.Errorf(msgReleaseNotRecounted, name, err, name)}
	case usage.Objects > 0:
		return &bucketKeptError{withKind(kindBucketHoldsData,
			fmt.Errorf(msgReleaseBucketFilled, name, session.Bucket, usage.Objects, humanBytes(usage.StoredBytes), name, name))}
	}
	return nil
}

// deleteBucketIn deletes session's bucket, with onlyIfEmpty only where the
// cloud finds nothing in it, warning of a retention the cloud forced, and gives
// its name.
func deleteBucketIn(ctx context.Context, env *Env, name string, session *storage.Session, onlyIfEmpty bool) (string, error) {
	ref := datasphere.BucketRef{Name: session.Bucket, Location: session.Location, Instance: name, OnlyIfEmpty: onlyIfEmpty}
	if err := session.Provider.DeleteBucket(ctx, ref); err != nil {
		if !errors.Is(err, datasphere.ErrRetentionForced) {
			return "", err
		}
		// Deleted, but the cloud is still holding — and billing for — copies.
		// Saying so is the whole point of the sentinel. The notice can quote
		// the cloud's own refusal, so nothing in it acts on the terminal
		// (output.ErrorText).
		fprintf(env.Err, "Warning: %s\n", output.ErrorText(err.Error()))
	}
	return session.Bucket, nil
}

// humanBytes renders a byte count for an operator rather than a machine.
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for size := n / unit; size >= unit; size /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// deleteRegistry removes the instance's image registry and returns the name of
// what it destroyed.
//
// A provider with no registry capability has nothing to delete, which is success
// rather than an error — the same reasoning that lets install skip it. Deleting
// an absent registry is likewise success (the provider contract), so this is
// safe to repeat after a partial teardown. The returned name is empty when
// nothing was recorded to name: the delete is still attempted for an instance
// whose record predates registries, but the report claims only what is known.
func deleteRegistry(ctx context.Context, p planck.Provider, meta *config.InstanceMetadata) (string, error) {
	rp, ok := p.(planck.RegistryProvider)
	if !ok {
		return "", nil
	}
	if err := rp.DeleteRegistry(ctx, registryRefFor(meta)); err != nil {
		return "", err
	}
	if meta.Registry == nil {
		return "", nil
	}
	return meta.Registry.Repository, nil
}

// confirm decides whether to proceed with destruction. With --yes it proceeds
// silently. Otherwise it requires an interactive session and asks the operator
// to retype the instance name (stronger than a y/N, because release is
// destructive); a non-interactive session without --yes is a usage error.
//
// With a teardown (ADR 0024 M3b.13), the question says, in the gate line
// that names no ID, what stays in Google until its block, printed once the
// cloud resources are deleted, is pasted; the block itself is never shown
// here. A finish (branch F of Run) says what an earlier release did and what
// this one does, in place of the summary and the storage and keeper lines, and
// the release of a hand-off that stopped that nothing is deleted in the cloud.
func (c *releaseCommand) confirm(interactive bool, p *prompter, errw io.Writer, meta *config.InstanceMetadata, step releaseStep) (bool, error) {
	if c.assumeYes {
		return true, nil
	}
	if !interactive {
		return false, usagef(msgReleaseYes, meta.Name)
	}
	c.question(errw, meta, step)
	typed, err := p.consent(fmt.Sprintf("Retype the instance name %q to confirm destruction", meta.Name))
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(typed) == meta.Name, nil
}

// question writes what the retyped name answers.
func (c *releaseCommand) question(errw io.Writer, meta *config.InstanceMetadata, step releaseStep) {
	stored, plan, reader, teardown := step.stored, step.plan, step.reader, step.teardown
	prints := ""
	if teardown != nil {
		prints = msgReleaseFinishPrints
	}
	switch {
	case step.handOff:
		fprintf(errw, msgReleaseHandOffSummary+"\n", meta.Name, meta.Cluster, prints)
	case step.finishing && meta.ClusterNeverAsked:
		fprintf(errw, msgReleaseNeverAskedSummary+"\n", meta.Name, prints)
	case step.finishing:
		fprintf(errw, msgReleaseFinishSummary+"\n", meta.Name, prints)
	default:
		printReleaseSummary(errw, meta)
		switch {
		case stored.uncounted != "" && meta.Storage != nil:
			after := msgReleaseUncountedStops
			if c.deleteData {
				after = msgReleaseUncountedDestroyed
			}
			fprintf(errw, msgReleaseStorageUncounted+"\n", meta.Storage.Bucket, stored.uncounted, after)
		case stored.Objects > 0:
			fprintf(errw, msgReleaseStorageCounted+"\n", meta.Storage.Bucket, stored.Objects, humanBytes(stored.StoredBytes))
		}
		if plan != nil && plan.store != nil {
			fprintf(errw, "  keeper:      this machine's bundle and leaf key for %q — its ledger is kept\n", meta.Name)
		}
		if others := keepersElsewhere(meta.Keepers, plan); len(others) > 0 {
			fprintf(errw, "  keepers:     %d other device(s) hold this instance's bundle; release cannot reach them\n", len(others))
		}
	}
	if reader != nil {
		fprintf(errw, "  reader:      %s\n", reader.gateLine())
	}
	if teardown != nil {
		fprintf(errw, "  teardown:    %s\n", teardown.gateLine(meta.Name, step.handOff || meta.ClusterNeverAsked))
	}
}

func printReleaseSummary(w io.Writer, meta *config.InstanceMetadata) {
	fprintln(w, "About to PERMANENTLY destroy this instance:")
	fprintf(w, "  name:      %s\n", meta.Name)
	fprintf(w, "  provider:  %s\n", meta.Provider)
	fprintf(w, "  region:    %s\n", meta.Region)
	fprintf(w, "  cluster:   %s\n", meta.Cluster)
	// Named only when the instance is recorded as owning one, so the summary
	// never promises to destroy something that was never created. Release still
	// attempts the (idempotent) delete either way.
	if meta.Registry != nil && meta.Registry.Repository != "" {
		fprintf(w, "  registry:  %s (and every image in it)\n", meta.Registry.Repository)
	}
	fprintln(w, "This deletes the cloud cluster and the instance's images, and cannot be undone.")
}

// releaseResultKind is the kind of release's JSON result, which begins as
// install's documents do (installDocument), so the FarSight app reads it by
// the same rule.
const releaseResultKind = "release_result"

// releaseProjectOrigin is where the instance's project came from, in the
// setup document's words. The project outlives the instance either way.
func releaseProjectOrigin(meta *config.InstanceMetadata) string {
	if meta.ProjectOrigin == config.ProjectFromSetup {
		return projectFromSetup
	}
	return projectGiven
}

type releaseResult struct {
	installDocument
	Name     string `json:"name"`
	Provider string `json:"provider"`
	// Project stays, with what the provider logged in it, and Origin says who
	// made it: projectGiven, or projectFromSetup for the instance's own setup.
	Project string `json:"project"`
	Origin  string `json:"project_origin"`
	Cluster string `json:"cluster"`
	// NeverAsked is an instance whose install stopped before it asked for that
	// cluster, or for anything else that bills: nothing was deleted in the
	// cloud, by this run or an earlier one.
	NeverAsked bool   `json:"cluster_never_asked,omitempty"`
	Registry   string `json:"registry,omitempty"`
	Bucket     string `json:"bucket,omitempty"`
	// DeletedData is how many stored objects went with the instance. It is
	// reported because it is the one number in this result that cannot be
	// undone by reinstalling.
	DeletedData int64 `json:"deleted_objects,omitempty"`
	// Keeper is what happened to a keeper on this machine for the instance.
	Keeper *releaseKeeper `json:"keeper,omitempty"`
	// Elsewhere are keeper devices still holding the instance's bundle.
	Elsewhere []string `json:"keepers_elsewhere,omitempty"`
	// CloudLogs is what the provider keeps about the instance after it is
	// gone (ADR 0019).
	CloudLogs *releaseCloudLogs `json:"cloud_logs,omitempty"`
	// Reader is the reader service account the instance leaves in Google,
	// when one was recorded and is not on the certificate route.
	Reader *releaseReader `json:"reader,omitempty"`
	// Teardown is the block that removes what the instance's setup made in
	// Google (ADR 0024 M3b.13), where the record names any of it: once the
	// record is removed, it is the only copy.
	Teardown *releaseTeardown `json:"teardown,omitempty"`
	Status   string           `json:"status"`
}

// Human writes the result into a buffer and then to w at once, and returns
// that write's error (ADR 0024 M3b.13): a result that did not reach w is
// not one release may remove the record after. The teardown's block comes
// last, at column 0, as it is: an indent would leave its here-document
// unterminated.
func (r releaseResult) Human(w io.Writer) error {
	b := &strings.Builder{}
	r.human(b)
	_, err := io.WriteString(w, b.String())
	return err
}

// human is Human's lines.
func (r releaseResult) human(w io.Writer) {
	fprintf(w, "✓ instance %q released\n", r.Name)
	fprintf(w, "  provider:    %s\n", r.Provider)
	if r.NeverAsked {
		fprintln(w, "  cluster:     none: its install stopped before it asked for one, and nothing was deleted in the cloud")
	} else {
		fprintf(w, "  cluster:     %s (deleted)\n", r.Cluster)
	}
	if r.Registry != "" {
		fprintf(w, "  registry:    %s (deleted)\n", r.Registry)
	}
	if r.Bucket != "" {
		if r.DeletedData > 0 {
			fprintf(w, "  storage:     %s (deleted — %d objects are now permanently unreadable)\n", r.Bucket, r.DeletedData)
		} else {
			fprintf(w, "  storage:     %s (deleted — it held nothing)\n", r.Bucket)
		}
	}
	if k := r.Keeper; k != nil {
		switch k.Action {
		case "wiped":
			fprintf(w, "  keeper:      bundle and leaf key wiped; ledger kept at %s — 'farcast keeper status' still reads it\n", k.Ledger)
		case "failed":
			fprintf(w, "  keeper:      NOT wiped — %s\n", k.Reason)
		default:
			fprintf(w, "  keeper:      %s %s — %s\n", k.Dir, k.Action, k.Reason)
		}
	}
	if len(r.Elsewhere) > 0 {
		n := len(r.Elsewhere)
		fprintf(w, "  elsewhere:   %s %s this instance's bundle — run 'farcast keeper uninstall %s' %s\n",
			strings.Join(r.Elsewhere, ", "), noun(n, "still holds", "still hold"), r.Name, noun(n, "on it", "on each"))
	}
	if l := r.CloudLogs; l != nil {
		if l.AuditUntil != "" {
			fprintf(w, "  cloud logs:  kept by the provider; release cannot remove them — its audit log of writes to the\n"+
				"               cluster's API, every Pod's spec among them, until about %s, its system logs and events until about %s (default retention)",
				l.AuditUntil, l.SystemUntil)
			if l.MetricsUntil != "" {
				fprintf(w, ",\n               its metrics about the instance's Pods (names, states, resource use) until about %s",
					l.MetricsUntil)
			}
			fprintln(w)
		} else {
			fprintln(w, "  cloud logs:  whatever the provider logged or measured about this instance is kept by it; release cannot remove it")
		}
		if l.WorkloadLogs {
			fprintln(w, "               this instance was not verified as system-only logging: its applications' output may be among them")
		}
	}
	if r.Reader != nil {
		r.Reader.human(w)
	}
	fprintln(w, "  state:       removed")
	if t := r.Teardown; t != nil {
		if t.ownProject {
			fprintln(w, msgTeardownProjectKept)
		}
		fprintf(w, msgTeardownResult+"\n", t.SHA256)
		_, _ = io.WriteString(w, t.Block)
	}
}

// clusterDeleteTimeout bounds how long release waits for the cluster to be
// gone. The 5.3 re-walk measured ~200 s after the delete was accepted. Expiry
// stops the wait, not the delete: the cloud continues it, and a re-run waits
// on it.
var clusterDeleteTimeout = 15 * time.Minute

// releaseProgressEvery is how often a human release says it is still waiting
// on the cluster delete: about six lines over the walk's six-minute wait.
var releaseProgressEvery = time.Minute

// waitNotice prints, every interval until stop is called or ctx ends, that
// release is still waiting for the cloud. It reports elapsed time only and
// claims nothing about the cluster's state, which it does not know.
//
// stop is synchronous: it returns once the goroutine has exited, so nothing
// the caller writes to w afterwards can race it.
func waitNotice(ctx context.Context, w io.Writer, cluster string, start time.Time, every, limit time.Duration) (stop func()) {
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-quit:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			// A tick that raced stop or the deadline prints nothing.
			select {
			case <-quit:
				return
			case <-ctx.Done():
				return
			default:
			}
			fprintf(w, "  still waiting for the cloud to report %s gone — %s so far, of at most %s\n",
				cluster, keeper.HumanWindow(time.Since(start).Round(time.Second)), keeper.HumanWindow(limit))
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() { close(quit) })
		<-done
	}
}

// releaseKeeper is what release did with a keeper on this machine.
type releaseKeeper struct {
	Dir    string `json:"dir"`
	Action string `json:"action"` // wiped | kept | untouched | failed
	Reason string `json:"reason,omitempty"`
	Ledger string `json:"ledger,omitempty"`
}

// keeperPlan is decided before the confirmation and carried out after the
// cloud resources are gone.
type keeperPlan struct {
	report releaseKeeper
	store  *keeper.Store // set when the material is to be wiped
	device string
}

// planKeeper decides what release does with a keeper on this machine for the
// instance — read-only, before anything is confirmed.
//
// The bundle and leaf key go with the instance, when provably its: release
// already destroys the keyring they derive from, and afterwards they have no
// lawful use — only the power to open ciphertext the cloud may still hold. A
// renewal request pending beside them goes too (keeper.Store.Wipe). The
// ledger never goes.
func planKeeper(env *Env, name string, meta *config.InstanceMetadata) *keeperPlan {
	dir := env.ConfigDir.KeeperDir(name)
	store, err := keeper.OpenStore(dir)
	if err != nil {
		// A request made here and never installed proves nothing about
		// which instance it was for — no certificate came back to compare —
		// so it is left, and said.
		if pending, perr := keeper.PendingRequest(dir); perr == nil && pending != nil {
			return &keeperPlan{report: releaseKeeper{
				Dir: dir, Action: "untouched",
				Reason: fmt.Sprintf("a pending request for an instance named %q, which nothing proves is this one; 'farcast keeper uninstall %s' discards it", name, name),
			}}
		}
		return nil // nothing enrolled here
	}
	plan := &keeperPlan{report: releaseKeeper{Dir: dir, Ledger: store.LedgerPath()}}
	if cfg, err := store.Config(); err == nil {
		plan.device = cfg.Device
	}
	mine, err := env.ConfigDir.LoadInstanceCACert(name)
	theirs, terr := store.CACert()
	switch {
	case err != nil || terr != nil:
		plan.report.Action, plan.report.Reason = "untouched", "nothing proves it belongs to this instance (no CA to compare)"
	case !bytes.Equal(mine, theirs):
		plan.report.Action, plan.report.Reason = "untouched", fmt.Sprintf("it keeps a different instance also named %q", name)
	case (meta.Storage == nil || meta.Storage.Bucket == "") && keyringHeld(env, name):
		plan.report.Action, plan.report.Reason = "kept", "a bucket this release could not find may hold data only this bundle opens"
	default:
		plan.store = store
	}
	return plan
}

// wipedKeeperHere is this machine's keeper for instance name where an earlier
// release already wiped it, for a finish's result: without it that machine
// would be named among the devices that still hold the bundle. The instance's
// CA proves it, as it does in planKeeper. After a finish that stopped with
// the CA already removed, what is left is the keeper's own record, which
// must name the instance and a device the instance's record holds. nil where
// no keeper is here, or it was not wiped, or it is another instance's.
func wipedKeeperHere(env *Env, name string, keepers []config.Keeper) *keeperPlan {
	dir := env.ConfigDir.KeeperDir(name)
	store, err := keeper.OpenStore(dir)
	if err != nil {
		return nil
	}
	cfg, err := store.Config()
	if err != nil || cfg.WipedAt.IsZero() || cfg.Instance != name {
		return nil
	}
	if mine, err := env.ConfigDir.LoadInstanceCACert(name); err == nil {
		if theirs, err := store.CACert(); err != nil || !bytes.Equal(mine, theirs) {
			return nil
		}
	} else if !slices.ContainsFunc(keepers, func(k config.Keeper) bool { return k.Device == cfg.Device }) {
		return nil
	}
	return &keeperPlan{report: releaseKeeper{Dir: dir, Action: "wiped", Ledger: store.LedgerPath()}, store: store, device: cfg.Device}
}

// wipedReport is what a finish reports of p, wipedKeeperHere's.
func (p *keeperPlan) wipedReport() *releaseKeeper {
	if p == nil {
		return nil
	}
	return &p.report
}

func keyringHeld(env *Env, name string) bool {
	held, err := env.ConfigDir.InstanceKeyringExists(name)
	return err == nil && held
}

// execute wipes what the plan said to, and reports.
func (p *keeperPlan) execute(env *Env) *releaseKeeper {
	if p == nil {
		return nil
	}
	if p.store == nil {
		return &p.report
	}
	if err := p.store.Wipe("instance released", time.Now()); err != nil {
		fprintf(env.Err, "warning: this machine's keeper material was not wiped: %v\n", err)
		p.report.Action = "failed"
		p.report.Reason = fmt.Sprintf("%v — delete bundle.yaml and leaf.key in %s by hand, and keep ledger.jsonl", err, p.report.Dir)
		return &p.report
	}
	p.report.Action = "wiped"
	return &p.report
}

// keepersElsewhere names every enrolled device other than this machine's
// wiped keeper. A revoked one is named too: revoke does not reach the device,
// so it still holds a bundle.
func keepersElsewhere(keepers []config.Keeper, plan *keeperPlan) []string {
	var out []string
	for _, k := range keepersNotHere(keepers, plan) {
		name := k.Device
		if k.Revoked {
			name += " (revoked)"
		}
		out = append(out, name)
	}
	return out
}

// keepersNotHere is keepers without this machine's, where plan wipes it.
func keepersNotHere(keepers []config.Keeper, plan *keeperPlan) []config.Keeper {
	var out []config.Keeper
	for _, k := range keepers {
		if plan == nil || plan.store == nil || k.Device != plan.device {
			out = append(out, k)
		}
	}
	return out
}
