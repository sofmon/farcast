package cli

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/goccy/go-yaml"

	aldeploy "github.com/sofmon/farcast/allthing/deploy"
	"github.com/sofmon/farcast/datasphere"
	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/planck"
)

// aiScope is the name of AllThing's storage scope.
var aiScope = datasphere.SystemScopeName(datasphere.AllThing)

// aiRig is ai deploy against writeInstance's fixture, its material saved and
// its record changed by edit, as a release farcast carrying the fake
// components: its provider, builder, writer and keyholder fakes, its plan's
// reader the in-memory pin's read-only view, and its writer's pin that same
// pin. log orders the registry's pushes, the pin's writes and the applies.
type aiRig struct {
	dir       config.Dir
	fp        *fakeProvider
	fb        *fakeBuilder
	fc        *fakeCluster
	kh        *fakeStateKeyholder
	ps        *fakePinStore
	log       []string
	keyholder int // the keyholder's opens
	writers   int
	onWriter  func()
	// noTunnel has the keyholder's opener time out, and silent is the replica
	// that does not answer, none when negative. It says so, or with hangs keeps
	// its caller waiting.
	noTunnel, hangs bool
	silent          int
	// unbounded lets the keyholder be dialled with no deadline, as run does.
	unbounded bool
}

// silentReplica is a keyholder one of whose replicas does not answer.
type silentReplica struct {
	*fakeStateKeyholder
	i     int
	hangs bool
}

func (s silentReplica) State(ctx context.Context, i int) (keyholder.State, error) {
	if err := ctx.Err(); err != nil {
		return keyholder.State{}, err
	}
	if i == s.i {
		if s.hangs {
			// The real client's own limit is longer than the deploy's.
			ctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			<-ctx.Done()
			return keyholder.State{}, ctx.Err()
		}
		return keyholder.State{}, errors.New("no answer")
	}
	return s.fakeStateKeyholder.State(ctx, i)
}

func newAIRig(t *testing.T, edit func(meta *config.InstanceMetadata)) *aiRig {
	t.Helper()
	dir, meta := writeInstance(t, kubetest.New(t), true)
	writeMaterial(t, dir)
	if edit != nil {
		edit(meta)
		if err := dir.SaveInstanceMetadata(writeName, meta); err != nil {
			t.Fatal(err)
		}
	}
	r := &aiRig{dir: dir, fp: &fakeProvider{}, fb: &fakeBuilder{resolveFn: notFoundForTags}, fc: &fakeCluster{uid: "u1"},
		kh: &fakeStateKeyholder{phase: "unsealed"}, ps: pinStoreOf(dir, writeName), silent: -1}
	if meta.Registry != nil {
		r.fp.registry = &planck.Registry{Ref: registryRefFor(meta), Prefix: meta.Registry.Prefix}
	}
	r.ps.uid = "u1"
	r.fb.log, r.fc.log, r.ps.log = &r.log, &r.log, &r.log
	return r
}

func (r *aiRig) cmd(t *testing.T, flags ...string) *aiDeployCommand {
	t.Helper()
	c := withFlags(t, &aiDeployCommand{}, flags...)
	asRelease(&c.deployer, nil)
	c.deployer.openProvider = providerOf(r.fp)
	c.deployer.newBuilder = func(func(string)) imageBuilder { return r.fb }
	c.deployer.newCluster = func(ref clusterRef) (clusterApplier, error) {
		if ref.Identity != kube.Writer {
			return nil, fmt.Errorf("test: the deploy's cluster opened as %q", ref.Identity)
		}
		r.writers++
		if r.onWriter != nil {
			r.onWriter()
		}
		return r.fc, nil
	}
	c.newPlanReader = testPinPlanReader
	c.newPinStore = testDefaultPinStore
	c.newKeyholder = func(ctx context.Context, _ *Env, _ string) (sealStateClient, func(), error) {
		r.keyholder++
		if _, ok := ctx.Deadline(); !ok && !r.unbounded {
			t.Error("the keyholder was dialled with no deadline")
		}
		if r.noTunnel {
			return nil, nil, errors.New("i/o timeout")
		}
		if r.silent >= 0 {
			return silentReplica{r.kh, r.silent, r.hangs}, func() {}, nil
		}
		return r.kh, func() {}, nil
	}
	return c
}

// run runs ai deploy with flags, in human mode with no terminal.
func (r *aiRig) run(t *testing.T, flags ...string) (stdout, stderr string, err error) {
	t.Helper()
	env, out, errb := testEnvBoth(r.dir, output.ModeHuman)
	err = r.cmd(t, flags...).Run(t.Context(), env, []string{writeName})
	return out.String(), errb.String(), err
}

// mustRun is run, which must succeed.
func (r *aiRig) mustRun(t *testing.T, flags ...string) (stdout, stderr string) {
	t.Helper()
	stdout, stderr, err := r.run(t, flags...)
	if err != nil {
		t.Fatalf("ai deploy %v: %v\n%s", flags, err, stderr)
	}
	return stdout, stderr
}

// plan is ai deploy's --plan, with flags.
func (r *aiRig) plan(t *testing.T, flags ...string) plan.Document {
	t.Helper()
	env, out, errb := testEnvBoth(r.dir, output.ModeJSON)
	if err := r.cmd(t, append([]string{"--plan"}, flags...)...).Run(t.Context(), env, []string{writeName}); err != nil {
		t.Fatalf("ai deploy --plan: %v\n%s", err, errb)
	}
	return printedDocument(t, out.Bytes())
}

