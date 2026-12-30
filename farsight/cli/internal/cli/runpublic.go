package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/manifest/parser"
	"github.com/sofmon/farcast/planck/translate"
	tkube "github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/pricing"
)

// What run and storage deploy make of the instance's route record (ADR 0026
// decisions 2, 3 and 15). The record says which application is public, under
// which address, and from which repository. Only `farcast publish`
// writes a route into it: nothing here does. `kernel deploy` makes it, empty (kernelrecords.go).

// msgUpdateFarcast ends the refusal of a record that a newer farcast wrote.
const msgUpdateFarcast = "Update farcast on this machine, and run the command again"

// readRoutes reads the instance's route record, with its resourceVersion. It
// has the three outcomes of readEgressPolicyAt. An empty record is an instance
// on which nothing was ever published, and so is no ConfigMap, before the first
// 'kernel deploy'. Neither is an error. A record that is
// there and cannot be read IS one: taken for "nothing is public", it would
// have run take the app's door away from a public site, and storage deploy put
// a keyholder without a limit behind a public form.
//
// Neither of the two beside a running application that has the app's door is the
// ordinary "never published". The record outlives its last route, so either
// somebody deleted it, or a first publish is under way on another machine: it
// puts the door in first and writes the route last (ADR 0026 decision 1). This
// read cannot tell, so run looks at the doors too (publicApps.live).
func readRoutes(ctx context.Context, rd configMapDataReader) (*routes.Document, string, error) {
	data, rv, found, err := readRoutesData(ctx, rd)
	if err != nil {
		return nil, "", err
	}
	if !found {
		return &routes.Document{Version: routes.Version}, "", nil
	}
	doc, err := parseRoutes(data)
	if err != nil {
		return nil, "", err
	}
	return doc, rv, nil
}

// readRoutesData is readRoutes' read alone. Its error is the cluster's, never
// the record's.
func readRoutesData(ctx context.Context, rd configMapDataReader) (map[string]string, string, bool, error) {
	data, rv, found, err := rd.ConfigMapData(ctx, routes.Namespace, routes.ConfigMapName)
	if err != nil {
		return nil, "", false, fmt.Errorf("read the instance's route record: %w", err)
	}
	return data, rv, found, nil
}

// routesWhere is the record's ConfigMap as the refusals name it.
const routesWhere = routes.Namespace + "/" + routes.ConfigMapName

// errNoRoutesKey is a record whose ConfigMap is there without the record in it.
var errNoRoutesKey = fmt.Errorf("the route record in the ConfigMap %s has no %q", routesWhere, routes.Key)

// decodeRoutes is the record in the ConfigMap's data, or what is wrong with it
// and nothing about what follows from that.
func decodeRoutes(data map[string]string) (*routes.Document, error) {
	raw, ok := data[routes.Key]
	if !ok {
		return nil, errNoRoutesKey
	}
	return routes.Parse([]byte(raw))
}

// parseRoutes is the record in the ConfigMap's data, or the refusal of one that
// this farcast cannot read whole. A record in another version, or with a value
// that a later version opens, is version skew: this farcast is the older side.
func parseRoutes(data map[string]string) (*routes.Document, error) {
	doc, err := decodeRoutes(data)
	var version *routes.VersionError
	var later *routes.LaterError
	switch {
	case err == nil:
		return doc, nil
	case errors.Is(err, errNoRoutesKey):
		return nil, withKind(kindDocumentUnreadable, fmt.Errorf("%w. It says what is public on this instance, so farcast stops here and does not guess", err))
	case errors.As(err, &version):
		return nil, withKind(kindVersionSkew, fmt.Errorf("%w. %s", err, msgUpdateFarcast))
	case errors.As(err, &later):
		return nil, withKind(kindVersionSkew, fmt.Errorf("%w. This farcast is too old for what the record holds. %s", err, msgUpdateFarcast))
	}
	return nil, withKind(kindDocumentUnreadable, fmt.Errorf("%w. The record, in the ConfigMap %s, says what is public on this instance, "+
		"so farcast stops here and does not guess", err, routesWhere))
}

// mayReadRoutes asks for the record as the instance's reader, before the read
// of the manifest bills, only to learn whether it may: a reader that was
// granted before ADR 0026 may not, and would find out after the bill, on every
// run again. What the record says, and any other failure, is the deploy plan's
// business (publicIn), which reads it once more.
func mayReadRoutes(ctx context.Context, rd configMapDataReader, meta *config.InstanceMetadata) error {
	if _, _, _, err := readRoutesData(ctx, rd); errors.Is(err, tkube.ErrForbidden) {
		return fmt.Errorf("%w. Nothing was written.", planRead(kube.Reader, err, meta))
	}
	return nil
}

