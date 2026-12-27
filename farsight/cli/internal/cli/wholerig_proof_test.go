//go:build unix

package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/fatline/tunnel"
	"github.com/sofmon/farcast/planck"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// The rig of a whole FarCast (wholerig_test.go), proved on what farcast does
// today: that its command lines, each by its own plan and that plan's
// digest, make a whole FarCast on it, that it is whole no sooner, and that a
// stop on the way is made good by the same command line; that it refuses the
// reader what neither the cluster nor Google gives it, and a dial of the
// tunnel what a real one would; and that wholeFarCast says so when any one
// thing is missing, is there twice or is somebody else's.

// wholeSteps are the command lines that make a whole FarCast today, in
// order, and the parts that are still wanting after each.
var wholeSteps = []struct {
	line  []string
	wants []string
}{
	{[]string{"install", "--name", "atlas"}, []string{"bucket read", "datasphered", "fatline", "reader", "storage", "technocore"}},
	{[]string{"connect", "atlas"}, []string{"bucket read", "datasphered", "reader", "storage", "technocore"}},
	{[]string{"reader", "grant", "atlas"}, []string{"bucket read", "datasphered", "storage", "technocore"}},
	{[]string{"kernel", "deploy", "atlas"}, []string{"bucket read", "datasphered", "storage"}},
	{[]string{"storage", "deploy", "atlas", "--grant-bucket"}, []string{"bucket read"}},
	{[]string{"reader", "grant", "atlas"}, nil},
}

// madeWhole is a rig on which wholeSteps were run.
func madeWhole(t *testing.T) *wholeRig {
	t.Helper()
	r := newWholeRig(t)
	for _, step := range wholeSteps {
		r.planAndConfirm(t, step.line...)
	}
	return r
}

// parts is the parts lacks names.
func parts(lacks []string) []string {
	var out []string
	for _, l := range lacks {
		part, _, _ := strings.Cut(l, ": ")
		out = noted(out, part)
	}
	slices.Sort(out)
	return out
}

