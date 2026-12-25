//go:build unix

package cli

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/sofmon/farcast/datasphere"
	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/fatline"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/tunnel"
	"github.com/sofmon/farcast/planck"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// The rig of a whole FarCast (the install wizard's W5b): one machine, one
// Google and one cluster, on which farcast's own command lines make every
// part of an instance, and one check that says what a whole one lacks. What
// the rig says of itself is tested in wholerig_proof_test.go.

// wholeRig is that machine, with an install of atlas verified and not yet
// begun. Only the router is driven (farcast, planAndConfirm). Between the
// router and Google nothing is a fake: each role opens its own keys,
// exchanges its certificate at the federation's fake and mints its own
// token. What stands for Google remembers what was made, asks whose token it
// was handed, and lets the reader change nothing:
//   - planck's side is rigCloud, the clusters and the registries;
//   - datasphere's side is rigStorage, the buckets and their IAM policies;
//   - the registry's images are rigImages;
//   - the cluster is server, a kubetest.Server whose reader may read only
//     what the bindings the cluster holds give it (readerMay);
//   - the tunnel is dialTunnel, at the address the cluster gave.
//
// What a real cluster and a real Google do beyond that is not here: the
// admission of a Pod, the time a grant takes to spread, a load balancer's
// warm-up.
type wholeRig struct {
	*planRig
	// t is told of what no command may do, whatever its answer: a change
	// asked for as the reader.
	t      testing.TB
	server *kubetest.Server
	// hooks is planck's fake with its scripts: hooks.fakeProvider's errors
	// refuse a call of planck's, as in every other test.
	hooks *hookedProvider
	// peek is the rig's own look at the cluster, as no role of farcast's.
	peek *kube.Client
	// carried is what the release farcast of this machine carries, each
	// component under a digest of its own.
	carried *fakeCarried
	// dial is connect's dial of the carrier: dialTunnel, unless a test sets
	// its own, which is then not counted.
	dial func(context.Context, string, tunnel.ClientIdentity) (tunnelConn, error)
	// refuse is what a call answers in place of its work, by its name:
	// "EnsureBucket", "EnsureGrant", "EnsureMemberGrant" or "push" and a
	// component's name.
	refuse map[string]error

	// What follows is kept under lock.
	lock     sync.Mutex
	clock    time.Time
	accounts map[string]string // whose each of Google's tokens seen so far is
	dials    int               // see dialed
	silent   int               // see silentFor
	held
}

// held is what the rig came to hold: Google, the cluster and this machine.
type held struct {
	// clusters is every cluster made, by its name and location, and the
	// account its nodes run as.
	clusters map[planck.ClusterRef]string
	// registries is every image registry made, by its name and location, and
	// images is their images by digest and by tag.
	registries map[planck.RegistryRef]rigRegistry
	images     map[string]string
	// buckets is each bucket's IAM policy, the members of each role.
	buckets map[string]map[string][]string
	// written is what the writer last sent to each of the cluster's paths,
	// and pinReplaces how often it sent a key pin in the place of another.
	// How often one was created needs no count: the cluster takes one.
	written     map[string]string
	pinReplaces int
	// cas and keys are every CA certificate, and every key-encryption key,
	// this machine held at the end of a run.
	cas, keys []string
}

// rigRegistry is one image registry: the prefix of its images, and who holds
// the reader's role on it, which an ensure gives the account of the
// cluster's nodes and a grant gives the instance's reader.
type rigRegistry struct {
	prefix  string
	readers []string
}

// readable is how many of the registries member may read.
func (h held) readable(member string) (n int) {
	for _, registry := range h.registries {
		if slices.Contains(registry.readers, member) {
			n++
		}
	}
	return n
}

// copied is h, sharing nothing with it that changes.
func (h held) copied() held {
	h.cas, h.keys = slices.Clone(h.cas), slices.Clone(h.keys)
	h.clusters, h.registries = maps.Clone(h.clusters), maps.Clone(h.registries) // a registry's readers are replaced, never changed
	h.images, h.written = maps.Clone(h.images), maps.Clone(h.written)
	buckets := map[string]map[string][]string{}
	for name, policy := range h.buckets {
		buckets[name] = maps.Clone(policy) // a role's members are replaced, never changed
	}
	h.buckets = buckets
	return h
}

// holdings is held, copied.
func (r *wholeRig) holdings() held {
	r.lock.Lock()
	defer r.lock.Unlock()
	return r.copied()
}

// newWholeRig is a wholeRig. Every seam it sets is set back at t's end.
func newWholeRig(t *testing.T) *wholeRig {
	t.Helper()
	r := &wholeRig{
		planRig: barePlanRig(t), t: t, carried: newFakeCarried(), refuse: map[string]error{},
		clock: time.Now().UTC().Truncate(time.Second), accounts: map[string]string{},
		held: held{clusters: map[planck.ClusterRef]string{}, registries: map[planck.RegistryRef]rigRegistry{},
			images: map[string]string{}, buckets: map[string]map[string][]string{}, written: map[string]string{}},
	}
	r.dial = r.dialTunnel
	for i, c := range components.All() {
		a := r.carried.arts[c.Name]
		a.Manifest = sha(string(rune('a' + i)))
		r.carried.arts[c.Name] = a
	}

	r.hooks = &hookedProvider{fakeProvider: r.fp}
	r.prov += "-whole"
	planck.Register(r.prov, func(c planck.Config) (planck.Provider, error) {
		hook(r.hooks.atOpen)
		return rigCloud{hookedProvider: r.hooks, rig: r, src: c.Tokens}, nil
	})
	disk := newDataCloud("atlas")
	datasphere.Register(r.prov+"-storage", func(c datasphere.Config) (datasphere.Provider, error) {
		return rigStorage{dataCloud: disk, rig: r, src: c.Tokens}, nil
	})
	t.Cleanup(storage.AddProviderForTest(r.prov, r.prov+"-storage"))
	r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
	r.start(t)
	r.seams(t)
	return r
}

// start starts the cluster.
func (r *wholeRig) start(t *testing.T) {
	t.Helper()
	rbac, err := renderReaderRBAC(r.e.readerEmail, nil)
	if err != nil {
		t.Fatal("the reader's RBAC did not render")
	}
	r.server = kubetest.New(t, kubetest.WithFederation(r.fed), kubetest.WithSettledWorkloads(), kubetest.WithRBAC(r.e.readerEmail, rbac),
		kubetest.WithFederatedIdentity(string(kube.Reader), r.e.readerEmail), kubetest.WithFederatedIdentity(fedWriterLabel, r.e.writerEmail),
		kubetest.WithHandler(r.onRequest))
	ep, err := kube.ParseEndpoint(r.server.Endpoint(), "", r.server.CAPEM())
	if err != nil {
		t.Fatal(err)
	}
	if r.peek, err = kube.New(kube.Config{Endpoint: ep, Credential: r.server.Credential("rig"), Identity: kube.Writer}); err != nil {
		t.Fatal(err)
	}
}