// meta is the instance's record on disk.
func (r *aiRig) meta(t *testing.T) *config.InstanceMetadata {
	t.Helper()
	m, err := r.dir.LoadInstanceMetadata(writeName)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// scopeKey is the id of the one key AllThing's scope holds in keys.yaml, and
// "" when the keyring has no such scope.
func (r *aiRig) scopeKey(t *testing.T) string {
	t.Helper()
	sc, ok := liveKeyring(t, r.dir, writeName).ScopeNamed(aiScope)
	if !ok {
		return ""
	}
	keks := sc.Keyring().KEKs()
	if len(keks) != 1 || sc.Prefix != datasphere.SystemScopePrefix(datasphere.AllThing) {
		t.Fatalf("AllThing's scope holds %d keys and owns %q", len(keks), sc.Prefix)
	}
	return keks[0].ID.String()
}

// nothingDone fails t unless the rig ensured, pushed and applied nothing,
// opened no keyholder and wrote no pin.
func (r *aiRig) nothingDone(t *testing.T) {
	t.Helper()
	if len(r.fp.ensured)+len(r.fb.embedded)+len(r.fb.built)+len(r.fc.applied)+r.keyholder+r.ps.version != 0 {
		t.Errorf("ensured %d registries, pushed %d, built %d, applied %d, opened the keyholder %d times and wrote the pin %d times; want none",
			len(r.fp.ensured), len(r.fb.embedded), len(r.fb.built), len(r.fc.applied), r.keyholder, r.ps.version)
	}
}

// aiSecret is the certificates and keys an applied stream's Secret carries,
// by name.
func aiSecret(t *testing.T, stream []byte) map[string][]byte {
	t.Helper()
	docs, err := kube.SplitStream(stream)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		if d.Kind.Kind != "Secret" {
			continue
		}
		var s struct {
			Data map[string]string `yaml:"data"`
		}
		if err := yaml.Unmarshal(d.Raw, &s); err != nil {
			t.Fatal(err)
		}
		out := map[string][]byte{}
		for k, v := range s.Data {
			if out[k], err = base64.StdEncoding.DecodeString(v); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	t.Fatal("the stream holds no Secret")
	return nil
}

// aiLeaves are the certificates of s that are no CA.
func aiLeaves(t *testing.T, s map[string][]byte) []*x509.Certificate {
	t.Helper()
	var out []*x509.Certificate
	for _, data := range s {
		block, _ := pem.Decode(data)
		if block == nil || block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		if !cert.IsCA {
			out = append(out, cert)
		}
	}
	return out
}

// A first ai deploy, in the order that leaves nothing half done: the image is
// pushed, the scope minted, the pin raised to require it and the serving
// replicas handed it, and only then is the gateway applied, over a record
// already saved. The gateway carries two leaves of its own, the server's name
// and AllThing's identity, and the record says when they lapse.
func TestAIDeployMintsHandsOverThenApplies(t *testing.T) {
	r := newAIRig(t, func(m *config.InstanceMetadata) {
		m.Keepers = []config.Keeper{{Device: "attic"}, {Device: "sold", Revoked: true}}
	})
	var atApply *config.InstanceMetadata
	var heldAtApply []string
	r.fc.onApply = func() {
		atApply = r.meta(t)
		for i := range 2 {
			heldAtApply = append(heldAtApply, r.kh.replica(i).keys[aiScope]...)
		}
	}
	stdout, stderr := r.mustRun(t, "--yes")

	key := r.scopeKey(t)
	if key == "" || !slices.Equal(heldAtApply, []string{key, key}) {
		t.Errorf("at the apply the replicas held %q of AllThing's scope; want its key %q on both", heldAtApply, key)
	}
	if atApply == nil || atApply.AI == nil || !atApply.AI.Deployed || atApply.AI.Applied {
		t.Fatalf("at the apply the record held AllThing as %+v; want deployed and not yet applied", atApply)
	}
	var steps []string
	for _, l := range r.log {
		word, _, _ := strings.Cut(l, " ")
		steps = append(steps, word)
	}
	if want := []string{"push", "pin", "apply"}; !slices.Equal(steps, want) {
		t.Errorf("wrote in the order %q; want %q", steps, want)
	}
	if !slices.ContainsFunc(r.ps.pin(t).Require, func(id datasphere.KeyID) bool { return id.String() == key }) {
		t.Error("the key pin does not require AllThing's key")
	}

	after := r.meta(t)
	ai := after.AI
	if ai == nil || !ai.Applied || ai.RecordedAt.IsZero() || !strings.HasPrefix(ai.Image, after.Registry.Prefix+"/system/allthing@sha256:") {
		t.Fatalf("recorded AllThing as %+v", ai)
	}
	if rec := after.SystemImages[components.AllThing.Name]; rec.Image != ai.Image || rec.Origin != config.OriginEmbedded {
		t.Errorf("recorded the image's provenance as %+v", rec)
	}
	if len(r.fc.applied) != 1 || r.fc.rollouts != 1 {
		t.Fatalf("applied %d streams and waited on %d rollouts; want one and one", len(r.fc.applied), r.fc.rollouts)
	}
	leaves := aiLeaves(t, aiSecret(t, r.fc.applied[0]))
	var names, uris []string
	for _, c := range leaves {
		names = append(names, c.DNSNames...)
		for _, u := range c.URIs {
			uris = append(uris, u.String())
		}
		if !ai.LeafExpires.Equal(c.NotAfter) && ai.LeafExpires.After(c.NotAfter) {
			t.Errorf("recorded that the leaves lapse at %s; one lapses at %s", ai.LeafExpires, c.NotAfter)
		}
	}
	if len(leaves) != 2 || !slices.Contains(names, identity.AllThingServerName(writeName)) || !slices.Contains(uris, identity.SystemURI(writeName, identity.AllThing)) {
		t.Errorf("the gateway carries %d leaves, for %q and %q; want its server name and AllThing's identity", len(leaves), names, uris)
	}

	for _, want := range []string{
		"Minted a storage scope for AllThing.",
		"A backup of keys.yaml made before now does not hold these keys",
		"The keyholder now holds AllThing's scope",
		"farcast keeper enroll atlas attic",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the deploy did not say %q:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, "sold") {
		t.Errorf("a re-enrolment line names a revoked keeper:\n%s", stderr)
	}
	for _, want := range []string{"farcast ai status atlas", msgAINoGPU} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the result does not say %q:\n%s", want, stdout)
		}
	}
}

// The scope is minted once. A second deploy mints nothing, since a second scope
// would leave what the first one wrote unreadable. It looks at the pin and asks
// the replicas, finds both right, and so raises no pin, hands nothing over and
// says nothing of either; its leaves are new.
func TestASecondAIDeployMintsNothing(t *testing.T) {
	r := newAIRig(t, func(m *config.InstanceMetadata) { m.Keepers = []config.Keeper{{Device: "attic"}} })
	r.mustRun(t, "--yes")
	key, pushes, version, opens := r.scopeKey(t), r.kh.pushes, r.ps.version, r.keyholder
	_, stderr := r.mustRun(t, "--yes")
	if got := r.scopeKey(t); got != key {
		t.Errorf("AllThing's key went from %q to %q", key, got)
	}
	if r.kh.pushes != pushes || r.ps.version != version || r.keyholder != opens+1 {
		t.Errorf("the second deploy pushed %d bundles, wrote the pin %d times and opened the keyholder %d times; want none, none and one",
			r.kh.pushes-pushes, r.ps.version-version, r.keyholder-opens)
	}
	if stderr != "" {
		t.Errorf("the second deploy says:\n%s", stderr)
	}
	serials := map[string]bool{}
	for _, stream := range r.fc.applied {
		for _, c := range aiLeaves(t, aiSecret(t, stream)) {
			serials[c.SerialNumber.String()] = true
		}
	}
	if len(serials) != 4 {
		t.Errorf("two deploys issued %d leaves; want four, two each", len(serials))
	}
}

