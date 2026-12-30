package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/planck/translate"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// How something public is closed (ADR 0026 decision 9,
// docs/design/concourse-publish-design.md, "rm").

// publicWriter is what the commands of 'farcast publish' write through. What
// they read after the consent they read through it too.
type publicWriter interface {
	publicReader
	Apply(ctx context.Context, manifest []byte) error
	ApplyAt(ctx context.Context, manifest []byte, resourceVersion string) error
	GetMeta(ctx context.Context, k kube.Kind, namespace, name string) (kube.Object, error)
	DeleteSecret(ctx context.Context, namespace, name, uid string) error
	RolloutStatus(ctx context.Context, namespace, name string, timeout time.Duration) error
	CreateMissing(ctx context.Context, manifest []byte) (made bool, err error)
	CreateMissingConfigMap(ctx context.Context, manifest []byte) (made bool, err error)
	WaitExternalIP(ctx context.Context, namespace, name string, timeout time.Duration) (string, error)
	ReadyPod(ctx context.Context, namespace, deployment string) (cluster.PodVersion, bool, error)
}

var _ publicWriter = (*cluster.Client)(nil)

// publishWriterDefault opens the instance's writer, with the consent that the
// ref carries. A variable, as publishReaderDefault is.
var publishWriterDefault = func(r clusterRef) (publicWriter, error) {
	cl, err := openWriter(r)
	if err != nil {
		return nil, err
	}
	return cl, nil
}

const (
	// publicWait is how long a command waits until a part in the cluster has
	// seen what it wrote, and publicPoll how often it looks. The renewer looks
	// every minute, and Kubernetes may need another one to bring it the record.
	publicWait = 5 * time.Minute
	publicPoll = 5 * time.Second

	// recordTries is how often a document is read and written anew because
	// somebody else wrote it in between.
	recordTries = 5
)

// appAt is where an application is.
type appAt struct{ namespace, app string }

func (a appAt) String() string { return a.namespace + "/" + a.app }

// The words of a closing that did not get through.
const (
	msgRecordUnknown = "write the instance's route record: %w. The record could not be read again either, so nobody knows whether it was written. 'farcast publish check %s' says what is open"
	msgRecordLate    = "write the instance's route record: %w. The record is as it was, and the write may still come through. 'farcast publish check %s' says what is open"
	msgRecordCovered = "write the instance's route record: %w. Another command wrote the record at the same moment, so nobody knows whether this write came through. 'farcast publish check %s' says what is open"
	msgRecordMoved   = "another 'farcast publish' changed the route record of instance %q in the meantime, so this one stopped"
	msgRecordBusy    = "the route record of instance %q was changed by somebody else each time that farcast wrote it"
	// msgRecordRemedy is what is wrong with the record, and the instance.
	msgRecordRemedy = "%w. 'farcast publish rm %s --everything' closes everything public and writes a new record"

	msgNotSeen = "the certificate renewer has not seen the change after %d minutes, so nobody knows whether a certificate of %s still has to be revoked. " +
		"Its Secret and the renewer stay until that is known"
	msgNotRevoked = "a certificate of %s still has to be revoked after %d minutes. Its Secret, which names it, and the renewer stay until that is done"
	msgDoorStays  = "the app's door stays in %s: %w"
	msgStaysShut  = "visitors are kept out of %s, and a hostname leads there: %w. Close that hostname with 'farcast publish rm', and then open it again with 'farcast publish add'"
)

// errRecordMoved ends a command whose route record another one has written.
var errRecordMoved = errors.New("the route record moved")

// closing takes what is public on an instance down, as far as the route record
// says so.
//
// It works towards a state and does not undo a list of changes. So it can be run
// again after a stop, and it leaves alone what is in that state already. A write
// that fails does not keep it from the others that do not depend on it.
type closing struct {
	cl    publicWriter
	meta  *config.InstanceMetadata
	say   func(format string, a ...any)
	now   func() time.Time
	sleep func(context.Context, time.Duration) error

	// entrance is the visitors' entrance as it was before the record was
	// written, so that nothing has to be read between that write and its stop.
	entrance     cluster.DeploymentState
	entranceRead bool
	entranceErr  error // why it could not be read

	// entranceOff says that nothing of the visitors' entrance costs money any
	// more, as far as this command knows.
	entranceOff bool

	// record is the route record as this command wrote it last.
	record *routes.Document
	// shut are the applications whose policy this run had to close, and whether
	// it is closed.
	shut map[appAt]shutting

	was    closed
	failed []error
}

type shutting struct {
	origin string
	done   bool
}

// shutOut closes the policy of an application, unless this run has done it.
func (c *closing) shutOut(ctx context.Context, at appAt, origin string) error {
	if c.shut[at].done {
		return nil
	}
	err := c.policy(ctx, at, origin, true)
	c.shut[at] = shutting{origin, err == nil}
	return err
}

