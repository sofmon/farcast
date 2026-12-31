package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
)

// release --plan and --confirm (the install wizard's design, §5.11, its step
// W7). They are two more ways to answer release's question, for the FarSight
// app, which has no terminal to show it in. The terminal's retyped name and
// --yes are as they were.
//
// The plan is made from the record, this machine's files by stats, and one
// read of the cloud: whether the bucket holds data, as the instance's reader.
// It opens no writer and says nothing on stderr. --confirm makes it again,
// and only what it still says is done, in destroy's order.

// msgReleaseYes refuses a release with no terminal and no answer: the
// instance.
const msgReleaseYes = "refusing to destroy %q without confirmation; pass --yes" + consentSuffix

// msgReleaseHoldsData is the block of a plan whose bucket holds data where
// --delete-data was not given: the instance, the bucket, the instance. It
// names no count: a plan binds none (plan.StoredDataFact).
const msgReleaseHoldsData = "%q still holds data in storage bucket %s. " +
	"Stored data derives from nothing and soft delete is disabled on this bucket, so deleting it is immediate and final. " +
	"Copy it out first with 'farcast storage cp -r %s: <dir>', or pass --delete-data to destroy it with the instance"

// msgReleaseRecordChanged is a --confirm whose plan is no longer what the
// record and this machine's files say, found before the first delete: the
// instance.
const msgReleaseRecordChanged = "release of %q stopped before this run deleted anything: the instance's record, or this machine's files for it, " +
	"changed after the plan was compared"

// msgReleaseBucketChanged is a --confirm whose writer found in the bucket what
// the plan said was not there: the instance and the bucket.
const msgReleaseBucketChanged = "release of %q stopped before this run deleted anything: its storage bucket %s " +
	"is no longer as the plan says, empty or gone"

// The notices of release's plan: what the facts cannot say. None names an
// account, an email or a date, so a plan holds for as long as what it says is
// true. msgReleasePlanNoBucket is a keyring with no recorded bucket: the
// instance twice.
const (
	msgReleasePlanBegun = "An earlier release of this instance began and did not finish, so some of its cloud resources may already be deleted: " +
		"this one deletes what is left."
	msgReleasePlanBilling = "The cluster bills until the cloud reports it gone. release waits for that, up to 15 minutes, " +
		"and the cloud carries on with the delete if release stops waiting."
	msgReleasePlanProjectGiven = "The project stays: the instance's setup did not make it, and release does not remove it."
	msgReleasePlanProjectMade  = "The project the instance's setup made stays: release does not remove it."
	msgReleasePlanReader       = "The reader's service account, made when 'farcast reader init' was run, stays in Google, and any key uploaded for it with it: " +
		"release's result says how to delete it."
	msgReleasePlanNoBucket = "%q has a storage keyring but no recorded bucket, so its bucket cannot be found or deleted, and once the keyring is erased " +
		"nothing can read what it holds. Look for a bucket named farcast-%s-* in the cloud console first."
	msgReleasePlanLogsUnknown = "Whatever the provider logged or measured about this instance is kept by it, and release cannot remove it."
	msgReleasePlanLogs        = "The provider keeps what it logged and measured about this instance, and release cannot remove it: its audit log of writes to the " +
		"cluster's API, every Pod's spec among them, for %d days from each write, and its system logs and events for %d days by default%s."
	msgReleasePlanMetrics      = ", and its metrics about the instance's Pods for %d months from each sample"
	msgReleasePlanWorkloadLogs = " This instance was not verified as system-only logging: its applications' output may be among them."
	msgReleasePlanGone         = "An earlier release deleted this instance's cloud resources and stopped before it finished on this machine: " +
		"nothing is left to delete in the cloud, and no cloud API is called."
	// An install that stopped before it asked for a cluster: the cluster's
	// name, where its hand-off is still to be finished; and nothing, where an
	// earlier release did that and stopped after it.
	msgReleasePlanHandOff = "This instance's install stopped before it asked for a cluster, so nothing is deleted in the cloud, and no cloud API is called: " +
		"a cluster named %s, if one is there, is not this instance's and stays. " +
		"This machine finishes the instance's record first, and then erases what this plan names."
	msgReleasePlanNeverAsked = "An earlier release of this instance stopped before it finished on this machine. The instance's install never asked for a cluster: " +
		"nothing was deleted in the cloud, nothing is left to delete there, and no cloud API is called."
)

