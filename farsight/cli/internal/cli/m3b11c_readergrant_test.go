package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.11, builder C, test 12 (E3, E9): 'farcast reader grant'
// grants the instance's reader its read of the instance's image registry
// and bucket at Google, as the writer, only once it has applied the RBAC,
// verified the reader read-only and recorded that; then it probes each
// granted resource as the reader, retrying a 401 or a 403 while IAM
// propagates, and records each only once the reader has read it. No
// failure message here quotes a path, an email, a key or a drawn ID.

// The record the rig adds to newGrantFixture's: an image registry and a
// created bucket, as connect and storage deploy record them.
const (
	m3b11cPrefix = "us-central1-docker.pkg.dev/proj-test1/farcast-" + grantName
	m3b11cBucket = "farcast-" + grantName + "-0c0c0c0c"
)

// m3b11cJournal is what one reader grant run did, in order: "rbac" (an
// apply as the writer), "verify" (a read or a review as the reader),
// "grant <resource> as <identity>/<consent>" (a grant written at Google),
// "probe <resource> as <identity>" (a probe made), and, at each grant and
// probe, what the record showed then.
type m3b11cJournal struct {
	mu    sync.Mutex
	steps []string
	// atGrant is, at each grant, whether the record showed the reader
	// verified; atProbe, at each probe, the resource's field the record
	// showed ("" for none).
	atGrant []bool
	atProbe []string
}

func (j *m3b11cJournal) add(step string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.steps = append(j.steps, step)
}

// order is the journal's steps with each run of one step folded into one.
func (j *m3b11cJournal) order() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Compact(slices.Clone(j.steps))
}

// count is how many times step was journaled.
func (j *m3b11cJournal) count(step string) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := 0
	for _, s := range j.steps {
		if s == step {
			n++
		}
	}
	return n
}

// m3b11cGrantRig is newGrantFixture's 'reader grant' on a record that names
// an image registry and a bucket, its Google seams journaled: the provider
// opener (fp, wrapped so each grant and probe says who made it), the
// bucket's IAM (bg), the storage token seam (tokens) and the bucket's
// storage (cloud). Its reader is on the uploaded-key route.
type m3b11cGrantRig struct {
	*grantFixture
	j      *m3b11cJournal
	fp     *fakeProvider
	bg     *fakeBucketGrants
	cloud  *m3b11Cloud
	tokens *m3b11TokenJournal
	// opens is each provider and bucket-IAM open, as "provider" or
	// "grants", its source's identity and kind, and its consent's kind.
	opens []string
	// bareProvider: the writer's provider has no
	// planck.RegistryReaderAccess; bareGrants: its storage provider has no
	// bucket IAM (storage.ErrNoBucketGrants).
	bareProvider, bareGrants bool
	// slept counts the fake clock's sleeps; onSleep runs after each.
	slept   int
	onSleep func(n int)
}

// m3b11cProvider is one open of the rig's provider: fp, its grant and
// probe journaled under the open's identity.
type m3b11cProvider struct {
	*fakeProvider
	rig *m3b11cGrantRig
	src roleSource
}

func (p *m3b11cProvider) GrantRegistryRole(ctx context.Context, ref planck.RegistryRef, role, member string) (bool, error) {
	p.rig.j.add(fmt.Sprintf("grant repository as %s/%d", p.src.Identity(), p.src.Consent().Kind()))
	p.rig.noteGrant()
	return p.fakeProvider.GrantRegistryRole(ctx, ref, role, member)
}

func (p *m3b11cProvider) RegistryReadable(ctx context.Context, ref planck.RegistryRef) error {
	p.rig.j.add("probe repository as " + string(p.src.Identity()))
	p.rig.noteProbe(func(r *config.Reader) string { return r.Repository })
	return p.fakeProvider.RegistryReadable(ctx, ref)
}

// m3b11cBare is a provider with no planck.RegistryReaderAccess.
type m3b11cBare struct{ planck.Provider }