// ---------------------------------------------------------------- run

// liveDoors are the manifest's applications whose running Deployment was read,
// each with whether it has the app's door now. One that could not be read, or
// whose namespace does not exist, is not in it.
type liveDoors map[string]bool

// doorReader is what run reads the applications' Deployments through. It keeps
// which of them have the app's door, from the reads that run makes anyway.
type doorReader struct {
	liveReader
	seen liveDoors
}

func watchDoors(rd liveReader) doorReader { return doorReader{rd, liveDoors{}} }

func (d doorReader) DeploymentState(ctx context.Context, namespace, name string) (cluster.DeploymentState, error) {
	st, err := d.liveReader.DeploymentState(ctx, namespace, name)
	if err == nil {
		d.seen[name] = st.HasDoor()
	}
	return st, err
}

// publicApps is what the route record means for one deployment: which of its
// applications are public, and the origin all of them are labelled with.
type publicApps struct {
	// origin is routes.Origin of this deployment. Every application gets it as
	// a label, public or not, so that what is published later can be tied to
	// the repository that runs (ADR 0026 decision 3).
	origin string
	// here is everything public in the deployment's namespace, as the record
	// had it. The later readings are compared with it.
	here []routes.Published
	// doors and addresses are the manifest's public applications, by name: the
	// app's door each keeps, and the addresses that lead to it.
	doors     map[string]translate.Door
	addresses map[string][]string
	// left are the public applications that the manifest no longer names.
	left []routes.Published
	// live is which applications have the app's door now, as the plan read
	// them. A door without an address in the record is one this deploy takes
	// out, and that must not happen without a word (lostDoors).
	live liveDoors
}

// publicPlan is the one place that decides what a run may do to what is public
// (ADR 0026 decision 3). An application stays public when a route leads to it
// AND the route was published for this same repository and manifest file. Its
// name alone is no proof: another repository can use the same one.
//
// Any route into the namespace that was published for other code refuses the
// whole run, whatever the manifest names, and --replace-repository does not
// change that. Otherwise the run would leave the address leading to nothing or,
// with a door, show other code to visitors who came for the first one.
func publicPlan(doc *routes.Document, namespace, origin string, m parser.Manifest) (publicApps, error) {
	p := publicApps{origin: origin, here: doc.In(namespace), doors: map[string]translate.Door{}, addresses: map[string][]string{}}
	var others []string
	for _, r := range p.here {
		switch {
		case r.Origin != origin:
			others = append(others, r.URL)
		case !slices.ContainsFunc(m.Apps, func(a parser.App) bool { return a.Name == r.Application }):
			p.left = append(p.left, r)
		default:
			p.doors[r.Application] = translate.Door{Image: doc.DoorImage, Replaced: doc.Replaced}
			p.addresses[r.Application] = append(p.addresses[r.Application], r.URL)
		}
	}
	if len(others) > 0 {
		return p, publicElsewhere(namespace, others)
	}
	return p, nil
}

// publicElsewhere refuses a run into a namespace with a site of other code. It
// does not print the two origins: they are digests, and they tell an operator
// nothing.
func publicElsewhere(namespace string, addresses []string) error {
	leads, which := "is public and leads", "that address"
	if len(addresses) > 1 {
		leads, which = "are public and lead", "those addresses"
	}
	return fmt.Errorf("%s %s into namespace %q, which belongs to another repository or to another manifest file. "+
		"A manifest file that was moved inside its repository counts as another one too. "+
		"The same repository address written with other capital letters counts as another repository too: "+
		"type it as it was when the public address was opened. "+
		"The manifest was read, and nothing was built or deployed. --replace-repository does not change this. "+
		"Close %s first, with 'farcast publish rm'. Or pass --namespace to deploy beside it",
		terminalText(strings.Join(addresses, ", ")), leads, namespace, which)
}

// msgPlainAddress is why run refuses a repository address that git itself may
// take: what is wrong with it follows. farcast took such addresses before ADR
// 0026, so an operator may have deployed from this one.
const msgPlainAddress = "farcast ties every application to its repository's address, so it needs the address in one plain form: %v"