// releaseStep is what a release decided before its consent, for destroy.
type releaseStep struct {
	stored   releaseStorage
	plan     *keeperPlan
	reader   *releaseReader
	teardown *releaseTeardown
	// finishing is that an earlier release did the cloud part (branch F of
	// Run), and handOff that the install that recorded the instance stopped in
	// its hand-off (handOffUnfinished), so that there is no cloud part.
	finishing, handOff bool
	// unchanged refuses just before the status write if the confirmed plan, or
	// what the question was about, is no longer the instance's. It is nil under
	// --yes, and for the question of a hand-off, which endHandOff looks at.
	unchanged func() error
}

// local reports whether the release has no part in the cloud: it opens no
// writer, reads no bucket, and deletes nothing but this machine's files.
func (s releaseStep) local() bool { return s.finishing || s.handOff }

// neverAsked reports whether the release takes the instance that meta records
// for one whose install never asked for a cluster: now, or as an earlier
// release found and marked it.
func (s releaseStep) neverAsked(meta *config.InstanceMetadata) bool {
	return s.handOff || s.finishing && meta.ClusterNeverAsked
}

// releaseStepOf is a release of instance name as far as its record and the
// entry beside it tell: whether it has a part in the cloud, and why not. Its
// error is a record that no release goes on from (handOffUnfinished).
func releaseStepOf(dir config.Dir, name string, meta *config.InstanceMetadata) (releaseStep, error) {
	handOff, err := handOffUnfinished(dir, name, meta)
	if err != nil {
		return releaseStep{}, err
	}
	return releaseStep{finishing: releaseFinishing(meta), handOff: handOff}, nil
}

// planned is release under --plan or --confirm, once its record is loaded and
// checked.
func (c *releaseCommand) planned(ctx context.Context, env *Env, mode consentMode, digest, name string, meta *config.InstanceMetadata, step releaseStep) error {
	var err error
	if step.teardown, err = releaseTeardownOf(name, meta); err != nil {
		return err
	}
	checked := env.Events.checking(mode)
	var found plan.StoredDataFact
	if !step.local() {
		if found, err = c.storedDataAsReader(ctx, env, name, meta); err != nil {
			return err
		}
		step.plan = planKeeper(env, name, meta)
	}
	b, err := c.releaseBound(env, name, meta, step, found)
	if err != nil {
		return err
	}
	if mode == consentPlan {
		return printPlan(env, b, c.clock()())
	}
	if err := checked(confirmPlan(b, digest)); err != nil {
		return err
	}
	printNotices(env.Err, b)

	step.reader = releaseReaderOf(name, meta)
	if !step.local() {
		// What the plan said of the bucket, for the writer's count after it: the
		// plan's answer is a moment old.
		step.stored.gone = found.State == plan.StoredGone
		step.stored.nothing = step.stored.gone || found.State == plan.StoredEmpty
	}
	if !step.finishing {
		step.unchanged = func() error { return c.stillPlanned(env, digest, name, meta, found) }
	}
	return c.destroy(ctx, env, mode, name, meta, step)
}

// stillPlanned makes the confirmed plan once more, from the record and this
// machine's files as they are now, and refuses with plan_changed if it is
// another. A save of the record alone would not tell: it merges what another
// command wrote meanwhile (config's SaveInstanceMetadata), so a bucket or a
// keeper recorded since the plan would go unsaid. The bucket is not read
// again: the writer just counted the one the plan named, and was held to the
// plan's word of it (stillToldOf), and a record that names another is refused.
func (c *releaseCommand) stillPlanned(env *Env, digest, name string, meta *config.InstanceMetadata, found plan.StoredDataFact) error {
	now, err := loadRecord(env.ConfigDir, name)
	if err != nil {
		return releaseNothingDeleted(name, meta, err)
	}
	teardown, err := releaseTeardownOf(name, now)
	if err != nil {
		return err
	}
	if recordedBucket(now) != found.Bucket {
		return changedAfterPlan(consentConfirm, fmt.Sprintf(msgReleaseRecordChanged, name))
	}
	step, err := releaseStepOf(env.ConfigDir, name, now)
	if err != nil {
		return err
	}
	step.teardown = teardown
	if !step.local() {
		step.plan = planKeeper(env, name, now)
	}
	b, err := c.releaseBound(env, name, now, step, found)
	if err != nil {
		return releaseNothingDeleted(name, meta, err)
	}
	switch got, err := boundDigest(b); {
	case err != nil:
		return releaseNothingDeleted(name, meta, err)
	case got != digest:
		return changedAfterPlan(consentConfirm, fmt.Sprintf(msgReleaseRecordChanged, name))
	}
	return nil
}

