package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.11, builder A, test 5 (E1): the pure reads with no usable
// reader. No failure message here quotes a path, an email, a key or a drawn
// ID, and no test reaches the GCS adapter.

// m3b11aRead is one of the four pure reads: its name and the command it
// runs, with --yes or not, against newDataEnv's "prod", whose bucket holds
// m3b11aObject.
type m3b11aRead struct {
	name string
	run  func(t *testing.T, env *Env, yes bool) error
}

// m3b11aObject is the one object the pure reads' rig holds.
const m3b11aObject = "a/1"

// m3b11aReads are storage ls, storage usage, storage cp's download of
// m3b11aObject and secret ls.
func m3b11aReads() []m3b11aRead {
	flags := func(yes bool) []string {
		if yes {
			return []string{"--yes"}
		}
		return nil
	}
	return []m3b11aRead{
		{"storage ls", func(t *testing.T, env *Env, yes bool) error {
			return withFlags(t, &storageLsCommand{}, flags(yes)...).Run(t.Context(), env, []string{"prod:"})
		}},
		{"storage usage", func(t *testing.T, env *Env, yes bool) error {
			return withFlags(t, &storageUsageCommand{}, flags(yes)...).Run(t.Context(), env, []string{"prod"})
		}},
		{"storage cp's download", func(t *testing.T, env *Env, yes bool) error {
			return withFlags(t, &storageCpCommand{}, flags(yes)...).Run(t.Context(), env, []string{"prod:" + m3b11aObject, filepath.Join(t.TempDir(), "out")})
		}},
		{"secret ls", func(t *testing.T, env *Env, yes bool) error {
			return withFlags(t, &secretLsCommand{}, flags(yes)...).Run(t.Context(), env, []string{"prod"})
		}},
	}
}

// m3b11aReadRig is newDataEnv's "prod", its keyring here, m3b11aObject
// stored, its storage a journaled cloud (m3b11CloudFor) and every
// resolution of the storage token seam journaled (m3b11TokensFor).
type m3b11aReadRig struct {
	env    *Env
	dir    config.Dir
	cloud  *m3b11Cloud
	tokens *m3b11TokenJournal
}

func newM3b11aReadRig(t *testing.T, mode output.Mode) *m3b11aReadRig {
	t.Helper()
	env, _, _, dir, f := newDataEnv(t, mode)
	seedData(t, dataSession(t, env), map[string][]byte{m3b11aObject: []byte("one")})
	return &m3b11aReadRig{env: env, dir: dir, cloud: m3b11CloudFor(t, dir, "prod", f, nil), tokens: m3b11TokensFor(t, nil)}
}

// m3b11aReaderState is a state of prod's reader in which it may not read
// the bucket: the edit that makes it, and the reader's own refusal of it.
type m3b11aReaderState struct {
	name    string
	edit    func(t *testing.T, dir config.Dir)
	refusal string
}

// m3b11aReaderStates are the five states E1 names: no reader route, a
// reader recorded and not uploaded, its key missing, not verified, and
// verified but not granted the bucket. remedy is grantRemedy's for the
// record's writer.
func m3b11aReaderStates(remedy string) []m3b11aReaderState {
	reader := func(edit func(m *config.InstanceMetadata)) func(t *testing.T, dir config.Dir) {
		return func(t *testing.T, dir config.Dir) { m3b10cRecordEdit(t, dir, "prod", edit) }
	}
	return []m3b11aReaderState{
		{"no reader route", reader(func(m *config.InstanceMetadata) {
			m.Identity.SetRoute(config.RoleReader, config.RouteNone)
			m.Reader = nil
		}), fmt.Sprintf(msgNoReaderIdentity, "prod", "prod")},
		{"a reader recorded and not uploaded", reader(func(m *config.InstanceMetadata) { m.Reader.KeyID, m.Reader.GrantedAt = "", time.Time{} }),
			`instance "prod"'s reader key is not yet uploaded; run the printed Cloud Shell script, then 'farcast reader record prod --key-id <id>'`},
		{"its key missing", func(t *testing.T, dir config.Dir) {
			if err := os.Remove(filepath.Join(dir.InstancePath("prod"), "reader.key")); err != nil {
				stepFailed(t, "os.Remove", err)
			}
		}, `instances/prod/reader.key is missing; run 'farcast reader init prod --rotate'`},
		{"not verified", reader(func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} }),
			fmt.Sprintf(msgReaderUngranted, "prod", remedy)},
		{"verified and not granted the bucket", reader(func(m *config.InstanceMetadata) { m.Reader.Bucket = "" }),
			fmt.Sprintf(msgReaderResourceUngranted, "prod", "gs://"+dataBucket, remedy)},
	}
}