// m3b11cGrants is one open of the rig's bucket IAM: bg, its member grant
// journaled under the open's identity.
type m3b11cGrants struct {
	*fakeBucketGrants
	rig *m3b11cGrantRig
	src roleSource
}

func (g *m3b11cGrants) EnsureMember(ctx context.Context, bucket string, roles []string, member string) (bool, error) {
	g.rig.j.add(fmt.Sprintf("grant bucket as %s/%d", g.src.Identity(), g.src.Consent().Kind()))
	g.rig.noteGrant()
	return g.fakeBucketGrants.EnsureMember(ctx, bucket, roles, member)
}

// m3b11cApplier journals each apply of the writer's.
type m3b11cApplier struct {
	clusterApplier
	j *m3b11cJournal
}

func (a m3b11cApplier) Apply(ctx context.Context, manifests []byte) error {
	a.j.add("rbac")
	return a.clusterApplier.Apply(ctx, manifests)
}

// m3b11cVerifier journals each read and review of the reader's.
type m3b11cVerifier struct {
	readerVerifier
	j *m3b11cJournal
}

func (v m3b11cVerifier) NamespacesLabelled(ctx context.Context, selector string) ([]string, error) {
	v.j.add("verify")
	return v.readerVerifier.NamespacesLabelled(ctx, selector)
}

func (v m3b11cVerifier) CanI(ctx context.Context, a kube.ResourceAttributes) (bool, error) {
	v.j.add("verify")
	return v.readerVerifier.CanI(ctx, a)
}

// noteGrant records whether the record shows the reader verified now.
func (r *m3b11cGrantRig) noteGrant() {
	meta, err := r.dir.LoadInstanceMetadata(grantName)
	verified := err == nil && meta.Reader != nil && !meta.Reader.GrantedAt.IsZero()
	r.j.mu.Lock()
	defer r.j.mu.Unlock()
	r.j.atGrant = append(r.j.atGrant, verified)
}

// noteProbe records the field of the reader's record field names now.
func (r *m3b11cGrantRig) noteProbe(field func(*config.Reader) string) {
	shown := "<unloaded>"
	if meta, err := r.dir.LoadInstanceMetadata(grantName); err == nil && meta.Reader != nil {
		shown = field(meta.Reader)
	}
	r.j.mu.Lock()
	defer r.j.mu.Unlock()
	r.j.atProbe = append(r.j.atProbe, shown)
}