// recordedBucket is the bucket meta names, or "" for none.
func recordedBucket(meta *config.InstanceMetadata) string {
	if meta.Storage == nil {
		return ""
	}
	return meta.Storage.Bucket
}

// storedDataAsReader is what the instance's reader finds in the recorded
// bucket, as a fact: gateOnStoredData's read, with nothing said on stderr and
// no refusal. A reader that may not read it, or whose count failed, is
// not_counted: it never blocks the release of a cluster that bills. Only a
// command that was stopped is an error.
func (c *releaseCommand) storedDataAsReader(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata) (plan.StoredDataFact, error) {
	f := plan.StoredDataFact{Type: plan.TypeStoredData, Bucket: recordedBucket(meta), State: plan.StoredNone}
	if f.Bucket == "" {
		return f, nil
	}
	if state, err := bucketReadable(env, meta); err != nil || state != "" {
		f.State, f.Reason = plan.StoredNotCounted, plan.UncountedNotGranted
		return f, nil
	}
	usage, err := c.countAsReader(ctx, env, name, meta)
	switch {
	case ctx.Err() != nil:
		return f, ctx.Err()
	case errors.Is(err, datasphere.ErrBucketNotFound):
		f.State = plan.StoredGone
	case err != nil:
		f.State, f.Reason = plan.StoredNotCounted, plan.UncountedReaderFailed
	case usage.Objects > 0:
		f.State = plan.StoredHoldsData
	default:
		f.State = plan.StoredEmpty
	}
	return f, nil
}

// releaseBound is release's plan: pure of the cloud, from the record, this
// machine's files by stats, step's teardown and keeper, and what the reader
// found. A blocked plan carries no facts. A finish is a plan of its own: what
// it erases, the block it prints, and that the cloud part is done. So is the
// release of an install whose hand-off stopped, which had no cloud part.
func (c *releaseCommand) releaseBound(env *Env, name string, meta *config.InstanceMetadata, step releaseStep, found plan.StoredDataFact) (plan.Bound, error) {
	b := newBound("release", meta, "none", "")
	b.Options = []plan.Option{{Flag: "delete-data", Value: strconv.FormatBool(c.deleteData)}}
	if !step.local() {
		if b.Blocked = c.releaseBlocks(env, name, meta, found); len(b.Blocked) > 0 {
			return b, nil
		}
	}
	items, err := releaseErases(env.ConfigDir, name, meta, step)
	if err != nil {
		return plan.Bound{}, err
	}
	erase := plan.EraseFact{Type: plan.TypeErase, Items: items}
	if step.local() {
		b.Facts = []plan.Fact{erase, releaseTeardownFact(meta, step.teardown)}
		for _, text := range localNotices(name, meta, step) {
			b.Facts = append(b.Facts, noticeFact(text))
		}
		return b, nil
	}
	b.Facts = []plan.Fact{
		plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudContainer, Action: plan.CloudDeleteCluster, Target: meta.Cluster},
		// Named where the record names no registry too: release tries it all
		// the same, under the name the instance's would have.
		plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudArtifactRegistry, Action: plan.CloudDeleteRepository, Target: registryTarget(meta)},
	}
	if found.State != plan.StoredNone && found.State != plan.StoredGone {
		b.Facts = append(b.Facts, plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudStorage, Action: plan.CloudDeleteBucket, Target: "gs://" + found.Bucket})
	}
	b.Facts = append(b.Facts, found, keepersFact(meta.Keepers, step.plan), erase, releaseTeardownFact(meta, step.teardown))
	for _, text := range releaseNotices(env, name, meta, step.teardown) {
		b.Facts = append(b.Facts, noticeFact(text))
	}
	return withIdentityRoute(b, meta), nil
}

