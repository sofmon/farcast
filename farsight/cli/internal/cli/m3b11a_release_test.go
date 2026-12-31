package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.11, builder A, test 4 (N11, E2): release's gate on both
// paths. No failure message here quotes a path, an email, a key or a drawn
// ID, and no test reaches the GCS adapter.

// m3b11aBucket is the bucket giveStorage records for "prod".
const m3b11aBucket = "farcast-prod-0badc0de"

// m3b11aReleaseRig is recordInstance's "prod" with a bucket holding one
// object of 10 bytes (giveStorage), its storage a journaled cloud, and one
// journal of the release's steps: each storage resolution, as
// "storage <identity> after <answer bytes>", planck's open as release's
// opener journals it, and the cluster's and the registry's deletes.
type m3b11aReleaseRig struct {
	env      *Env
	out, err *bytes.Buffer
	dir      config.Dir
	answers  *m3b10cAnswers
	journal  *teardownJournal
	tokens   *m3b11TokenJournal
	cloud    *m3b11Cloud
	storage  *fakeStorage
	atRead   string
}

// newM3b11aReleaseRig is the rig with the writer on writer's route (the
// certificate route with this machine's store enrolled and the identity
// seams set, setTestRoutes; otherwise the Google-made-key route), the
// reader on the uploaded-key route with none recorded, and answer as the
// terminal's line.
func newM3b11aReleaseRig(t *testing.T, writer config.Route, answer string) *m3b11aReleaseRig {
	t.Helper()
	_, _, _, dir := newInstallEnv(t, output.ModeHuman)
	recordInstance(t, dir, "prod", "gke")
	if writer == config.RouteCertificate {
		useCertificateSeams(t, kubetest.NewFederation(t))
		m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
			setTestRoutes(t, dir, m, testRoutes{Writer: config.RouteCertificate})
		})
	}
	f := giveStorage(t, dir, "prod", 10)
	r := &m3b11aReleaseRig{dir: dir, answers: newM3b10cAnswers(answer), journal: &teardownJournal{}, storage: f}
	r.cloud = m3b11CloudFor(t, dir, "prod", f, r.answers.bytesRead)
	r.tokens = m3b11TokensFor(t, r.answers.bytesRead, func(res m3b11Resolution) {
		r.journal.record(fmt.Sprintf("storage %s after %d", res.Tokens.id, res.Answered))
	})
	r.env, r.out, r.err = testEnvBoth(dir, output.ModeHuman)
	r.env.In = r.answers
	r.answers.at = func() { r.atRead = r.err.String() }
	return r
}

// release runs release of "prod" with flags.
func (r *m3b11aReleaseRig) release(t *testing.T, flags ...string) error {
	t.Helper()
	c := withFlags(t, &releaseCommand{}, flags...)
	c.openProvider = releaseOpener(journalingProvider{fakeProvider: &fakeProvider{}, journal: r.journal}, r.journal, r.answers.bytesRead)
	return c.Run(t.Context(), r.env, []string{"prod"})
}

// steps is the journal with each step's answer count dropped, its "after"
// kept as before or after the answer.
func (r *m3b11aReleaseRig) steps() []string {
	var out []string
	for _, s := range m3b10bSteps(r.journal) {
		if i := strings.Index(s, " after "); i >= 0 {
			when := "before the answer"
			if s[i+len(" after "):] != "0" {
				when = "after the answer"
			}
			s = s[:strings.Index(s, " ")] + " " + firstWord(s[strings.Index(s, " ")+1:]) + " " + when
		}
		out = append(out, s)
	}
	return out
}

// firstWord is s up to its first space.
func firstWord(s string) string {
	if i := strings.Index(s, " "); i >= 0 {
		return s[:i]
	}
	return s
}

// status is prod's recorded status, "" once its record is removed.
func (r *m3b11aReleaseRig) status(t *testing.T) string {
	t.Helper()
	exists, err := r.dir.InstanceExists("prod")
	if err != nil {
		stepFailed(t, "dir.InstanceExists", err)
	}
	if !exists {
		return ""
	}
	meta, err := r.dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	return meta.Status
}

// m3b11aPlanck is the step of planck's open as the writer with consent, as
// steps shows it, before or after the answer.
func m3b11aPlanck(consent devicekey.ConsentKind, when string) string {
	return fmt.Sprintf("planck %s/%d/%d %s the answer", sourceWriter, consent, kube.ScopesRegistry, when)
}

// m3b11aCountLine is confirm's line for the counted bucket.
const m3b11aCountLine = "  storage:     " + m3b11aBucket + " (1 objects, 10 B, counted now) — whatever it holds when it is deleted is PERMANENTLY UNREADABLE after this\n"

