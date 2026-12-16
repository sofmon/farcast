package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/keeper"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/planck"
	_ "github.com/sofmon/farcast/planck/providers" // register cloud adapters (gke)
)

type releaseCommand struct {
	assumeYes  bool
	deleteData bool

	// openProvider opens planck as the instance's writer, after the
	// retyped name or --yes (ADR 0024 M3b.10): openProviderDefault when
	// unset (ensureDefaults).
	openProvider providerOpener

	now func() time.Time // the clock the provider-log dates run from; nil = time.Now
}

// msgReleaseNothingDeleted wraps the refusals of the writer's sources, its
// storage token-source resolution and its provider open, after the
// question (ADR 0024 M3b.10, M3b.11). It says what was kept, the
// cluster that may still be billing and the instance's record, and keeps
// the refusal's words and its kind (%w). storage.Open's, BucketUsage's and
// DeleteCluster's own refusals keep their texts, and a refusal met when a
// token is minted comes inside storage.Open's "inspect the storage" wrap at
// the gate, or inside DeleteCluster's words after the status write
// (departure 11; O2). On a record an earlier release already marked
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
Usage: farcast release <instance> [flags]

Destroy a FarCast instance: tear down its cloud cluster through Planck and
remove its local state. Destructive and irreversible.

Provider, project and region come from the recorded instance — release
takes no cloud flags, only the instance name. It destroys as the instance's
writer, opened only after the retyped name or --yes: on an instance installed
with a Google-made key the installer's key in credentials.yaml, whose presence
is told by a stat before the question and which is read only after it; and on
the certificate route this machine's writer certificate, exchanged only after
the retyped name or --yes. With --yes, a recorded bucket's object count is
read as the instance's writer before anything is deleted. Otherwise it is
read before the question as the instance's reader, where 'farcast reader
grant' has verified it and granted it the bucket; where no reader may, or the
reader's count fails, it is read after the retyped name, as the writer, before
anything is deleted, and the question says it was not counted.

Flags:
  -y, --yes           Skip the confirmation prompt (required when non-interactive)
      --delete-data   Also destroy the instance's stored data

release refuses while the instance's storage bucket still holds objects.
Stored data is the one thing in FarCast that derives from nothing — a cluster
is re-provisionable and every registry image rebuilds from Git — and soft
delete is disabled on the bucket by design, so its deletion is immediate and
final. Copy it out with 'farcast storage cp' first, or pass --delete-data.

--delete-data is a scope flag, not a consent flag: --yes never implies it, so
the confirmation you click through daily cannot destroy the irreplaceable
thing. A bucket with no objects needs neither.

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