// seams puts the rig behind farcast's commands.
func (r *wholeRig) seams(t *testing.T) {
	t.Helper()
	setFor(t, &routerRegistry, r.commands)
	setFor(t, &routerNow, r.now)
	setFor(t, &deployerNowDefault, r.now)
	setFor(t, &openProviderDefault, providerOpener(defaultProviderOpener))
	setFor(t, &newBuilderDefault, func(func(string)) imageBuilder { return rigImages{rig: r} })
	setFor(t, &openReaderDefault, loopbackReader)
	setFor(t, &defaultPinStore, pinStoreOpener(openPinStore))
	setFor(t, &ensureStorageDefault, mintStorage)
	setFor(t, &openBucketGrantsDefault, openInstanceBucketGrants)
	setFor(t, &storageTokensDefault, storageTokenSource(resolveStorageTokens))
}

// setFor sets *p to v until t ends.
func setFor[T any](t *testing.T, p *T, v T) {
	t.Helper()
	saved := *p
	*p = v
	t.Cleanup(func() { *p = saved })
}

// now and sleep are the rig's one clock, which only a sleep moves.
func (r *wholeRig) now() time.Time {
	r.lock.Lock()
	defer r.lock.Unlock()
	return r.clock
}

func (r *wholeRig) sleep(_ context.Context, d time.Duration) error {
	r.lock.Lock()
	defer r.lock.Unlock()
	r.clock = r.clock.Add(d)
	return nil
}

// commands is farcast's commands as a release farcast of this machine has
// them: the four that make an instance's parts after its cluster carry the
// components, keep the rig's clock, and dial through dial. A carrier that
// warms up is dialed again after a millisecond, and given up after a second.
func (r *wholeRig) commands() *Registry {
	reg := defaultRegistry()
	sub := func(of, name string) Command { return reg.byName[of].(*group).subs.byName[name] }
	connect, grant := reg.byName["connect"].(*connectCommand), sub("reader", "grant").(*readerGrantCommand)
	kernel, keyholder := sub("kernel", "deploy").(*kernelDeployCommand), sub("storage", "deploy").(*storageDeployCommand)
	// Install holds four of its own.
	for _, c := range []wholeCommands{{connect, grant, kernel, keyholder}, reg.byName["install"].(*installCommand).wholeCommands()} {
		for _, d := range []*fatlineDeployer{&c.connect.fatlineDeployer, &c.kernel.deployer, &c.storage.deployer} {
			asRelease(d, r.carried)
			d.now = r.now
		}
		c.connect.dial = func(ctx context.Context, endpoint string, id tunnel.ClientIdentity) (tunnelConn, error) {
			return r.dial(ctx, endpoint, id)
		}
		c.connect.warmupRetry, c.connect.warmupWindow = time.Millisecond, time.Second
		c.reader.now, c.reader.sleep = r.now, r.sleep
	}
	return reg
}

// farcast is one farcast process on this machine, in JSON: it starts with no
// role's credential, and what it leaves of the CA and the keyring is noted.
func (r *wholeRig) farcast(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	forgetRoleCredentials()
	stdout, stderr, code = routerInstall(t, r.dir, nil, append([]string{"-o", "json"}, args...)...)
	r.lock.Lock()
	defer r.lock.Unlock()
	if ca, err := r.dir.LoadInstanceCACert("atlas"); err == nil {
		r.cas = noted(r.cas, string(ca))
	}
	if raw, err := r.dir.LoadInstanceKeyring("atlas"); err == nil {
		k, err := datasphere.ParseKeyring(raw)
		if err != nil {
			t.Fatal("this machine's keyring does not parse")
		}
		for _, e := range k.KEKs() {
			r.keys = noted(r.keys, e.ID.String())
		}
	}
	return stdout, stderr, code
}

// noted is list with v in it once.
func noted(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

// plan is args with --plan: what it binds, and its digest. It fails t unless
// the plan was made and left this machine, Google and the cluster as they
// were, with nothing of the writer's used.
func (r *wholeRig) plan(t *testing.T, args ...string) (plan.Bound, string) {
	t.Helper()
	files, before, writer := treeOf(t, r.dir.Path()), r.made(), r.writerUses()
	stdout, stderr, code := r.farcast(t, append(slices.Clone(args), "--plan")...)
	if code != 0 {
		t.Fatalf("%v --plan exited %d:\n%s", args, code, printable(stdout+stderr))
	}
	sameTree(t, fmt.Sprintf("%v --plan", args), files, treeOf(t, r.dir.Path()))
	if after := r.made(); after != before {
		t.Errorf("%v --plan changed what Google and the cluster hold:\n%s\nwas\n%s", args, after, before)
	}
	if r.writerUses() != writer {
		t.Errorf("%v --plan used the writer", args)
	}
	doc := printedDocument(t, []byte(stdout))
	return decodedBound(t, doc), doc.Digest
}

// planAndConfirm is args with --plan, and then with --confirm and the
// digest of that plan. It fails t unless both end well, and returns what the
// confirm said. Install's plan is of the whole, so install makes the cluster
// alone (clusterAlone).
func (r *wholeRig) planAndConfirm(t *testing.T, args ...string) (stdout, stderr string) {
	t.Helper()
	if args[0] == "install" {
		return r.clusterAlone(t)
	}
	_, digest := r.plan(t, args...)
	stdout, stderr, code := r.farcast(t, append(slices.Clone(args), "--confirm", digest)...)
	if code != 0 {
		t.Fatalf("%v --confirm exited %d:\n%s", args, code, printable(stdout+stderr))
	}
	return stdout, stderr
}

// made is what Google and the cluster hold, in words that differ when any of
// it does.
func (r *wholeRig) made() string {
	r.lock.Lock()
	defer r.lock.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "clusters %d, registries %d, pins replaced %d\n", len(r.clusters), len(r.registries), r.pinReplaces)
	var registries []string
	for _, reg := range r.registries {
		registries = append(registries, fmt.Sprintf("registry %s, read by %d\n", reg.prefix, len(reg.readers)))
	}
	slices.Sort(registries)
	b.WriteString(strings.Join(registries, ""))
	for _, ref := range slices.Sorted(maps.Keys(r.images)) {
		fmt.Fprintf(&b, "image %s\n", ref)
	}
	for _, name := range slices.Sorted(maps.Keys(r.buckets)) {
		fmt.Fprintf(&b, "bucket %s\n", name)
		for _, role := range slices.Sorted(maps.Keys(r.buckets[name])) {
			fmt.Fprintf(&b, "  %s: %d\n", role, len(r.buckets[name][role]))
		}
	}
	for _, at := range slices.Sorted(maps.Keys(r.written)) {
		fmt.Fprintf(&b, "object %s, %d bytes\n", at, len(r.written[at]))
	}
	return b.String()
}