// releaseBlocks is what --confirm would refuse of the plan: a writer this
// machine cannot open, told without opening it, since its deletes would
// fail after the consent; and data nobody agreed to lose.
func (c *releaseCommand) releaseBlocks(env *Env, name string, meta *config.InstanceMetadata, found plan.StoredDataFact) []plan.Block {
	var blocks []plan.Block
	err := googleWriterRefused(name, meta)
	if err == nil {
		err = writerKeyHere(env.ConfigDir, name, meta)
	}
	if err == nil {
		err = writerAnchorEnded(name, meta, c.clock()())
	}
	if err != nil {
		blocks = append(blocks, blockOf(err))
	}
	if found.State == plan.StoredHoldsData && !c.deleteData {
		blocks = append(blocks, plan.Block{Kind: kindBucketHoldsData, Message: fmt.Sprintf(msgReleaseHoldsData, name, found.Bucket, name)})
	}
	return blocks
}

// keepersFact is what release does with the instance's keepers: p is this
// machine's (planKeeper), nil for none.
func keepersFact(keepers []config.Keeper, p *keeperPlan) plan.KeepersFact {
	f := plan.KeepersFact{Type: plan.TypeKeepers, Here: plan.KeeperNone, Elsewhere: []plan.KeeperDevice{}}
	switch {
	case p == nil:
	case p.store != nil:
		f.Here = plan.KeeperWipe
	case p.report.Action == "kept":
		f.Here = plan.KeeperKeep
	default:
		f.Here = plan.KeeperUntouched
	}
	for _, k := range keepersNotHere(keepers, p) {
		f.Elsewhere = append(f.Elsewhere, plan.KeeperDevice{Device: k.Device, Revoked: k.Revoked})
	}
	return f
}

// releaseErases is what release erases of instance name on this machine, in
// the order plan's Erase* constants have, told by stats alone. The instance's
// directory goes whole; these are the things in it that cannot be made again.
// The keys of a hand-off that stopped are named the same whether they have
// moved into that directory yet or not.
func releaseErases(dir config.Dir, name string, meta *config.InstanceMetadata, step releaseStep) ([]string, error) {
	var items []string
	reader, writer := roleKeysToErase(dir, name, meta)
	staged := false
	if step.handOff {
		pending, err := pendingKeysToErase(dir, name)
		if err != nil {
			return nil, err
		}
		reader, writer, staged = reader || pending.reader, writer || pending.writer, pending.staged
	}
	if reader {
		items = append(items, plan.EraseReaderKeys)
	}
	if writer {
		items = append(items, plan.EraseWriterKeys)
	}
	switch ok, err := installerKeyHere(dir, name); {
	case err != nil:
		return nil, err
	case ok || staged:
		items = append(items, plan.EraseGoogleMadeKey)
	}
	for _, f := range []struct {
		item, file string
		exists     func(string) (bool, error)
	}{
		{plan.EraseUploadedReaderKey, "reader.key", dir.ReaderKeyExists},
		{plan.EraseUploadedReaderKey, "reader.key.next", dir.NextReaderKeyExists},
		{plan.EraseStorageKeys, "keys.yaml", dir.InstanceKeyringExists},
		{plan.EraseTunnelKeys, "fatline", dir.InstanceMTLSExists},
		{plan.EraseTunnelKeys, "fatline", dir.InstanceCAKeyExists},
	} {
		ok, err := f.exists(name)
		if err != nil {
			return nil, statRefused(name, f.file, err)
		}
		if ok && !slices.Contains(items, f.item) {
			items = append(items, f.item)
		}
	}
	if files, err := dir.PublicKeys(name); err != nil {
		return nil, statRefused(name, "concourse", err)
	} else if len(files) > 0 {
		items = append(items, plan.EraseAccountKeys)
	}
	if p := step.plan; p != nil && p.store != nil {
		items = append(items, plan.EraseKeeperBundle)
	}
	return append(items, plan.EraseInstanceRecord), nil
}

// releaseTeardownFact is the teardown block t by its SHA-256, or why there is
// none. The block itself is left out on purpose (plan.TeardownNotRecorded's
// comment): only release's result holds it.
func releaseTeardownFact(meta *config.InstanceMetadata, t *releaseTeardown) plan.TeardownFact {
	f := plan.TeardownFact{Type: plan.TypeTeardown, None: plan.TeardownNotRecorded, ProjectOrigin: releaseProjectOrigin(meta)}
	if t != nil {
		f.SHA256, f.None = t.SHA256, ""
	}
	return f
}