// checkOrigin refuses a repository or a manifest path that no origin can be
// made of. Every application needs one, so without this the run would fail only
// after the manifest's read has billed. The namespace is not known yet and
// cannot be the reason.
func checkOrigin(instance, repo, manifestPath string) error {
	// With the default path first, so that what fails here is the address.
	if _, err := routes.Origin(instance, "any", repo, ""); err != nil {
		return usagef(msgPlainAddress, err)
	}
	if _, err := routes.Origin(instance, "any", repo, manifestPath); err != nil {
		return usagef("%v", err)
	}
	return nil
}

// publicIn is what the deploy plan's look says of the deployment that repo and
// manifestPath make in namespace. refused is publicPlan's refusal, which is a
// block of the plan. err is a record that could not be read, or is lost: taken
// for "nothing is public", it would have the run take the doors out of the site.
func publicIn(k *publicLook, namespace, repo, manifestPath string, m parser.Manifest) (p publicApps, refused, err error) {
	origin, err := routes.Origin(k.meta.Name, namespace, repo, manifestPath)
	switch {
	case err != nil:
		return publicApps{}, nil, err
	case k.recordErr != nil:
		return publicApps{}, nil, planRead(k.as, k.recordErr, k.meta)
	case k.stands() == publicLost:
		return publicApps{}, nil, recordRefusal(k.damaged, k.meta.Name)
	case k.damaged != nil:
		return publicApps{}, nil, k.damaged
	}
	p, refused = publicPlan(k.record, namespace, origin, m)
	return p, refused, nil
}

// msgDoorsUnexplained is about applications, their number and what could not be
// read.
const msgDoorsUnexplained = "%s %s the app's door, and the route record says that nothing was ever public. " +
	"So the record may be lost, and this run would close a site. Nobody could see whether it is: %w"

// doorsUnexplained refuses a run that would take out a door beside an empty
// record that nobody can believe. Where everything could be read, such a door
// belongs to a 'publish add' that has not ended, and the plan says that it goes.
func (p publicApps) doorsUnexplained(k *publicLook) error {
	lost := p.lostDoors()
	if len(lost) == 0 || k.record.EverPublished() || k.unsure() == nil {
		return nil
	}
	return planRead(k.as, fmt.Errorf(msgDoorsUnexplained, listText(lost), noun(len(lost), "has", "have"), k.unsure()), k.meta)
}

// msgImagesBuiltOnly ends every refusal of the record's second reading.
const msgImagesBuiltOnly = "the images were built, and nothing was deployed"

// recheckPublic reads the record again, as the writer, once the images are
// built, and gives what the workloads are rendered from. The builds take
// minutes, and a site may be published or closed meanwhile from another
// machine. Deployed from the first reading, an application would then lose its
// door, or keep one that nobody asked for any more.
//
// live is which applications have the door now, from the re-read of the
// applications that comes just before. A publish on another machine puts the
// door in first and writes the route last, so for some minutes only the door
// shows it.
//
// It runs BEFORE the egress policy is written, never after. That policy holds a
// new credential for each application of this deployment, in place of the one
// the running application has. A stop between the policy and the workloads
// leaves the running application with a credential the policy no longer knows,
// so it could not reach anything until the next run. A stop here costs the
// builds and nothing else.
func (c *runCommand) recheckPublic(ctx context.Context, cl configMapDataReader, live liveDoors, p preparedDeploy, m consentMode) (publicApps, error) {
	doc, _, err := readRoutes(ctx, cl)
	if err != nil {
		return publicApps{}, fmt.Errorf("%w; %s", err, msgImagesBuiltOnly)
	}
	// A refusal needs a route that the plan did not have, and that is a change
	// too, so the change is said first.
	now, refused := publicPlan(doc, p.namespace, p.public.origin, p.m)
	if changed := append(p.public.changedTo(now), p.public.doorsChangedTo(live)...); len(changed) > 0 {
		msg := fmt.Sprintf("what is public in namespace %q changed while the images were built: %s; %s", p.namespace, listText(changed), msgImagesBuiltOnly)
		said := answeredIn(m, p.readAs == kube.Reader)
		if said == consentYes {
			// No plan was shown, so there is none to review again.
			msg += "; run the command again"
		}
		return publicApps{}, changedAfterPlan(said, msg)
	}
	now.live = p.public.live
	return now, refused
}

