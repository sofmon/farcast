package cli

import (
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.11, test 1 (R9): every read D5 names presents the reader,
// never the installer's key. Builder A built its storage subtests (9 to
// 16), here; builder B's plans' (1 to 8) are m3b11R9Plans
// (m3b11b_r9_test.go), which the test runs first. No failure message here
// quotes a path, an email, a key or a drawn ID, and no test reaches the GCS
// adapter.

// m3b11R9Record is one of the two records R9's reads run on: the writer on
// the Google-made-key route with a granted reader on the uploaded-key
// route, and the writer and the reader on the certificate route, granted;
// each with its registry and its bucket granted to the reader.
type m3b11R9Record string

const (
	m3b11R9GoogleMadeKey m3b11R9Record = "the google-made-key writer with a granted uploaded-key reader"
	m3b11R9Certificate   m3b11R9Record = "the certificate route"
)

// on puts dir's "prod" on the record: on the Google-made-key route a
// reader verified and granted the record's registry and bucket
// (grantReaderOn); on the certificate route the writer and the reader
// there, the reader granted them, this machine's store enrolled
// (setTestRoutes) and the identity seams set over fake.
func (rec m3b11R9Record) on(t *testing.T, dir config.Dir, fake *kubetest.Federation) {
	t.Helper()
	if rec == m3b11R9GoogleMadeKey {
		grantReaderOn(t, dir, "prod", resourceRepository, resourceBucket)
		return
	}
	useCertificateSeams(t, fake)
	m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
		setTestRoutes(t, dir, m, testRoutes{Writer: config.RouteCertificate, Reader: config.RouteCertificate, Granted: true, Fed: fake})
	})
}

// m3b11R9Rig is a read's "prod" on a record, its storage a journaled cloud
// and every resolution of the storage token seam journaled.
type m3b11R9Rig struct {
	env    *Env
	dir    config.Dir
	cloud  *m3b11Cloud
	tokens *m3b11TokenJournal
	run    func(t *testing.T) error
}

// m3b11R9Read is one subtest of R9: its number and name, and its rig on a
// record, answers being a terminal's lines where it asks.
type m3b11R9Read struct {
	name string
	rig  func(t *testing.T, rec m3b11R9Record, fake *kubetest.Federation) *m3b11R9Rig
}

// m3b11R9DataRig is newDataEnv's "prod" holding a/1 and apps/api's secret
// TOKEN, on rec, its keyring here, in a terminal answering answers.
func m3b11R9DataRig(t *testing.T, rec m3b11R9Record, fake *kubetest.Federation, answers string) *m3b11R9Rig {
	t.Helper()
	env, _, _, dir, f := newDataEnv(t, output.ModeHuman)
	seedData(t, dataSession(t, env), map[string][]byte{"a/1": []byte("1")})
	mintAppScopes(t, env, "apps", "api")
	if err := spaceFor(t, dataSession(t, env), m3b10dSecretKey).Write(t.Context(), m3b10dSecretKey, []byte("hunter2")); err != nil {
		stepFailed(t, "store.Write", err)
	}
	rec.on(t, dir, fake)
	setInteractive(t, answers != "")
	env.In = newM3b10cAnswers(answers)
	return &m3b11R9Rig{env: env, dir: dir, cloud: m3b11CloudFor(t, dir, "prod", f, nil), tokens: m3b11TokensFor(t, nil)}
}