// closed is what a closing did, for the command that says it.
type closed struct {
	never bool       // nothing was ever public on the instance
	read  bool       // the route record was read
	open  bool       // what is to be closed was open in it, as far as it could be used
	paths []openPath // the hostnames that were open, and where each led
	// damaged is why the route record could not be used. A new one is there now,
	// and paths is empty then.
	damaged error
	away    []appAt // the applications that have nothing of a public one any more
	// kept are those that lost their app's door and its key, while their
	// certificate still has to be revoked.
	kept []appAt
	// good are the certificates that nobody has to revoke and that have not
	// ended.
	good []certstatus.Application
}

func (c *closing) fail(err error) {
	if err != nil {
		c.failed = append(c.failed, err)
	}
}

// openPath is an open hostname and where it leads.
type openPath struct {
	hostname string
	to       routes.Path
}

func (p openPath) at() appAt { return appAt{p.to.Namespace, p.to.Application} }

// run closes hostname, or everything when that is "", and then does what follows
// from the record. Its error is what was not done. A nil record afterwards says
// that nothing was written.
func (c *closing) run(ctx context.Context, hostname string) error {
	c.shut = map[appAt]shutting{}
	c.lookAtEntrance(ctx)
	err := c.takeOut(ctx, hostname)
	if err == nil && !c.was.never {
		if err = c.entranceFollows(ctx, hostname); err == nil {
			err = c.finish(ctx, hostname)
		}
	}
	return errors.Join(append(c.failed, err)...)
}

func (c *closing) lookAtEntrance(ctx context.Context) {
	c.entrance, c.entranceErr = c.cl.DeploymentState(ctx, routes.Namespace, deploy.Entrance)
	c.entranceRead = c.entranceErr == nil
}

// openPaths are the open hostnames that a closing takes out: hostname alone, or
// all of them when it is "".
func openPaths(d *routes.Document, hostname string) []openPath {
	var out []openPath
	for _, r := range d.Routes {
		if (hostname == "" || r.Hostname == hostname) && len(r.Paths) > 0 {
			out = append(out, openPath{r.Hostname, r.Paths[0]})
		}
	}
	return out
}

// pathOf is where hostname leads, and pathsTo is everything that leads to an
// application.
func pathOf(d *routes.Document, hostname string) (routes.Path, bool) {
	for _, r := range d.Routes {
		if r.Hostname == hostname && len(r.Paths) > 0 {
			return r.Paths[0], true
		}
	}
	return routes.Path{}, false
}

func pathsTo(d *routes.Document, at appAt) []routes.Path {
	var out []routes.Path
	for _, r := range d.Routes {
		for _, p := range r.Paths {
			if (appAt{p.Namespace, p.Application}) == at {
				out = append(out, p)
			}
		}
	}
	return out
}

// takeOut writes the record without hostname. The policy comes first: it keeps
// new visitors out also when TechnoCore and the entrance are gone, or when the
// entrance works with an old record.
//
// Somebody else may write the record in between. Then it is read again and
// written anew: closing is right whatever they did.
func (c *closing) takeOut(ctx context.Context, hostname string) error {
	err := c.writeWithout(ctx, hostname)
	if err != nil && c.record == nil {
		// A site is closed as a whole or not at all: somebody may have stopped the
		// command because the hostname was the wrong one.
		short, stop := context.WithTimeout(context.WithoutCancel(ctx), recordWait)
		defer stop()
		// An empty record says nothing here: the one with the hostname is lost.
		if record, _, unread := readRoutes(short, c.cl); unread == nil && record.EverPublished() {
			c.was.read, c.was.open = true, len(openPaths(record, hostname)) > 0
			_ = c.letIn(short, record)
		}
	}
	return err
}

// letIn opens the policies again that this run has closed, of the applications
// that record still leads to. Nothing else writes such a policy, so it tries more
// than once, also after somebody has stopped the command. What stays in c.shut
// may be closed.
func (c *closing) letIn(ctx context.Context, record *routes.Document) error {
	var failed []error
	for at := range c.shut {
		to := pathsTo(record, at)
		if len(to) == 0 {
			continue
		}
		var err error
		for try := range 3 {
			if try > 0 && c.sleep(ctx, recordAgain) != nil {
				break
			}
			if err = c.policy(ctx, at, to[0].Origin, false); err == nil {
				break
			}
		}
		if err != nil {
			failed = append(failed, fmt.Errorf(msgStaysShut, at, err))
			continue
		}
		delete(c.shut, at)
	}
	return errors.Join(failed...)
}