// Test 5 (E1, departure 5): storage ls, storage usage, storage cp's download
// and secret ls, on newDataEnv's "prod" with its reader in each state in
// which it may not read the bucket. Without --yes each is refused,
// credential_missing, in the reader's own refusal, then, with the writer on
// the Google-made-key route or the certificate route, which this machine
// opens, msgReadWithYes, then "; nothing was sent"; the bucket's factory is
// never reached, nothing is resolved and credentials.yaml is not read. On a
// reader-only device, its writer on the uploaded-key route, the public-key
// route or none, the refusal offers no --yes, and --yes is refused at
// googleWriterRefused in its words, before anything is resolved. With --yes
// on a writer this machine opens, the read is made as the writer, its one
// session the writer's with --yes's consent and no mint, and the reader is
// never opened. With a reader that may read the bucket, --yes changes
// nothing: the reader reads.
func TestM3b11PureReadsWithNoUsableReader(t *testing.T) {
	writers := []struct {
		name   string
		route  config.Route
		opens  bool
		remedy string
		yes    string
	}{
		{"the writer on the google-made-key route", config.RouteGoogleMadeKey, true, "run 'farcast reader grant prod'", ""},
		{"the writer on the certificate route", config.RouteCertificate, true, "run 'farcast reader grant prod'", ""},
		{"a reader-only device with the writer on the uploaded-key route", config.RouteUploadedKey, false,
			"'farcast reader grant prod' verifies it" + " from M3b.17, when the writer on the uploaded-key route opens", fmt.Sprintf(msgGoogleUploadedKey, "prod")},
		{"a reader-only device with the writer on the public-key route", config.RoutePublicKey, false,
			"'farcast reader grant prod' verifies it" + " from M3b.18, when the writer on the public-key route opens", fmt.Sprintf(msgGooglePublicKey, "prod")},
		{"a reader-only device with the writer on none", config.RouteNone, false,
			"'farcast reader grant prod' verifies it" + "; it opens the instance's writer, and this machine's record names none; " + deviceAddWriter("prod"),
			fmt.Sprintf(msgGoogleNoWriter, "prod", deviceAddWriter("prod"))},
	}
	for _, read := range m3b11aReads() {
		for _, w := range writers {
			for _, state := range m3b11aReaderStates(w.remedy) {
				for _, yes := range []bool{false, true} {
					name := read.name + "; " + w.name + "; " + state.name
					if yes {
						name += "; --yes"
					}
					t.Run(name, func(t *testing.T) {
						r := newM3b11aReadRig(t, output.ModeHuman)
						m3b11aWriterOn(t, r.dir, w.route)
						state.edit(t, r.dir)
						reads := observeConfigReads(t)
						err := read.run(t, r.env, yes)
						if slices.Contains(reads(), installerKeyPath(r.dir, "prod")) {
							t.Errorf("%s read credentials.yaml", name)
						}
						switch {
						case yes && w.opens:
							if err != nil {
								t.Fatalf("%s: %s", name, m3b9dSaid(err))
							}
							got := r.tokens.Resolutions()
							if len(got) != 1 || got[0].Tokens != (m3b11Tokens{id: kube.Writer, kind: sourceWriter, consent: devicekey.ConsentYes}) ||
								got[0].Scopes != kube.ScopesStorage {
								t.Errorf("%s resolved %v; want the writer alone, with --yes's consent", name, got)
							}
							if len(r.cloud.by(kube.Writer)) == 0 || len(r.cloud.by(kube.Reader)) != 0 || len(r.cloud.ops("EnsureBucket")) != 0 {
								t.Errorf("%s made %v; want the read on the writer's session alone, with no ensure", name, r.cloud.seen())
							}
							return
						case yes:
							m3b9aRefused(t, name, err, w.yes)
						default:
							want := state.refusal + nothingSent
							if w.opens {
								want = state.refusal + fmt.Sprintf(msgReadWithYes, "prod") + nothingSent
							}
							m3b9aRefused(t, name, err, want)
						}
						if got := r.tokens.Resolutions(); len(got) != 0 {
							t.Errorf("%s resolved %v; want nothing", name, got)
						}
						if got := r.cloud.sessions(); len(got) != 0 {
							t.Errorf("%s reached the bucket's factory %v", name, got)
						}
					})
				}
			}
		}
	}

	// A reader that may read the bucket reads it, --yes or not.
	for _, read := range m3b11aReads() {
		for _, yes := range []bool{false, true} {
			name := read.name + "; a reader that may read"
			if yes {
				name += "; --yes"
			}
			t.Run(name, func(t *testing.T) {
				r := newM3b11aReadRig(t, output.ModeHuman)
				if err := read.run(t, r.env, yes); err != nil {
					t.Fatalf("%s: %s", name, m3b9dSaid(err))
				}
				got := r.tokens.Resolutions()
				if len(got) != 1 || got[0].Tokens != (m3b11Tokens{id: kube.Reader, kind: sourceStorageRead}) {
					t.Errorf("%s resolved %v; want the reader alone", name, got)
				}
				if len(r.cloud.by(kube.Reader)) == 0 || len(r.cloud.by(kube.Writer)) != 0 {
					t.Errorf("%s made %v; want the reader's session alone", name, r.cloud.seen())
				}
			})
		}
	}
}

// m3b11aWriterOn puts prod's writer on route, its reader kept on the
// uploaded-key route as it is: on the certificate route this machine's
// store enrolled for it (setTestRoutes, the identity seams set), and on any
// other route the route alone.
func m3b11aWriterOn(t *testing.T, dir config.Dir, route config.Route) {
	t.Helper()
	if route == config.RouteCertificate {
		useCertificateSeams(t, kubetest.NewFederation(t))
		m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
			setTestRoutes(t, dir, m, testRoutes{Writer: config.RouteCertificate})
		})
		return
	}
	m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) { m.Identity.SetRoute(config.RoleWriter, route) })
}