// writerUses counts the opens of the writer's keys and the tokens minted for
// its account.
func (r *wholeRig) writerUses() int {
	n := r.writerTokens()
	for _, c := range r.log.Calls() {
		if c.Op == "OpenForWrite" {
			n++
		}
	}
	return n
}

// errRigReaderWrites refuses the reader a call that changes something, which
// no command may make as it.
var errRigReaderWrites = errors.New("rig: the reader may change nothing")

// caller is the role whose token src hands: the account noted when that
// token was first seen. A source seen for the first time drops the token it
// may hold and mints another, and the account the federation minted that one
// for is the source's. writes refuses the reader and fails the test.
func (r *wholeRig) caller(ctx context.Context, src planck.TokenSource, call string, writes bool) (kube.Identity, error) {
	r.lock.Lock()
	defer r.lock.Unlock()
	token, _, err := src.Token(ctx)
	if err != nil {
		return "", err
	}
	email, seen := r.accounts[token]
	if !seen {
		src.(interface{ Invalidate(token string) }).Invalidate(token)
		before := r.minted()
		if token, _, err = src.Token(ctx); err != nil {
			return "", err
		}
		for account, n := range r.minted() {
			if n > before[account] {
				email = account
			}
		}
		r.accounts[token] = email
	}
	switch {
	case email == r.e.writerEmail:
		return kube.Writer, nil
	case email != r.e.readerEmail:
		r.t.Errorf("rig: %s was asked as neither of the instance's roles", call)
		return "", errors.New("rig: an account of no role")
	case writes:
		r.t.Errorf("rig: %s was asked as the reader", call)
		return kube.Reader, errRigReaderWrites
	}
	return kube.Reader, nil
}

// minted is how many tokens the federation minted for each account.
func (r *wholeRig) minted() map[string]int {
	out := map[string]int{}
	for _, sa := range r.fed.ServiceAccountTokens() {
		out[sa.Email]++
	}
	return out
}

// refused is what refuse says of call.
func (r *wholeRig) refused(call string) error {
	r.lock.Lock()
	defer r.lock.Unlock()
	return r.refuse[call]
}

// errRigNoRelease refuses a delete: the rig forgets nothing.
var errRigNoRelease = errors.New("rig: nothing is deleted here")

// errRigNoNodeAccount refuses a cluster, and a registry, for nodes of no
// account, as planck's Google adapter does before it sends anything.
var errRigNoNodeAccount = errors.New("rig: the account of the cluster's nodes is required")

// rigCloud is planck's side of Google, opened with a role's tokens: the
// hooked fake, which here remembers the clusters and the registries it made.
// Each is another one under another name or in another region.
type rigCloud struct {
	*hookedProvider
	rig *wholeRig
	src planck.TokenSource
}

func (c rigCloud) Validate(ctx context.Context) error {
	if _, err := c.rig.caller(ctx, c.src, "Validate", false); err != nil {
		return err
	}
	return c.fakeProvider.Validate(ctx)
}

// ReadCluster finds what a test scripts (fakeProvider.finding), and with no
// script what was made.
func (c rigCloud) ReadCluster(ctx context.Context, spec planck.ClusterSpec) (planck.ClusterFinding, error) {
	if _, err := c.rig.caller(ctx, c.src, "ReadCluster", false); err != nil {
		return planck.ClusterFinding{}, err
	}
	found, err := c.fakeProvider.ReadCluster(ctx, spec)
	if err == nil && c.fp().finding.State == "" {
		found.State = c.rig.finds(spec)
	}
	return found, err
}

// finds is what stands under spec's name and location: no cluster, one whose
// nodes run as spec's account, or one of another account's.
func (r *wholeRig) finds(spec planck.ClusterSpec) planck.ClusterState {
	r.lock.Lock()
	defer r.lock.Unlock()
	switch nodes, made := r.clusters[planck.ClusterRef{Name: spec.Name, Location: spec.Location}]; {
	case !made:
		return planck.ClusterAbsent
	case nodes != spec.NodeServiceAccount:
		return planck.ClusterForeign
	}
	return planck.ClusterAdoptable
}

// CreateCluster makes the cluster, or answers with the one it made before
// under the same name and location, and a script of ReadCluster's ends with
// it. The certificate the loopback server answers with is put beside the
// instance's record: a real endpoint's is signed by a public authority, and
// farcast stores none.
func (c rigCloud) CreateCluster(ctx context.Context, spec planck.ClusterSpec) (*planck.Cluster, error) {
	if _, err := c.rig.caller(ctx, c.src, "CreateCluster", true); err != nil {
		return nil, err
	}
	if spec.NodeServiceAccount == "" {
		return nil, errRigNoNodeAccount
	}
	hook(c.atCreate)
	defer hook(c.atCreated)
	found := c.rig.finds(spec)
	if found == planck.ClusterForeign {
		return nil, fmt.Errorf("rig: its nodes run as another account: %w", planck.ErrClusterForeign)
	}
	c.fp().cluster = &planck.Cluster{Ref: planck.ClusterRef{Name: spec.Name, Location: spec.Location}, Status: planck.StatusRunning,
		Endpoint: c.rig.server.Endpoint(), SystemLogsOnly: true, Created: found == planck.ClusterAbsent}
	made, err := c.fakeProvider.CreateCluster(ctx, spec)
	if err != nil {
		return nil, err
	}
	if err := c.rig.dir.SaveClusterCA("atlas", c.rig.server.CAPEM()); err != nil {
		return nil, errors.New("rig: the cluster's CA could not be stored")
	}
	c.rig.lock.Lock()
	c.rig.clusters[made.Ref] = spec.NodeServiceAccount
	c.rig.lock.Unlock()
	c.fp().finding = planck.ClusterFinding{}
	return made, nil
}

func (c rigCloud) fp() *fakeProvider { return c.fakeProvider }