func (c *closing) writeWithout(ctx context.Context, hostname string) error {
	for range recordTries {
		// What the last try read is no longer so.
		c.was.read, c.was.open = false, false
		record, version, err := c.readRecord(ctx, hostname)
		if err != nil || c.was.never {
			return err
		}
		c.was.read, c.was.open = true, c.was.damaged != nil || len(openPaths(record, hostname)) > 0
		next, err := recordWithout(record, hostname)
		if err != nil {
			return err
		}
		paths := openPaths(record, hostname)
		for _, p := range paths {
			if len(pathsTo(next, p.at())) == 0 {
				// When this fails, the record still closes the hostname, and
				// finish writes the policy again.
				_ = c.shutOut(ctx, p.at(), p.to.Origin)
			}
		}
		raw, err := routes.RenderConfigMap(next, version)
		if err != nil {
			return err
		}
		switch err := c.recorded(ctx, next, version, c.cl.ApplyAt(ctx, raw, version)); {
		case errors.Is(err, tkube.ErrConflict) && !unknownRecord(err):
			continue
		case err != nil:
			return err
		}
		c.record, c.was.paths = next, paths
		// Between two tries somebody may have opened another hostname of an
		// application whose policy is closed by now.
		short, stop := context.WithTimeout(context.WithoutCancel(ctx), recordWait)
		defer stop()
		c.fail(c.letIn(short, next))
		maps.DeleteFunc(c.shut, func(at appAt, _ shutting) bool { return len(pathsTo(next, at)) > 0 })
		return ctx.Err()
	}
	return fmt.Errorf(msgRecordBusy, c.meta.Name)
}

// readRecord reads the route record, as the version that this command replaces.
// To close everything, a record that cannot be used is no reason to stop: a new
// one takes its place.
func (c *closing) readRecord(ctx context.Context, hostname string) (*routes.Document, string, error) {
	data, version, found, err := readRoutesData(ctx, c.cl)
	if err != nil {
		return nil, "", err
	}
	if !c.entranceRead {
		c.lookAtEntrance(ctx)
	}
	record, damaged, unread := recordBeside(ctx, c.cl, data, found, c.entrance.Present, c.now())
	switch {
	case damaged == nil && !record.EverPublished() && (!c.entranceRead || unread != nil):
		return nil, "", fmt.Errorf("%w: %w", errNeverUnsure, cmp.Or(c.entranceErr, unread))
	case damaged == nil:
		c.was.never = !record.EverPublished()
		return record, version, nil
	case hostname != "":
		return nil, "", recordRefusal(damaged, c.meta.Name)
	}
	c.was.damaged = damaged
	return rescuedRecord(ctx, c.cl, c.meta, data, c.now()), version, nil
}

// errRecordGone is an instance that shows something of a public side while its
// route record says that nothing was ever public.
var errRecordGone = errors.New("the instance's route record says that nothing was ever public, and yet the visitors' entrance is there, or TechnoCore has worked with a public site. " +
	"So somebody deleted the record, and nobody knows what is open")

// errNeverUnsure is a route record that says the same while nobody could look
// for the visitors' entrance, or ask TechnoCore.
var errNeverUnsure = errors.New("the route record says that nothing was ever public, and what else would show it could not be read, so nobody knows whether that is so")

// usableRecord is the route record in a ConfigMap, or why it cannot be used. An
// empty one is as good as none, and is the truth only where neither the visitors'
// entrance nor TechnoCore says otherwise.
func usableRecord(data map[string]string, found, entrance bool, guard guardLook) (*routes.Document, error) {
	record := &routes.Document{Version: routes.Version}
	if found {
		var err error
		if record, err = parseRoutes(data); err != nil {
			return nil, err
		}
	}
	if !record.EverPublished() && (entrance || guard.sawPublic()) {
		return nil, withKind(kindDocumentUnreadable, errRecordGone)
	}
	return record, nil
}

// recordBeside is usableRecord for a command that has not read TechnoCore's
// checkpoint. It reads that for an empty record alone. unread is why it could not
// ask TechnoCore, when that would have decided.
func recordBeside(ctx context.Context, rd configMapReader, data map[string]string, found, entrance bool, now time.Time) (record *routes.Document, damaged, unread error) {
	record, damaged = usableRecord(data, found, entrance, guardLook{})
	if damaged != nil || record.EverPublished() {
		return record, damaged, nil
	}
	// A checkpoint that cannot be used may still show that something was public.
	guard, err := readGuard(ctx, rd, now)
	if record, damaged = usableRecord(data, found, entrance, guard); damaged == nil {
		unread = cmp.Or(err, guard.unread)
	}
	return record, damaged, unread
}

// recordRefusal adds to the refusal of a record that cannot be used what gets past
// it.
func recordRefusal(err error, instance string) error {
	return withKind(kindOf(classified(err)), fmt.Errorf(msgRecordRemedy, err, instance))
}

