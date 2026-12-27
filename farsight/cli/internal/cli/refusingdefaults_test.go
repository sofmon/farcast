package cli

import (
	"context"
	"crypto"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/fatline/tunnel"
	"github.com/sofmon/farcast/planck"
)

// Nineteen seams refuse in the package's tests when a test leaves them unset
// (ADR 0023 M2.6, A23-49, A25-20 and M2.8): the provider opener of the
// deployer, and, since M2.8, of build and run, which read the push grant
// with it (design §33, A33-22), and, since ADR 0024 M3b.10, of release,
// which opens planck as the writer, and since M3b.11 of reader grant, which
// grants the reader its read of the registry and probes it; the image
// builder of the deployer commands, run and build; connect's dial of the
// carrier; the deployer's search for a
// farcast checkout and its question to that checkout's Go, which runs `go
// env` from PATH; the reader a plan reads the cluster as (openReaderDefault,
// M2.6c), which run's plan reader wraps, lazily, since M2.6d, and build's
// since M2.8 (A33-21); storage deploy's mint of the bucket and
// keyring (ensureStorageDefault, M2.6c); the opener of the keyholder of
// storage key pin, storage key rotate and, since M2.6d, run, which dials the
// tunnel (openKeyholderDefault, M2.6c), run's uses of the two adding no seam
// (A28-11); and, since M2.8, storage deploy's opener of the bucket's IAM,
// with the installer's key (openBucketGrantsDefault, design §33, A33-14),
// which reader grant opens too since ADR 0024 M3b.11, to grant the reader
// its read of the bucket, and git-credential's writer (gitCredentialWriterDefault, A33-32), which
// here opens the writer only for a record whose endpoint is a loopback test
// server's, the cluster a test started, and refuses any other record before
// it is opened. M2.7's eleventh, migrate's writer, went with migrate at ADR
// 0023 M2.9a (design A37-10). Since ADR 0024 M3b.7, the certificate route's
// two (identity.go): the opener of an instance's identity store
// (identityOpener), which devicekey's reads bypass ObserveReads for, and the
// federation its credentials exchange through (newFederation), Google's
// hosts by default; neither is reached on a fallback route. And since ADR
// 0024 M3b.9, toolchain's builder (mirrorBuilderDefault), when its provider
// opener became the deployer's default too; and since ADR 0024 M3b.10 the
// resolver of every storage open's role source (storageTokensDefault), which
// would parse a fixture's key, and the opener of this process's controlling
// terminal (controllingTerminalDefault), which secret set asks its question
// on; and since ADR 0026 P3.9 the reader that 'farcast publish' opens
// (publishReaderDefault) and its writer (publishWriterDefault), which here open
// only a cluster that a test started, the certificate authority that it opens an
// account at (certificateAuthorityDefault) and the DNS that it asks
// (publicDNSDefault).
// The twenty are openProviderDefault, newBuilderDefault,
// mirrorBuilderDefault, connectDialDefault, findSourceDefault,
// findToolchainDefault, openReaderDefault, ensureStorageDefault,
// openBucketGrantsDefault, openKeyholderDefault, identityOpener,
// newFederation, gitCredentialWriterDefault, storageTokensDefault,
// controllingTerminalDefault, publishReaderDefault, publishWriterDefault,
// certificateAuthorityDefault, publicDNSDefault and visitDefault. Their defaults refuse here, as
// defaultPinStore's does (storagepin_test.go), so no test reaches a real
// provider, registry, carrier, cluster, bucket, bucket policy, keyholder,
// identity store, Google's STS or terminal, runs this machine's Go, or binds
// the checkout it runs in, through these by forgetting a fake; a test that
// drives a command past one sets the seam to a fake of its own, or, through
// the router, takes fakeDeployDefaults. Other seams keep their real
// defaults, and some commands open a provider, storage or a tunnel directly,
// so this guard is no wider than the twenty.