// releaseNotices is what release's plan says beside its facts, in the order
// it is printed.
func releaseNotices(env *Env, name string, meta *config.InstanceMetadata, teardown *releaseTeardown) []string {
	var out []string
	if meta.Status == config.InstanceDeleting {
		out = append(out, msgReleasePlanBegun)
	}
	out = append(out, msgReleasePlanBilling)
	if recordedBucket(meta) == "" && keyringHeld(env, name) {
		out = append(out, fmt.Sprintf(msgReleasePlanNoBucket, name, name))
	}
	if teardown != nil {
		out = append(out, teardown.gateLine(name, false)) // it names a project the setup made
	}
	out = append(out, projectNotice(meta, teardown)...)
	if releaseReaderOf(name, meta) != nil {
		out = append(out, msgReleasePlanReader)
	}
	return append(out, releaseLogsNotice(meta))
}

// projectNotice is that the instance's project stays, where the teardown's
// notice does not say so already.
func projectNotice(meta *config.InstanceMetadata, teardown *releaseTeardown) []string {
	switch {
	case releaseProjectOrigin(meta) == projectGiven:
		return []string{msgReleasePlanProjectGiven}
	case teardown == nil:
		return []string{msgReleasePlanProjectMade}
	}
	return nil
}

// localNotices is what the plan of a release with no part in the cloud says
// beside its facts: of a finish, what an earlier release did; of a hand-off
// that stopped, that no cluster was asked for, and what stays in Google.
func localNotices(name string, meta *config.InstanceMetadata, step releaseStep) []string {
	switch {
	case !step.handOff && meta.ClusterNeverAsked:
		return []string{msgReleasePlanNeverAsked}
	case !step.handOff:
		return []string{msgReleasePlanGone}
	}
	out := []string{fmt.Sprintf(msgReleasePlanHandOff, meta.Cluster)}
	if step.teardown != nil {
		out = append(out, step.teardown.gateLine(name, true))
	}
	return append(append(out, projectNotice(meta, step.teardown)...), msgReleasePlanLogsUnknown)
}

// releaseLogsNotice is what the provider keeps of the instance, by how long:
// the result, which is printed when the deletes are done, gives the dates.
func releaseLogsNotice(meta *config.InstanceMetadata) string {
	text := msgReleasePlanLogsUnknown
	if ret, ok := providerLogRetention[meta.Provider]; ok {
		metrics := ""
		if ret.metricsMonths > 0 {
			metrics = fmt.Sprintf(msgReleasePlanMetrics, ret.metricsMonths)
		}
		text = fmt.Sprintf(msgReleasePlanLogs, int(ret.audit.Hours()/24), int(ret.system.Hours()/24), metrics)
	}
	if meta.CloudLogging != config.CloudLoggingSystem {
		text += msgReleasePlanWorkloadLogs
	}
	return text
}

// planFactLines is one fact of the plan b in the command's words: factLines',
// but for release's own facts, and for its teardown and its erase, which
// factLines words for a pending install.
func planFactLines(b plan.Bound, f plan.Fact, keys map[string]string, minted string) []string {
	if b.Command == "release" {
		deleteData := slices.Contains(b.Options, plan.Option{Flag: "delete-data", Value: "true"})
		switch f := factValue(f).(type) {
		case plan.StoredDataFact:
			return []string{storedDataLine(f, deleteData)}
		case plan.KeepersFact:
			return keepersLines(f, b.Instance)
		case plan.TeardownFact:
			return releaseTeardownLines(f)
		case plan.EraseFact:
			return []string{releaseEraseLine(f)}
		}
	}
	return factLines(f, keys, minted, b.Instance)
}

// storedDataLine is the stored_data fact: the bucket, what it holds, and what
// becomes of it.
func storedDataLine(f plan.StoredDataFact, deleteData bool) string {
	bucket, state := terminalText(f.Bucket), terminalText(f.State)
	if f.Reason != "" {
		state += ", " + terminalText(f.Reason)
	}
	fate := "the writer counts it before anything is deleted, and release stops, deleting nothing, if it holds objects"
	if deleteData {
		fate = "it is destroyed whatever it holds, and what it held is permanently unreadable"
	}
	switch f.State {
	case plan.StoredNone:
		return strings.TrimSpace(fmt.Sprintf("stored data: %s, the record names no storage bucket %s", state, bucket))
	case plan.StoredEmpty:
		return fmt.Sprintf("stored data: %s holds nothing (%s)", bucket, state)
	case plan.StoredHoldsData:
		return fmt.Sprintf("stored data: %s holds data (%s), which is destroyed with the instance and permanently unreadable after that", bucket, state)
	case plan.StoredGone:
		return fmt.Sprintf("stored data: %s is no longer there (%s), so there is nothing to delete", bucket, state)
	case plan.StoredNotCounted:
		return fmt.Sprintf("stored data: %s was not counted (%s): %s", bucket, state, fate)
	}
	return fmt.Sprintf("stored data: %s (%s)", bucket, state)
}