// rescuedRecord is a record with nothing open that takes the place of one which
// cannot be used. It holds what the old one and everybody else still say.
func rescuedRecord(ctx context.Context, rd configMapReader, meta *config.InstanceMetadata, data map[string]string, now time.Time) *routes.Document {
	known := routes.Known{Today: now, Account: meta.Public.AccountHere()}
	if meta.Public != nil {
		for _, a := range meta.Public.Addresses {
			if a.Address != "" {
				known.Address, known.AddressName = a.Address, a.Name
			}
		}
	}
	if d, err := readCertificates(ctx, rd); err == nil {
		known.Revision, known.Rekey = d.Revision, d.Rekey
		if d.Account != "" {
			known.Account = d.Account
		}
		for _, h := range d.Hostnames {
			known.Hostnames = append(known.Hostnames, h.Hostname)
		}
	}
	if g, err := readGuard(ctx, rd, now); err == nil && g.cp.Public != nil {
		known.Revision, known.Raised = max(known.Revision, g.cp.Public.Revision), g.cp.Public.Raised
		known.Since = g.cp.Public.PublishedSince
	}
	return routes.Rescue([]byte(data[routes.Key]), known)
}

// recordWithout is the record that the command writes. A hostname that is not
// open goes into the list of the former ones, because its DNS record may lead
// here all the same. When that list is full, only the number of the record goes
// up: that is what tells another command that this one is at work. Without a
// hostname everything is closed.
func recordWithout(record *routes.Document, hostname string) (*routes.Document, error) {
	if hostname == "" {
		var all []routes.Change
		for _, r := range record.Routes {
			all = append(all, routes.Close(r.Hostname))
		}
		return record.Next(all...)
	}
	next, err := record.Next(routes.Close(hostname))
	if errors.Is(err, routes.ErrNotOpen) {
		if next, err = record.Next(routes.Announce(hostname)); err != nil {
			next, err = record.Next()
		}
	}
	return next, err
}

// policy applies the policy that admits the visitors' entrance to an
// application, or the one that admits nobody.
func (c *closing) policy(ctx context.Context, at appAt, origin string, closed bool) error {
	st, _ := c.cl.DeploymentState(ctx, at.namespace, at.app)
	raw, err := entrancePolicy(at, st, origin, closed)
	if err == nil {
		err = c.cl.Apply(ctx, raw)
	}
	if err != nil {
		return fmt.Errorf("write the policy of %s for visitors: %w", at, err)
	}
	return nil
}

// entrancePolicy is that policy. The deployment's name in it is only a label. So
// an application that is gone, or that could not be read, gets its own name
// there, and the policy closes all the same.
func entrancePolicy(at appAt, st cluster.DeploymentState, origin string, closed bool) ([]byte, error) {
	part := st.PartOf
	if translate.ValidName(part) != nil {
		part = at.app
	}
	return translate.RenderEntrancePolicy(translate.EntrancePolicy{
		Namespace: at.namespace, App: at.app, Deployment: part, Origin: origin, Closed: closed,
	})
}

// entranceFollows waits until no visitors' entrance works with an older record.
// It matters while others stay open, because the entrance goes on then. It never
// fails: the policy or the app's door keep visitors out too.
func (c *closing) entranceFollows(ctx context.Context, hostname string) error {
	if len(c.record.Routes) == 0 || !wantsCopy(c.entrance) {
		return nil
	}
	said := false
	done, err := c.until(ctx, publicWait, func() bool {
		g, err := readGuard(ctx, c.cl, c.now())
		if err != nil || !g.found || g.unread != nil || g.stale || g.cp.Observed.Public == nil {
			return true // nobody says anything about the entrance
		}
		p := g.cp.Observed.Public
		if p.Revision >= c.record.Revision && (p.Pods == 0 || p.EntranceRevision >= uint64(c.record.Revision)) {
			return true
		}
		if !said {
			said = true
			c.say("waiting until the visitors' entrance no longer leads anybody to %s (up to %d minutes)", hostname, int(publicWait/time.Minute))
		}
		return false
	})
	if err == nil && !done {
		c.say("the visitors' entrance has not said that it knows of the change. It reads the route record by itself, usually within a minute")
	}
	return err
}

// wantsCopy reports whether a part of FarCast is there and is to have a copy.
func wantsCopy(st cluster.DeploymentState) bool {
	return st.Present && (st.Replicas == nil || *st.Replicas > 0)
}

// until asks done again and again. It is false when the time ran out. An error
// is the command's own end alone.
func (c *closing) until(ctx context.Context, limit time.Duration, done func() bool) (bool, error) {
	for end := c.now().Add(limit); ; {
		if done() {
			return true, ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if !c.now().Add(publicPoll).Before(end) {
			return false, nil
		}
		if err := c.sleep(ctx, publicPoll); err != nil {
			return false, err
		}
	}
}

// ours stops the command when the record is no longer the one that it wrote.
// What follows could take away what the other command needs.
func (c *closing) ours(ctx context.Context) error {
	record, _, err := readRoutes(ctx, c.cl)
	switch {
	case err != nil:
		return err
	case record.Revision != c.record.Revision:
		return withKind(kindClusterRejected, refuse(errRecordMoved, msgRecordMoved, c.meta.Name))
	}
	return nil
}

// present is the route record as it is now, also after somebody has stopped the
// command.
func (c *closing) present(ctx context.Context) (*routes.Document, error) {
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), recordWait)
	defer stop()
	record, _, err := readRoutes(ctx, c.cl)
	return record, err
}