func (c rigCloud) ClusterStatus(ctx context.Context, ref planck.ClusterRef) (planck.ClusterStatus, error) {
	if _, err := c.rig.caller(ctx, c.src, "ClusterStatus", false); err != nil {
		return planck.StatusUnknown, err
	}
	if _, made := c.rig.holdings().clusters[ref]; !made {
		return planck.StatusUnknown, errors.New("rig: there is no such cluster")
	}
	return c.hookedProvider.ClusterStatus(ctx, ref)
}

func (c rigCloud) EnsureRegistry(ctx context.Context, spec planck.RegistrySpec) (*planck.Registry, error) {
	if _, err := c.rig.caller(ctx, c.src, "EnsureRegistry", true); err != nil {
		return nil, err
	}
	if spec.NodeServiceAccount == "" {
		return nil, errRigNoNodeAccount
	}
	reg, err := c.hookedProvider.EnsureRegistry(ctx, spec)
	if err != nil {
		return nil, err
	}
	c.rig.lock.Lock()
	defer c.rig.lock.Unlock()
	readers := slices.Clone(c.rig.registries[reg.Ref].readers)
	c.rig.registries[reg.Ref] = rigRegistry{prefix: reg.Prefix, readers: noted(readers, "serviceAccount:"+spec.NodeServiceAccount)}
	return reg, nil
}

// RegistryToken is a credential that says whose it is (rigImages).
func (c rigCloud) RegistryToken(ctx context.Context) (planck.RegistryToken, error) {
	who, err := c.rig.caller(ctx, c.src, "RegistryToken", false)
	if err != nil {
		return planck.RegistryToken{}, err
	}
	tok, err := c.hookedProvider.RegistryToken(ctx)
	tok.Password = string(who)
	return tok, err
}

func (c rigCloud) GrantRegistryRole(ctx context.Context, ref planck.RegistryRef, role, member string) (bool, error) {
	if _, err := c.rig.caller(ctx, c.src, "GrantRegistryRole", true); err != nil {
		return false, err
	}
	if _, err := c.hookedProvider.GrantRegistryRole(ctx, ref, role, member); err != nil {
		return false, err
	}
	c.rig.lock.Lock()
	defer c.rig.lock.Unlock()
	reg, made := c.rig.registries[ref]
	if !made || role != readerRepositoryRole {
		return false, errors.New("rig: that is not the reader's role on a registry that is there")
	}
	held := slices.Contains(reg.readers, member)
	reg.readers = noted(slices.Clone(reg.readers), member)
	c.rig.registries[ref] = reg
	return !held, nil
}

func (c rigCloud) RegistryReadable(ctx context.Context, ref planck.RegistryRef) error {
	who, err := c.rig.caller(ctx, c.src, "RegistryReadable", false)
	if err != nil {
		return err
	}
	if err := c.hookedProvider.RegistryReadable(ctx, ref); err != nil {
		return err
	}
	return c.rig.mayReadRegistry(who, ref)
}

func (c rigCloud) DeleteCluster(context.Context, planck.ClusterRef) error   { return errRigNoRelease }
func (c rigCloud) DeleteRegistry(context.Context, planck.RegistryRef) error { return errRigNoRelease }

// readerIs is the instance's reader as Google's policies name it.
func (r *wholeRig) readerIs() string { return "serviceAccount:" + r.e.readerEmail }

// mayReadRegistry refuses who the registry at ref when there is none, or
// when who is a reader its policy does not name.
func (r *wholeRig) mayReadRegistry(who kube.Identity, ref planck.RegistryRef) error {
	r.lock.Lock()
	defer r.lock.Unlock()
	reg, made := r.registries[ref]
	switch {
	case !made:
		return errors.New("rig: there is no such registry")
	case who != kube.Writer && !slices.Contains(reg.readers, r.readerIs()):
		return fmt.Errorf("rig: the reader is not granted the registry: %w", planck.ErrRegistryRefused)
	}
	return nil
}

// registryOf is the registry an image's reference is in: none that is there,
// for a reference under no registry's prefix.
func (r *wholeRig) registryOf(image string) planck.RegistryRef {
	r.lock.Lock()
	defer r.lock.Unlock()
	for ref, reg := range r.registries {
		if strings.HasPrefix(image, reg.prefix+"/") {
			return ref
		}
	}
	return planck.RegistryRef{}
}

// rigImages is the images in the registries, which hold what was pushed and
// nothing else. A release farcast builds none.
type rigImages struct {
	refusingBuilder
	rig *wholeRig
}

func (b rigImages) Resolve(_ context.Context, ref, _, pass string) (string, error) {
	if err := b.rig.mayReadRegistry(kube.Identity(pass), b.rig.registryOf(ref)); err != nil {
		return "", err
	}
	b.rig.lock.Lock()
	defer b.rig.lock.Unlock()
	digest, ok := b.rig.images[ref]
	if !ok {
		return "", fmt.Errorf("rig: %s: %w", ref, image.ErrNotFound)
	}
	return digest, nil
}

func (b rigImages) PushEmbedded(_ context.Context, opts image.EmbeddedOptions, _, pass string) (image.Pushed, error) {
	if err := b.rig.refused("push " + path.Base(pinnedRepository(opts.Ref))); err != nil {
		return image.Pushed{}, err
	}
	if kube.Identity(pass) != kube.Writer {
		b.rig.t.Errorf("rig: %s was pushed as %q", opts.Ref, pass)
		return image.Pushed{}, errRigReaderWrites
	}
	if err := b.rig.mayReadRegistry(kube.Writer, b.rig.registryOf(opts.Ref)); err != nil {
		return image.Pushed{}, err
	}
	digest := pinnedRepository(opts.Ref) + "@" + opts.Manifest
	b.rig.lock.Lock()
	defer b.rig.lock.Unlock()
	b.rig.images[opts.Ref], b.rig.images[digest] = digest, digest
	return image.Pushed{Ref: digest, GoVersion: opts.GoVersion}, nil
}

// rigStorage is datasphere's side of Google, opened with a role's tokens:
// the project's buckets, none at first, each with its IAM policy. What is
// stored in one is dataCloud's. storage validates a bucket before anything
// else it does with it, so that is where a role that may not read is
// refused.
type rigStorage struct {
	*dataCloud
	rig *wholeRig
	src datasphere.TokenSource
}

var _ datasphere.BucketGrants = rigStorage{}