// A sealed keyholder is not unsealed: pushing to it would be an unseal nobody
// asked for. The deploy goes on, and says which command hands the scope over.
func TestAIDeployNeverUnsealsASealedKeyholder(t *testing.T) {
	r := newAIRig(t, nil)
	r.kh.phase = "restart-sealed"
	_, stderr := r.mustRun(t, "--yes")
	if r.kh.pushes != 0 {
		t.Errorf("pushed %d bundles to a sealed keyholder", r.kh.pushes)
	}
	if !strings.Contains(stderr, "farcast storage unseal atlas") || !strings.Contains(stderr, "AllThing takes no work") {
		t.Errorf("did not say how AllThing gets its scope, or what it does until then:\n%s", stderr)
	}
	if len(r.fc.applied) != 1 || !r.meta(t).AI.Applied {
		t.Error("the gateway was not deployed")
	}
}

// The question says what it costs and that it is the gateway alone; answered
// no, nothing on this machine or anywhere else changes, and the writer is
// never opened, on an instance whose reader reads the plan and on one with no
// reader route alike. Answered yes, it deploys.
func TestADeclinedAIDeployChangesNothing(t *testing.T) {
	setInteractive(t, true)
	for _, route := range []struct {
		name string
		edit func(t *testing.T, r *aiRig)
	}{
		{"the reader's plan", func(*testing.T, *aiRig) {}},
		{"no reader route", func(t *testing.T, r *aiRig) { m3b8bNoReaderRoute(t, r.dir, writeName) }},
	} {
		t.Run(route.name, func(t *testing.T) {
			r := newAIRig(t, nil)
			route.edit(t, r)
			before := treeFiles(t, string(r.dir))
			env, out, errb := testEnvBoth(r.dir, output.ModeHuman)
			env.In = strings.NewReader("n\n")
			if err := r.cmd(t).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("a declined deploy: %v", err)
			}
			for _, want := range []string{msgAINoGPU, "1 replica (~$" + amount(cents(allThingMonthlyUSD)) + "/month estimated)", "USD 100.00/monthly", "Aborted."} {
				if !strings.Contains(errb.String(), want) {
					t.Errorf("the question does not say %q:\n%s", want, errb)
				}
			}
			if out.Len() != 0 || r.writers != 0 {
				t.Errorf("a declined deploy printed %q and opened the writer %d times", out, r.writers)
			}
			r.nothingDone(t)
			sameFiles(t, "a declined ai deploy", before, treeFiles(t, string(r.dir)))

			env, _, errb = testEnvBoth(r.dir, output.ModeHuman)
			env.In = strings.NewReader("y\n")
			if err := r.cmd(t).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("a confirmed deploy: %v\n%s", err, errb)
			}
			if !r.meta(t).AI.Applied || r.scopeKey(t) == "" {
				t.Error("the confirmed deploy did not deploy")
			}
		})
	}
}

// A failed apply leaves the record saying that the gateway may exist, unapplied,
// and the scope on this machine: the same command again finishes the deploy
// with that scope.
func TestAIDeployAfterAFailedApply(t *testing.T) {
	r := newAIRig(t, nil)
	r.fc.applyErr = errors.New("the connection dropped")
	_, _, err := r.run(t, "--yes")
	if err == nil || !strings.Contains(err.Error(), "the connection dropped") || !strings.Contains(err.Error(), "'farcast ai deploy atlas' again") {
		t.Fatalf("ai deploy = %v; want the apply's failure and what to run", err)
	}
	if ai := r.meta(t).AI; ai == nil || !ai.Deployed || ai.Applied {
		t.Errorf("recorded AllThing as %+v; want deployed and not applied", ai)
	}
	key := r.scopeKey(t)
	r.fc.applyErr = nil
	r.mustRun(t, "--yes")
	if r.scopeKey(t) != key || !r.meta(t).AI.Applied {
		t.Errorf("the second run holds AllThing's key %q, was %q, applied %t", r.scopeKey(t), key, r.meta(t).AI.Applied)
	}
}

// --plan mints nothing, issues nothing and writes nothing. It states the scope,
// its key and the two leaves, the pin over the new key's placeholder, that
// keepers must be enrolled again, and that no GPU is started; and it opens
// neither the CA's key nor the installer's.
func TestAIDeployPlanChangesNothing(t *testing.T) {
	r := newAIRig(t, func(m *config.InstanceMetadata) { m.Keepers = []config.Keeper{{Device: "attic"}} })
	before := treeFiles(t, string(r.dir))
	reads := observeConfigReads(t)
	b := decodedBound(t, r.plan(t))
	r.nothingDone(t)
	if r.writers != 0 {
		t.Errorf("a plan opened the writer %d times", r.writers)
	}
	for _, p := range reads() {
		if name := filepath.Base(p); name == "ca.key" || name == "credentials.yaml" {
			t.Errorf("a plan read %s", name)
		}
	}
	sameFiles(t, "ai deploy --plan", before, treeFiles(t, string(r.dir)))

	var minted []string
	for _, f := range b.Facts {
		if m, ok := f.(plan.MintFact); ok {
			minted = append(minted, m.What+" "+m.Subject)
		}
	}
	if want := []string{
		plan.MintSystemScope + " " + aiScope, plan.MintKey + " " + aiScope,
		plan.MintAllThingLeaf + " " + identity.AllThingServerName(writeName),
		plan.MintAllThingClientLeaf + " " + identity.SystemURI(writeName, identity.AllThing),
	}; !slices.Equal(minted, want) {
		t.Errorf("the plan mints %q; want %q", minted, want)
	}
	if id := placeholderKeyID(aiScope, 1).String(); !slices.Contains(pinFactOf(t, b).Require, id) {
		t.Errorf("the plan's pin does not require AllThing's placeholder key")
	}
	notices := noticesOf(b)
	for _, want := range []string{msgAINoGPU, msgAIKeepers} {
		if !slices.Contains(notices, want) {
			t.Errorf("the plan has no notice %q: %q", want, notices)
		}
	}
}