// publicApp is an application that may have something of a public one.
type publicApp struct {
	at     appAt
	door   bool // its Pod has the app's door
	listed bool // the renewer's record names it
	// certificate and key say whether the two Secrets are there.
	certificate, key bool
}

// finish brings the instance into the state that the record describes: what no
// hostname leads to has no app's door, no certificate and no key, and an instance
// with nothing public has no entrance, no load balancer and no renewer.
func (c *closing) finish(ctx context.Context, hostname string) error {
	c.stopEntrance(ctx)
	if err := c.ours(ctx); err != nil {
		return err
	}
	c.fail(c.forget(ctx, hostname))
	for at, s := range c.shut {
		c.fail(c.shutOut(ctx, at, s.origin))
	}

	apps := c.apps(ctx)
	free, err := c.revoked(ctx, apps)
	if err != nil {
		return err
	}
	clean := true
	for _, a := range apps {
		if !a.door && !a.certificate && !a.key {
			continue
		}
		done, err := c.private(ctx, a, free[a.at])
		if err != nil {
			return err
		}
		switch {
		case done && free[a.at]:
			c.was.away = append(c.was.away, a.at)
		case done:
			c.was.kept = append(c.was.kept, a.at)
		}
		clean = clean && done && free[a.at]
	}
	if len(c.record.Routes) > 0 || !clean || len(c.unfree(apps, free)) > 0 {
		return nil
	}
	return c.stopRenewer(ctx)
}

// stopEntrance takes the visitors' entrance and its load balancer away when no
// route is left. It does so every time, because nobody can see whether the
// balancer is gone already. Without its Deployment there is nothing to do.
func (c *closing) stopEntrance(ctx context.Context) {
	if len(c.record.Routes) > 0 {
		return
	}
	if !c.entranceRead {
		if c.lookAtEntrance(ctx); !c.entranceRead {
			c.fail(errors.New("the visitors' entrance could not be read, so it was not stopped. Its load balancer goes on costing money"))
			return
		}
	}
	if !c.entrance.Present {
		c.entranceOff = true
		return
	}
	raw, err := entranceOff(c.entrance, c.record.Replaced)
	if err == nil {
		err = c.cl.Apply(ctx, raw)
	}
	if err != nil {
		c.fail(fmt.Errorf("stop the visitors' entrance and give its load balancer back: %w", err))
	}
	c.entranceOff = err == nil
}

// entranceOff is the entrance without a copy and without a load balancer.
func entranceOff(st cluster.DeploymentState, replaced int64) ([]byte, error) {
	return deploy.RenderEntrance(deploy.EntranceConfig{Image: imageOff(st.Images[deploy.EntranceContainer]), Replaced: replaced})
}

// renewerOff is the certificate renewer without a copy.
func renewerOff(st cluster.DeploymentState, replaced int64) ([]byte, error) {
	return deploy.RenderRenewer(deploy.RenewerConfig{Image: imageOff(st.Images[deploy.RenewerContainer]), Replaced: replaced})
}

// imageOff is the image of a part that has no copy. Nobody pulls it, so one that
// farcast would not run does not keep the part from being stopped. The next
// 'farcast publish add' puts its own there.
func imageOff(image string) string {
	if routes.CheckImage(image) != nil {
		return "registry.invalid/none@sha256:" + strings.Repeat("0", 64)
	}
	return image
}

// forget takes what was closed out of the rules of the app's door. The
// application is known when the hostname was open. Otherwise an earlier run may
// have stopped before this, and the rules of every public application are looked
// at.
func (c *closing) forget(ctx context.Context, hostname string) error {
	paths := c.was.paths
	if len(paths) == 0 {
		paths = openPaths(c.record, "")
	}
	at := appsOf(paths)
	var failed []error
	for _, a := range at {
		failed = append(failed, c.forgetIn(ctx, a, hostname))
	}
	return errors.Join(failed...)
}

// forgetIn is forget for one application. A hostname more or less in the rules
// lets nobody in, because the visitors' entrance leads nobody there.
func (c *closing) forgetIn(ctx context.Context, at appAt, hostname string) error {
	if err := c.rules(ctx, at, hostname); err != nil {
		return fmt.Errorf("take what is closed out of the rules of the app's door of %s: %w", at, err)
	}
	return nil
}

func compareApps(a, b appAt) int { return strings.Compare(a.String(), b.String()) }

// appsOf are the applications that paths lead to, each once and in order.
func appsOf(paths []openPath) []appAt {
	var out []appAt
	for _, p := range paths {
		out = append(out, p.at())
	}
	slices.SortFunc(out, compareApps)
	return slices.Compact(out)
}