// newM3b11cGrantRig is the rig, granted as newGrantFixture's granted says,
// its record naming the registry and the bucket and changed by edit.
func newM3b11cGrantRig(t *testing.T, granted bool, edit func(m *config.InstanceMetadata), opts ...kubetest.Option) *m3b11cGrantRig {
	t.Helper()
	f := newGrantFixture(t, granted, append([]kubetest.Option{grantRBAC(t)}, opts...)...)
	r := &m3b11cGrantRig{grantFixture: f, j: &m3b11cJournal{}, fp: &fakeProvider{}, bg: &fakeBucketGrants{}}
	m3b10cRecordEdit(t, f.dir, grantName, func(m *config.InstanceMetadata) {
		m.Registry = &config.Registry{Prefix: m3b11cPrefix, Repository: "farcast-" + grantName, Location: "us-central1"}
		m.Storage = &config.Storage{Bucket: m3b11cBucket, Location: "us-central1", Provider: "unregistered",
			RecordedAt: grantStart, CreatedAt: grantStart}
		if edit != nil {
			edit(m)
		}
	})
	r.cloud = m3b11CloudFor(t, f.dir, grantName, newDataCloud(grantName), nil)
	r.tokens = m3b11TokensFor(t, nil, func(res m3b11Resolution) {
		r.j.add("probe bucket as " + string(res.Tokens.id))
		r.noteProbe(func(rd *config.Reader) string { return rd.Bucket })
	})
	applier := f.cmd.newApplier
	f.cmd.newApplier = func(ref clusterRef) (clusterApplier, error) {
		a, err := applier(ref)
		if err != nil {
			return nil, err
		}
		return m3b11cApplier{clusterApplier: a, j: r.j}, nil
	}
	f.cmd.newReader = func(ref clusterRef) (readerVerifier, error) {
		v, err := openReaderVerifier(ref)
		if err != nil {
			return nil, err
		}
		return m3b11cVerifier{readerVerifier: v, j: r.j}, nil
	}
	f.cmd.openProvider = func(_ *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		r.opens = append(r.opens, fmt.Sprintf("provider %s/%s/%d", src.Identity(), src.Kind(), src.Consent().Kind()))
		if r.bareProvider && src.Identity() == kube.Writer {
			return m3b11cBare{r.fp}, nil
		}
		return &m3b11cProvider{fakeProvider: r.fp, rig: r, src: src}, nil
	}
	f.cmd.openBucketGrants = func(ctx context.Context, env *Env, meta *config.InstanceMetadata, src roleSource) (bucketGrants, error) {
		r.opens = append(r.opens, fmt.Sprintf("grants %s/%s/%d", src.Identity(), src.Kind(), src.Consent().Kind()))
		if r.bareGrants {
			return nil, storage.ErrNoBucketGrants
		}
		g, err := r.bg.open(ctx, env, meta, src)
		if err != nil {
			return nil, err
		}
		return &m3b11cGrants{fakeBucketGrants: g.(*fakeBucketGrants), rig: r, src: src}, nil
	}
	f.cmd.sleep = func(ctx context.Context, d time.Duration) error {
		r.slept++
		if err := f.clock.Sleep(ctx, d); err != nil {
			return err
		}
		if r.onSleep != nil {
			r.onSleep(r.slept)
		}
		return nil
	}
	return r
}

// readerRecord is the rig's reader as recorded now.
func (r *m3b11cGrantRig) readerRecord(t *testing.T) *config.Reader {
	t.Helper()
	return r.reader(t)
}

// m3b11cAnswered is the consent's kind a terminal's yes gives.
var m3b11cAnswered = devicekey.ConsentAnswered

// m3b11cGrantSteps are a clean run's steps, in order: the RBAC, the
// verification, the two grants as the writer with the terminal's yes, then
// the two probes as the reader.
func m3b11cGrantSteps(consent devicekey.ConsentKind) []string {
	return []string{"rbac", "verify",
		fmt.Sprintf("grant repository as writer/%d", consent), fmt.Sprintf("grant bucket as writer/%d", consent),
		"probe repository as reader", "probe bucket as reader"}
}