// --confirm does the plan it was shown and no other: the plan's digest
// deploys; one whose scope was minted meanwhile is refused; a pin moved as the
// writer opens is refused before anything is minted; and a scope minted, or a
// pin moved, after that stops the deploy before the gateway is applied.
func TestAIDeployConfirm(t *testing.T) {
	t.Run("as planned", func(t *testing.T) {
		r := newAIRig(t, nil)
		doc := r.plan(t)
		r.mustRun(t, "--confirm", doc.Digest)
		if key := r.scopeKey(t); !slices.ContainsFunc(r.ps.pin(t).Require, func(id datasphere.KeyID) bool { return id.String() == key }) {
			t.Error("the pin written is not over the key minted")
		}
		if !r.meta(t).AI.Applied {
			t.Error("the plan was not carried out")
		}
	})
	t.Run("the scope minted since the plan", func(t *testing.T) {
		r := newAIRig(t, nil)
		doc := r.plan(t)
		r.mintScope(t)
		if _, _, err := r.run(t, "--confirm", doc.Digest); kindOf(classified(err)) != kindPlanChanged {
			t.Fatalf("ai deploy --confirm = %v; want plan_changed", err)
		}
		r.nothingDone(t)
	})
	t.Run("the scope minted once the writer is open", func(t *testing.T) {
		r := newAIRig(t, nil)
		doc := r.plan(t)
		var theirs string
		r.onWriter = func() { theirs = r.mintScope(t) }
		_, _, err := r.run(t, "--confirm", doc.Digest)
		if kindOf(classified(err)) != kindPlanChanged || !strings.Contains(err.Error(), msgAIScopeChanged) {
			t.Fatalf("ai deploy --confirm = %v; want %q", err, msgAIScopeChanged)
		}
		if r.scopeKey(t) != theirs || len(r.fc.applied) != 0 || r.ps.version != 0 {
			t.Error("it minted, applied or raised the pin all the same")
		}
	})
	t.Run("the pin moved as the writer opens", func(t *testing.T) {
		r := newAIRig(t, nil)
		doc := r.plan(t)
		r.onWriter = func() { r.ps.set(pinRetiringForeign) }
		if _, _, err := r.run(t, "--confirm", doc.Digest); kindOf(classified(err)) != kindPlanChanged {
			t.Fatalf("ai deploy --confirm = %v; want plan_changed", err)
		}
		if r.scopeKey(t) != "" || len(r.fb.embedded)+len(r.fc.applied)+r.keyholder != 0 {
			t.Error("it minted, pushed, applied or opened the keyholder all the same")
		}
	})
	t.Run("the pin moved at the hand-over", func(t *testing.T) {
		r := newAIRig(t, nil)
		doc := r.plan(t)
		r.ps.onWrite = func() { r.ps.set(pinRetiringForeign) }
		_, _, err := r.run(t, "--confirm", doc.Digest)
		if kindOf(classified(err)) != kindPlanChanged || !strings.Contains(err.Error(), "farcast storage unseal atlas") {
			t.Fatalf("ai deploy --confirm = %v; want plan_changed, naming the unseal", err)
		}
		if len(r.fc.applied) != 0 || r.kh.pushes != 0 || r.meta(t).AI != nil || r.scopeKey(t) == "" {
			t.Errorf("applied %d, pushed %d bundles and recorded %+v; want nothing but the scope in keys.yaml", len(r.fc.applied), r.kh.pushes, r.meta(t).AI)
		}
	})
}

// Each thing AllThing needs, missing, is a refusal that names the command that
// puts it there, in every mode, with nothing opened and nothing written.
func TestAIDeployNeedsTheInstanceReady(t *testing.T) {
	for _, tc := range []struct {
		name    string
		edit    func(m *config.InstanceMetadata)
		prepare func(t *testing.T, dir config.Dir)
		want    string
	}{
		{"not connected", func(m *config.InstanceMetadata) { m.FatLineDeployed = false }, nil, "'farcast connect atlas'"},
		{"no keyholder", func(m *config.InstanceMetadata) { m.Keyholder = nil }, nil, "'farcast storage deploy atlas'"},
		{"no bucket", func(m *config.InstanceMetadata) { m.Storage = nil }, nil, "'farcast storage deploy atlas'"},
		{"no kernel", func(m *config.InstanceMetadata) { m.Kernel = nil }, nil, "'farcast kernel deploy atlas'"},
		{"a kernel recorded and never applied", func(m *config.InstanceMetadata) { m.Kernel.Applied = false }, nil, "'farcast kernel deploy atlas'"},
		{"a kernel that does not meter farcast-system", func(m *config.InstanceMetadata) { m.Kernel.Namespaces = []string{"shop"} }, nil, "'farcast kernel deploy atlas'"},
		{"no CA key here", nil, func(t *testing.T, dir config.Dir) {
			if err := os.Remove(filepath.Join(dir.InstancePath(writeName), "fatline", "ca.key")); err != nil {
				t.Fatal(err)
			}
		}, "deploy from the machine that installed the instance"},
	} {
		for _, flags := range [][]string{{"--yes"}, {"--plan"}, {"--confirm", zeroDigest}, nil} {
			t.Run(fmt.Sprint(tc.name, flags), func(t *testing.T) {
				r := newAIRig(t, tc.edit)
				if tc.prepare != nil {
					tc.prepare(t, r.dir)
				}
				before := treeFiles(t, string(r.dir))
				_, _, err := r.run(t, flags...)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("ai deploy = %v; want %q", err, tc.want)
				}
				r.nothingDone(t)
				if r.writers != 0 || len(r.ps.openedBy()) != 0 {
					t.Error("it opened the cluster before refusing")
				}
				sameFiles(t, tc.name, before, treeFiles(t, string(r.dir)))
			})
		}
	}
}

// aiDeployRefusalsNameThePlan is TestNonInteractiveRefusalsNameThePlan's row
// for ai deploy: with no terminal and no answer it refuses, exit 2, from the
// record alone, naming the plan's route and the gateway's cost, or that the
// limit is below what the instance costs with it.
func aiDeployRefusalsNameThePlan(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit float64
		want  func(meta *config.InstanceMetadata) string
	}{
		{"the cost", 500, func(*config.InstanceMetadata) string {
			return fmt.Sprintf(msgAICostYes, amount(cents(allThingMonthlyUSD)))
		}},
		{"below the floor", 50, func(meta *config.InstanceMetadata) string {
			return fmt.Sprintf(msgAIBelowFloorYes, "USD 50.00", "monthly", money("USD", cents(floorFull(meta).Total+allThingMonthlyUSD)))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newAIRig(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount = tc.limit })
			_, _, err := r.run(t)
			if want := tc.want(r.meta(t)); err == nil || err.Error() != want || exitCodeOf(err) != 2 {
				t.Errorf("ai deploy with no terminal = %v (exit %d); want %q", err, exitCodeOf(err), want)
			}
			r.nothingDone(t)
		})
	}
}

// ai deploy's image, namespace and replicas are allthing/deploy's, and its
// leaves outlast the day they are issued by about 90.
func TestAIDeployResult(t *testing.T) {
	r := newAIRig(t, nil)
	env, out, errb := testEnvBoth(r.dir, output.ModeJSON)
	if err := r.cmd(t, "--yes").Run(t.Context(), env, []string{writeName}); err != nil {
		t.Fatalf("ai deploy: %v\n%s", err, errb)
	}
	var got aiDeployResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if got.Instance != writeName || got.Namespace != aldeploy.DefaultNamespace || got.Replicas != aldeploy.Replicas || !got.ScopeMinted ||
		got.Storage != "system/allthing/" || got.Image != r.meta(t).AI.Image {
		t.Errorf("the result is %+v", got)
	}
	if left := time.Until(got.LeafExpires); left < 80*24*time.Hour || left > 100*24*time.Hour {
		t.Errorf("the leaves lapse in %s; want about 90 days", left)
	}
}

// mintScope puts AllThing's scope into this machine's keyring, as a deploy that
// was cut short right after the mint leaves it, and returns its key's id.
func (r *aiRig) mintScope(t *testing.T) string {
	t.Helper()
	scope, err := datasphere.NewSystemScope(datasphere.AllThing)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := liveKeyring(t, r.dir, writeName).AddScope(scope)
	if err != nil {
		t.Fatal(err)
	}
	saveKeyring(t, r.dir, writeName, keys)
	return r.scopeKey(t)
}