// m3b11aUncountedLine is confirm's line for a bucket not counted before the
// question, for why, with --delete-data or without.
func m3b11aUncountedLine(why string, deleteData bool) string {
	after := msgReleaseUncountedStops
	if deleteData {
		after = msgReleaseUncountedDestroyed
	}
	return fmt.Sprintf(msgReleaseStorageUncounted, m3b11aBucket, why, after) + "\n"
}

// m3b11aWriterRoutes are the two writer routes release opens.
var m3b11aWriterRoutes = []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate}

// Test 4a (N11): with a reader that may read the bucket, on the
// uploaded-key route and on the certificate route, release reads its gate
// as the reader before the retype, which shows the count; then, after the
// retyped name, the writer counts the bucket again, in the session it then
// deletes the bucket through, and planck is opened as the writer, for the
// cluster's and the registry's deletes. credentials.yaml is not read before the
// retype.
func TestM3b11ReleaseReadsAsTheReaderBeforeTheRetype(t *testing.T) {
	for _, reader := range []config.Route{config.RouteUploadedKey, config.RouteCertificate} {
		t.Run(string(reader), func(t *testing.T) {
			setInteractive(t, true)
			r := newM3b11aReleaseRig(t, config.RouteGoogleMadeKey, "prod\n")
			if reader == config.RouteCertificate {
				useCertificateSeams(t, kubetest.NewFederation(t))
				m3b10cRecordEdit(t, r.dir, "prod", func(m *config.InstanceMetadata) {
					setTestRoutes(t, r.dir, m, testRoutes{Writer: config.RouteCertificate, Reader: config.RouteCertificate, Granted: true})
				})
			} else {
				grantReaderOn(t, r.dir, "prod", resourceBucket)
			}
			reads := observeConfigReads(t)
			var readBefore bool
			r.answers.at = func() {
				r.atRead = r.err.String()
				readBefore = slices.Contains(reads(), installerKeyPath(r.dir, "prod"))
			}
			if err := r.release(t, "--delete-data"); err != nil {
				t.Fatalf("release: %s", m3b9dSaid(err))
			}
			want := []string{"storage reader before the answer", "storage writer after the answer", m3b11aPlanck(devicekey.ConsentAnswered, "after"), "cluster", "registry"}
			if got := r.steps(); !slices.Equal(got, want) {
				t.Errorf("release made %q; want %q", got, want)
			}
			if !strings.Contains(r.atRead, m3b11aCountLine) {
				t.Errorf("release did not show the count before the retype:\n%s", printable(r.atRead))
			}
			if readBefore {
				t.Error("release read credentials.yaml before the retype")
			}
		})
	}
}

// m3b11aNoReader is a state of prod's reader in which it may not read the
// bucket, and that state as release's uncounted line shows it.
type m3b11aNoReader struct {
	name  string
	edit  func(t *testing.T, dir config.Dir)
	shown string
}

// m3b11aNoReaders are reader none, not uploaded, not verified and verified
// without the bucket.
func m3b11aNoReaders() []m3b11aNoReader {
	return []m3b11aNoReader{
		{"reader none", func(t *testing.T, dir config.Dir) {
			m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) { m.Identity.SetRoute(config.RoleReader, config.RouteNone) })
		}, "none"},
		{"not uploaded", func(t *testing.T, dir config.Dir) {
			grantReaderOn(t, dir, "prod", resourceBucket)
			m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) { m.Reader.KeyID, m.Reader.GrantedAt = "", time.Time{} })
		}, "not uploaded"},
		{"not verified", func(t *testing.T, dir config.Dir) {
			grantReaderOn(t, dir, "prod", resourceBucket)
			m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} })
		}, "not granted"},
		{"verified without the bucket", func(t *testing.T, dir config.Dir) { grantReaderOn(t, dir, "prod") },
			"granted, but not on gs://" + m3b11aBucket},
	}
}