With --output json the command prints one JSON result and never prompts.`)
}

func (c *releaseCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.assumeYes, "yes", false, "skip the confirmation prompt")
	fs.BoolVar(&c.assumeYes, "y", false, "skip the confirmation prompt")
	fs.BoolVar(&c.deleteData, "delete-data", false, "also destroy the instance's stored data")
}

func (c *releaseCommand) ensureDefaults() {
	if c.openProvider == nil {
		c.openProvider = openProviderDefault
	}
}

// Run's order (ADR 0024 M3b.10, M3b.11), each step before anything the
// next one does: the record, its identity and its name; the writer's
// route, from the record alone; the writer's key, by a stat; the gate
// before the question (gateOnStoredData), which, but under --yes, reads a
// recorded bucket's object count as the instance's reader where it may
// read the bucket (N11); but under --yes, the keeper's plan and the
// reader's line; the retyped name, or --yes; then, under --yes or for a
// bucket the reader did not count, the gate as the writer (gateAsWriter),
// and under --yes the keeper's plan and the reader's line after it; and
// only then the writer's source and planck opened as the writer, the
// status write, the cluster's, the registry's and the bucket's deletes,
// the last as the writer too, and the local removal.
func (c *releaseCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) == 0 {
		return usagef("release requires an instance name")
	}
	if len(args) > 1 {
		return usagef("release takes one instance name; got %d arguments", len(args))
	}
	name := args[0]
	c.ensureDefaults()

	exists, err := env.ConfigDir.InstanceExists(name)
	if err != nil {
		return fmt.Errorf("check instance %q: %w", name, err)
	}
	if !exists {
		return fmt.Errorf("no such instance %q", name)
	}
	meta, err := env.ConfigDir.LoadInstanceMetadata(name)
	if err != nil {
		return fmt.Errorf("load instance %q: %w", name, err)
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
	if err := writerKeyHere(env.ConfigDir, name, meta); err != nil {
		return err
	}

	// The storage gate runs BEFORE the confirmation, so an operator is never
	// asked to confirm a teardown whose scope they have not been shown,
	// where its reader may count the bucket; otherwise the question says it
	// was not counted, and the writer counts it after the answer (N11).
	stored, err := c.gateOnStoredData(ctx, env, name, meta)
	if err != nil {
		return err
	}

	// The keeper's plan and the reader's line are decided before anything is
	// deleted, and shown in the question. Under --yes, which asks nothing,
	// they are decided after the writer's gate (gateAsWriter), so a gate that
	// refuses still comes before the keeper's files are read, as it does in
	// a terminal (fix round 7, M3).
	var plan *keeperPlan
	var reader *releaseReader
	if !c.assumeYes {
		plan = planKeeper(env, name, meta)
		// The reader's account outlives the instance in Google, and what to
		// delete is decided before anything is.
		reader = releaseReaderOf(name, meta)
	}

	interactive := isInteractive(env)
	ok, err := c.confirm(interactive, newPrompter(env.In, env.Err), env.Err, meta, stored, plan, reader)
	if err != nil {
		return err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
		return nil
	}

	// The writer, only now: the retyped name (ConsentAnswered) or --yes
	// (ConsentYes). planck is opened with the writer's token source for
	// cloud-platform's scopes, which serve the Container API's delete and
	// Artifact Registry's (writerSource). A refusal of either, the key's or
	// the identity store's, comes before the status write, so the record is
	// as it was, and says what was kept.
	mode := consentAsk
	if c.assumeYes {
		mode = consentYes
	}
	consent := writerConsent(mode, true)
	if stored.afterConsent {
		// The writer counts the bucket before anything is deleted: under
		// --yes, or where the reader did not count it before the question.
		if stored, err = c.gateAsWriter(ctx, env, name, meta, consent); err != nil {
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
	meta.Status = config.InstanceDeleting
	meta.UpdatedAt = time.Now().UTC()
	_ = env.ConfigDir.SaveInstanceMetadata(name, meta)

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
	err = p.DeleteCluster(dctx, ref)
	// Stopped before anything else writes to env.Err: the notice runs on its
	// own goroutine, and stopNotice returns only once that goroutine has.
	stopNotice()
	if err != nil {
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
	registry, err := deleteRegistry(ctx, p, meta)
	if err != nil {
		return fmt.Errorf("cluster destroyed but destroying the image registry %q failed: %w; the instance is kept — re-run 'farcast release %s'",
			registryRefFor(meta).Name, err, name)
	}

	// The bucket goes last of the cloud resources: it is the only one whose
	// contents cannot be rebuilt, so a failure anywhere earlier leaves the data
	// intact and the record in place for a re-run.
	bucket, err := deleteBucket(ctx, env, name, meta, consent, stored)
	if err != nil {
		return fmt.Errorf("cluster and registry destroyed but destroying the storage bucket failed: %w; the instance is kept — re-run 'farcast release %s --delete-data'", err, name)
	}

	// After every cloud resource, before local state: a failure here leaves
	// the record a re-run proves the keeper against. Nothing billable rides
	// on it, so a failure is a warning.
	keeperDone := plan.execute(env)
	elsewhere := keepersElsewhere(meta.Keepers, plan)

	if err := env.ConfigDir.RemoveInstance(name); err != nil {
		return fmt.Errorf("cloud resources destroyed but removing local state failed: %w", err)
	}

	now := time.Now
	if c.now != nil {
		now = c.now
	}
	return env.Printer.Print(releaseResult{
		Name:        name,
		Provider:    meta.Provider,
		Cluster:     meta.Cluster,
		Registry:    registry,
		Bucket:      bucket,
		DeletedData: stored.Objects,
		Keeper:      keeperDone,
		Elsewhere:   elsewhere,
		CloudLogs:   cloudLogsAfterRelease(meta, now()),
		Reader:      reader,
		Status:      "released",
	})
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
	// refuses the record, or when the reader is on the certificate route
	// (msgReaderOnCertificateRoute). release never refuses on it.
	Unprintable string `json:"unprintable,omitempty"`

	project string // for the human rendering of the binding command
}

// msgReaderOnCertificateRoute is what release says of a reader on the
// certificate route (ADR 0024 M3b.7): its account, its pool and its
// providers stay in Google, and the teardown that removes them is printed
// from M3b.13. It names no drawn ID and no email.
const msgReaderOnCertificateRoute = "instance %q's reader on the certificate route, with its account, its pool and its providers, stays in Google; release prints their teardown from M3b.13"

// releaseReaderOf is what release says about the instance's reader, or nil
// when none is recorded. A reader on the certificate route is said in
// msgReaderOnCertificateRoute's words, never as M2's two Cloud Shell lines,
// which would name its drawn account and leave its pool and providers.
func releaseReaderOf(name string, meta *config.InstanceMetadata) *releaseReader {
	if routeOf(meta, config.RoleReader) == config.RouteCertificate {
		return &releaseReader{Unprintable: fmt.Sprintf(msgReaderOnCertificateRoute, name)}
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
func cloudLogsAfterRelease(meta *config.InstanceMetadata, now time.Time) *releaseCloudLogs {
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

// releaseStorage is what release knows of a recorded bucket's contents
// when it asks (ADR 0024 M3b.11, N11): the count, the gate's, or none yet.
// uncounted is why a recorded bucket was not counted before the question,
// "" when it was, or under --yes, which asks nothing; afterConsent is set
// when the writer counts it after the answer (gateAsWriter): under --yes,
// or uncounted.
type releaseStorage struct {
	datasphere.Usage
	uncounted    string
	afterConsent bool
	// writer is the writer's session gateAsWriter counted the bucket in,
	// which deleteBucket deletes it through, so the writer's storage is
	// opened once; gone is set when gateAsWriter found the bucket already
	// gone, and there is nothing to delete.
	writer *storage.Session
	gone   bool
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
const (
	msgReleaseReaderFailed       = "Note: instance %q's reader could not count gs://%s (%s); the writer counts it after your answer."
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
//   - under --yes it reads nothing: the writer counts the bucket after the
//     confirm, which returns at once (gateAsWriter);
//   - where the instance's reader may not read the bucket (bucketReadable,
//     or a state that cannot be told), it reads nothing, and the question
//     says the bucket was not counted;
//   - otherwise the reader counts it (storageReadSource). A bucket gone is
//     the note, and nothing to gate on; a count of objects with no
//     --delete-data refuses; any other failure of the reader's source, its
//     open or its count is a note (msgReleaseReaderFailed), and the bucket
//     is left to the writer after the answer, as an uncounted one is.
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
		return releaseStorage{afterConsent: true}, nil
	}
	state, err := bucketReadable(env, meta)
	if err != nil {
		state = err.Error()
	}
	if state != "" {
		return releaseStorage{uncounted: fmt.Sprintf(msgReleaseReaderMayNotRead, output.ErrorText(shownState(state))), afterConsent: true}, nil
	}

	usage, err := c.countAsReader(ctx, env, name, meta)
	switch {
	case errors.Is(err, datasphere.ErrBucketNotFound):
		// The bucket is already gone — a partial earlier release, or someone
		// deleted it in the console. There is nothing to gate on, and refusing
		// here would let a free, absent bucket permanently block the teardown of
		// the billable cluster beside it.
		fprintf(env.Err, "Note: the recorded storage bucket %s no longer exists; nothing to delete.\n", meta.Storage.Bucket)
		return releaseStorage{}, nil
	case err != nil:
		fprintf(env.Err, msgReleaseReaderFailed+"\n", name, meta.Storage.Bucket, output.ErrorText(err.Error()))
		return releaseStorage{uncounted: msgReleaseReaderCountFailed, afterConsent: true}, nil
	}
	if err := c.refuseStoredData(name, meta, usage); err != nil {
		return releaseStorage{}, err
	}
	return releaseStorage{Usage: usage}, nil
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
// under --yes or for a bucket the reader did not count, made as the
// instance's writer with the release's consent, before the writer's source
// and planck are opened and before the status write, so a refusal here
// deletes nothing and leaves the record as it was: the writer's source and
// its token source, each refusal wrapped in what was kept
// (releaseNothingDeleted); its open, with no keyring and no mint, a bucket
// gone being the note and nothing to gate on, any other failure in its own
// words; its count; and a count of objects with no --delete-data, the
// usage refusal.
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
		fprintf(env.Err, "Note: the recorded storage bucket %s no longer exists; nothing to delete.\n", meta.Storage.Bucket)
		return releaseStorage{gone: true}, nil
	}
	if err != nil {
		return releaseStorage{}, fmt.Errorf("inspect the storage for %q: %w; re-run once it can be reached, or the bucket may be left behind", name, err)
	}
	usage, err := datasphere.BucketUsage(ctx, session.Provider, session.Bucket)
	if err != nil {
		return releaseStorage{}, fmt.Errorf("count the stored objects for %q: %w; re-run once it can be reached", name, err)
	}
	if err := c.refuseStoredData(name, meta, usage); err != nil {
		return releaseStorage{}, err
	}
	return releaseStorage{Usage: usage, writer: session}, nil
}

// refuseStoredData is the gate's refusal of a bucket that holds objects,
// without --delete-data: a usage error naming the count, the bytes and the
// bucket, and how to copy the data out. A bucket with none, or --delete-data,
// passes.
func (c *releaseCommand) refuseStoredData(name string, meta *config.InstanceMetadata, usage datasphere.Usage) error {
	if usage.Objects == 0 || c.deleteData {
		return nil
	}
	return usagef("%q still holds %d object(s) (%s) in storage bucket %s.\n"+
		"Stored data derives from nothing and soft delete is disabled on this bucket, so deleting it is immediate and final.\n"+
		"Copy it out first with 'farcast storage cp -r %s: <dir>', or pass --delete-data to destroy it with the instance.",
		name, usage.Objects, humanBytes(usage.StoredBytes), meta.Storage.Bucket, name)
}

// deleteBucket destroys the instance's storage bucket. An instance that never
// had one, or whose bucket the writer's gate found gone, has nothing to
// delete. The delete is the writer's (ADR 0024 M3b.10), through the session
// the writer's gate counted the bucket in (ADR 0024 M3b.11), or else opened
// with the release's consent for Cloud Storage's scopes
// (openStorageWriter), with no keyring.
func deleteBucket(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata, consent roleConsent, stored releaseStorage) (string, error) {
	if meta.Storage == nil || meta.Storage.Bucket == "" || stored.gone {
		return "", nil
	}
	session := stored.writer
	if session != nil {
		return deleteBucketIn(ctx, env, name, session)
	}
	session, err := openStorageWriter(ctx, env, meta, consent, storage.Options{WithoutKeyring: true})
	if errors.Is(err, datasphere.ErrBucketNotFound) {
		// Already gone. Teardown is idempotent by design, and a release must
		// always be safe to repeat.
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return deleteBucketIn(ctx, env, name, session)
}

// deleteBucketIn deletes session's bucket, warning of a retention the cloud
// forced, and gives its name.
func deleteBucketIn(ctx context.Context, env *Env, name string, session *storage.Session) (string, error) {
	ref := datasphere.BucketRef{Name: session.Bucket, Location: session.Location, Instance: name}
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
func (c *releaseCommand) confirm(interactive bool, p *prompter, errw io.Writer, meta *config.InstanceMetadata, stored releaseStorage, plan *keeperPlan, reader *releaseReader) (bool, error) {
	if c.assumeYes {
		return true, nil
	}
	if !interactive {
		return false, usagef("refusing to destroy %q without confirmation; pass --yes", meta.Name)
	}
	printReleaseSummary(errw, meta)
	switch {
	case stored.uncounted != "" && meta.Storage != nil:
		after := msgReleaseUncountedStops
		if c.deleteData {
			after = msgReleaseUncountedDestroyed
		}
		fprintf(errw, msgReleaseStorageUncounted+"\n", meta.Storage.Bucket, stored.uncounted, after)
	case stored.Objects > 0:
		fprintf(errw, "  storage:     %s (%d objects, %s) — PERMANENTLY UNREADABLE after this\n",
			meta.Storage.Bucket, stored.Objects, humanBytes(stored.StoredBytes))
	}
	if plan != nil && plan.store != nil {
		fprintf(errw, "  keeper:      this machine's bundle and leaf key for %q — its ledger is kept\n", meta.Name)
	}
	if others := keepersElsewhere(meta.Keepers, plan); len(others) > 0 {
		fprintf(errw, "  keepers:     %d other device(s) hold this instance's bundle; release cannot reach them\n", len(others))
	}
	if reader != nil {
		fprintf(errw, "  reader:      %s\n", reader.gateLine())
	}
	typed, err := p.line(fmt.Sprintf("Retype the instance name %q to confirm destruction", meta.Name))
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(typed) == meta.Name, nil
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

type releaseResult struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Cluster  string `json:"cluster"`
	Registry string `json:"registry,omitempty"`
	Bucket   string `json:"bucket,omitempty"`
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
	// when one was recorded.
	Reader *releaseReader `json:"reader,omitempty"`
	Status string         `json:"status"`
}

func (r releaseResult) Human(w io.Writer) error {
	fprintf(w, "✓ instance %q released\n", r.Name)
	fprintf(w, "  provider:    %s\n", r.Provider)
	fprintf(w, "  cluster:     %s (deleted)\n", r.Cluster)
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
	return nil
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
	for _, k := range keepers {
		if plan != nil && plan.store != nil && k.Device == plan.device {
			continue
		}
		name := k.Device
		if k.Revoked {
			name += " (revoked)"
		}
		out = append(out, name)
	}
	return out
}