// serve gives replica i this machine's keyring, as an unseal does.
func (r *aiRig) serve(t *testing.T, i int) {
	t.Helper()
	rep := r.kh.replica(i)
	rep.phase, rep.keys, rep.generation = "unsealed", heldKeys(liveKeyring(t, r.dir, writeName)), 1
}

// pinned puts the pin this machine's keyring implies, and more, in the cluster.
func (r *aiRig) pinned(t *testing.T, more ...datasphere.KeyID) {
	t.Helper()
	pin := pinFor(liveKeyring(t, r.dir, writeName))
	pin.Require = append(pin.Require, more...)
	r.ps.set(pin.Marshal())
}

// pinRequires reports whether the pin in the cluster requires key.
func (r *aiRig) pinRequires(t *testing.T, key string) bool {
	t.Helper()
	return slices.Contains(ids(r.ps.pin(t).Require), key)
}

// aiAnswers are the ways a deploy is consented to: each plans it as who reads
// the plan there, and answers it.
var aiAnswers = []struct {
	name string
	run  func(t *testing.T, r *aiRig) (stderr string, err error)
}{
	{"--yes", func(t *testing.T, r *aiRig) (string, error) {
		_, stderr, err := r.run(t, "--yes")
		return stderr, err
	}},
	{"--confirm", func(t *testing.T, r *aiRig) (string, error) {
		_, stderr, err := r.run(t, "--confirm", r.plan(t).Digest)
		return stderr, err
	}},
	{"a terminal, the reader's plan", aiInATerminal},
	{"a terminal, no reader route", func(t *testing.T, r *aiRig) (string, error) {
		m3b8bNoReaderRoute(t, r.dir, writeName)
		return aiInATerminal(t, r)
	}},
}

func aiInATerminal(t *testing.T, r *aiRig) (string, error) {
	t.Helper()
	setInteractive(t, true)
	env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
	env.In = strings.NewReader("y\n")
	err := r.cmd(t).Run(t.Context(), env, []string{writeName})
	return errb.String(), err
}

// A keyring that lacks a key the pin requires mints no scope, however the
// deploy is answered: what it lacks may be AllThing's own scope, minted on
// another machine, and with a second one of that name the import that would have
// brought it here is refused for good. The refusal names that import, and the
// plan carries it as its block.
func TestAIDeployBehindThePinMintsNothing(t *testing.T) {
	for _, sealed := range []bool{false, true} {
		for _, answer := range aiAnswers {
			t.Run(fmt.Sprintf("%s, sealed %t", answer.name, sealed), func(t *testing.T) {
				// The other machine deployed AllThing; this one holds the
				// keyring from before.
				r := newAIRig(t, nil)
				before := liveKeyring(t, r.dir, writeName)
				r.mintScope(t)
				theirs := liveKeyring(t, r.dir, writeName)
				r.pinned(t)
				for i := range 2 {
					r.serve(t, i)
					if sealed {
						r.kh.replica(i).phase, r.kh.replica(i).keys = "restart-sealed", nil
					}
				}
				saveKeyring(t, r.dir, writeName, before)
				version := r.ps.version

				_, err := answer.run(t, r)
				if err == nil {
					t.Fatal("ai deploy went on from a keyring behind the pin")
				}
				for _, want := range []string{"'farcast storage key export'", "'farcast storage key import'", "'farcast storage key pin atlas --replace'", "nothing was minted"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("the refusal does not say %q: %v", want, err)
					}
				}
				if r.scopeKey(t) != "" || len(r.fp.ensured)+len(r.fb.embedded)+len(r.fc.applied)+r.keyholder+r.kh.pushes != 0 || r.ps.version != version {
					t.Error("it minted, pushed, applied, wrote the pin or opened the keyholder all the same")
				}
				if _, err := liveKeyring(t, r.dir, writeName).Merge(theirs); err != nil {
					t.Errorf("the import it names is refused after it: %v", err)
				}
				if askSummary(r.meta(t)) {
					return // no reader makes this one a plan
				}
				if b := decodedBound(t, r.plan(t)); len(b.Blocked) != 1 || b.Blocked[0].Message != err.Error() {
					t.Errorf("the plan's blocks are %+v; want the refusal", b.Blocked)
				}
			})
		}
	}
}

// The pin does not show every scope: a first deploy whose tunnel was down left
// it as it was, and a later unseal handed the scope over. An older keyring put
// back then mints no second one, whether the replicas serve the first or cannot
// say, and the import that brings the first one back is not refused after it.
func TestAIDeployMintsNoSecondScope(t *testing.T) {
	for name, tc := range map[string]struct {
		set   func(t *testing.T, r *aiRig)
		wants []string
	}{
		"serving": {func(*testing.T, *aiRig) {}, []string{"a keyholder replica serves AllThing's storage keys", "'farcast storage seal atlas' and then 'farcast storage unseal atlas'"}},
		"served by another machine": {func(t *testing.T, r *aiRig) {
			m := r.meta(t)
			m.AI = nil
			if err := r.dir.SaveInstanceMetadata(writeName, m); err != nil {
				t.Fatal(err)
			}
		}, []string{"a keyholder replica serves AllThing's storage keys"}},
		"sealed": {func(_ *testing.T, r *aiRig) {
			for i := range 2 {
				r.kh.replica(i).phase, r.kh.replica(i).keys = "restart-sealed", nil
			}
		}, []string{"this machine's record says that AllThing is deployed", "every replica that answered is sealed", "'farcast storage unseal atlas'"}},
		"no tunnel": {func(_ *testing.T, r *aiRig) { r.noTunnel = true }, []string{"i/o timeout"}},
		"one silent": {func(t *testing.T, r *aiRig) {
			r.serve(t, 0)
			r.silent = 1
		}, []string{"replica 1 did not answer: no answer"}},
	} {
		for _, answer := range aiAnswers {
			t.Run(name+", "+answer.name, func(t *testing.T) {
				r := newAIRig(t, nil)
				before := liveKeyring(t, r.dir, writeName)
				r.noTunnel = true
				r.mustRun(t, "--yes")
				r.noTunnel = false
				theirs := liveKeyring(t, r.dir, writeName)
				if r.ps.version != 0 || r.scopeKey(t) == "" {
					t.Fatal("want a scope that the pin does not require")
				}
				r.serve(t, 0)
				r.serve(t, 1)
				saveKeyring(t, r.dir, writeName, before)
				tc.set(t, r)
				applied := len(r.fc.applied)

				_, err := answer.run(t, r)
				if err == nil {
					t.Fatal("ai deploy minted a second scope")
				}
				for _, want := range append(tc.wants, "'farcast storage key export'", "'farcast storage key import'", "nothing was minted") {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("the refusal does not say %q: %v", want, err)
					}
				}
				if r.scopeKey(t) != "" || len(r.fc.applied) != applied || r.kh.pushes != 0 || r.ps.version != 0 {
					t.Error("it minted, applied, pushed or wrote the pin all the same")
				}
				if _, err := liveKeyring(t, r.dir, writeName).Merge(theirs); err != nil {
					t.Errorf("the import it names is refused after it: %v", err)
				}
			})
		}
	}

	// What the refusal names for keys that are gone: an unseal from here, after
	// which the replicas serve without the scope.
	t.Run("the keys are gone", func(t *testing.T) {
		r := newAIRig(t, func(m *config.InstanceMetadata) { m.AI = &config.AI{Deployed: true} })
		r.serve(t, 0)
		r.kh.replica(1).phase = "restart-sealed"
		if r.mustRun(t, "--yes"); r.scopeKey(t) == "" {
			t.Error("no scope was minted")
		}
	})
}