// rules writes the rules of an app's door without hostname, and without any
// hostname when none leads there any more. Rules that are damaged are made new
// then, because the next opening begins with them.
func (c *closing) rules(ctx context.Context, at appAt, hostname string) error {
	names, err := translate.NamesOfPublished(at.app)
	if err != nil {
		return err
	}
	private := len(pathsTo(c.record, at)) == 0
	for range recordTries {
		data, version, found, err := c.cl.ConfigMapData(ctx, at.namespace, names.DoorConfigMap)
		if err != nil || !found {
			return err
		}
		rules, err := doorrules.Parse([]byte(data[doorrules.RulesFile]))
		switch {
		case err != nil && !private:
			return err
		case err != nil:
			rules = &doorrules.Rules{Version: doorrules.Version, EntranceKeys: []string{c.record.EntranceKey}}
		default:
			before := len(rules.Hostnames)
			rules.Hostnames = slices.DeleteFunc(rules.Hostnames, func(h doorrules.Hostname) bool { return private || h.Hostname == hostname })
			if len(rules.Hostnames) == before {
				return nil
			}
		}
		st, _ := c.cl.DeploymentState(ctx, at.namespace, at.app)
		part := st.PartOf
		if translate.ValidName(part) != nil {
			part = at.app
		}
		raw, err := translate.RenderDoorRules(at.namespace, at.app, part, rules, version)
		if err != nil {
			return err
		}
		if err := c.ours(ctx); err != nil {
			return err
		}
		if err := c.cl.ApplyAt(ctx, raw, version); !errors.Is(err, tkube.ErrConflict) {
			return err
		}
	}
	return errors.New("somebody else changed them each time that farcast wrote them")
}

// apps are the applications that no hostname leads to and that may still have
// something of a public one. What cannot be read is a failure, and the others are
// found all the same.
func (c *closing) apps(ctx context.Context) []publicApp {
	found := map[appAt]*publicApp{}
	add := func(at appAt) *publicApp {
		if len(pathsTo(c.record, at)) > 0 || at.namespace == routes.Namespace {
			return &publicApp{}
		}
		if _, err := translate.NamesOfPublished(at.app); err != nil {
			return &publicApp{} // no application with such a name was ever public
		}
		if found[at] == nil {
			found[at] = &publicApp{at: at}
		}
		return found[at]
	}
	for _, p := range c.was.paths {
		add(p.at())
	}
	status, err := readCertificates(ctx, c.cl)
	if err != nil {
		c.fail(err)
	} else {
		for _, a := range status.Applications {
			add(appAt{a.Namespace, a.Application}).listed = true
		}
	}
	namespaces, err := c.namespaces(ctx, found)
	c.fail(err)
	for _, ns := range namespaces {
		listed, err := c.cl.Workloads(ctx, ns)
		if err != nil {
			c.fail(fmt.Errorf("look for what an earlier command left behind in %s: %w", ns, err))
			continue
		}
		for _, w := range listed {
			if w.Kind != "Deployment" {
				continue
			}
			a := add(appAt{w.Namespace, w.Name})
			a.door = slices.ContainsFunc(w.Containers, func(k cluster.WorkloadContainer) bool { return k.Name == translate.DoorContainer })
		}
	}
	out := make([]publicApp, 0, len(found))
	for _, a := range found {
		names, _ := translate.NamesOfPublished(a.at.app)
		for _, s := range []struct {
			name string
			is   *bool
		}{{names.CertificateSecret, &a.certificate}, {names.DoorKeySecret, &a.key}} {
			// One that cannot be looked at may be there. Its delete says why.
			_, err := c.cl.GetMeta(ctx, secretKind, a.at.namespace, s.name)
			*s.is = !errors.Is(err, tkube.ErrNotFound)
		}
		if a.door || a.certificate || a.key || a.listed {
			out = append(out, *a)
		}
	}
	slices.SortFunc(out, func(a, b publicApp) int { return compareApps(a.at, b.at) })
	return out
}

var secretKind, _ = kube.KindOf("v1", "Secret")

// namespaces are those in which an application may have been public: the ones
// that TechnoCore meters, because nothing is opened in another one, and those that
// this machine knows. TechnoCore need not be there.
func (c *closing) namespaces(ctx context.Context, more map[appAt]*publicApp) ([]string, error) {
	present, err := existingNamespaces(ctx, c.cl)
	if err != nil {
		return nil, err
	}
	args, _, _ := c.cl.ContainerArgs(ctx, tcdeploy.DefaultNamespace, tcdeploy.DefaultName, tcdeploy.DefaultName)
	listed, _ := kernelNamespaces(ctx, c.cl)
	all := meteredWith(c.meta, args, listed)
	for at := range more {
		all = append(all, at.namespace)
	}
	slices.Sort(all)
	there, _ := partitionByExistence(present, slices.Compact(all))
	return there, nil
}