// Test 4b (N11): with no reader that may read the bucket, for each such
// reader on each writer route, release reads nothing before the retype; its
// question shows the uncounted line in place of the count, in each
// --delete-data form; after the retype the writer counts the bucket before
// planck is opened, in the session it then deletes the bucket through. Holding an object, without --delete-data, release is
// then refused in the gate's words, deleting nothing, opening no planck and
// leaving the status as it was; with --delete-data it deletes. With neither
// a terminal nor --yes it is refused as a usage error, reading nothing; a
// bucket gone at its provider is the note, after the retype.
func TestM3b11ReleaseReadsAsTheWriterAfterTheRetype(t *testing.T) {
	for _, writer := range m3b11aWriterRoutes {
		for _, state := range m3b11aNoReaders() {
			why := fmt.Sprintf(msgReleaseReaderMayNotRead, state.shown)
			for _, deleteData := range []bool{false, true} {
				name := string(writer) + "; " + state.name
				if deleteData {
					name += "; --delete-data"
				}
				t.Run(name, func(t *testing.T) {
					setInteractive(t, true)
					r := newM3b11aReleaseRig(t, writer, "prod\n")
					state.edit(t, r.dir)
					var flags []string
					if deleteData {
						flags = append(flags, "--delete-data")
					}
					err := r.release(t, flags...)
					if !strings.HasSuffix(r.atRead, "Retype the instance name \"prod\" to confirm destruction: ") ||
						!strings.Contains(r.atRead, m3b11aUncountedLine(why, deleteData)) || strings.Contains(r.atRead, "objects,") {
						t.Errorf("release's question was not the uncounted one:\n%s\nwant the line %q", printable(r.atRead), printable(m3b11aUncountedLine(why, deleteData)))
					}
					for _, res := range r.tokens.Resolutions() {
						if res.Answered == 0 || res.Tokens.id != kube.Writer {
							t.Errorf("release resolved %v before the answer, or as another than the writer", res.Tokens)
						}
					}
					if deleteData {
						if err != nil {
							t.Fatalf("release --delete-data: %s", m3b9dSaid(err))
						}
						// The writer's count's session is the one the bucket is
						// deleted through.
						want := []string{"storage writer after the answer", m3b11aPlanck(devicekey.ConsentAnswered, "after"), "cluster", "registry"}
						if got := r.steps(); !slices.Equal(got, want) {
							t.Errorf("release made %q; want %q", got, want)
						}
						if r.status(t) != "" {
							t.Error("release kept the instance's record")
						}
						return
					}
					want := fmt.Sprintf(`"prod" still holds 1 object(s) (10 B) in storage bucket %s.`, m3b11aBucket)
					if _, usage := errors.AsType[*usageError](err); !usage || !strings.HasPrefix(err.Error(), want) {
						t.Errorf("release = %s; want the gate's usage refusal", m3b9dSaid(err))
					}
					if got := r.steps(); !slices.Equal(got, []string{"storage writer after the answer"}) {
						t.Errorf("release made %q; want the writer's count alone", got)
					}
					if r.status(t) != config.InstanceRunning || len(r.storage.objects) != 1 {
						t.Errorf("a refused release left status %q and %d objects; want running and 1", r.status(t), len(r.storage.objects))
					}
				})
			}
		}
	}

	for _, writer := range m3b11aWriterRoutes {
		t.Run(string(writer)+"; neither a terminal nor --yes", func(t *testing.T) {
			setInteractive(t, false)
			r := newM3b11aReleaseRig(t, writer, "")
			err := r.release(t)
			want := `refusing to destroy "prod" without confirmation; pass --yes, or --plan and then --confirm <digest>`
			if _, usage := errors.AsType[*usageError](err); !usage || err.Error() != want {
				t.Errorf("release = %s; want %q", m3b9dSaid(err), want)
			}
			if got := r.steps(); len(got) != 0 || len(r.cloud.sessions()) != 0 {
				t.Errorf("release made %q and opened %v; want nothing", got, r.cloud.sessions())
			}
		})

		t.Run(string(writer)+"; the bucket gone at its provider", func(t *testing.T) {
			setInteractive(t, true)
			r := newM3b11aReleaseRig(t, writer, "prod\n")
			r.storage.absent = true
			if err := r.release(t); err != nil {
				t.Fatalf("release: %s", m3b9dSaid(err))
			}
			note := "Note: the recorded storage bucket " + m3b11aBucket + " no longer exists; nothing to delete.\n"
			if strings.Contains(r.atRead, note) || !strings.Contains(r.err.String(), note) {
				t.Errorf("release did not note the bucket gone after the retype:\n%s", printable(r.err.String()))
			}
			// The writer's count found it gone, and it is looked for once more
			// where its delete would be: one made meanwhile is not left behind.
			want := []string{"storage writer after the answer", m3b11aPlanck(devicekey.ConsentAnswered, "after"), "cluster", "registry", "storage writer after the answer"}
			if got := r.steps(); !slices.Equal(got, want) {
				t.Errorf("release made %q; want %q", got, want)
			}
		})
	}
}