// A replica that hangs takes none of the next one's time: that one is asked, and
// is handed the scope it lacks.
func TestAReplicaThatHangsHoldsUpNoOther(t *testing.T) {
	r := newAIRig(t, nil)
	r.serve(t, 0)
	r.serve(t, 1)
	key := r.mintScope(t)
	r.pinned(t)
	r.silent, r.hangs = 0, true
	synctest.Test(t, func(t *testing.T) {
		r.mustRun(t, "--yes")
	})
	if !slices.Contains(r.kh.replica(1).keys[aiScope], key) {
		t.Error("the replica that answers was not handed the scope")
	}
}

// A keyring that holds every key and writes under one the pin retired mints
// nothing either, and there an import would not help: the refusal names the
// rotation that does.
func TestAIDeployUnderARetiredKeyNamesTheRotation(t *testing.T) {
	r := newAIRig(t, nil)
	pin := pinFor(liveKeyring(t, r.dir, writeName))
	pin.Retired = pin.Require
	r.ps.set(pin.Marshal())
	_, _, err := r.run(t, "--yes")
	if err == nil || !strings.Contains(err.Error(), "'farcast storage key rotate atlas'") || strings.Contains(err.Error(), "key import") {
		t.Fatalf("ai deploy = %v; want a refusal that names the rotation", err)
	}
	if r.scopeKey(t) != "" || len(r.fc.applied) != 0 {
		t.Error("it minted or applied all the same")
	}
}

// Behind the pin or not, a deploy that mints nothing renews the gateway's
// certificates: another machine's new application must not stop that.
func TestARenewalBehindThePinGoesOn(t *testing.T) {
	foreign, err := datasphere.ParseKeyID(foreignKeyID)
	if err != nil {
		t.Fatal(err)
	}
	for _, answer := range aiAnswers {
		t.Run(answer.name, func(t *testing.T) {
			r := newAIRig(t, nil)
			r.mintScope(t)
			r.pinned(t, foreign)
			r.serve(t, 0)
			r.serve(t, 1)
			version := r.ps.version
			stderr, err := answer.run(t, r)
			if err != nil {
				t.Fatalf("a renewal behind the pin: %v\n%s", err, stderr)
			}
			if !r.meta(t).AI.Applied || r.kh.pushes != 0 || r.ps.version != version {
				t.Errorf("applied %t, pushed %d bundles, wrote the pin %d times; want applied and nothing else", r.meta(t).AI.Applied, r.kh.pushes, r.ps.version-version)
			}
		})
	}
}

// A first deploy cut short after the mint is finished by the next one, however
// that is answered: it raises the pin, hands the serving replicas the scope the
// first one minted, in that order, and names every keeper: none is left out by the
// date of the key, which says when it was minted and not since when this machine
// held it. Its plan lists the pin's write.
func TestAnInterruptedAIDeployIsFinishedByTheNext(t *testing.T) {
	for _, answer := range aiAnswers {
		t.Run(answer.name, func(t *testing.T) {
			r := newAIRig(t, func(m *config.InstanceMetadata) {
				m.Keepers = []config.Keeper{{Device: "attic"}, {Device: "cellar", EnrolledAt: time.Now().Add(time.Hour)}, {Device: "sold", Revoked: true}}
			})
			r.noTunnel, r.fc.applyErr = true, errors.New("the API server is away")
			if _, _, err := r.run(t, "--yes"); err == nil {
				t.Fatal("the first deploy was not cut short")
			}
			r.noTunnel, r.fc.applyErr = false, nil
			key := r.scopeKey(t)
			if key == "" || r.ps.version != 0 {
				t.Fatalf("the first deploy left the key %q and wrote the pin %d times; want a key and no pin", key, r.ps.version)
			}

			pushedAtPin := -1
			r.ps.onWrite = func() { pushedAtPin = r.kh.pushes }
			stderr, err := answer.run(t, r)
			if err != nil {
				t.Fatalf("the second deploy: %v\n%s", err, stderr)
			}
			if got := r.scopeKey(t); got != key {
				t.Errorf("AllThing's key went from %q to %q", key, got)
			}
			if !r.pinRequires(t, key) || r.ps.version != 1 || pushedAtPin != 0 {
				t.Errorf("the pin requires the key %t, was written %d times, after %d pushes; want it once, before any", r.pinRequires(t, key), r.ps.version, pushedAtPin)
			}
			for i := range 2 {
				if !slices.Contains(r.kh.replica(i).keys[aiScope], key) {
					t.Errorf("replica %d does not hold AllThing's scope", i)
				}
			}
			for _, want := range []string{"farcast keeper enroll atlas attic", "farcast keeper enroll atlas cellar",
				"A keeper enrolled before this machine held AllThing's scope refuses to re-seed", "One enrolled since can be left out"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("does not say %q:\n%s", want, stderr)
				}
			}
			if strings.Contains(stderr, "sold") || strings.Contains(stderr, "Every keeper's bundle") {
				t.Errorf("names a revoked keeper, or says of every keeper that it lacks the scope:\n%s", stderr)
			}
			if !r.meta(t).AI.Applied {
				t.Error("the gateway was not deployed")
			}
		})
	}

	t.Run("its plan", func(t *testing.T) {
		r := newAIRig(t, func(m *config.InstanceMetadata) { m.Keepers = []config.Keeper{{Device: "attic"}} })
		key := r.mintScope(t)
		b := decodedBound(t, r.plan(t))
		r.nothingDone(t)
		if !slices.Contains(pinFactOf(t, b).Require, key) {
			t.Errorf("the plan's pin does not require AllThing's key %s", key)
		}
		if !slices.ContainsFunc(planWrites(b), func(f plan.Fact) bool {
			w := f.(plan.WriteFact)
			return w.Kind == "ConfigMap" && w.Method == plan.WriteCreate
		}) {
			t.Error("the plan does not list the pin's write")
		}
		if !slices.Contains(noticesOf(b), msgAIKeepersBefore) {
			t.Error("the plan does not say what the pin does to the keepers")
		}
	})
}