// readCertificates reads what the certificate renewer says. An instance without
// that record has no renewer yet, and an empty document says so.
func readCertificates(ctx context.Context, rd configMapReader) (*certstatus.Document, error) {
	d, _, err := lookAtCertificates(ctx, rd)
	return d, err
}

// lookAtCertificates is readCertificates, and says too whether the ConfigMap is
// there. Beside an open site a missing one is not an empty one: the renewer
// cannot make it, and orders nothing without it.
func lookAtCertificates(ctx context.Context, rd configMapReader) (d *certstatus.Document, there bool, err error) {
	raw, found, err := rd.ConfigMapValue(ctx, routes.Namespace, routes.CertificatesConfigMap, certstatus.Key)
	switch {
	case err != nil && !found:
		return nil, false, fmt.Errorf("read the certificate renewer's record: %w", err)
	case err != nil || !found:
		return &certstatus.Document{Version: certstatus.Version}, found, nil
	}
	if d, err = certstatus.Parse([]byte(raw)); err != nil {
		return nil, true, fmt.Errorf("the certificate renewer's record cannot be used: %w", err)
	}
	return d, true, nil
}

func inStatus(d *certstatus.Document, at appAt) (certstatus.Application, bool) {
	i := slices.IndexFunc(d.Applications, func(a certstatus.Application) bool { return (appAt{a.Namespace, a.Application}) == at })
	if i < 0 {
		return certstatus.Application{}, false
	}
	return d.Applications[i], true
}

// revoked waits until the renewer has seen the record of this command and has
// nothing left to revoke in these applications. free says for which that is so.
//
// Without a renewer that has a copy nobody waits: no certificate was made since
// the last one ended with nothing left.
func (c *closing) revoked(ctx context.Context, apps []publicApp) (free map[appAt]bool, err error) {
	free = map[appAt]bool{}
	apps = slices.DeleteFunc(slices.Clone(apps), func(a publicApp) bool {
		free[a.at] = !a.certificate && !a.listed
		return free[a.at]
	})
	if len(apps) == 0 {
		return free, nil
	}
	renewer, err := c.cl.DeploymentState(ctx, routes.Namespace, deploy.Renewer)
	if err != nil {
		c.fail(fmt.Errorf("read the certificate renewer: %w", err))
		return free, ctx.Err()
	}
	if !wantsCopy(renewer) {
		for _, a := range apps {
			free[a.at] = true
		}
		return free, nil
	}
	seen, said := false, false
	good := map[appAt]certstatus.Application{}
	done, err := c.until(ctx, publicWait, func() bool {
		d, err := readCertificates(ctx, c.cl)
		if err == nil && d.Revision >= c.record.Revision {
			seen = true
			all := true
			for _, a := range apps {
				e, known := inStatus(d, a.at)
				free[a.at] = !known || e.Revision >= c.record.Revision && len(e.Closed) == 0
				all = all && free[a.at]
				good[a.at] = e
			}
			if all {
				return true
			}
		}
		if !said {
			said = true
			c.say("waiting until the certificate renewer has seen the change and has nothing left to revoke (up to %d minutes)", int(publicWait/time.Minute))
		}
		return false
	})
	for _, a := range apps {
		if e := good[a.at]; e.StillGood > 0 {
			c.was.good = append(c.was.good, e)
		}
	}
	if err != nil || done {
		return free, err
	}
	names := make([]string, 0, len(apps))
	for _, at := range c.unfree(apps, free) {
		names = append(names, at.String())
	}
	if seen {
		c.fail(fmt.Errorf(msgNotRevoked, strings.Join(names, ", "), int(publicWait/time.Minute)))
	} else {
		c.fail(fmt.Errorf(msgNotSeen, int(publicWait/time.Minute), strings.Join(names, ", ")))
	}
	return free, nil
}

func (c *closing) unfree(apps []publicApp, free map[appAt]bool) []appAt {
	var out []appAt
	for _, a := range apps {
		if !free[a.at] {
			out = append(out, a.at)
		}
	}
	return out
}

// private takes the app's door out of an application and then deletes the door's
// key and, when free says that nothing in it has to be revoked, the certificate.
// The Secrets come last, because a Pod with the door does not start without
// them. done is false when something of that failed.
func (c *closing) private(ctx context.Context, a publicApp, free bool) (done bool, err error) {
	if err := c.ours(ctx); err != nil {
		return false, err
	}
	st, err := c.cl.DeploymentState(ctx, a.at.namespace, a.at.app)
	if err != nil {
		c.fail(fmt.Errorf("read the application %s: %w", a.at, err))
		return false, ctx.Err()
	}
	if st.HasDoor() {
		if err := c.takeDoor(ctx, a.at, st); err != nil {
			c.fail(fmt.Errorf(msgDoorStays, a.at, err))
			return false, ctx.Err()
		}
		if err := c.ours(ctx); err != nil {
			return false, err
		}
	}
	names, err := translate.NamesOfPublished(a.at.app)
	if err != nil {
		return false, err
	}
	gone := []string{names.DoorKeySecret}
	if free {
		gone = append(gone, names.CertificateSecret)
	}
	done = true
	for _, name := range gone {
		if err := c.deleteSecret(ctx, a.at.namespace, name); err != nil {
			c.fail(err)
			done = false
		}
	}
	return done, ctx.Err()
}