// m3b11R9Reads are R9's subtests; builder A's are 9 to 16.
func m3b11R9Reads() []m3b11R9Read {
	data := func(answers string, run func(t *testing.T, env *Env) error) func(t *testing.T, rec m3b11R9Record, fake *kubetest.Federation) *m3b11R9Rig {
		return func(t *testing.T, rec m3b11R9Record, fake *kubetest.Federation) *m3b11R9Rig {
			r := m3b11R9DataRig(t, rec, fake, answers)
			r.run = func(t *testing.T) error { return run(t, r.env) }
			return r
		}
	}
	rekey := func(dryRun bool) func(t *testing.T, rec m3b11R9Record, fake *kubetest.Federation) *m3b11R9Rig {
		return func(t *testing.T, rec m3b11R9Record, fake *kubetest.Federation) *m3b11R9Rig {
			env, out, dir, f, _ := rekeyInstance(t)
			kh := &fakeStateKeyholder{phase: "unsealed"}
			mustRotate(t, env, "prod", kh)
			out.Reset()
			rec.on(t, dir, fake)
			answers := "n\n"
			if dryRun {
				answers = ""
			}
			setInteractive(t, !dryRun)
			env.In = newM3b10cAnswers(answers)
			r := &m3b11R9Rig{env: env, dir: dir, cloud: m3b11CloudFor(t, dir, "prod", f, nil), tokens: m3b11TokensFor(t, nil)}
			r.run = func(t *testing.T) error {
				return (&keyRekeyCommand{dryRun: dryRun, newKeyholder: openerFor(kh)}).Run(t.Context(), r.env, []string{"prod"})
			}
			return r
		}
	}
	return []m3b11R9Read{
		{"9 storage ls", data("", func(t *testing.T, env *Env) error {
			return (&storageLsCommand{}).Run(t.Context(), env, []string{"prod:"})
		})},
		{"10 storage usage", data("", func(t *testing.T, env *Env) error {
			return (&storageUsageCommand{}).Run(t.Context(), env, []string{"prod"})
		})},
		{"11 storage cp's download", data("", func(t *testing.T, env *Env) error {
			return (&storageCpCommand{}).Run(t.Context(), env, []string{"prod:a/1", filepath.Join(t.TempDir(), "out")})
		})},
		{"12 secret ls", data("", func(t *testing.T, env *Env) error {
			return (&secretLsCommand{}).Run(t.Context(), env, []string{"prod"})
		})},
		{"13 storage rm's bucket check", data("0\n", func(t *testing.T, env *Env) error {
			return (&storageRmCommand{}).Run(t.Context(), env, []string{"prod:a/1"})
		})},
		{"13 storage rm -r's listing", data("0\n", func(t *testing.T, env *Env) error {
			return (&storageRmCommand{recursive: true}).Run(t.Context(), env, []string{"prod:a/"})
		})},
		{"14 secret rm's existence check", data("NOPE\n", func(t *testing.T, env *Env) error {
			return (&secretRmCommand{}).Run(t.Context(), env, []string{"prod", "apps/api", "TOKEN"})
		})},
		{"15 storage key rekey's listing", rekey(false)},
		{"15 storage key rekey --dry-run's listing", rekey(true)},
		{"16 release's gate", func(t *testing.T, rec m3b11R9Record, fake *kubetest.Federation) *m3b11R9Rig {
			_, _, _, dir := newInstallEnv(t, output.ModeHuman)
			recordInstance(t, dir, "prod", "gke")
			f := giveStorage(t, dir, "prod", 10)
			rec.on(t, dir, fake)
			setInteractive(t, true)
			env, _, _ := testEnvBoth(dir, output.ModeHuman)
			env.In = newM3b10cAnswers("nope\n")
			r := &m3b11R9Rig{env: env, dir: dir, cloud: m3b11CloudFor(t, dir, "prod", f, nil), tokens: m3b11TokensFor(t, nil)}
			r.run = func(t *testing.T) error {
				c := withFlags(t, &releaseCommand{}, "--delete-data")
				c.openProvider = releaseOpener(&fakeProvider{}, &teardownJournal{}, func() int { return 0 })
				return c.Run(t.Context(), r.env, []string{"prod"})
			}
			return r
		}},
	}
}