// errRefusingDefault is what a default seam answers in a test.
var errRefusingDefault = errors.New("test: a seam was left at its default, which no test may reach; set it to a fake")

func init() {
	openProviderDefault = func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
		return nil, errRefusingDefault
	}
	newBuilderDefault = func(func(string)) imageBuilder { return refusingBuilder{} }
	mirrorBuilderDefault = func(func(string)) mirroringBuilder { return refusingBuilder{} }
	connectDialDefault = func(context.Context, string, tunnel.ClientIdentity) (tunnelConn, error) {
		return nil, errRefusingDefault
	}
	findSourceDefault = func(string) (string, error) { return "", errRefusingDefault }
	findToolchainDefault = func(context.Context, []string, string) (image.Toolchain, error) {
		return image.Toolchain{}, errRefusingDefault
	}
	openReaderDefault = func(clusterRef) (*cluster.Client, error) { return nil, errRefusingDefault }
	publishReaderDefault = func(r clusterRef) (publicReader, error) {
		cl, err := loopbackReader(r)
		if err != nil {
			return nil, err
		}
		return cl, nil
	}
	publishWriterDefault = func(r clusterRef) (publicWriter, error) {
		if r.Meta == nil || !loopbackEndpoint(r.Meta.Endpoint) {
			return nil, errors.New("test: a writer opens only a loopback test server")
		}
		cl, err := openWriter(r)
		if err != nil {
			return nil, err
		}
		return cl, nil
	}
	certificateAuthorityDefault = func(authority.Authority, string, crypto.Signer) certificateAuthority { return refusingAuthority{} }
	publicDNSDefault = func() (publicDNS, error) { return nil, errRefusingDefault }
	visitDefault = func(context.Context, string, string, string) visited { panic(errRefusingDefault) }
	ensureStorageDefault = func(context.Context, *Env, string, roleConsent) error { return errRefusingDefault }
	openBucketGrantsDefault = func(context.Context, *Env, *config.InstanceMetadata, roleSource) (bucketGrants, error) {
		return nil, errRefusingDefault
	}
	storageTokensDefault = func(roleSource) (datasphere.TokenSource, error) { return nil, errRefusingDefault }
	controllingTerminalDefault = func() (io.ReadWriteCloser, error) { return nil, errRefusingDefault }
	openKeyholderDefault = func(context.Context, *Env, string) (sealStateClient, func(), error) {
		return nil, nil, errRefusingDefault
	}
	identityOpener = func(string, kube.Identity, rolePurpose) (identityStore, error) { return nil, errRefusingDefault }
	newFederation = func() (*kube.Federation, error) { return nil, errRefusingDefault }
	gitCredentialWriterDefault = func(r clusterRef) (gitCredentialCluster, error) {
		if r.Meta == nil || !loopbackEndpoint(r.Meta.Endpoint) {
			return nil, errRefusingDefault
		}
		cl, err := openWriter(r)
		if err != nil {
			return nil, err
		}
		return cl, nil
	}
}

// refusingAuthority is the certificate authority a test gets by default.
type refusingAuthority struct{}

func (refusingAuthority) Terms(context.Context) (string, error) { return "", errRefusingDefault }
func (refusingAuthority) Open(context.Context, string, string, []byte) (string, error) {
	return "", errRefusingDefault
}
func (refusingAuthority) Close(context.Context) error { return errRefusingDefault }

// refusingBuilder is the image builder a test gets by default: every call
// refuses, and nothing is resolved, built or pushed.
type refusingBuilder struct{}

func (refusingBuilder) Resolve(context.Context, string, string, string) (string, error) {
	return "", errRefusingDefault
}

func (refusingBuilder) BuildAndPush(context.Context, image.Options, string, string) (image.Pushed, error) {
	return image.Pushed{}, errRefusingDefault
}

func (refusingBuilder) PushEmbedded(context.Context, image.EmbeddedOptions, string, string) (image.Pushed, error) {
	return image.Pushed{}, errRefusingDefault
}