// keepersLines is the keepers fact: the one on this machine, and the devices
// release cannot reach.
func keepersLines(f plan.KeepersFact, instance string) []string {
	here := terminalText(f.Here)
	switch f.Here {
	case plan.KeeperWipe:
		here += ", its bundle and leaf key are wiped and its ledger is kept"
	case plan.KeeperKeep:
		here += ", a bucket release could not find may hold data only its bundle opens"
	case plan.KeeperUntouched:
		here += ", nothing proves that it is this instance's"
	}
	if len(f.Elsewhere) == 0 {
		return []string{"keeper on this machine: " + here, "keepers on other devices: none"}
	}
	names := make([]string, len(f.Elsewhere))
	for i, k := range f.Elsewhere {
		names[i] = terminalText(k.Device)
		if k.Revoked {
			names[i] += " (revoked)"
		}
	}
	return []string{
		"keeper on this machine: " + here,
		fmt.Sprintf("keepers on other devices: %s; release cannot reach them, and each holds this instance's bundle until "+
			"'farcast keeper uninstall %s' is run on it", strings.Join(names, ", "), terminalText(instance)),
	}
}

// releaseTeardownLines is release's teardown fact: the block by its hash, and
// when it is printed. Unlike an abandon's it is never printed first. A field
// release never sets would still show, as JSON.
func releaseTeardownLines(f plan.TeardownFact) []string {
	if f.Block != "" || f.Partial {
		return fallbackLines(f)
	}
	var lines []string
	if f.None != "" {
		why := ""
		if f.None == plan.TeardownNotRecorded {
			why = ": the record names nothing a setup made in Google"
		}
		lines = append(lines, fmt.Sprintf("teardown: none (%s)%s", terminalText(f.None), why))
	}
	if f.None == "" || f.SHA256 != "" {
		lines = append(lines,
			fmt.Sprintf("teardown: a block, sha256 %s, which release prints once everything in the cloud is gone", terminalText(f.SHA256)),
			"  it is not shown before that: pasted first, it would remove the account that deletes the cluster")
	}
	switch f.ProjectOrigin {
	case projectGiven:
		lines = append(lines, "  project: given (its setup did not make it)")
	case projectFromSetup:
		lines = append(lines, "  project: setup (its setup made it, and no block removes it)")
	default:
		lines = append(lines, "  project: "+terminalText(f.ProjectOrigin))
	}
	return lines
}

// releaseEraseLine is release's erase fact: each thing by what it is and its
// word. It has no state, a pending install's.
func releaseEraseLine(f plan.EraseFact) string {
	what := map[string]string{
		plan.EraseReaderKeys:        "the reader's keys and certificates",
		plan.EraseWriterKeys:        "the writer's keys and certificates",
		plan.EraseGoogleMadeKey:     "farcast's copy of the key Google made",
		plan.EraseUploadedReaderKey: "the reader's uploaded key",
		plan.EraseStorageKeys:       "the storage keys, which alone open its stored data",
		plan.EraseTunnelKeys:        "its certificate authority and the tunnel's keys",
		plan.EraseAccountKeys:       "the keys of its account at the certificate authority, in concourse/",
		plan.EraseKeeperBundle:      "this machine's keeper's bundle and leaf key",
		plan.EraseInstanceRecord:    "the instance's record",
	}
	items := make([]string, len(f.Items))
	for i, item := range f.Items {
		items[i] = terminalText(item)
		if words := what[item]; words != "" {
			items[i] = words + " (" + items[i] + ")"
		}
	}
	line := "erase, on this machine, once everything in the cloud is gone: " + strings.Join(items, "; ")
	if f.State != "" {
		line += "; state " + terminalText(f.State)
	}
	return line
}