// changedTo says what is different in now, one line for each thing. The door's
// image counts where this deployment has a door.
func (p publicApps) changedTo(now publicApps) []string {
	var said []string
	byURL := func(in []routes.Published) map[string]routes.Published {
		out := make(map[string]routes.Published, len(in))
		for _, r := range in {
			out[r.URL] = r
		}
		return out
	}
	was, is := byURL(p.here), byURL(now.here)
	for _, r := range now.here {
		switch before, ok := was[r.URL]; {
		case !ok:
			said = append(said, r.URL+" was opened")
		case before != r:
			said = append(said, r.URL+" leads to something else")
		}
	}
	for _, r := range p.here {
		if _, ok := is[r.URL]; !ok {
			said = append(said, r.URL+" was closed")
		}
	}
	if len(said) > 0 || maps.Equal(p.doors, now.doors) {
		return said
	}
	// The addresses are the same here, and so are the applications behind them.
	for app, door := range now.doors {
		if door.Image != p.doors[app].Image {
			return append(said, "the app's door has another image")
		}
	}
	return append(said, "`farcast redeploy` has replaced the public parts")
}

// doorsChangedTo says which applications got or lost the app's door since the
// plan read them. For one the plan could not read, a door is news only where
// the record gives it no address: otherwise it is the door that belongs there.
func (p publicApps) doorsChangedTo(now liveDoors) []string {
	var said []string
	for _, app := range slices.Sorted(maps.Keys(now)) {
		was, read := p.live[app]
		switch {
		case now[app] && !was && (read || len(p.addresses[app]) == 0):
			said = append(said, "the app's door of "+app+" appeared")
		case was && !now[app]:
			said = append(said, "the app's door of "+app+" is gone")
		}
	}
	return said
}

// The lines about a change that was found only after the workloads were
// written: the namespace, and what changed or why nobody can say.
const (
	msgPublicChangedLate = "What is public in namespace %q changed while the applications were being deployed: %s. " +
		"This deploy did not take that into account. " + msgSameCommandAgain
	msgPublicUnreadLate = "The route record could not be read again after the applications were deployed, " +
		"so what is public in namespace %q may have changed meanwhile: %v. %s"
	msgSameCommandAgain = "Run the same command again."
)

// publicAfter is the last look at the record, once the workloads are written.
type publicAfter struct {
	// read is whether the record could be read, and now what it says.
	read bool
	now  publicApps
	// notice says what changed since the reading the workloads were rendered
	// from, or that it could not be read. "" when nothing did.
	notice string
}

// lookAgain reads the record a last time, as the writer, when the workloads are
// applied. Between the reading they were rendered from and that apply come the
// egress policy and the hand-over of the storage scopes to every replica of the
// keyholder, and a site that is opened or closed meanwhile is not in them. This
// cannot prevent that and never fails the run, because the workloads are in: it
// says so, and the next run puts it right.
func (p publicApps) lookAgain(ctx context.Context, cl configMapDataReader, namespace string, m parser.Manifest) publicAfter {
	doc := &routes.Document{Version: routes.Version}
	data, _, found, err := readRoutesData(ctx, cl)
	if err == nil && found {
		doc, err = decodeRoutes(data)
	}
	if err != nil {
		again := msgSameCommandAgain
		var version *routes.VersionError
		var later *routes.LaterError
		if errors.As(err, &version) || errors.As(err, &later) {
			again = msgUpdateFarcast + "."
		}
		return publicAfter{notice: fmt.Sprintf(msgPublicUnreadLate, namespace, err, again)}
	}
	// A route of other code is a change like any other here.
	now, _ := publicPlan(doc, namespace, p.origin, m)
	after := publicAfter{read: true, now: now}
	if what := p.changedTo(now); len(what) > 0 {
		after.notice = fmt.Sprintf(msgPublicChangedLate, namespace, strings.Join(what, ", "))
	}
	return after
}

// msgNewCommitsGoLive is what a public application changes about a deploy (ADR
// 0026 decision 3 and choice 5): it is said, and no further question is asked.
const msgNewCommitsGoLive = "New commits go live for everybody on the internet as soon as this deploy is done, " +
	"and whoever can push to the repository can change what the public sees."

// What the result says in place of msgNewCommitsGoLive, which speaks of a
// deploy that is still to come: the applications, and msgWhoCanPush after them.
const (
	msgNewVersionLive  = "Everybody on the internet now sees the new version of %s."
	msgNewVersionWaits = "The new version of %s is not live yet."
	msgWhoCanPush      = "Whoever can push to the repository can change what the public sees."
)