func TestM3b11ReaderGrantGrantsTheReadersResources(t *testing.T) {
	member := "serviceAccount:" + grantEmail
	remedy := "run 'farcast reader grant " + grantName + "' again"

	t.Run("the plan states both grants from the record", func(t *testing.T) {
		r := newM3b11cGrantRig(t, false, nil)
		r.cmd.consent = consentFlags{plan: true}
		r.env, r.out, r.errb = testEnvBoth(r.dir, output.ModeJSON)
		if err := r.run(t); err != nil {
			t.Fatalf("reader grant --plan = %s", m3b9dSaid(err))
		}
		b := decodedBound(t, printedDocument(t, r.out.Bytes()))
		var got []plan.Fact
		for _, f := range b.Facts {
			switch f := f.(type) {
			case plan.ReaderGrantFact:
				got = append(got, f)
			case plan.CloudFact:
				got = append(got, f)
			}
		}
		want := []plan.Fact{
			plan.ReaderGrantFact{Type: plan.TypeReaderGrant, Resource: plan.ReaderGrantRepository, Target: m3b11cPrefix, Member: member,
				Roles: []string{"roles/artifactregistry.reader"}},
			plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudArtifactRegistry, Action: plan.CloudSetReaderRepositoryGrant, Target: m3b11cPrefix},
			plan.ReaderGrantFact{Type: plan.TypeReaderGrant, Resource: plan.ReaderGrantBucket, Target: "gs://" + m3b11cBucket, Member: member,
				Roles: []string{"roles/storage.objectViewer", "roles/storage.legacyBucketReader"}},
			plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudStorage, Action: plan.CloudSetReaderBucketGrant, Target: "gs://" + m3b11cBucket},
		}
		if !reflectEqualFacts(got, want) {
			t.Errorf("the plan's reader grants are\n  %+v\nwant\n  %+v", got, want)
		}
		if n := len(b.Facts); n < 2 || b.Facts[n-1].FactType() != plan.TypeIdentityRoute || b.Facts[n-2].FactType() != plan.TypeCloud {
			t.Errorf("the reader grants are not the facts after the RBAC and before the writer's route: %v", b.Facts)
		}
		if len(r.opens) != 0 || len(r.tokens.Resolutions()) != 0 || len(r.j.order()) != 0 {
			t.Errorf("--plan opened %v, resolved %d storage tokens and did %v; want nothing", r.opens, len(r.tokens.Resolutions()), r.j.order())
		}
		for _, edit := range []struct {
			name string
			edit func(m *config.InstanceMetadata)
			want []plan.Fact
		}{
			{"no bucket", func(m *config.InstanceMetadata) { m.Storage = nil }, want[:2]},
			{"no registry", func(m *config.InstanceMetadata) { m.Registry = nil }, want[2:]},
			{"neither", func(m *config.InstanceMetadata) { m.Storage, m.Registry = nil, nil }, nil},
			{"a bucket that was only named", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} }, want[:2]},
		} {
			meta := &config.InstanceMetadata{Name: grantName, Registry: &config.Registry{Prefix: m3b11cPrefix}, Storage: &config.Storage{Bucket: m3b11cBucket, CreatedAt: bucketMadeAt}}
			edit.edit(meta)
			if got := readerGrantFacts(meta, grantEmail, readerGrantResources(meta)); !reflectEqualFacts(got, edit.want) {
				t.Errorf("a record with %s: the reader grants are %+v; want %+v", edit.name, got, edit.want)
			}
		}
	})

	t.Run("the order is rbac then verify then the grants then the probes then the record", func(t *testing.T) {
		r := newM3b11cGrantRig(t, false, nil)
		if err := r.run(t); err != nil {
			t.Fatalf("reader grant = %s\n%s", m3b9dSaid(err), printable(r.errb.String()))
		}
		if got, want := r.j.order(), m3b11cGrantSteps(m3b11cAnswered); !slices.Equal(got, want) {
			t.Errorf("reader grant did\n  %q\nwant\n  %q", got, want)
		}
		if !slices.Equal(r.j.atGrant, []bool{true, true}) {
			t.Errorf("at the grants the record showed the reader verified %v; want it at each", r.j.atGrant)
		}
		if !slices.Equal(r.j.atProbe, []string{"", ""}) {
			t.Errorf("at the probes the record showed the resources %q; want neither recorded before its probe", r.j.atProbe)
		}
		rd := r.readerRecord(t)
		if rd.GrantedAt.IsZero() || rd.Repository != m3b11cPrefix || rd.Bucket != m3b11cBucket {
			t.Errorf("the reader's record shows verified %t, the registry %q and the bucket %q; want both recorded", !rd.GrantedAt.IsZero(), rd.Repository, rd.Bucket)
		}
		if !slices.Equal(r.fp.roleGrants, []roleGrant{{Ref: planck.RegistryRef{Name: "farcast-" + grantName, Location: "us-central1"},
			Role: "roles/artifactregistry.reader", Member: member}}) {
			t.Errorf("the registry grants are %+v; want one, the reader's read on the recorded repository", r.fp.roleGrants)
		}
		if got := r.bg.members(); !slices.Equal(got, []string{"EnsureMember " + member}) || !slices.Equal(r.bg.calls[0].Roles, readerBucketRoles) ||
			r.bg.calls[0].Bucket != m3b11cBucket || r.bg.calls[0].Shared != "" {
			t.Errorf("the bucket grants are %+v; want one, the reader's read of the recorded bucket, removing nobody", r.bg.calls)
		}
		if got, want := r.opens, []string{
			fmt.Sprintf("provider writer/writer/%d", m3b11cAnswered), fmt.Sprintf("grants writer/writer/%d", m3b11cAnswered),
			"provider reader/plan/0",
		}; !slices.Equal(got, want) {
			t.Errorf("the opens are %q; want %q", got, want)
		}
		if got := r.tokens.Identities(); !slices.Equal(got, []kube.Identity{kube.Reader}) {
			t.Errorf("the bucket's probe resolved its tokens as %v; want the reader's once", got)
		}
		if got := r.cloud.by(kube.Reader); len(got) != 1 || got[0].Op != "Validate" || len(r.cloud.by(kube.Writer)) != 0 {
			t.Errorf("the bucket saw %v; want one Validate as the reader and nothing as the writer", r.cloud.seen())
		}
		for _, want := range []string{
			"  the reader " + grantEmail + " may now read the image registry " + m3b11cPrefix + " (roles/artifactregistry.reader)\n",
			"  the reader " + grantEmail + " may now read gs://" + m3b11cBucket + " (roles/storage.objectViewer, roles/storage.legacyBucketReader)\n",
		} {
			if !strings.Contains(r.out.String(), want) {
				t.Errorf("reader grant's result does not say %q", want)
			}
		}
		prompt := fmt.Sprintf(msgReaderGrantPromptGoogle, "roles/artifactregistry.reader on the image registry "+m3b11cPrefix+
			", and roles/storage.objectViewer and roles/storage.legacyBucketReader on gs://"+m3b11cBucket) + "? [y/N]: "
		if !strings.Contains(r.errb.String(), prompt) {
			t.Errorf("the question does not name the grants as %q:\n%s", prompt, printable(r.errb.String()))
		}
	})

	t.Run("a failed verification makes no grant", func(t *testing.T) {
		r := newM3b11cGrantRig(t, false, nil, kubetest.WithAccess(func(id string, a kube.ResourceAttributes) bool {
			return a.Verb == "create" && a.Resource == "deployments"
		}))
		err := r.run(t)
		if err == nil || !strings.Contains(err.Error(), "it is not read-only, so nothing was recorded") {
			t.Fatalf("reader grant = %s; want the read-only refusal", m3b9dSaid(err))
		}
		if len(r.opens) != 0 || len(r.tokens.Resolutions()) != 0 || len(r.fp.grantCalls) != 0 || r.bg.memberSets != 0 {
			t.Errorf("a refused verification opened %v, resolved %d storage tokens and called %v", r.opens, len(r.tokens.Resolutions()), r.fp.grantCalls)
		}
		if rd := r.readerRecord(t); !rd.GrantedAt.IsZero() || rd.Repository != "" || rd.Bucket != "" {
			t.Error("a refused verification recorded the reader")
		}
	})

	t.Run("a failed grant records the reader verified without its resource", func(t *testing.T) {
		r := newM3b11cGrantRig(t, false, nil)
		cause := errors.New("test: the writer may not set the repository's policy")
		r.fp.roleGrantErr = cause
		err := r.run(t)
		want := fmt.Sprintf("instance %q's reader is verified and its RBAC applied, and its grant on %s failed: %s; %s", grantName, m3b11cPrefix, cause, remedy)
		if err == nil || err.Error() != want || !errors.Is(err, cause) {
			t.Fatalf("reader grant = %s\nwant %q", m3b9dSaid(err), want)
		}
		rd := r.readerRecord(t)
		if rd.GrantedAt.IsZero() || rd.Repository != "" || rd.Bucket != m3b11cBucket {
			t.Errorf("the reader's record shows verified %t, the registry %q and the bucket %q; want it verified and the bucket alone",
				!rd.GrantedAt.IsZero(), rd.Repository, rd.Bucket)
		}
		if r.j.count("probe repository as reader") != 0 || r.j.count("probe bucket as reader") != 1 {
			t.Errorf("reader grant did %q; want the bucket's probe alone", r.j.order())
		}
	})

	for _, row := range []struct {
		name                     string
		bareProvider, bareGrants bool
		// target is the refused grant's; repository and bucket are what
		// the record shows after.
		target, repository, bucket string
	}{
		{"a registry provider that cannot grant is refused internal and the bucket is still granted", true, false,
			m3b11cPrefix, "", m3b11cBucket},
		{"a storage provider that cannot grant is refused internal and the registry is still granted", false, true,
			"gs://" + m3b11cBucket, m3b11cPrefix, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newM3b11cGrantRig(t, false, nil)
			r.bareProvider, r.bareGrants = row.bareProvider, row.bareGrants
			err := r.run(t)
			if !errors.Is(err, errNoReaderGrantCapability) || kindOf(classified(err)) != kindInternal ||
				!strings.HasPrefix(err.Error(), fmt.Sprintf("instance %q's reader is verified and its RBAC applied, and its grant on %s failed: ", grantName, row.target)) {
				t.Fatalf("reader grant = %s (kind %s); want the grant on the provider with none refused internal", m3b9dSaid(err), kindOf(classified(err)))
			}
			if rd := r.readerRecord(t); rd.GrantedAt.IsZero() || rd.Repository != row.repository || rd.Bucket != row.bucket {
				t.Errorf("the reader's record shows verified %t, the registry %q and the bucket %q; want %q and %q",
					!rd.GrantedAt.IsZero(), rd.Repository, rd.Bucket, row.repository, row.bucket)
			}
		})
	}

	t.Run("the probes retry a refusal as the reader until it reads", func(t *testing.T) {
		r := newM3b11cGrantRig(t, false, nil)
		refused := fmt.Errorf("test: not yet: %w", planck.ErrRegistryRefused)
		r.fp.readable = []error{refused, refused}
		r.cloud.mu.Lock()
		r.cloud.denyReader = "Validate"
		r.cloud.mu.Unlock()
		r.onSleep = func(n int) {
			if n == 2 {
				r.cloud.mu.Lock()
				r.cloud.denyReader = ""
				r.cloud.mu.Unlock()
			}
		}
		if err := r.run(t); err != nil {
			t.Fatalf("reader grant = %s\n%s", m3b9dSaid(err), printable(r.errb.String()))
		}
		if !slices.Equal(r.clock.slept, []time.Duration{5 * time.Second, 10 * time.Second}) {
			t.Errorf("reader grant waited %v; want 5s then 10s", r.clock.slept)
		}
		if n := strings.Count(r.errb.String(), "IAM changes typically take 2 minutes"); n != 1 {
			t.Errorf("reader grant said why it waits %d times; want once", n)
		}
		if r.j.count("probe repository as reader") != 3 || r.j.count("probe bucket as reader") != 3 {
			t.Errorf("reader grant did %q; want three probes of each as the reader", r.j.steps)
		}
		for _, step := range r.j.steps {
			if strings.HasPrefix(step, "probe ") && !strings.HasSuffix(step, " as reader") {
				t.Errorf("a probe was made as another identity: %q", step)
			}
		}
		if got := r.tokens.Identities(); !slices.Equal(got, []kube.Identity{kube.Reader, kube.Reader, kube.Reader}) {
			t.Errorf("the bucket's probes resolved their tokens as %v; want the reader's thrice", got)
		}
		if rd := r.readerRecord(t); rd.Repository != m3b11cPrefix || rd.Bucket != m3b11cBucket {
			t.Errorf("the reader's record shows the registry %q and the bucket %q; want both recorded", rd.Repository, rd.Bucket)
		}
	})

	t.Run("a probe that times out leaves its field unrecorded", func(t *testing.T) {
		r := newM3b11cGrantRig(t, true, func(m *config.InstanceMetadata) {
			m.Reader.Repository, m.Reader.Bucket = m3b11cPrefix, m3b11cBucket
		})
		refused := fmt.Errorf("test: never: %w", planck.ErrRegistryRefused)
		for range 20 {
			r.fp.readable = append(r.fp.readable, refused)
		}
		err := r.run(t)
		want := fmt.Sprintf("instance %q's reader was granted %s and still cannot read it after 8m0s: %s; %s", grantName, m3b11cPrefix, refused, remedy)
		if err == nil || err.Error() != want || !errors.Is(err, planck.ErrRegistryRefused) {
			t.Fatalf("reader grant = %s\nwant %q", m3b9dSaid(err), want)
		}
		if got := r.clock.Now().Sub(grantStart); got != readerPropagation {
			t.Errorf("reader grant gave up after %s; want %s", got, readerPropagation)
		}
		rd := r.readerRecord(t)
		if rd.GrantedAt.IsZero() || rd.Repository != "" || rd.Bucket != m3b11cBucket {
			t.Errorf("the reader's record shows verified %t, the registry %q and the bucket %q; want the registry cleared and the bucket kept",
				!rd.GrantedAt.IsZero(), rd.Repository, rd.Bucket)
		}
		if r.j.count("probe bucket as reader") != 1 {
			t.Errorf("the bucket, which read at once, was probed %d times", r.j.count("probe bucket as reader"))
		}
	})

	t.Run("a probe that fails otherwise is not retried", func(t *testing.T) {
		r := newM3b11cGrantRig(t, false, nil)
		cause := errors.New("test: the repository is not there")
		r.fp.readable = []error{cause}
		err := r.run(t)
		want := fmt.Sprintf("instance %q's reader was granted %s, and its read of it failed: %s; %s", grantName, m3b11cPrefix, cause, remedy)
		if err == nil || err.Error() != want || !errors.Is(err, cause) {
			t.Fatalf("reader grant = %s\nwant %q", m3b9dSaid(err), want)
		}
		if len(r.clock.slept) != 0 || r.j.count("probe repository as reader") != 1 {
			t.Errorf("reader grant waited %v and probed the registry %d times; want once, with no wait", r.clock.slept, r.j.count("probe repository as reader"))
		}
		if rd := r.readerRecord(t); rd.Repository != "" || rd.Bucket != m3b11cBucket {
			t.Errorf("the reader's record shows the registry %q and the bucket %q; want the bucket alone", rd.Repository, rd.Bucket)
		}
	})

	t.Run("a reader changed meanwhile records nothing of Google", func(t *testing.T) {
		r := newM3b11cGrantRig(t, false, nil)
		r.onSleep = nil
		open := r.cmd.openBucketGrants
		r.cmd.openBucketGrants = func(ctx context.Context, env *Env, meta *config.InstanceMetadata, src roleSource) (bucketGrants, error) {
			m3b10cRecordEdit(t, r.dir, grantName, func(m *config.InstanceMetadata) { m.Reader.Email = "other@kubetest.invalid" })
			return open(ctx, env, meta, src)
		}
		err := r.run(t)
		if err == nil || !strings.Contains(err.Error(), "was changed by another command while this one ran, so what it reads at Google was not recorded; "+remedy) {
			t.Fatalf("reader grant = %s; want the changed reader's refusal", m3b9dSaid(err))
		}
		if rd := r.readerRecord(t); rd.Repository != "" || rd.Bucket != "" {
			t.Errorf("a changed reader's record shows the registry %q and the bucket %q; want neither", rd.Repository, rd.Bucket)
		}
	})

	t.Run("the certificate route's member is the account's email", func(t *testing.T) {
		s, _, dir, _, f, _ := certificateReaderInstance(t, grantName, config.RouteGoogleMadeKey, false, []string{"farcast-system"})
		managed := map[string]any{"app.kubernetes.io/managed-by": "farcast"}
		s.Put(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "farcast-system", "labels": managed}})
		m3b10cRecordEdit(t, dir, grantName, func(m *config.InstanceMetadata) {
			m.Registry = &config.Registry{Prefix: m3b11cPrefix, Repository: "farcast-" + grantName, Location: "us-central1"}
			m.Storage = &config.Storage{Bucket: m3b11cBucket, Location: "us-central1", Provider: "unregistered", RecordedAt: grantStart, CreatedAt: grantStart}
		})
		cloud := m3b11CloudFor(t, dir, grantName, newDataCloud(grantName), nil)
		tokens := m3b11TokensFor(t, nil)
		fp, bg := &fakeProvider{}, &fakeBucketGrants{}
		var opened []kube.Identity
		clock := &grantClock{now: grantStart}
		cmd := func(flags consentFlags) *readerGrantCommand {
			return &readerGrantCommand{consent: flags, now: clock.Now, sleep: clock.Sleep,
				openProvider: func(_ *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
					opened = append(opened, src.Identity())
					return fp, nil
				},
				openBucketGrants: bg.open}
		}
		env, out, _ := testEnvBoth(dir, output.ModeJSON)
		if err := cmd(consentFlags{plan: true}).Run(t.Context(), env, []string{grantName}); err != nil {
			t.Fatalf("reader grant --plan = %s", m3b9dSaid(err))
		}
		want := "serviceAccount:" + f.ReaderEmail
		doc := printedDocument(t, out.Bytes())
		for _, fact := range decodedBound(t, doc).Facts {
			if g, ok := fact.(plan.ReaderGrantFact); ok && g.Member != want {
				t.Error("a reader grant fact names another member than the record's account")
			}
		}
		env, _, errb := testEnvBoth(dir, output.ModeJSON)
		if err := cmd(consentFlags{confirm: doc.Digest, confirmGiven: true}).Run(t.Context(), env, []string{grantName}); err != nil {
			t.Fatalf("reader grant --confirm = %s\n%s", m3b9dSaid(err), printable(errb.String()))
		}
		if len(fp.roleGrants) != 1 || fp.roleGrants[0].Member != want {
			t.Error("the registry's grant does not name the record's account alone")
		}
		if got := bg.members(); len(got) != 1 || got[0] != "EnsureMember "+want {
			t.Error("the bucket's grant does not name the record's account alone")
		}
		if !slices.Equal(opened, []kube.Identity{kube.Writer, kube.Reader}) || !slices.Equal(tokens.Identities(), []kube.Identity{kube.Reader}) {
			t.Errorf("the provider was opened as %v and the bucket's tokens resolved as %v; want the writer to grant and the reader to probe",
				opened, tokens.Identities())
		}
		if got := cloud.by(kube.Reader); len(got) != 1 {
			t.Errorf("the bucket saw %v as the reader; want its probe's Validate", cloud.seen())
		}
		meta, err := dir.LoadInstanceMetadata(grantName)
		if err != nil || meta.Reader == nil || meta.Reader.Repository != m3b11cPrefix || meta.Reader.Bucket != m3b11cBucket {
			t.Error("the certificate reader's record does not show both resources granted")
		}
	})
}

// reflectEqualFacts is whether two fact lists are equal, field by field.
func reflectEqualFacts(got, want []plan.Fact) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if fmt.Sprintf("%#v", got[i]) != fmt.Sprintf("%#v", want[i]) {
			return false
		}
	}
	return true
}