func (s rigStorage) Validate(ctx context.Context, ref datasphere.BucketRef) error {
	who, err := s.rig.caller(ctx, s.src, "storage's Validate", false)
	if err != nil || ref.Name == "" {
		return err
	}
	s.rig.lock.Lock()
	policy, ok := s.rig.buckets[ref.Name]
	granted := who == kube.Writer || policyHolds(policy, readerBucketRoles, s.rig.readerIs())
	s.rig.lock.Unlock()
	switch {
	case !ok:
		return fmt.Errorf("rig: %w", datasphere.ErrBucketNotFound)
	case !granted:
		return fmt.Errorf("rig: the reader is not granted the bucket: %w", datasphere.ErrPermissionDenied)
	}
	return s.dataCloud.Validate(ctx, ref)
}

func (s rigStorage) EnsureBucket(ctx context.Context, spec datasphere.BucketSpec) (*datasphere.Bucket, error) {
	if _, err := s.rig.caller(ctx, s.src, "EnsureBucket", true); err != nil {
		return nil, err
	}
	if err := s.rig.refused("EnsureBucket"); err != nil {
		return nil, err
	}
	b, err := s.dataCloud.EnsureBucket(ctx, spec)
	if err != nil {
		return nil, err
	}
	s.rig.lock.Lock()
	defer s.rig.lock.Unlock()
	if s.rig.buckets[spec.Name] == nil {
		s.rig.buckets[spec.Name] = map[string][]string{}
	}
	return b, nil
}

func (s rigStorage) DeleteBucket(context.Context, datasphere.BucketRef) error { return errRigNoRelease }

// policyHolds is whether policy's every role of roles has member.
func policyHolds(policy map[string][]string, roles []string, member string) bool {
	for _, role := range roles {
		if !slices.Contains(policy[role], member) {
			return false
		}
	}
	return true
}

// GrantState is unknown to the reader: its roles let it read a bucket, and
// not a bucket's policy.
func (s rigStorage) GrantState(ctx context.Context, bucket string, roles []string, member, shared string) (state, sharedState datasphere.GrantState, sharedRoles []string, err error) {
	who, err := s.rig.caller(ctx, s.src, "GrantState", false)
	if err != nil {
		return "", "", nil, err
	}
	if who != kube.Writer {
		return datasphere.GrantUnknown, datasphere.GrantUnknown, nil, nil
	}
	s.rig.lock.Lock()
	defer s.rig.lock.Unlock()
	state, sharedState = datasphere.GrantMissing, datasphere.GrantMissing
	if policyHolds(s.rig.buckets[bucket], roles, member) {
		state = datasphere.GrantPresent
	}
	for _, role := range roles {
		if slices.Contains(s.rig.buckets[bucket][role], shared) {
			sharedState, sharedRoles = datasphere.GrantPresent, append(sharedRoles, role)
		}
	}
	return state, sharedState, sharedRoles, nil
}

func (s rigStorage) EnsureGrant(ctx context.Context, bucket string, roles []string, member, shared string) (bool, error) {
	return s.grant(ctx, "EnsureGrant", bucket, roles, member, shared)
}

func (s rigStorage) EnsureMemberGrant(ctx context.Context, bucket string, roles []string, member string) (bool, error) {
	return s.grant(ctx, "EnsureMemberGrant", bucket, roles, member, "")
}

func (s rigStorage) grant(ctx context.Context, call, bucket string, roles []string, member, shared string) (changed bool, err error) {
	if _, err := s.rig.caller(ctx, s.src, call, true); err != nil {
		return false, err
	}
	if err := s.rig.refused(call); err != nil {
		return false, err
	}
	s.rig.lock.Lock()
	defer s.rig.lock.Unlock()
	policy := s.rig.buckets[bucket]
	if policy == nil || member == "" {
		return false, errors.New("rig: a grant of nobody, or on no bucket")
	}
	for _, role := range roles {
		had := len(policy[role])
		kept := slices.DeleteFunc(slices.Clone(policy[role]), func(m string) bool { return shared != "" && m == shared })
		changed = changed || len(kept) != had || !slices.Contains(kept, member)
		policy[role] = noted(kept, member)
	}
	return changed, nil
}

// onRequest is what the cluster's API does before it answers: it notes what
// the writer sends, and refuses the reader what no binding there gives it.
func (r *wholeRig) onRequest(q kubetest.Request) (status int, body []byte, handled bool) {
	switch q.As {
	case string(kube.Reader):
		return r.readerMay(q)
	case fedWriterLabel:
		r.noteWrite(q)
	}
	return 0, nil, false
}

func (r *wholeRig) noteWrite(q kubetest.Request) {
	to, pin := q.Path, objectPath("ConfigMap", dsdeploy.DefaultNamespace, dsdeploy.PinConfigMapName(""))
	r.lock.Lock()
	defer r.lock.Unlock()
	switch q.Method {
	case http.MethodPatch:
	case http.MethodPost:
		var cm tkube.ConfigMap
		if to != path.Dir(pin) || json.Unmarshal(q.Body, &cm) != nil {
			return // a review
		}
		to = objectPath("ConfigMap", cm.Metadata.Namespace, cm.Metadata.Name)
		if _, there := r.written[to]; there {
			return // a 409, which leaves it as it is
		}
	case http.MethodPut:
		if to == pin {
			r.pinReplaces++
		}
	default:
		return
	}
	r.written[to] = string(q.Body)
}

// readerBinding is one of the reader's bindings: its kind and namespace, the
// kind of the role it gives, and the one name both have.
type readerBinding struct{ kind, namespace, role, name string }

func (b readerBinding) path() string { return objectPath(b.kind, b.namespace, b.name) }

// readerBindings are the reader's in a whole FarCast.
var readerBindings = []readerBinding{
	{"ClusterRoleBinding", "", "ClusterRole", readerNamespacesRole},
	{"RoleBinding", tcdeploy.DefaultNamespace, "ClusterRole", readerRole},
	{"RoleBinding", tcdeploy.DefaultNamespace, "Role", readerServiceAccountsRole},
}

// bindsReader is whether b, as the writer last sent it, gives its role to
// this instance's reader and to nobody else.
func (r *wholeRig) bindsReader(b readerBinding) bool {
	var sent struct {
		RoleRef  struct{ Kind, Name string } `yaml:"roleRef"`
		Subjects []struct{ Kind, Name string }
	}
	if err := yaml.Unmarshal([]byte(r.lastWritten(b.path())), &sent); err != nil {
		return false
	}
	return sent.RoleRef.Kind == b.role && sent.RoleRef.Name == b.name &&
		len(sent.Subjects) == 1 && sent.Subjects[0].Kind == "User" && sent.Subjects[0].Name == r.e.readerEmail
}