// Mirror is toolchain's push (mirroringBuilder, ADR 0024 M3b.9): it refuses
// too, and nothing is mirrored.
func (refusingBuilder) Mirror(context.Context, string, string, string, string) (string, error) {
	return "", errRefusingDefault
}

// TestUnsetSeamsRefuseInTests: every command whose provider, builder, dial,
// checkout, Go, plan reader, storage mint, bucket IAM, storage token
// resolver, controlling terminal or keyholder seam is left unset
// gets the refusing default, never the real one; git-credential's
// writer, left unset, opens no cluster but a loopback test server's; and the
// certificate route's identity store and federation (ADR 0024 M3b.7) refuse.
func TestUnsetSeamsRefuseInTests(t *testing.T) {
	var d fatlineDeployer
	d.ensureDefaults()
	// A provider no adapter registers, and a role source of no kind (ADR
	// 0024 M3b.9), so that even the real opener would refuse it at once,
	// before any credential is looked for.
	meta := &config.InstanceMetadata{Name: "atlas", Provider: "unregistered-test-provider"}
	if _, err := d.openProvider(meta, roleSource{}); !errors.Is(err, errRefusingDefault) {
		t.Errorf("fatlineDeployer's default provider opener = %v, want the refusing default", err)
	}

	run, build := &runCommand{}, &buildCommand{}
	run.ensureDefaults()
	build.ensureDefaults()
	for name, b := range map[string]imageBuilder{
		"fatlineDeployer": d.newBuilder(nil),
		"run":             run.newBuilder(nil),
		"build":           build.newBuilder(nil),
	} {
		// The type first, so that a real builder is never called here.
		if _, ok := b.(refusingBuilder); !ok {
			t.Errorf("%s's default builder is a %T, not the refusing default", name, b)
			continue
		}
		if _, err := b.Resolve(t.Context(), "example.invalid/x:1", "", ""); !errors.Is(err, errRefusingDefault) {
			t.Errorf("%s's default builder Resolve = %v, want the refusing default", name, err)
		}
		if _, err := b.BuildAndPush(t.Context(), image.Options{}, "", ""); !errors.Is(err, errRefusingDefault) {
			t.Errorf("%s's default builder BuildAndPush = %v, want the refusing default", name, err)
		}
		if _, err := b.PushEmbedded(t.Context(), image.EmbeddedOptions{}, "", ""); !errors.Is(err, errRefusingDefault) {
			t.Errorf("%s's default builder PushEmbedded = %v, want the refusing default", name, err)
		}
	}

	// connect's dial, with a context already cancelled and a TEST-NET-1
	// address (RFC 5737), so that even the real dial sends nothing.
	conn := newConnectCommand()
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := conn.dial(cancelled, "https://192.0.2.10:8443", tunnel.ClientIdentity{}); !errors.Is(err, errRefusingDefault) {
		t.Errorf("connect's default dial = %v, want the refusing default", err)
	}

	// The checkout and its Go, asked from an empty directory with a PATH
	// that holds no go, so that even the real ones find nothing and run
	// nothing.
	empty := t.TempDir()
	if _, err := d.findSource(empty); !errors.Is(err, errRefusingDefault) {
		t.Errorf("fatlineDeployer's default findSource = %v, want the refusing default", err)
	}
	if _, err := d.findToolchain(t.Context(), []string{"PATH=" + empty}, empty); !errors.Is(err, errRefusingDefault) {
		t.Errorf("fatlineDeployer's default findToolchain = %v, want the refusing default", err)
	}

	// The reader each plan that reads the cluster opens, for a record that
	// names no endpoint, so that even the real reader would refuse it before
	// anything is sent (ADR 0023 M2.6c).
	readerRef := clusterRef{Dir: config.Dir(empty), Meta: meta, Identity: kube.Reader}
	kd := &kernelDeployCommand{}
	kd.ensureDefaults()
	if _, err := kd.newPlanReader(readerRef); !errors.Is(err, errRefusingDefault) {
		t.Errorf("kernel deploy's default plan reader = %v, want the refusing default", err)
	}
	sd, kp, kr := &storageDeployCommand{}, &keyPinCommand{}, &keyRotateCommand{}
	sd.ensureDefaults()
	kp.ensureDefaults()
	kr.ensureDefaults()
	for name, open := range map[string]func(clusterRef) (pinPlanReader, error){
		"storage key pin": kp.newPlanReader, "storage key rotate": kr.newPlanReader,
	} {
		if rd, err := open(readerRef); !errors.Is(err, errRefusingDefault) || rd != nil {
			t.Errorf("%s's default plan reader = %v, %v; want the refusing default", name, rd, err)
		}
	}
	// storage deploy's, which since ADR 0023 M2.8 also reads the
	// keyholder's ServiceAccount (design §33, A33-18).
	if rd, err := sd.newPlanReader(readerRef); !errors.Is(err, errRefusingDefault) || rd != nil {
		t.Errorf("storage deploy's default plan reader = %v, %v; want the refusing default", rd, err)
	}
	// run's, which wraps openReaderDefault when it is called (A28-11), and
	// so refuses with it, returning no reader; and build's, since ADR 0023
	// M2.8 (design §33, A33-21), likewise.
	if rd, err := run.newPlanReader(readerRef); !errors.Is(err, errRefusingDefault) || rd != nil {
		t.Errorf("run's default plan reader = %v, %v; want the refusing default", rd, err)
	}
	if rd, err := build.newPlanReader(readerRef); !errors.Is(err, errRefusingDefault) || rd != nil {
		t.Errorf("build's default plan reader = %v, %v; want the refusing default", rd, err)
	}
	// toolchain's, since ADR 0024 M3b.9: its provider opener, the
	// deployer's default, and its builder (mirrorBuilderDefault), whose
	// Resolve and Mirror refuse.
	tc := &toolchainCommand{}
	tc.ensureDefaults()
	mb := tc.newBuilder(nil)
	if _, ok := mb.(refusingBuilder); !ok {
		t.Errorf("toolchain's default builder is a %T, not the refusing default", mb)
	} else {
		if _, err := mb.Resolve(t.Context(), "example.invalid/x:1", "", ""); !errors.Is(err, errRefusingDefault) {
			t.Errorf("toolchain's default builder Resolve = %v, want the refusing default", err)
		}
		if _, err := mb.Mirror(t.Context(), "example.invalid/x@sha256:0", "example.invalid/y:0", "", ""); !errors.Is(err, errRefusingDefault) {
			t.Errorf("toolchain's default builder Mirror = %v, want the refusing default", err)
		}
	}

	// build's, run's and, since ADR 0024 M3b.9, toolchain's provider
	// opener, since ADR 0023 M2.8 (A33-22): the deployer's default; and,
	// since ADR 0024 M3b.10, release's, which opens planck as the writer
	// after the retyped name or --yes.
	rel := &releaseCommand{}
	rel.ensureDefaults()
	for name, open := range map[string]providerOpener{"build": build.openProvider, "run": run.openProvider, "toolchain": tc.openProvider, "release": rel.openProvider} {
		if _, err := open(meta, roleSource{}); !errors.Is(err, errRefusingDefault) {
			t.Errorf("%s's default provider opener = %v, want the refusing default", name, err)
		}
	}

	// storage deploy's mint of the bucket and keyring, for an instance this
	// directory has no record of, so that even the real mint would refuse
	// it before any cloud is reached; and the keyholder of storage key pin
	// and storage key rotate, with a context already cancelled, for the
	// same instance.
	if err := sd.ensureStorage(cancelled, &Env{ConfigDir: config.Dir(empty)}, "atlas", roleConsent{}); !errors.Is(err, errRefusingDefault) {
		t.Errorf("storage deploy's default storage mint = %v, want the refusing default", err)
	}
	// storage deploy's bucket IAM (ADR 0023 M2.8, A33-14), for the same
	// instance in a directory holding no key, so that even the real opener
	// would refuse it before anything is opened.
	if g, err := sd.openBucketGrants(cancelled, &Env{ConfigDir: config.Dir(empty)}, meta, roleSource{}); !errors.Is(err, errRefusingDefault) || g != nil {
		t.Errorf("storage deploy's default bucket IAM = %v, %v; want the refusing default", g, err)
	}
	// Every storage open's resolver of its role source (ADR 0024 M3b.10),
	// for the zero source, which even the real resolver refuses before
	// anything is read.
	if ts, err := storageTokensDefault(roleSource{}); !errors.Is(err, errRefusingDefault) || ts != nil {
		t.Errorf("the default storage token resolver = %v, %v; want the refusing default", ts, err)
	}
	// The controlling terminal secret set asks on (ADR 0024 M3b.10, D2),
	// and secret set's own, which defaults to it: neither opens /dev/tty.
	if tty, err := controllingTerminalDefault(); !errors.Is(err, errRefusingDefault) || tty != nil {
		t.Errorf("the default controlling terminal opened (%v) or refused otherwise (%v); want the refusing default", tty != nil, err)
	}
	ss := &secretSetCommand{}
	ss.ensureDefaults()
	if tty, err := ss.openTerminal(); !errors.Is(err, errRefusingDefault) || tty != nil {
		t.Errorf("secret set's default terminal opened (%v) or refused otherwise (%v); want the refusing default", tty != nil, err)
	}
	for name, open := range map[string]keyholderOpener{"storage key pin": kp.newKeyholder, "storage key rotate": kr.newKeyholder, "run": run.newKeyholder} {
		if _, _, err := open(cancelled, &Env{ConfigDir: config.Dir(empty)}, "atlas"); !errors.Is(err, errRefusingDefault) {
			t.Errorf("%s's default keyholder = %v, want the refusing default", name, err)
		}
	}

	// The certificate route's seams (ADR 0024 M3b.7): the identity store's
	// opener, asked for a directory that does not exist, so that even the
	// real one would open nothing; and the federation, which even the real
	// one builds without sending anything.
	// Neither error is printed: devicekey's names an absolute path.
	if st, err := identityOpener(filepath.Join(empty, "identity"), kube.Reader, purposeRead); !errors.Is(err, errRefusingDefault) || st != nil {
		t.Errorf("the default identity store opener opened a store (%v) or refused otherwise (%v); want the refusing default", st != nil, err != nil)
	}
	if fed, err := newFederation(); !errors.Is(err, errRefusingDefault) || fed != nil {
		t.Errorf("the default federation was built (%v) or refused otherwise (%v); want the refusing default", fed != nil, err != nil)
	}

	// git-credential's writer (ADR 0023 M2.8, design §33, A33-32), for both
	// its commands: for a record whose endpoint is a TEST-NET-1 address (RFC
	// 5737), and for one with none, in a directory holding no key, so that
	// even the real writer would refuse each before anything is sent.
	for _, action := range []string{plan.GitCredentialSet, plan.GitCredentialRm} {
		gc := &gitCredentialCommand{action: action}
		gc.ensureDefaults()
		for _, endpoint := range []string{"192.0.2.10:443", ""} {
			remote := &config.InstanceMetadata{Name: "atlas", Provider: "gke", Region: "us-central1", Endpoint: endpoint}
			if w, err := gc.newCluster(clusterRef{Dir: config.Dir(empty), Meta: remote, Identity: kube.Writer}); !errors.Is(err, errRefusingDefault) || w != nil {
				t.Errorf("git-credential %s's default writer for endpoint %q = %v, %v; want the refusing default", action, endpoint, w, err)
			}
		}
	}
}