// The pin and the replicas are looked at apart: one that is right is left, and
// what the other lacks is put right. A plan that lists no write of the pin
// writes none, even where the pin was lowered since.
func TestAIDeployPutsRightOnlyWhatIsNot(t *testing.T) {
	t.Run("an unseal handed the scope over and left the pin", func(t *testing.T) {
		r := newAIRig(t, nil)
		key := r.mintScope(t)
		r.serve(t, 0)
		r.serve(t, 1)
		r.mustRun(t, "--yes")
		if !r.pinRequires(t, key) {
			t.Error("the pin does not require AllThing's key")
		}
	})
	for _, answer := range aiAnswers {
		t.Run("a replica serves without the scope: "+answer.name, func(t *testing.T) {
			r := newAIRig(t, nil)
			r.serve(t, 1) // the keyring from before the mint
			key := r.mintScope(t)
			r.serve(t, 0)
			r.pinned(t)
			version := r.ps.version
			if stderr, err := answer.run(t, r); err != nil {
				t.Fatalf("ai deploy: %v\n%s", err, stderr)
			}
			if !slices.Contains(r.kh.replica(1).keys[aiScope], key) {
				t.Error("the replica was not handed the scope")
			}
			if r.ps.version != version {
				t.Error("it wrote a pin that required the scope already")
			}
		})
	}
	t.Run("the pin lowered since the plan", func(t *testing.T) {
		r := newAIRig(t, nil)
		r.mintScope(t)
		r.serve(t, 0)
		r.pinned(t)
		doc := r.plan(t)
		if b := decodedBound(t, doc); slices.ContainsFunc(b.Facts, func(f plan.Fact) bool { _, ok := f.(plan.PinFact); return ok }) ||
			!slices.Contains(noticesOf(b), msgAIScopeAsked) {
			t.Error("want a plan with no pin, that says a replica may be handed the scope")
		}
		r.onWriter = func() { r.ps.set(pinRetiringForeign) }
		if _, stderr, err := r.run(t, "--confirm", doc.Digest); err != nil {
			t.Fatalf("ai deploy --confirm: %v\n%s", err, stderr)
		}
		if !r.ps.pin(t).Equal(mustPin(t, pinRetiringForeign)) {
			t.Error("--confirm wrote a pin its plan did not list")
		}
	})
	// The plan left the pin as it was, because this keyring was behind it. That
	// another machine lowered it since makes no write of it the plan's.
	t.Run("the pin refused in the plan, and lowered since", func(t *testing.T) {
		r := newAIRig(t, nil)
		r.mintScope(t)
		r.serve(t, 0)
		r.serve(t, 1)
		r.ps.set(pinRequiringForeign)
		doc := r.plan(t)
		if len(planWrites(decodedBound(t, doc))) == 0 || strings.Contains(string(doc.Bound), `"datasphered-pin"`) {
			t.Error("want a plan that applies the gateway and writes no pin")
		}
		r.onWriter = func() { r.ps.set(pinRetiringForeign) }
		if _, stderr, err := r.run(t, "--confirm", doc.Digest); err != nil {
			t.Fatalf("ai deploy --confirm: %v\n%s", err, stderr)
		}
		if !r.ps.pin(t).Equal(mustPin(t, pinRetiringForeign)) {
			t.Error("--confirm wrote a pin its plan did not list")
		}
	})
	t.Run("a pin that requires the scope and lacks another key", func(t *testing.T) {
		r := newAIRig(t, nil)
		r.serve(t, 1) // the keyring from before the mint
		key := r.mintScope(t)
		r.serve(t, 0)
		id, err := datasphere.ParseKeyID(key)
		if err != nil {
			t.Fatal(err)
		}
		r.ps.set(dskeyholder.Pin{Require: []datasphere.KeyID{id}}.Marshal())
		version := r.ps.version
		r.mustRun(t, "--yes")
		if r.ps.version != version {
			t.Error("it wrote the pin for a key that is not AllThing's")
		}
		if !slices.Contains(r.kh.replica(1).keys[aiScope], key) {
			t.Error("the replica was not handed the scope")
		}
	})
}