// takeDoor takes the app's door out of an application. The door goes last: the
// next run knows by it that something is left to do here.
func (c *closing) takeDoor(ctx context.Context, at appAt, st cluster.DeploymentState) error {
	if routes.ValidOrigin(st.Origin) {
		if err := c.shutOut(ctx, at, st.Origin); err != nil {
			return err
		}
	}
	if err := c.forgetIn(ctx, at, ""); err != nil {
		return err
	}
	raw, err := withoutDoor(at, st)
	if err != nil {
		return err
	}
	if !stoppedApplication(st) {
		c.say("%s restarts without the app's door", at)
	}
	if err := c.cl.Apply(ctx, raw); err != nil {
		return err
	}
	return c.cl.RolloutStatus(ctx, at.namespace, at.app, rolloutTimeout)
}

// withoutDoor is an application as it runs, without the app's door. It keeps its
// size and its number of copies.
func withoutDoor(at appAt, st cluster.DeploymentState) ([]byte, error) {
	w, err := liveWorkload(at.namespace, at.app, st)
	if err != nil {
		return nil, err
	}
	return translate.RenderWorkload(w)
}

func (c *closing) deleteSecret(ctx context.Context, namespace, name string) error {
	o, err := c.cl.GetMeta(ctx, secretKind, namespace, name)
	if err == nil {
		err = c.cl.DeleteSecret(ctx, namespace, name, o.Metadata.UID)
	}
	switch {
	case err == nil || errors.Is(err, tkube.ErrNotFound):
		return nil
	case errors.Is(err, tkube.ErrConflict):
		return withKind(kindClusterRejected, refuse(tkube.ErrConflict, "somebody replaced the Secret %s/%s in the meantime, so it was not deleted", namespace, name))
	}
	return fmt.Errorf("delete the Secret %s/%s: %w", namespace, name, err)
}

// stopRenewer stops the certificate renewer and takes its way out away: its entry
// in FatLine's policy. It first lets the renewer see that the Secrets are gone.
// Its record would otherwise name them for as long as nobody is there to change
// it.
func (c *closing) stopRenewer(ctx context.Context) error {
	st, err := c.cl.DeploymentState(ctx, routes.Namespace, deploy.Renewer)
	if err != nil {
		c.fail(fmt.Errorf("read the certificate renewer: %w", err))
		return ctx.Err()
	}
	if wantsCopy(st) {
		said := false
		if _, err := c.until(ctx, publicWait, func() bool {
			d, err := readCertificates(ctx, c.cl)
			if err == nil && d.Revision >= c.record.Revision && len(d.Applications) == 0 {
				return true
			}
			if !said {
				said = true
				c.say("waiting until the certificate renewer has seen that nothing is left for it to do (up to %d minutes)", int(publicWait/time.Minute))
			}
			return false
		}); err != nil {
			return err
		}
	}
	if err := c.ours(ctx); err != nil {
		return err
	}
	if wantsCopy(st) {
		raw, err := renewerOff(st, c.record.Replaced)
		if err == nil {
			err = c.cl.Apply(ctx, raw)
		}
		if err != nil {
			c.fail(fmt.Errorf("stop the certificate renewer: %w", err))
		}
	}
	c.fail(c.closeWayOut(ctx))
	return ctx.Err()
}

// closeWayOut takes the renewer out of FatLine's policy. A run may write the
// policy at the same time, and only its own entry goes.
func (c *closing) closeWayOut(ctx context.Context) error {
	for range recordTries {
		doc, version, err := readEgressPolicyAt(ctx, c.cl)
		if err != nil {
			return err
		}
		if !dropRenewer(doc) {
			return nil
		}
		raw, err := fldeploy.RenderPolicyConfigMap(fldeploy.DefaultNamespace, doc, version)
		if err == nil {
			err = c.ours(ctx)
		}
		if err != nil {
			return err
		}
		if err := c.cl.ApplyAt(ctx, raw, version); !errors.Is(err, tkube.ErrConflict) {
			if err != nil {
				return fmt.Errorf("take the certificate renewer out of FatLine's policy: %w", err)
			}
			return nil
		}
	}
	return errors.New("somebody else changed FatLine's policy each time that farcast wrote it, so the certificate renewer is still in it")
}

// dropRenewer takes the renewer's entry out of doc, and reports whether there was
// one.
func dropRenewer(doc *policy.Document) bool {
	before := len(doc.Apps)
	doc.Apps = slices.DeleteFunc(doc.Apps, func(a policy.App) bool {
		return a.Name == deploy.Renewer && a.Namespace == routes.Namespace
	})
	return len(doc.Apps) < before
}