// Test 1 (R9, PLAN:719): each read D5 names, run on each of the two records
// with its resources granted to the reader, before any consent (plans under
// --plan, the deletes in a terminal answering no at their question,
// release with a wrong retype), presents the reader: every resolution of
// the storage token seam is the reader's, of the storage read's kind
// (Identity, Kind); every call of the bucket is made on a reader's session;
// the writer's installer key is never read (installerKeyRead) and
// credentials.yaml is not read.
func TestInstallerMintedReadsPresentTheReader(t *testing.T) {
	m3b11R9Plans(t)
	for _, read := range m3b11R9Reads() {
		for _, rec := range []m3b11R9Record{m3b11R9GoogleMadeKey, m3b11R9Certificate} {
			t.Run(read.name+"; "+string(rec), func(t *testing.T) {
				var keyReads atomic.Int64
				prev := installerKeyRead
				installerKeyRead = func(clusterRef) { keyReads.Add(1) }
				t.Cleanup(func() { installerKeyRead = prev })
				r := read.rig(t, rec, kubetest.NewFederation(t))
				reads := observeConfigReads(t)
				if err := r.run(t); err != nil {
					t.Fatalf("%s: %s", read.name, m3b9dSaid(err))
				}
				got := r.tokens.Resolutions()
				if len(got) == 0 {
					t.Fatalf("%s resolved nothing", read.name)
				}
				for _, res := range got {
					if res.Tokens != (m3b11Tokens{id: kube.Reader, kind: sourceStorageRead}) || res.Scopes != kube.ScopesStorage {
						t.Errorf("%s resolved %v; want the reader's storage read alone", read.name, got)
						break
					}
				}
				calls := r.cloud.seen()
				if len(calls) == 0 || slices.ContainsFunc(calls, func(c m3b11Call) bool { return c.ID != kube.Reader }) {
					t.Errorf("%s called the bucket %v; want every call on a reader's session", read.name, calls)
				}
				if n := keyReads.Load(); n != 0 {
					t.Errorf("%s read the installer's key %d times", read.name, n)
				}
				if slices.Contains(reads(), installerKeyPath(r.dir, "prod")) {
					t.Errorf("%s read credentials.yaml", read.name)
				}
			})
		}
	}

	// On the certificate route the storage read's source resolves, for
	// real, against a loopback federation: the token it mints impersonates
	// the reader's account alone, for Cloud Storage's scopes.
	t.Run("the storage read resolved on the certificate route", func(t *testing.T) {
		fake := kubetest.NewFederation(t)
		_, _, _, dir, _ := newDataEnv(t, output.ModeHuman)
		var f *certificateFixture
		m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
			f = setTestRoutes(t, dir, m, testRoutes{Writer: config.RouteCertificate, Reader: config.RouteCertificate, Granted: true, Fed: fake})
		})
		useCertificateSeams(t, fake)
		meta, err := dir.LoadInstanceMetadata("prod")
		if err != nil {
			stepFailed(t, "dir.LoadInstanceMetadata", err)
		}
		src, err := storageReadSource(dir, meta)
		if err != nil {
			t.Fatalf("storageReadSource: %s", m3b9dSaid(err))
		}
		if src.Identity() != kube.Reader || src.Kind() != sourceStorageRead {
			t.Errorf("the storage read's source presents %q as %s; want the reader", src.Identity(), src.Kind())
		}
		rt, err := src.tokens()
		if err != nil {
			t.Fatalf("the storage read's source did not resolve: %s", m3b9dSaid(err))
		}
		if _, _, err := rt.Token(t.Context()); err != nil {
			t.Fatalf("the reader's token was not minted: %s", m3b9dSaid(err))
		}
		minted := fake.ServiceAccountTokens()
		if len(minted) == 0 {
			t.Fatal("no service-account token was minted")
		}
		for _, sa := range minted {
			if sa.Email != f.ReaderEmail || !slices.Equal(sa.Scopes, kube.ScopesStorage.List()) {
				t.Errorf("a token impersonated another account than the reader's, or for other scopes than Cloud Storage's (%d scopes)", len(sa.Scopes))
			}
		}
	})
}