func mustPin(t *testing.T, value string) dskeyholder.Pin {
	t.Helper()
	p, _, err := dskeyholder.ParsePin(value)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A tunnel that does not open stops no renewal and does not hold it up: the
// dial has a deadline, the unseal that hands the scope over is named, and the
// gateway is deployed. Only where the pin lacks the scope is the pin named too,
// and then nothing is claimed of keepers, whom nothing stops without it.
func TestARenewalWithoutATunnelGoesOn(t *testing.T) {
	for _, pinned := range []bool{true, false} {
		for _, answer := range aiAnswers {
			t.Run(fmt.Sprintf("%s, pinned %t", answer.name, pinned), func(t *testing.T) {
				r := newAIRig(t, func(m *config.InstanceMetadata) { m.Keepers = []config.Keeper{{Device: "attic"}} })
				r.mintScope(t)
				if pinned {
					r.pinned(t)
				}
				r.noTunnel = true
				version := r.ps.version
				stderr, err := answer.run(t, r)
				if err != nil || !r.meta(t).AI.Applied {
					t.Fatalf("ai deploy with no tunnel: %v\n%s", err, stderr)
				}
				if r.ps.version != version {
					t.Error("the pin was raised without a look at the replicas")
				}
				if !strings.Contains(stderr, "i/o timeout") || !strings.Contains(stderr, "farcast storage unseal atlas") {
					t.Errorf("did not say that the keyholder was not reached, and what hands the scope over:\n%s", stderr)
				}
				for _, line := range []string{"'farcast storage key pin atlas'", "farcast keeper enroll atlas attic"} {
					if strings.Contains(stderr, line) == pinned {
						t.Errorf("says %s: %t, with the pin right %t:\n%s", line, pinned, pinned, stderr)
					}
				}
				if strings.Contains(stderr, "AllThing's scope refuses to re-seed") {
					t.Errorf("claims that keepers refuse:\n%s", stderr)
				}
			})
		}
	}
}

// What a renewal finds of the replicas and cannot put right it says: none
// serves, or one does not answer. Neither is unsealed.
func TestARenewalSaysWhatTheReplicasLack(t *testing.T) {
	for _, tc := range []struct {
		name  string
		set   func(t *testing.T, r *aiRig)
		wants []string
	}{
		{"both sealed", func(t *testing.T, r *aiRig) { r.kh.phase = "restart-sealed" },
			[]string{"2 of 2 keyholder replicas are sealed", "farcast storage unseal atlas"}},
		{"one silent", func(t *testing.T, r *aiRig) { r.serve(t, 0); r.silent = 1 },
			[]string{"keyholder replica 1 did not say whether it holds AllThing's scope", "'farcast storage state atlas'", "'farcast storage unseal atlas'"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newAIRig(t, nil)
			r.mintScope(t)
			r.pinned(t)
			tc.set(t, r)
			_, stderr := r.mustRun(t, "--yes")
			for _, want := range tc.wants {
				if !strings.Contains(stderr, want) {
					t.Errorf("did not say %q:\n%s", want, stderr)
				}
			}
			if r.kh.pushes != 0 {
				t.Errorf("pushed %d bundles", r.kh.pushes)
			}
		})
	}
}

// A hand-over that ends before the pin is raised says so, with the command that
// raises it, and claims nothing of keepers: a plan that listed the pin's write
// is not carried out in silence. One that raises it says that keepers refuse.
func TestAHandOverThatEndsBeforeThePinSaysSo(t *testing.T) {
	keeper := func(m *config.InstanceMetadata) { m.Keepers = []config.Keeper{{Device: "attic"}} }
	check := func(t *testing.T, r *aiRig, stderr string, raised bool) {
		t.Helper()
		if got := r.ps.version == 1; got != raised {
			t.Fatalf("the pin was raised: %t; want %t", got, raised)
		}
		if got := strings.Contains(stderr, "key pin was not raised") && strings.Contains(stderr, "'farcast storage key pin atlas' raises it"); got == raised {
			t.Errorf("says that the pin was not raised: %t; want %t:\n%s", got, !raised, stderr)
		}
		if got := strings.Contains(stderr, "so each refuses to re-seed"); got != raised {
			t.Errorf("claims that keepers refuse: %t; want %t:\n%s", got, raised, stderr)
		}
		if !strings.Contains(stderr, "farcast keeper enroll atlas attic") {
			t.Errorf("does not name the keeper to enrol again:\n%s", stderr)
		}
	}
	for _, noTunnel := range []bool{true, false} {
		t.Run(fmt.Sprintf("ai deploy --confirm, no tunnel %t", noTunnel), func(t *testing.T) {
			r := newAIRig(t, keeper)
			r.noTunnel = noTunnel
			_, stderr := r.mustRun(t, "--confirm", r.plan(t).Digest)
			check(t, r, stderr, !noTunnel)
		})
		t.Run(fmt.Sprintf("run's applications, no tunnel %t", noTunnel), func(t *testing.T) {
			r := newAIRig(t, keeper)
			r.noTunnel, r.unbounded = noTunnel, true
			env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
			c := &runCommand{newKeyholder: r.cmd(t).newKeyholder, newPinStore: testDefaultPinStore}
			if err := c.handScopesToTheKeyholder(t.Context(), env, r.meta(t), []string{"web"}, nil, writerConsent(consentYes, true), nil); err != nil {
				t.Fatal(err)
			}
			check(t, r, errb.String(), !noTunnel)
		})
	}
	t.Run("the pin could not be written", func(t *testing.T) {
		r := newAIRig(t, keeper)
		r.ps.failWrite = errors.New("the API server is away")
		_, stderr := r.mustRun(t, "--yes")
		check(t, r, stderr, false)
	})
}

// With one replica serving and one sealed, the scope is on the one that serves
// and in use: the deploy says that, and that an unseal brings it to the other.
func TestAIDeployWithOneReplicaSealed(t *testing.T) {
	r := newAIRig(t, nil)
	r.kh.replica(1).phase = "restart-sealed"
	_, stderr := r.mustRun(t, "--yes")
	if len(r.kh.replica(0).keys[aiScope]) != 1 || r.kh.replica(1).phase != "restart-sealed" {
		t.Fatal("want the scope on the serving replica alone")
	}
	for _, want := range []string{"holds AllThing's scope on 1 of 2 replicas", "in use", "The sealed replicas (1) get it from:\n\n  farcast storage unseal atlas"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("did not say %q:\n%s", want, stderr)
		}
	}
	for _, not := range []string{"The keyholder does not hold", "takes no work"} {
		if strings.Contains(stderr, not) {
			t.Errorf("says %q of storage that works:\n%s", not, stderr)
		}
	}
}

// The gateway keeps its old certificates until the apply lands, so a renewal
// that fails leaves the record saying when those lapse, and the other commands
// warning of it. One that lands records the new ones.
func TestAFailedRenewalKeepsTheOldExpiry(t *testing.T) {
	soon := time.Now().Add(5 * 24 * time.Hour).UTC().Truncate(time.Second)
	r := newAIRig(t, func(m *config.InstanceMetadata) {
		m.AI = &config.AI{Deployed: true, Applied: true, Image: namedAllThingImage, LeafExpires: soon, RecordedAt: soon.AddDate(0, 0, -90)}
	})
	r.fc.applyErr = errors.New("the connection dropped")
	if _, _, err := r.run(t, "--yes"); err == nil {
		t.Fatal("the deploy did not fail")
	}
	ai := r.meta(t).AI
	if ai.Applied || !ai.LeafExpires.Equal(soon) {
		t.Errorf("a failed renewal recorded %+v; want it unapplied, lapsing on %s", ai, soon)
	}
	env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
	warnAILeaf(env, writeName, r.meta(t), time.Now())
	if !strings.Contains(errb.String(), soon.Format("2006-01-02")) {
		t.Errorf("nothing warns of the certificates that still run: %q", errb)
	}

	r.fc.applyErr = nil
	r.mustRun(t, "--yes")
	if ai := r.meta(t).AI; !ai.Applied || time.Until(ai.LeafExpires) < 80*24*time.Hour {
		t.Errorf("the renewal recorded %+v; want the new certificates' expiry", ai)
	}
}

// AllThing keeps a part of the limit back, so a limit just above the floor is
// one no window ever fits: that is said before the question, and in the plan,
// where the cost fact does not say it.
func TestAIDeployWarnsOfALimitNoWindowFits(t *testing.T) {
	floor := aiFloor(newAIRig(t, nil).meta(t)).Total
	for _, tc := range []struct {
		name               string
		limit              float64
		below, warns, fact bool
	}{
		{"below the floor", floor - 1, true, true, false},
		{"above it, and below it once a part is kept back", floor / 0.97, false, true, true},
		{"above it all the same", floor / 0.94, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newAIRig(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount = tc.limit })
			b := decodedBound(t, r.plan(t))
			if got := slices.Contains(noticesOf(b), msgAINoWindow); got != tc.fact {
				t.Errorf("the plan says that no window fits: %t; want %t", got, tc.fact)
			}
			_, stderr := r.mustRun(t, "--yes")
			if got := strings.Contains(stderr, "The cost limit is below what"); got != tc.below {
				t.Errorf("says that the limit is below the floor: %t; want %t:\n%s", got, tc.below, stderr)
			}
			if got := strings.Contains(stderr, "No window would ever fit"); got != tc.warns {
				t.Errorf("says that no window would fit: %t; want %t:\n%s", got, tc.warns, stderr)
			}
		})
	}

	// The share is the gateway's own, which it does not export.
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "allthing", "runtime", "money.go"))
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("keepBack = %v\n", aiKeepBack); !strings.Contains(string(src), want) {
		t.Errorf("allthing/runtime/money.go does not say %q: the share the deploy warns by is not the gateway's", strings.TrimSpace(want))
	}
}