// What a deploy does to a door without an address in the record: before, in the
// plan and the review, and after, in the result.
const (
	msgDoorGoes = "%s has the app's door, and the route record names no address for it. This deploy takes the door out. " +
		"If somebody is publishing it from another machine now, stop, and wait until that has ended."
	msgDoorWent = "%s had the app's door, and the route record named no address for it. This deploy took the door out."
)

// msgLeftPublic is the line for a public application that the manifest no
// longer names: its address and its name. Whether it runs is not said, because
// run does not read it.
const msgLeftPublic = "%s stays public. It leads to the application %q, which this manifest no longer names. " +
	"This deploy does not touch it, but takes away every host it may reach outside the instance. " +
	"'farcast publish rm' closes it."

// lostDoors are the applications whose door this deploy takes out: they have it
// now, and the record names no address for them (see readRoutes).
func (p publicApps) lostDoors() []string {
	var apps []string
	for _, app := range slices.Sorted(maps.Keys(p.live)) {
		if _, keeps := p.doors[app]; p.live[app] && !keeps {
			apps = append(apps, app)
		}
	}
	return apps
}

// notices are the lines for the whole deployment, which the plan and the review
// show before it. There are none when nothing here is public.
func (p publicApps) notices() []string {
	var lines []string
	if len(p.doors) > 0 {
		lines = append(lines, msgNewCommitsGoLive)
	}
	for _, app := range p.lostDoors() {
		lines = append(lines, fmt.Sprintf(msgDoorGoes, app))
	}
	for _, r := range p.left {
		lines = append(lines, fmt.Sprintf(msgLeftPublic, r.URL, r.Application))
	}
	return lines
}

// resultNotices are the lines the result shows in their place: what is so now
// that the deploy is done. notReady are the applications whose rollout did not
// finish, and after is the last look at the record. What that look contradicts
// is not said beside it.
func (p publicApps) resultNotices(notReady []string, after publicAfter) []string {
	var live, waiting []string
	for _, app := range slices.Sorted(maps.Keys(p.doors)) {
		switch {
		case slices.Contains(notReady, app):
			waiting = append(waiting, app)
		case after.read && slices.Equal(p.addresses[app], after.now.addresses[app]):
			live = append(live, app)
		}
	}
	var said, lines []string
	if len(live) > 0 {
		said = append(said, fmt.Sprintf(msgNewVersionLive, strings.Join(live, ", ")))
	}
	if len(waiting) > 0 {
		said = append(said, fmt.Sprintf(msgNewVersionWaits, strings.Join(waiting, ", ")))
	}
	if len(said) > 0 {
		lines = append(lines, strings.Join(append(said, msgWhoCanPush), " "))
	}
	for _, app := range p.lostDoors() {
		lines = append(lines, fmt.Sprintf(msgDoorWent, app))
	}
	for _, r := range p.left {
		if !after.read || slices.Contains(after.now.here, r) {
			lines = append(lines, fmt.Sprintf(msgLeftPublic, r.URL, r.Application))
		}
	}
	if after.notice != "" {
		lines = append(lines, after.notice)
	}
	return lines
}

// printPublic prints the addresses that lead to one application. The review and
// the result both print through it, as both print through printDeclared.
func printPublic(w io.Writer, addresses []string) {
	for _, a := range addresses {
		fprintf(w, "    public at %s\n", terminalText(a))
	}
}

// printPublicNotices prints notices, each as a paragraph of its own.
func printPublicNotices(w io.Writer, notices []string) {
	for _, line := range notices {
		fprintf(w, "\n%s\n", terminalText(line))
	}
}

// withPublic is a run's result for its applications, each with the addresses
// it is public at. An address that the last look no longer finds is left out:
// the notice beside it says that it was closed.
func withPublic(apps []runApp, p publicApps, after publicAfter) []runApp {
	for i, app := range apps {
		for _, address := range p.addresses[app.Name] {
			if !after.read || slices.Contains(after.now.addresses[app.Name], address) {
				apps[i].Public = append(apps[i].Public, address)
			}
		}
	}
	return apps
}

// msgPublicNotReady is what a rollout that did not finish means for a public
// application, which has a readiness check and an unpublished one does not (ADR
// 0026 decision 11): the application, and its port. The old version that still
// serves lost its credential when this deploy wrote the egress policy, so it is
// not as good as it was, and it stays that way until a run succeeds.
const msgPublicNotReady = "%s is public, so it counts as ready only when something answers on port %d at the Pod's own address. " +
	"It may be that nothing answers there: the application may listen on another port, or on 127.0.0.1 alone. " +
	"If a version of it ran before this deploy, that one keeps serving visitors until the new one is ready. " +
	"But it can no longer reach any host outside the instance, because this deploy gave its credential to the new one. " +
	"Fix the application and run the command again."