// Test 4c (N11, E2): under --yes nothing is read before the confirm, with a
// reader that may read the bucket and with none; the writer counts the
// bucket before planck is opened, and, holding an object without
// --delete-data, release is refused, deleting nothing, opening no planck
// and leaving the status as it was; with --delete-data it deletes. No
// reader is opened.
func TestM3b11ReleaseYesReadsAsTheWriter(t *testing.T) {
	for _, writer := range m3b11aWriterRoutes {
		for _, usable := range []bool{true, false} {
			for _, deleteData := range []bool{false, true} {
				name := string(writer) + "; a reader that may read"
				if !usable {
					name = string(writer) + "; no reader"
				}
				if deleteData {
					name += "; --delete-data"
				}
				t.Run(name, func(t *testing.T) {
					setInteractive(t, false)
					r := newM3b11aReleaseRig(t, writer, "")
					if usable {
						grantReaderOn(t, r.dir, "prod", resourceBucket)
					}
					flags := []string{"--yes"}
					if deleteData {
						flags = append(flags, "--delete-data")
					}
					err := r.release(t, flags...)
					if slices.Contains(r.tokens.Identities(), kube.Reader) || len(r.cloud.by(kube.Reader)) != 0 {
						t.Errorf("release --yes opened the reader: %v", r.tokens.Identities())
					}
					writer := m3b11Tokens{id: kube.Writer, kind: sourceWriter, consent: devicekey.ConsentYes}
					if got := r.tokens.Resolutions(); len(got) == 0 || got[0].Tokens != writer {
						t.Errorf("release --yes resolved %v; want the writer first, with --yes's consent", got)
					}
					if deleteData {
						if err != nil {
							t.Fatalf("release --yes --delete-data: %s", m3b9dSaid(err))
						}
						want := []string{"storage writer before the answer", m3b11aPlanck(devicekey.ConsentYes, "before"), "cluster", "registry"}
						if got := r.steps(); !slices.Equal(got, want) {
							t.Errorf("release made %q; want %q", got, want)
						}
						return
					}
					if _, usage := errors.AsType[*usageError](err); !usage {
						t.Errorf("release --yes of a bucket holding an object = %s; want the gate's usage refusal", m3b9dSaid(err))
					}
					if got := r.steps(); !slices.Equal(got, []string{"storage writer before the answer"}) {
						t.Errorf("release made %q; want the writer's count alone", got)
					}
					if r.status(t) != config.InstanceRunning || len(r.storage.objects) != 1 {
						t.Errorf("a refused release left status %q and %d objects; want running and 1", r.status(t), len(r.storage.objects))
					}
				})
			}
		}
	}
}

// Test 4d (N11, E2): a reader the record shows may read the bucket, whose
// read is refused at Google (a 403 at Validate), does not block release in
// a terminal: it notes that its reader could not count the bucket, the
// question shows the uncounted line, and the writer counts it after the
// retype; with --delete-data the release goes through.
func TestM3b11ReleaseFallsToTheWriterWhenTheReaderFails(t *testing.T) {
	for _, writer := range m3b11aWriterRoutes {
		t.Run(string(writer), func(t *testing.T) {
			setInteractive(t, true)
			r := newM3b11aReleaseRig(t, writer, "prod\n")
			grantReaderOn(t, r.dir, "prod", resourceBucket)
			r.cloud.denyReader = "Validate"
			if err := r.release(t, "--delete-data"); err != nil {
				t.Fatalf("release: %s", m3b9dSaid(err))
			}
			if !strings.HasPrefix(r.atRead, `Note: instance "prod"'s reader could not count gs://`+m3b11aBucket+" (") ||
				!strings.Contains(r.atRead, "); the writer counts it after your answer.\n") {
				t.Errorf("release did not note the reader's failure first:\n%s", printable(r.atRead))
			}
			if !strings.Contains(r.atRead, m3b11aUncountedLine(msgReleaseReaderCountFailed, true)) {
				t.Errorf("release's question was not the uncounted one:\n%s", printable(r.atRead))
			}
			want := []string{"storage reader before the answer", "storage writer after the answer", m3b11aPlanck(devicekey.ConsentAnswered, "after"),
				"cluster", "registry"}
			if got := r.steps(); !slices.Equal(got, want) {
				t.Errorf("release made %q; want %q", got, want)
			}
		})
	}

	// The record shows the reader granted, and its key is gone: its source
	// fails, and the writer counts after the retype, the record's
	// credentials.yaml unread before it.
	t.Run("a reader whose key is gone", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b11aReleaseRig(t, config.RouteGoogleMadeKey, "prod\n")
		grantReaderOn(t, r.dir, "prod", resourceBucket)
		if err := os.Remove(r.dir.InstancePath("prod") + "/reader.key"); err != nil {
			stepFailed(t, "os.Remove", err)
		}
		if err := r.release(t, "--delete-data"); err != nil {
			t.Fatalf("release: %s", m3b9dSaid(err))
		}
		if got := r.steps(); len(got) == 0 || got[0] != "storage writer after the answer" {
			t.Errorf("release made %q; want the writer's count first, after the answer", got)
		}
	})
}