// Each command line of today, by --plan and then --confirm, makes its part
// and no other, and the last makes the FarCast whole. connect, and no line
// before it, dials the tunnel. A plan made again on it finds a plan to make,
// and changes nothing.
func TestWholeRigMakesAWholeFarCast(t *testing.T) {
	r := newWholeRig(t)
	if lacks := r.lacks(t); len(lacks) != len(wholeObjects)+2 || !slices.Contains(lacks, "cluster: 0 clusters were made") || !slices.Contains(lacks, "cluster: no record") {
		t.Errorf("before anything is made the rig lacks %q; want every object, the cluster and its record", lacks)
	}
	for i, step := range wholeSteps {
		r.planAndConfirm(t, step.line...)
		if dials := r.dialed(); (dials > 0) != (i > 0) {
			t.Errorf("after %v the tunnel was dialed %d times", step.line, dials)
		}
		if got := parts(r.lacks(t)); !slices.Equal(got, step.wants) {
			t.Fatalf("after %v the rig lacks %v; want %v:\n%s", step.line, got, step.wants, strings.Join(r.lacks(t), "\n"))
		}
	}
	wholeFarCast(t, r)

	// wholeObjects is every object farcast sent, and no other.
	want := []string{objectPath("Namespace", "", tcdeploy.DefaultNamespace)}
	for _, o := range wholeObjects {
		in := ""
		if kindNamed(o.kind).Namespaced {
			in = tcdeploy.DefaultNamespace
		}
		want = append(want, objectPath(o.kind, in, o.name))
	}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(r.holdings().written)); !slices.Equal(got, want) {
		t.Errorf("farcast sent\n%s\nand wholeObjects names\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Plans of a FarCast that is whole, and the read commands, which run as
	// its reader.
	for _, step := range wholeSteps[2:] {
		r.plan(t, step.line...)
	}
	asReader := func(name string, read func() (said string, code int)) {
		t.Helper()
		writer := r.writerUses()
		if said, code := read(); code != 0 || r.writerUses() != writer {
			t.Errorf("%s exited %d, the writer used: %t\n%s", name, code, r.writerUses() != writer, printable(said))
		}
	}
	asReader("ps", func() (string, int) {
		stdout, stderr, code := r.farcast(t, "ps", "atlas")
		return stdout + stderr, code
	})
	// world through the router would dial the address the cluster gave, off
	// this machine, so it gets a tunnel that does not answer.
	asReader("world", func() (string, int) {
		forgetRoleCredentials()
		env, out, errb := installEnvAt(r.dir, output.ModeJSON, nil)
		err := (&worldCommand{connect: func(context.Context, string, tunnel.ClientIdentity) (worldTunnel, error) {
			return nil, errors.New("rig: the tunnel does not answer")
		}}).Run(t.Context(), env, []string{"atlas"})
		return out.String() + errb.String(), exitCodeOf(err)
	})
	wholeFarCast(t, r)
}

// A command line stopped where Google, the registry or the cluster refuses
// it leaves its own part wanting and none that was there, and the same line
// again goes on from there: at the end there is one of everything.
func TestWholeRigGoesOnAfterAStop(t *testing.T) {
	r := newWholeRig(t)
	refuse := func(call string) func() {
		return func() { r.refuse[call] = errEventCause }
	}
	path := func(kind, name string) string { return objectPath(kind, tcdeploy.DefaultNamespace, name) }
	fail := func(method, path string) func() {
		return func() { r.server.Fail(method, path, 403, kube.Status{}) }
	}
	// By step of wholeSteps: the part the line makes, and what stops it.
	stops := []struct {
		part string
		by   []func()
	}{
		{"cluster", []func(){func() { r.fp.createErr = errEventCause }}},
		{"fatline", []func(){refuse("push shrike"), fail("PATCH", path("Deployment", "fatline"))}},
		{"reader", []func(){fail("PATCH", path("RoleBinding", readerRole)), func() { r.fp.roleGrantErr = errEventCause }}},
		{"technocore", []func(){refuse("push technocore"), fail("PATCH", path("Deployment", "technocore"))}},
		{"datasphered", []func(){refuse("EnsureBucket"), refuse("push datasphered"), refuse("EnsureGrant"),
			fail("POST", strings.TrimSuffix(path("ConfigMap", ""), "/")), fail("PATCH", path("StatefulSet", "datasphered"))}},
		{"bucket read", []func(){refuse("EnsureMemberGrant")}},
	}
	for i, step := range wholeSteps {
		for n, stop := range stops[i].by {
			_, digest := r.plan(t, step.line...)
			before := parts(r.lacks(t))
			stop()
			stdout, _, code := r.farcast(t, append(slices.Clone(step.line), "--confirm", digest)...)
			clear(r.refuse)
			r.fp.createErr, r.fp.roleGrantErr = nil, nil
			after := parts(r.lacks(t))
			if code == 0 || !slices.Contains(after, stops[i].part) {
				t.Errorf("%v, stop %d: exited %d, and the rig lacks %v:\n%s", step.line, n, code, after, printable(stdout))
			}
			for _, part := range after {
				if i > 0 && !slices.Contains(before, part) {
					t.Errorf("%v, stop %d: the rig lacks %s, which it had", step.line, n, part)
				}
			}
		}
		r.planAndConfirm(t, step.line...)
		if got := parts(r.lacks(t)); !slices.Equal(got, step.wants) {
			t.Fatalf("after %v the rig lacks %v; want %v", step.line, got, step.wants)
		}
	}
	wholeFarCast(t, r)
}

// asReader is the instance's reader as farcast opens it to verify it.
func (r *wholeRig) asReader(t *testing.T) readerVerifier {
	t.Helper()
	forgetRoleCredentials()
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	v, err := openReaderVerifier(clusterRef{Dir: r.dir, Meta: meta, Warn: &strings.Builder{}})
	if err != nil {
		t.Fatalf("the reader did not open: %v", err)
	}
	return v
}

// The reader reads what the bindings the cluster holds give it, and nothing
// before they are there: with one binding refused, only what the others
// give; and nothing by a binding of another account.
func TestWholeRigReaderFollowsTheCluster(t *testing.T) {
	r := newWholeRig(t)
	r.planAndConfirm(t, wholeSteps[0].line...)
	r.planAndConfirm(t, wholeSteps[1].line...)
	reads := func() (namespaces, pin, account error) {
		c := r.asReader(t).(interface {
			readerVerifier
			keyholderPlanReader
		})
		_, namespaces = c.NamespacesLabelled(t.Context(), readerGrantSelector)
		_, _, _, pin = c.ConfigMapData(t.Context(), tcdeploy.DefaultNamespace, dsdeploy.PinConfigMapName(""))
		_, account = c.GetMeta(t.Context(), kindNamed("ServiceAccount"), tcdeploy.DefaultNamespace, "farcast-builder")
		return namespaces, pin, account
	}
	want := func(when string, may [3]bool) {
		t.Helper()
		a, b, c := reads()
		for i, err := range []error{a, b, c} {
			// What is not there yet is an answer too, to one who may ask.
			answered := err == nil || errors.Is(err, tkube.ErrNotFound)
			if refused := errors.Is(err, tkube.ErrForbidden); answered != may[i] || refused == may[i] {
				t.Errorf("%s, read %d of the reader's: %v; want it allowed: %t", when, i, err, may[i])
			}
		}
	}
	want("before the grant", [3]bool{})

	binding := objectPath("RoleBinding", tcdeploy.DefaultNamespace, readerRole)
	r.server.Fail("PATCH", binding, 403, kube.Status{})
	_, digest := r.plan(t, wholeSteps[2].line...)
	if _, _, code := r.farcast(t, append(slices.Clone(wholeSteps[2].line), "--confirm", digest)...); code == 0 {
		t.Error("reader grant ended well with a binding refused")
	}
	want("with one binding refused", [3]bool{true, false, true})

	r.planAndConfirm(t, wholeSteps[2].line...)
	want("once granted", [3]bool{true, true, true})

	r.lock.Lock()
	r.written[binding] = strings.ReplaceAll(r.written[binding], r.e.readerEmail, r.e.writerEmail)
	r.lock.Unlock()
	want("with another account's binding", [3]bool{true, false, true})
}

// The tunnel answers this machine, at the address the cluster gave and the
// record keeps, and nobody else: no other address, no client of another CA,
// and no client that trusts another CA than FatLine's. Each dial counts, and
// connect dials on through the tries that go unanswered.
func TestWholeRigsTunnelAnswersThisMachineAlone(t *testing.T) {
	r := newWholeRig(t)
	r.planAndConfirm(t, wholeSteps[0].line...)
	other, err := identity.Mint("atlas")
	if err != nil {
		t.Fatal(err)
	}
	theirs := config.MTLSMaterial{CACertPEM: other.CACertPEM, ClientCertPEM: other.ClientCertPEM, ClientKeyPEM: other.ClientKeyPEM}
	const address = "https://203.0.113.10:8443"
	dial := func(m config.MTLSMaterial, endpoint string) error {
		t.Helper()
		id, err := clientIdentity(m, "atlas")
		if err != nil {
			t.Fatal(err)
		}
		before := r.dialed()
		_, err = r.dial(t.Context(), endpoint, id)
		if r.dialed() != before+1 {
			t.Errorf("the dial was counted %d times", r.dialed()-before)
		}
		return err
	}
	if dial(theirs, address) == nil {
		t.Error("the tunnel answers before there is one")
	}

	before := r.dialed()
	r.silentFor(2)
	r.planAndConfirm(t, wholeSteps[1].line...)
	if n := r.dialed() - before; n != 3 {
		t.Errorf("connect dialed %d times through two silent tries; want 3", n)
	}

	ours, err := r.dir.LoadInstanceMTLS("atlas")
	if err != nil {
		t.Fatal("this machine's identity could not be loaded")
	}
	if err := dial(ours, address); err != nil {
		t.Errorf("the tunnel refuses this machine: %v", err)
	}
	mixed := theirs
	mixed.CACertPEM = ours.CACertPEM
	distrusting := ours
	distrusting.CACertPEM = theirs.CACertPEM
	for _, row := range []struct {
		name, endpoint string
		as             config.MTLSMaterial
		says           string
	}{
		{"another address", "https://192.0.2.1:8443", ours, "not the address"},
		{"another port", "https://203.0.113.10:443", ours, "not the address"},
		{"a client of another CA", address, mixed, "FatLine refuses the client"},
		{"a client that trusts another CA", address, distrusting, "the client refuses FatLine"},
	} {
		if err := dial(row.as, row.endpoint); err == nil || !strings.Contains(err.Error(), row.says) {
			t.Errorf("%s: %v; want %q", row.name, err, row.says)
		}
	}
	r.saveRecord(t, func(m *config.InstanceMetadata) { m.Carrier.Endpoint = "192.0.2.1:8443" })
	if dial(ours, "https://192.0.2.1:8443") == nil {
		t.Error("the tunnel answers at an address the record has and the cluster never gave")
	}
}

// faults takes what the rig would fail its test for.
type faults struct {
	testing.TB
	said []string
}

func (f *faults) Errorf(format string, args ...any) {
	f.said = append(f.said, fmt.Sprintf(format, args...))
}

// Google's side of the rig asks whose token it was handed: the reader reads
// the registry, its images and the bucket only once granted, never sees a
// policy, and is refused every change, which fails the test that asked.
func TestWholeRigAsksWhoseTokenItIs(t *testing.T) {
	r := newWholeRig(t)
	for _, step := range wholeSteps[:5] {
		r.planAndConfirm(t, step.line...)
	}
	forgetRoleCredentials()
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	ctx := t.Context()
	open := func(role kube.Identity) (planck.Provider, bucketGrants) {
		source := func(kind roleSourceKind, s kube.Scopes) roleSource {
			src, err := readerProbeSource(r.dir, meta, kind, s)
			if role == kube.Writer {
				src, err = writerKindSource(r.dir, meta, writerConsent(consentYes, true), s)
			}
			if err != nil {
				t.Fatalf("no source of the %s: %v", role, err)
			}
			return src
		}
		p, err := defaultProviderOpener(meta, source(sourcePlan, kube.ScopesRegistry))
		if err != nil {
			t.Fatalf("planck did not open as the %s: %v", role, err)
		}
		g, err := openInstanceBucketGrants(ctx, nil, meta, source(sourceStorageRead, kube.ScopesStorage))
		if err != nil {
			t.Fatalf("the bucket's policy did not open as the %s: %v", role, err)
		}
		return p, g
	}
	reader, readerDisk := open(kube.Reader)
	writer, writerDisk := open(kube.Writer)
	bucket, ref := meta.Storage.Bucket, registryRefFor(meta)
	member := readerMember(r.e.readerEmail)
	access := reader.(planck.RegistryReaderAccess)

	// Granted the registry, by step 3, and not the bucket.
	if err := access.RegistryReadable(ctx, ref); err != nil {
		t.Errorf("the granted reader reads the registry: %v", err)
	}
	if _, _, _, err := readerDisk.State(ctx, bucket, bucketRoles, member, "nobody"); !errors.Is(err, datasphere.ErrPermissionDenied) {
		t.Errorf("the reader reads the bucket ungranted: %v", err)
	}
	if state, _, _, err := writerDisk.State(ctx, bucket, readerBucketRoles, member, "nobody"); err != nil || state != datasphere.GrantMissing {
		t.Errorf("the writer finds the reader's grant %s, %v; want it missing", state, err)
	}
	if _, err := writerDisk.EnsureMember(ctx, bucket, readerBucketRoles, member); err != nil {
		t.Fatalf("the writer grants the reader the bucket: %v", err)
	}
	if state, _, _, err := readerDisk.State(ctx, bucket, bucketRoles, member, "nobody"); err != nil || state != datasphere.GrantUnknown {
		t.Errorf("the granted reader finds a grant %s, %v; want the policy unknown to it", state, err)
	}
	if state, _, _, err := writerDisk.State(ctx, bucket, readerBucketRoles, member, "nobody"); err != nil || state != datasphere.GrantPresent {
		t.Errorf("the writer finds the reader's grant %s, %v; want it present", state, err)
	}

	// Ungranted the registry again, nothing of it.
	r.registries[ref] = rigRegistry{prefix: r.registries[ref].prefix}
	images := rigImages{rig: r}
	tag := registryPrefix(meta) + "/" + components.FatLine.ImagePath + ":" + testVersion
	if err := access.RegistryReadable(ctx, ref); !errors.Is(err, planck.ErrRegistryRefused) {
		t.Errorf("the ungranted reader reads the registry: %v", err)
	}
	if _, err := images.Resolve(ctx, tag, "", string(kube.Reader)); !errors.Is(err, planck.ErrRegistryRefused) {
		t.Errorf("the ungranted reader resolves an image: %v", err)
	}
	if ref, err := images.Resolve(ctx, tag, "", string(kube.Writer)); err != nil || !strings.HasSuffix(ref, "@"+r.carried.arts[components.FatLine.Name].Manifest) {
		t.Errorf("the writer resolves FatLine's tag to %s, %v", ref, err)
	}

	// Every change, asked for as the reader.
	f := &faults{TB: t}
	r.t = f
	spec, err := clusterSpec(meta)
	if err != nil {
		t.Fatal("the record has no cluster's spec")
	}
	before := r.made()
	changes := map[string]func() error{
		"CreateCluster": func() error { _, err := reader.CreateCluster(ctx, spec); return err },
		"EnsureRegistry": func() error {
			_, err := reader.(planck.RegistryProvider).EnsureRegistry(ctx, registrySpec(meta))
			return err
		},
		"GrantRegistryRole": func() error { _, err := access.GrantRegistryRole(ctx, ref, readerRepositoryRole, member); return err },
		"EnsureGrant":       func() error { _, err := readerDisk.Ensure(ctx, bucket, bucketRoles, member, "nobody"); return err },
		"EnsureMemberGrant": func() error { _, err := readerDisk.EnsureMember(ctx, bucket, readerBucketRoles, member); return err },
	}
	changes["push"] = func() error {
		_, err := images.PushEmbedded(ctx, image.EmbeddedOptions{Ref: tag, Manifest: sha("9")}, "", string(kube.Reader))
		return err
	}
	for name, change := range changes {
		f.said = nil
		if err := change(); !errors.Is(err, errRigReaderWrites) || len(f.said) != 1 || !strings.Contains(f.said[0], name) {
			t.Errorf("%s as the reader: %v, and the rig said %q", name, err, f.said)
		}
	}
	if r.made() != before {
		t.Error("the reader changed what Google holds")
	}
	if c, err := writer.CreateCluster(ctx, spec); err != nil || c.Created || len(r.clusters) != 1 {
		t.Errorf("the writer's second create: %v, and %d clusters; want the one there", err, len(r.clusters))
	}
}

// Google's side of the rig keeps what it makes by name and region: the same
// again is the one there, another name or another region is another one, and
// wholeFarCast counts them. Neither a cluster nor a registry is made for
// nodes of no account.
func TestWholeRigKeepsWhatItMakesByName(t *testing.T) {
	r := madeWhole(t)
	forgetRoleCredentials()
	meta := loadedRecord(t, r.dir, "atlas")
	src, err := writerKindSource(r.dir, meta, writerConsent(consentYes, true), kube.ScopesRegistry)
	if err != nil {
		t.Fatal("no source of the writer")
	}
	p, err := defaultProviderOpener(meta, src)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := clusterSpec(meta)
	if err != nil {
		t.Fatal("the record has no cluster's spec")
	}
	makes := []struct {
		what string
		make func(name, region, node string) error
		own  [3]string // name, region and node account
	}{
		{"clusters", func(name, region, node string) error {
			_, err := p.CreateCluster(t.Context(), planck.ClusterSpec{Name: name, Location: region, NodeServiceAccount: node})
			return err
		}, [3]string{spec.Name, spec.Location, spec.NodeServiceAccount}},
		{"registries", func(name, region, node string) error {
			_, err := p.(planck.RegistryProvider).EnsureRegistry(t.Context(), planck.RegistrySpec{Name: name, Location: region, NodeServiceAccount: node})
			return err
		}, [3]string{meta.Name, meta.Region, spec.NodeServiceAccount}},
	}
	for _, m := range makes {
		name, region, node := m.own[0], m.own[1], m.own[2]
		if err := m.make(name, region, ""); !errors.Is(err, errRigNoNodeAccount) {
			t.Errorf("%s for nodes of no account: %v", m.what, err)
		}
		if err := m.make(name, region, node); err != nil {
			t.Errorf("the same of %s again: %v", m.what, err)
		}
		wholeFarCast(t, r)
		saved := r.holdings()
		for n, other := range [][2]string{{"another", region}, {name, "europe-west4"}} {
			if err := m.make(other[0], other[1], node); err != nil {
				t.Errorf("another of %s: %v", m.what, err)
			}
			want := fmt.Sprintf("cluster: %d %s were made", n+2, m.what)
			if lacks := r.lacks(t); !slices.Equal(lacks, []string{want}) {
				t.Errorf("wholeFarCast says %q; want %q", lacks, want)
			}
		}
		r.held = saved
	}
	if err := makes[0].make(spec.Name, spec.Location, r.e.writerEmail); !errors.Is(err, planck.ErrClusterForeign) {
		t.Errorf("a create for nodes of another account: %v", err)
	}
	wholeFarCast(t, r)
}

// wholeFarCast says each thing that is missing, each there twice and each
// that is somebody else's, on a rig that is whole but for it.
func TestWholeFarCastSaysWhatIsWrong(t *testing.T) {
	r := madeWhole(t)
	wholeFarCast(t, r)
	edit := func(edit func(m *config.InstanceMetadata)) func() {
		return func() { r.saveRecord(t, edit) }
	}
	drop := func(role string) func() {
		return func() {
			for _, policy := range r.buckets {
				policy[role] = nil
			}
		}
	}
	// cluster and registry put another in the place of the instance's own,
	// under a name and in a region, for nodes of an account and with the
	// members that may read it.
	cluster := func(at planck.ClusterRef, node string) func() {
		return func() { clear(r.clusters); r.clusters[at] = node }
	}
	registry := func(ref planck.RegistryRef, readers ...string) func() {
		return func() {
			for _, was := range r.registries {
				clear(r.registries)
				r.registries[ref] = rigRegistry{prefix: was.prefix, readers: readers}
			}
		}
	}
	meta := loadedRecord(t, r.dir, "atlas")
	clusterAt, registryAt := planck.ClusterRef{Name: meta.Cluster, Location: meta.Region}, registryRefFor(meta)
	node, reader, writer := "serviceAccount:"+r.e.nodeEmail, "serviceAccount:"+r.e.readerEmail, "serviceAccount:"+r.e.writerEmail
	// rebound sends a binding of the reader's again with now in the place of
	// was, and member does so with the members of the bucket's policy.
	rebound := func(b readerBinding, was, now string) func() {
		return func() { r.written[b.path()] = strings.ReplaceAll(r.written[b.path()], was, now) }
	}
	member := func(was, now string) func() {
		return func() {
			for _, policy := range r.buckets {
				for role, members := range policy {
					members = slices.Clone(members)
					for i, m := range members {
						members[i] = strings.Replace(m, was, now, 1)
					}
					policy[role] = members
				}
			}
		}
	}
	secret := func(part string) func() {
		return func() { r.written[objectPath("Secret", tcdeploy.DefaultNamespace, part+"-mtls")] = "another CA's" }
	}
	// started sends a workload again with now in the place of was.
	started := func(kind, name, was, now string) func() {
		at := objectPath(kind, tcdeploy.DefaultNamespace, name)
		if !strings.Contains(r.written[at], was) {
			t.Fatalf("the %s %s holds no %s", kind, name, was)
		}
		return func() { r.written[at] = strings.Replace(r.written[at], was, now, 1) }
	}
	record, keyring := r.recordBytes(t), r.dir.InstanceKeyringPath("atlas")
	for name, row := range map[string]struct {
		spoil func()
		want  string
	}{
		"two clusters":                     {func() { r.clusters[planck.ClusterRef{Name: "another"}] = r.e.nodeEmail }, "cluster: 2 clusters were made"},
		"another cluster":                  {cluster(planck.ClusterRef{Name: "another", Location: meta.Region}, r.e.nodeEmail), "cluster: none was made under the recorded name"},
		"a cluster elsewhere":              {cluster(planck.ClusterRef{Name: meta.Cluster, Location: "europe-west4"}, r.e.nodeEmail), "cluster: none was made under the recorded name"},
		"nodes of another":                 {cluster(clusterAt, r.e.writerEmail), "cluster: its nodes run as another account"},
		"two registries":                   {func() { r.registries[planck.RegistryRef{Name: "farcast-another"}] = rigRegistry{} }, "cluster: 2 registries were made"},
		"another registry":                 {registry(planck.RegistryRef{Name: "farcast-another", Location: meta.Region}, node, reader), "cluster: its registry is not made"},
		"a registry elsewhere":             {registry(planck.RegistryRef{Name: registryAt.Name, Location: "europe-west4"}, node, reader), "cluster: its registry is not made"},
		"another's pull":                   {registry(registryAt, writer, reader), "cluster: its nodes' account may not pull"},
		"a pull not recorded":              {edit(func(m *config.InstanceMetadata) { m.Registry.Puller = writer }), "cluster: its nodes' account may not pull"},
		"a stranger pulls":                 {registry(registryAt, node, reader, "allUsers"), "cluster: the registry's policy names somebody else"},
		"not running":                      {edit(func(m *config.InstanceMetadata) { m.Status = config.InstanceProvisioning }), "cluster: recorded as"},
		"another endpoint":                 {edit(func(m *config.InstanceMetadata) { m.Endpoint = "127.0.0.1:1" }), "cluster: recorded with another endpoint"},
		"no registry":                      {edit(func(m *config.InstanceMetadata) { m.Registry.Prefix = "elsewhere" }), "cluster: its registry"},
		"another image recorded":           {edit(func(m *config.InstanceMetadata) { m.SystemImages["shrike"] = m.SystemImages["fatline"] }), "fatline: the image recorded for shrike"},
		"an image never pushed":            {func() { clear(r.images) }, "technocore: the image recorded for technocore"},
		"not deployed":                     {edit(func(m *config.InstanceMetadata) { m.FatLineDeployed = false }), "fatline: the record names no carrier"},
		"no address":                       {edit(func(m *config.InstanceMetadata) { m.Carrier.Endpoint = "" }), "fatline: the record names no carrier"},
		"another address":                  {edit(func(m *config.InstanceMetadata) { m.Carrier.Endpoint = "192.0.2.1:8443" }), "fatline: the record names no carrier"},
		"two CAs":                          {func() { r.cas = append(r.cas, "another") }, "fatline: this machine held 2 CAs"},
		"FatLine of another CA":            {secret("fatline"), "fatline: its Secret"},
		"keyholder of another CA":          {secret("datasphered"), "datasphered: its Secret"},
		"reader not granted":               {edit(func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} }), "reader: not recorded as granted"},
		"registry not recorded":            {edit(func(m *config.InstanceMetadata) { m.Reader.Repository = "" }), "reader: not recorded as reading the registry"},
		"registry not granted":             {registry(registryAt, node), "reader: Google does not let it read the registry"},
		"registry granted to another":      {registry(registryAt, node, writer), "reader: Google does not let it read the registry"},
		"another bound":                    {rebound(readerBindings[1], r.e.readerEmail, r.e.writerEmail), "reader: the RoleBinding farcast-reader does not"},
		"another bound in every namespace": {rebound(readerBindings[0], r.e.readerEmail, r.e.writerEmail), "reader: the ClusterRoleBinding farcast-reader-namespaces does not"},
		"another bound to the accounts":    {rebound(readerBindings[2], r.e.readerEmail, r.e.writerEmail), "reader: the RoleBinding farcast-reader-serviceaccounts does not"},
		"another role bound":               {rebound(readerBindings[2], "name: farcast-reader-serviceaccounts", "name: farcast-reader"), "reader: the RoleBinding farcast-reader-serviceaccounts does not"},
		"another kind of role bound":       {rebound(readerBindings[1], "kind: ClusterRole", "kind: Role"), "reader: the RoleBinding farcast-reader does not"},
		"another bound beside it": {func() {
			r.written[readerBindings[1].path()] += "- apiGroup: rbac.authorization.k8s.io\n  kind: User\n  name: " + r.e.writerEmail + "\n"
		}, "reader: the RoleBinding farcast-reader does not"},
		"bucket not recorded":       {edit(func(m *config.InstanceMetadata) { m.Reader.Bucket = "" }), "bucket read: the reader is not recorded"},
		"bucket not granted":        {drop("roles/storage.objectViewer"), "bucket read: Google does not let the reader"},
		"bucket granted to another": {member(reader, writer), "bucket read: Google does not let the reader"},
		"kernel not applied":        {edit(func(m *config.InstanceMetadata) { m.Kernel.Applied = false }), "technocore: not recorded as applied"},
		"two buckets":               {func() { r.buckets["another"] = map[string][]string{} }, "storage: 2 buckets were made"},
		"bucket only meant":         {edit(func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} }), "storage: the bucket is not made and recorded"},
		"a stranger in it": {func() {
			for _, policy := range r.buckets {
				policy["roles/storage.admin"] = []string{"allUsers"}
			}
		}, "storage: the bucket's policy gives roles/storage.admin to somebody"},
		"a reader that writes": {func() {
			for _, policy := range r.buckets {
				policy["roles/storage.objectAdmin"] = append(slices.Clone(policy["roles/storage.objectAdmin"]), reader)
			}
		}, "storage: the bucket's policy gives roles/storage.objectAdmin to somebody"},
		"two keyrings":             {func() { r.keys = append(r.keys, "another") }, "storage: this machine held keys"},
		"no keyring":               {func() { _ = os.Rename(keyring, keyring+".away") }, "storage: this machine has no keyring"},
		"keyholder not deployed":   {edit(func(m *config.InstanceMetadata) { m.Keyholder.Deployed = false }), "datasphered: not recorded as deployed"},
		"keyholder not applied":    {edit(func(m *config.InstanceMetadata) { m.Keyholder.Applied = false }), "datasphered: not recorded as applied"},
		"'instances' says so too":  {edit(func(m *config.InstanceMetadata) { m.Keyholder.Applied = false }), "datasphered: the record does not show the part keyholder"},
		"a pin replaced":           {func() { r.pinReplaces++ }, "datasphered: the pin was replaced 1 times"},
		"keyholder not granted":    {drop("roles/storage.objectAdmin"), "datasphered: Google does not let its ServiceAccount"},
		"another project's number": {member("/projects/", "/projects/9"), "datasphered: Google does not let its ServiceAccount"},
		"another project's pool":   {member("/workloadIdentityPools/", "/workloadIdentityPools/another-"), "datasphered: Google does not let its ServiceAccount"},
		"the plan's bucket":        {started("StatefulSet", dsdeploy.DefaultName, "--bucket="+meta.Storage.Bucket, "--bucket=farcast-placeholder:bucket:atlas"), "datasphered: it is not started with --bucket="},
		"a stand-in":               {started("StatefulSet", dsdeploy.DefaultName, "--bucket="+meta.Storage.Bucket, "--bucket=farcast-placeholder:bucket:atlas"), "holds a plan's stand-in"},
		"a stand-in in a Secret": {func() {
			r.written[objectPath("Secret", tcdeploy.DefaultNamespace, "datasphered-mtls")] += "\n  x: " + base64.StdEncoding.EncodeToString([]byte("farcast-placeholder:server.crt"))
		}, "holds a plan's stand-in"},
		"another project's bucket": {started("StatefulSet", dsdeploy.DefaultName, "--project=", "--project=another-"), "datasphered: it is not started with --project="},
		"another limit":            {started("Deployment", tcdeploy.DefaultName, "--cost-limit=", "--cost-limit=1"), "technocore: it is not started with --cost-limit="},
		"a second load balancer":   {func() { r.written[objectPath("Service", tcdeploy.DefaultNamespace, "another")] = "type: LoadBalancer" }, "cluster: it also has "},
		"another ServiceAccount":   {member("/kubernetes.serviceaccount.uid/", "/kubernetes.serviceaccount.uid/0"), "datasphered: Google does not let its ServiceAccount"},
	} {
		saved := r.holdings()
		row.spoil()
		lacks := r.lacks(t)
		if !slices.ContainsFunc(lacks, func(l string) bool { return strings.Contains(l, row.want) }) {
			t.Errorf("%s: wholeFarCast says %q; want %q", name, lacks, row.want)
		}
		r.held = saved
		if err := os.WriteFile(filepath.Join(r.dir.InstancePath("atlas"), "metadata.yaml"), record, 0o600); err != nil {
			t.Fatal("the record was not put back")
		}
		if away := keyring + ".away"; os.Rename(away, keyring) != nil && name == "no keyring" {
			t.Fatal("the keyring was not put back")
		}
		if lacks := r.lacks(t); len(lacks) != 0 {
			t.Fatalf("%s: the rig was not put back: %q", name, lacks)
		}
	}

	// And of what the cluster itself holds, which is not put back.
	in := func(name string) map[string]any {
		return map[string]any{"name": name, "namespace": tcdeploy.DefaultNamespace}
	}
	r.server.Put(map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": in(tcdeploy.DefaultName),
		"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "technocore", "image": testNamedImage}}}}}})
	r.server.Put(map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": in(dsdeploy.PinConfigMapName("")), "data": map[string]any{dsdeploy.PinKey: "{"}})
	want := []string{"technocore: nothing in the cluster runs the image recorded for technocore", "datasphered: no pin in the cluster that this machine's keyring meets"}
	if lacks := r.lacks(t); !slices.Equal(lacks, want) {
		t.Errorf("with another kernel and a broken pin in the cluster, wholeFarCast says %q; want %q", lacks, want)
	}
}