// readerMay passes a request of the reader's when the cluster holds the
// binding that gives it, for this reader, and the rules it binds, and
// answers a 403 when it does not. What the rules allow is WithRBAC's, which
// was asked already.
func (r *wholeRig) readerMay(q kubetest.Request) (status int, body []byte, handled bool) {
	parts := strings.Split(strings.Trim(q.Path, "/"), "/")
	if parts[len(parts)-1] == "selfsubjectaccessreviews" {
		return 0, nil, false // every user may ask
	}
	by, rules := readerBindings[0], objectPath("ClusterRole", "", readerNamespacesRole)
	if i := slices.Index(parts, "namespaces"); i >= 0 && i+2 < len(parts) {
		by, rules = readerBindings[1], objectPath("ClusterRole", "", readerRole)
		if by.namespace = parts[i+1]; parts[i+2] == "serviceaccounts" {
			by = readerBindings[2]
			by.namespace = parts[i+1]
			rules = objectPath("Role", by.namespace, by.name)
		}
	}
	if r.holds(rules) && r.holds(by.path()) && r.bindsReader(by) {
		return 0, nil, false
	}
	body, err := json.Marshal(map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "Forbidden",
		"code": http.StatusForbidden, "message": "rig: no binding gives the reader this"})
	if err != nil {
		r.t.Errorf("rig: %v", err)
	}
	return http.StatusForbidden, body, true
}

// carrierAddress is the address the cluster gave FatLine's load balancer,
// with the tunnel's port, and "" while it gave none.
func (r *wholeRig) carrierAddress() string {
	service, err := r.peek.GetService(context.Background(), fldeploy.DefaultNamespace, fldeploy.DefaultName)
	if err != nil || len(service.Status.LoadBalancer.Ingress) == 0 {
		return ""
	}
	return net.JoinHostPort(service.Status.LoadBalancer.Ingress[0].IP, strconv.Itoa(fldeploy.DefaultTunnelPort))
}