// sayPublicNotReady adds msgPublicNotReady to a failed rollout of a public
// application.
func (p publicApps) sayPublicNotReady(w io.Writer, app string) {
	if len(p.addresses[app]) > 0 {
		fprintf(w, msgPublicNotReady+"\n", app, translate.DefaultPort)
	}
}

// ---------------------------------------------------------------- the price

// appRequests is what one replica of an application asks for. The app's door is
// a container in the same Pod, and a Pod is what is priced, with a floor for
// each. So the door's requests are added to the application's before anything
// is priced: as a Pod of its own the door would cost a floor it does not have.
func appRequests(public bool) (cpuMilli, memMiB int) {
	cpuMilli, memMiB = translate.RequestCPUMilli, translate.RequestMemMiB
	if public {
		cpuMilli += translate.DoorRequestCPUMilli
		memMiB += translate.DoorRequestMemMiB
	}
	return cpuMilli, memMiB
}

// appMonthlyUSD is what one application costs standing still for a month.
func appMonthlyUSD(public bool) float64 {
	cpu, mem := appRequests(public)
	return pricing.WorkloadMonthlyUSD(appReplicas, cpu, mem)
}

// applicationsMonthlyUSD is what a translated manifest costs standing still:
// apps applications, public of them with the app's door beside them.
func applicationsMonthlyUSD(apps, public int) float64 {
	return float64(apps-public)*appMonthlyUSD(false) + float64(public)*appMonthlyUSD(true)
}

// printDoorCost says, under the applications' price, what of it is the doors'.
func printDoorCost(w io.Writer, public int) {
	if public == 0 {
		return
	}
	fprintf(w, "             with the app's door in the Pod of %s, at %dm/%dMi more\n",
		plural(public, "public application", "public applications"), translate.DoorRequestCPUMilli, translate.DoorRequestMemMiB)
}

// ---------------------------------------------------------------- storage deploy

// msgFormNeedsLimit is storage deploy's refusal while the record holds a form:
// the instance, and what the record's reader said.
const msgFormNeedsLimit = "the route record of instance %q holds a form, and no keyholder that this farcast deploys " +
	"limits how much an application may store, so visitors could fill the instance's storage without end. " +
	msgUpdateFarcast + "; nothing was deployed. What was read: %w"

// msgFormUnknown is its refusal of a record this farcast cannot read.
const msgFormUnknown = "%w. It may hold a form, which no keyholder that this farcast deploys has a limit for; nothing was deployed"

// msgNoFormButLater is its refusal of a record that holds no form, and
// something else that only a later version opens.
const msgNoFormButLater = "%w. No keyholder is deployed beside a record that this farcast cannot read whole; nothing was deployed"

// refuseForForm is storage deploy's look at the route record (ADR 0026 decision
// 15). While the record holds a form, open or closed, it refuses: what visitors
// send is stored, and a keyholder of this farcast stores without a limit. A
// record it cannot read refuses too, because it may hold a form, and so does
// one with anything else that only a later version opens. No record, or one
// that this farcast can read whole, refuses nothing.
//
// refused is that refusal, a block of the plan. err is a read that failed. doc
// is the record, nil when there is none.
func refuseForForm(ctx context.Context, rd configMapDataReader, instance string) (doc *routes.Document, refused, err error) {
	data, _, found, err := readRoutesData(ctx, rd)
	if err != nil || !found {
		return nil, nil, err
	}
	doc, unreadable := parseRoutes(data)
	var later *routes.LaterError
	switch {
	case unreadable == nil:
		// A record this farcast can read whole has no form: version 1 does not
		// open one, and the record's reader names it before anything else.
		return doc, nil, nil
	case errors.As(unreadable, &later) && later.Form:
		return nil, withKind(kindVersionSkew, fmt.Errorf(msgFormNeedsLimit, instance, unreadable)), nil
	case errors.As(unreadable, &later):
		// The record's reader looks for a form first, so there is none.
		return nil, fmt.Errorf(msgNoFormButLater, unreadable), nil
	}
	return nil, fmt.Errorf(msgFormUnknown, unreadable), nil
}