// dialTunnel is a dial of the instance's tunnel. It is answered at the
// address the cluster gave, once the record has it, and only where each side
// takes the other's certificate: FatLine a client's of the CA in the Secret
// the cluster holds, and the client the certificate FatLine serves with. It
// speaks no TLS.
func (r *wholeRig) dialTunnel(_ context.Context, endpoint string, id tunnel.ClientIdentity) (tunnelConn, error) {
	r.lock.Lock()
	r.dials++
	silent := r.silent > 0
	if silent {
		r.silent--
	}
	r.lock.Unlock()
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	at := r.carrierAddress()
	switch {
	case err != nil || meta.Carrier == nil || at == "" || meta.Carrier.Endpoint != at || endpoint != "https://"+at:
		return nil, errors.New("rig: that is not the address of the recorded carrier")
	case silent:
		return nil, errors.New("rig: the tunnel does not answer yet")
	}
	serves, trusts, err := r.fatlineTLS()
	switch {
	case err != nil:
		return nil, err
	case id.Cert.Leaf == nil || id.CA == nil:
		return nil, errors.New("rig: the client has no certificate, or no CA")
	}
	if _, err := id.Cert.Leaf.Verify(x509.VerifyOptions{Roots: trusts, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return nil, fmt.Errorf("rig: FatLine refuses the client's certificate: %w", err)
	}
	if _, err := serves.Verify(x509.VerifyOptions{Roots: id.CA, DNSName: id.ServerName}); err != nil {
		return nil, fmt.Errorf("rig: the client refuses FatLine's certificate: %w", err)
	}
	return &fakeConn{st: fatline.ConnStatus{Connected: true}}, nil
}

// fatlineTLS is what FatLine's Secret in the cluster holds: the certificate
// it serves with, and the CA whose clients it takes.
func (r *wholeRig) fatlineTLS() (serves *x509.Certificate, trusts *x509.CertPool, err error) {
	var secret struct{ Data map[string]string }
	if err := yaml.Unmarshal([]byte(r.lastWritten(objectPath("Secret", fldeploy.DefaultNamespace, "fatline-mtls"))), &secret); err != nil {
		return nil, nil, errors.New("rig: FatLine's Secret does not parse")
	}
	held := map[string][]byte{}
	for name, value := range secret.Data {
		if held[name], err = base64.StdEncoding.DecodeString(value); err != nil {
			return nil, nil, errors.New("rig: FatLine's Secret is not in base64")
		}
	}
	pair, err := tls.X509KeyPair(held["server.crt"], held["server.key"])
	trusts = x509.NewCertPool()
	if err != nil || !trusts.AppendCertsFromPEM(held["ca.crt"]) {
		return nil, nil, errors.New("rig: FatLine's Secret holds no certificate with its key, or no CA")
	}
	return pair.Leaf, trusts, nil
}

// dialed is how often the tunnel was dialed, the dials it refused or left
// unanswered among them.
func (r *wholeRig) dialed() int {
	r.lock.Lock()
	defer r.lock.Unlock()
	return r.dials
}

// silentFor leaves the next n dials of the tunnel unanswered, as a load
// balancer does that has its address and forwards nothing yet.
func (r *wholeRig) silentFor(n int) {
	r.lock.Lock()
	defer r.lock.Unlock()
	r.silent = n
}

func (r *wholeRig) lastWritten(at string) string {
	r.lock.Lock()
	defer r.lock.Unlock()
	return r.written[at]
}

// objectPath is an object's path in the cluster's API.
func objectPath(kind, namespace, name string) string { return kindNamed(kind).Path(namespace, name) }

func kindNamed(kind string) kube.Kind {
	for _, k := range kube.Kinds {
		if k.Kind == kind {
			return k
		}
	}
	panic("rig: farcast applies no " + kind)
}

// holds is whether the cluster has the object at a path, asked of the
// cluster itself.
func (r *wholeRig) holds(at string) bool {
	parts := strings.Split(strings.Trim(at, "/"), "/")
	resource, name, ns := parts[len(parts)-2], parts[len(parts)-1], ""
	if i := slices.Index(parts, "namespaces"); i >= 0 && i+3 < len(parts) {
		ns = parts[i+1]
	}
	for _, k := range kube.Kinds {
		if k.Resource != resource {
			continue
		}
		_, err := r.peek.GetObject(context.Background(), k, ns, name)
		if err != nil && !errors.Is(err, tkube.ErrNotFound) {
			r.t.Errorf("rig: look at %s: %v", at, err)
		}
		return err == nil
	}
	r.t.Errorf("rig: %s is of no kind farcast applies", at)
	return false
}

// standsIn is whether an object holds a plan's stand-in, in clear or in a
// Secret's data.
func standsIn(text string) bool {
	const mark = "farcast-placeholder"
	if strings.Contains(text, mark) {
		return true
	}
	return slices.ContainsFunc(strings.Fields(text), func(word string) bool {
		clear, err := base64.StdEncoding.DecodeString(strings.Trim(word, `"`))
		return err == nil && strings.Contains(string(clear), mark)
	})
}

// wholeFarCast fails t for everything a whole FarCast has and the rig's has
// not, and for everything it has and should not have twice.
func wholeFarCast(t *testing.T, r *wholeRig) {
	t.Helper()
	for _, lack := range r.lacks(t) {
		t.Errorf("not a whole FarCast: %s", lack)
	}
}

// wholeObjects is every object a whole FarCast has in the cluster, beside
// its namespace, and the part that applies it.
var wholeObjects = []struct{ part, kind, name string }{
	{"fatline", "Secret", "fatline-mtls"},
	{"fatline", "Deployment", "fatline"},
	{"fatline", "Service", "fatline"},
	{"fatline", "Service", "fatline-egress"},
	{"fatline", "PodDisruptionBudget", "fatline"},
	{"reader", "ClusterRole", "farcast-reader-namespaces"},
	{"reader", "ClusterRoleBinding", "farcast-reader-namespaces"},
	{"reader", "ClusterRole", "farcast-reader"},
	{"reader", "RoleBinding", "farcast-reader"},
	{"reader", "Role", "farcast-reader-serviceaccounts"},
	{"reader", "RoleBinding", "farcast-reader-serviceaccounts"},
	{"technocore", "ConfigMap", "farcast-routes"},
	{"technocore", "ConfigMap", "technocore-confirmed"},
	{"technocore", "ConfigMap", "technocore-namespaces"},
	{"technocore", "ServiceAccount", "technocore"},
	{"technocore", "ServiceAccount", "farcast-builder"},
	{"technocore", "ClusterRole", "technocore"},
	{"technocore", "RoleBinding", "technocore"},
	{"technocore", "Role", "technocore-ledger"},
	{"technocore", "RoleBinding", "technocore-ledger"},
	{"technocore", "Deployment", "technocore"},
	{"datasphered", "Secret", "datasphered-mtls"},
	{"datasphered", "ServiceAccount", "datasphered"},
	{"datasphered", "ConfigMap", "datasphered-pin"},
	{"datasphered", "Service", "datasphered"},
	{"datasphered", "Service", "datasphered-status"},
	{"datasphered", "Service", "datasphered-unseal"},
	{"datasphered", "NetworkPolicy", "datasphered"},
	{"datasphered", "PodDisruptionBudget", "datasphered"},
	{"datasphered", "StatefulSet", "datasphered"},
}

// lacks is what wholeFarCast fails for, each line beginning with its part:
// cluster, fatline, reader, technocore, storage, datasphered, and bucket
// read, what the reader is given once there is a bucket. It reads the
// cluster, Google's side and this machine, and asks no command.
func (r *wholeRig) lacks(t *testing.T) (lacks []string) {
	t.Helper()
	h := r.holdings()
	need := func(ok bool, format string, args ...any) {
		if !ok {
			lacks = append(lacks, fmt.Sprintf(format, args...))
		}
	}
	const ns = tcdeploy.DefaultNamespace
	for _, o := range wholeObjects {
		in := ns
		if !kindNamed(o.kind).Namespaced {
			in = ""
		}
		need(r.holds(objectPath(o.kind, in, o.name)), "%s: no %s %s in the cluster", o.part, o.kind, o.name)
	}

	// Nothing else, a second load balancer least of all, and nothing that a
	// plan stood in the place of what was not known yet.
	for _, at := range slices.Sorted(maps.Keys(h.written)) {
		is := func(o struct{ part, kind, name string }) bool {
			return at == objectPath(o.kind, ns, o.name) || at == objectPath(o.kind, "", o.name)
		}
		need(at == objectPath("Namespace", "", ns) || slices.ContainsFunc(wholeObjects, is), "cluster: it also has %s", at)
		need(!standsIn(h.written[at]), "cluster: %s holds a plan's stand-in", at)
	}
	// told is whether the workload is started with these, each a whole
	// argument.
	told := func(part, kind, name string, args ...string) {
		for _, arg := range args {
			need(slices.Contains(strings.Fields(h.written[objectPath(kind, ns, name)]), arg), "%s: it is not started with %s", part, arg)
		}
	}

	// The cluster, and the record of the instance.
	need(len(h.clusters) == 1, "cluster: %d clusters were made", len(h.clusters))
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		return append(lacks, "cluster: no record")
	}
	missing := missingParts(meta) // before what it does not hold is made empty here
	if _, err := r.dir.LoadPending("atlas"); err == nil {
		lacks = append(lacks, "cluster: its pending entry is still there")
	}
	need(meta.Status == config.InstanceRunning, "cluster: recorded as %s", meta.Status)
	need(meta.Endpoint == r.server.Endpoint(), "cluster: recorded with another endpoint")
	if meta.Identity == nil {
		meta.Identity = &config.Identity{}
	}
	node, err := config.ServiceAccountEmail(meta.Identity.NodeAccount, meta.Project)
	nodes, made := h.clusters[planck.ClusterRef{Name: meta.Cluster, Location: meta.Region}]
	need(made, "cluster: none was made under the recorded name and region")
	need(!made || err == nil && nodes == node, "cluster: its nodes run as another account than the recorded one")

	// Its registry, whose images its nodes pull as their own account.
	if meta.Registry == nil {
		meta.Registry = &config.Registry{}
	}
	puller, member := "serviceAccount:"+node, r.readerIs()
	at := planck.RegistryRef{Name: "farcast-" + meta.Name, Location: meta.Region}
	registry, ensured := h.registries[at]
	need(len(h.registries) == 1, "cluster: %d registries were made", len(h.registries))
	need(ensured && at == planck.RegistryRef{Name: meta.Registry.Repository, Location: meta.Registry.Location} && meta.Registry.Prefix == registry.prefix,
		"cluster: its registry is not made and recorded")
	need(slices.Contains(registry.readers, puller) && meta.Registry.Puller == puller, "cluster: its nodes' account may not pull from the registry, or is not recorded")
	need(!slices.ContainsFunc(registry.readers, func(m string) bool { return m != puller && m != member }), "cluster: the registry's policy names somebody else")

	// Every component's image: the one this farcast carries, in the
	// registry, recorded, and what the cluster runs.
	image := func(part string, c components.Component, containers []kube.Container) {
		art, _ := r.carried.Lookup(c.Name)
		recorded := meta.SystemImages[c.Name].Image
		need(strings.HasSuffix(recorded, "@"+art.Manifest) && h.images[recorded] != "", "%s: the image recorded for %s is not the carried one", part, c.Name)
		runs := slices.ContainsFunc(containers, func(k kube.Container) bool { return k.Image == recorded && recorded != "" })
		need(runs, "%s: nothing in the cluster runs the image recorded for %s", part, c.Name)
	}
	deployment := func(name string) []kube.Container {
		d, err := r.peek.GetDeployment(t.Context(), ns, name)
		if err != nil {
			return nil // said above: no such object
		}
		return d.Spec.Template.Spec.Containers
	}

	// FatLine, Shrike beside it, the load balancer and this machine's CA,
	// which signed what the cluster serves with.
	boundary := deployment(fldeploy.DefaultName)
	image("fatline", components.FatLine, boundary)
	image("fatline", components.Shrike, boundary)
	address := r.carrierAddress()
	need(meta.FatLineDeployed && meta.Carrier != nil && address != "" && meta.Carrier.Endpoint == address, "fatline: the record names no carrier with its address")
	need(len(h.cas) == 1, "fatline: this machine held %d CAs", len(h.cas))
	if ca, err := r.dir.LoadInstanceCACert("atlas"); err != nil {
		lacks = append(lacks, "fatline: this machine has no CA")
	} else {
		for _, part := range []string{"fatline", "datasphered"} {
			secret := h.written[objectPath("Secret", ns, part+"-mtls")]
			need(strings.Contains(secret, base64.StdEncoding.EncodeToString(ca)), "%s: its Secret in the cluster is not of this machine's CA", part)
		}
	}

	// The reader: its bindings, its verification, and its read of the
	// registry and the bucket at Google and in the record.
	for _, b := range readerBindings {
		need(r.bindsReader(b), "reader: the %s %s does not give its role to the reader alone", b.kind, b.name)
	}
	reader := meta.Reader
	if reader == nil {
		reader = &config.Reader{}
	}
	need(!reader.GrantedAt.IsZero() && reader.Scope == readerScopeMetered, "reader: not recorded as granted")
	need(slices.Contains(registry.readers, member), "reader: Google does not let it read the registry")
	need(ensured && reader.Repository == registry.prefix, "reader: not recorded as reading the registry")

	// TechnoCore.
	image("technocore", components.TechnoCore, deployment(tcdeploy.DefaultName))
	need(meta.Kernel != nil && meta.Kernel.Deployed && meta.Kernel.Applied, "technocore: not recorded as applied")
	told("technocore", "Deployment", tcdeploy.DefaultName, "--instance="+meta.Name, fmt.Sprintf("--cost-limit=%g", meta.CostLimit.Amount))

	// The bucket and the keyring.
	if meta.Storage == nil {
		meta.Storage = &config.Storage{}
	}
	bucket := meta.Storage.Bucket
	policy := h.buckets[bucket]
	need(len(h.buckets) == 1, "storage: %d buckets were made", len(h.buckets))
	need(bucket != "" && policy != nil && !meta.Storage.CreatedAt.IsZero(), "storage: the bucket is not made and recorded")
	need(bucket != "" && reader.Bucket == bucket, "bucket read: the reader is not recorded as reading the bucket")
	need(policyHolds(policy, readerBucketRoles, member), "bucket read: Google does not let the reader read the bucket")
	raw, err := r.dir.LoadInstanceKeyring("atlas")
	keyring, perr := datasphere.ParseKeyring(raw)
	if err != nil || perr != nil {
		lacks = append(lacks, "storage: this machine has no keyring")
	} else {
		have := []string{}
		for _, e := range keyring.KEKs() {
			have = append(have, e.ID.String())
		}
		slices.Sort(have)
		need(slices.Equal(have, slices.Sorted(slices.Values(h.keys))), "storage: this machine held keys its keyring has not")
	}

	// The keyholder, its pin and its own grant on the bucket.
	holder, err := r.peek.GetStatefulSet(t.Context(), ns, dsdeploy.DefaultName)
	if err != nil {
		holder = kube.StatefulSet{} // said above
	}
	image("datasphered", components.Datasphered, holder.Spec.Template.Spec.Containers)
	need(meta.Keyholder != nil && meta.Keyholder.Deployed && meta.Keyholder.Image == meta.SystemImages[components.Datasphered.Name].Image, "datasphered: not recorded as deployed")
	need(meta.Keyholder != nil && meta.Keyholder.Applied, "datasphered: not recorded as applied")
	told("datasphered", "StatefulSet", dsdeploy.DefaultName, "--instance="+meta.Name, "--bucket="+bucket, "--project="+meta.Project, "--location="+meta.Storage.Location)
	pinned, err := r.peek.GetConfigMap(t.Context(), ns, dsdeploy.PinConfigMapName(""))
	pin, present, perr := dskeyholder.ParsePinAnySize(pinned.Data[dsdeploy.PinKey])
	need(err == nil && perr == nil && present && pinVerdict(pin, keyring) == nil, "datasphered: no pin in the cluster that this machine's keyring meets")
	need(h.pinReplaces == 0, "datasphered: the pin was replaced %d times", h.pinReplaces)

	// Who may use the bucket: the keyholder's own ServiceAccount, by its uid
	// in the project's pool, and the reader, each in its own roles.
	own := ""
	account, err := r.peek.GetObject(t.Context(), kindNamed("ServiceAccount"), ns, dsdeploy.DefaultName)
	number, nerr := strconv.ParseInt(meta.Identity.ProjectNumber, 10, 64)
	if err == nil && nerr == nil && account.Metadata.UID != "" {
		own = uidMember(number, meta.Project, account.Metadata.UID)
	}
	need(own != "" && policyHolds(policy, bucketRoles, own), "datasphered: Google does not let its ServiceAccount use the bucket")
	for _, role := range slices.Sorted(maps.Keys(policy)) {
		for _, m := range policy[role] {
			may := m == own && slices.Contains(bucketRoles, role) || m == member && slices.Contains(readerBucketRoles, role)
			need(may, "storage: the bucket's policy gives %s to somebody who should not have it", role)
		}
	}

	// What 'instances' says of the record (missingParts), each part under
	// this check's own word for it. A reader that lacks the bucket alone is
	// what a bucket made after its grant leaves.
	word := map[string]string{floorCarrier: "fatline", floorKeyholder: "datasphered"}
	if !reader.GrantedAt.IsZero() && ensured && reader.Repository == registry.prefix {
		word[partReader] = "bucket read"
	}
	for _, part := range missing {
		lacks = append(lacks, fmt.Sprintf("%s: the record does not show the part %s", cmp.Or(word[part], part), part))
	}
	return lacks
}
