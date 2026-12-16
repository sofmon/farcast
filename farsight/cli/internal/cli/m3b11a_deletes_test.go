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

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.11, builder A, test 6 (E2): storage rm, secret rm and storage
// key rekey read as the writer after consent where no reader may read the
// bucket, and under --yes in one writer session. No failure message here
// quotes a path, an email, a key or a drawn ID, and no test reaches the GCS
// adapter.

// m3b11aDelete is one of the deletes T6 runs: its name, the command's word
// in msgReadAsWriterQuestion, its rig, the answers that consent on the
// writer's path and that decline its first question, and whether the
// delete (or the rewrite) was made.
type m3b11aDelete struct {
	name    string
	word    string
	rig     func(t *testing.T, answers *m3b10cAnswers) *m3b11aDeleteRig
	consent string
	decline string
	// second is the second question's prompt on the writer's path, after
	// msgReadAsWriterQuestion; "" for secret rm, whose typed name is its
	// one question.
	second string
}

// m3b11aDeleteRig is a delete's "prod": its env and streams, its storage a
// journaled cloud (m3b11CloudFor) and every resolution of the storage token
// seam journaled (m3b11TokensFor), each counting the bytes of the answers
// read; run runs the command with --yes and --dry-run as asked, and done
// reports whether the delete or the rewrite was made.
type m3b11aDeleteRig struct {
	env      *Env
	out, err *bytes.Buffer
	dir      config.Dir
	cloud    *m3b11Cloud
	tokens   *m3b11TokenJournal
	answers  *m3b10cAnswers
	run      func(t *testing.T, yes, dryRun bool) error
	done     func(t *testing.T) bool
}

// m3b11aDeletes are storage rm of one key, storage rm -r, secret rm and
// storage key rekey.
func m3b11aDeletes() []m3b11aDelete {
	rmRig := func(recursive bool) func(t *testing.T, answers *m3b10cAnswers) *m3b11aDeleteRig {
		return func(t *testing.T, answers *m3b10cAnswers) *m3b11aDeleteRig {
			t.Helper()
			env, out, errb, dir, f := newDataEnv(t, output.ModeHuman)
			seedData(t, dataSession(t, env), map[string][]byte{"a/1": []byte("1"), "a/2": []byte("2"), "b/1": []byte("3")})
			env.In = answers
			r := &m3b11aDeleteRig{env: env, out: out, err: errb, dir: dir, answers: answers,
				cloud: m3b11CloudFor(t, dir, "prod", f, answers.bytesRead), tokens: m3b11TokensFor(t, answers.bytesRead)}
			operand := "prod:a/1"
			if recursive {
				operand = "prod:a/"
			}
			r.run = func(t *testing.T, yes, _ bool) error {
				return (&storageRmCommand{recursive: recursive, assumeYes: yes}).Run(t.Context(), r.env, []string{operand})
			}
			r.done = func(t *testing.T) bool {
				return !slices.Contains(storedKeys(t, dataSession(t, r.env), ""), "a/1")
			}
			return r
		}
	}
	return []m3b11aDelete{
		{name: "storage rm of one key", word: "storage rm", rig: rmRig(false), consent: "y\n1\n", decline: "n\n",
			second: "Type the number of objects to delete (1): "},
		{name: "storage rm -r", word: "storage rm", rig: rmRig(true), consent: "y\n2\n", decline: "n\n",
			second: "Type the number of objects to delete (2): "},
		{name: "secret rm", word: "secret rm", consent: "TOKEN\n", decline: "NOPE\n",
			rig: func(t *testing.T, answers *m3b10cAnswers) *m3b11aDeleteRig {
				t.Helper()
				env, out, errb, dir, f := newDataEnv(t, output.ModeHuman)
				mintAppScopes(t, env, "apps", "api")
				if err := spaceFor(t, dataSession(t, env), m3b10dSecretKey).Write(t.Context(), m3b10dSecretKey, []byte("hunter2")); err != nil {
					stepFailed(t, "store.Write", err)
				}
				env.In = answers
				r := &m3b11aDeleteRig{env: env, out: out, err: errb, dir: dir, answers: answers,
					cloud: m3b11CloudFor(t, dir, "prod", f, answers.bytesRead), tokens: m3b11TokensFor(t, answers.bytesRead)}
				r.run = func(t *testing.T, yes, _ bool) error {
					return (&secretRmCommand{assumeYes: yes}).Run(t.Context(), r.env, []string{"prod", "apps/api", "TOKEN"})
				}
				r.done = func(t *testing.T) bool {
					_, kept := m3b10cStored(t, r.env, m3b10dSecretKey)
					return !kept
				}
				return r
			}},
		{name: "storage key rekey", word: "storage key rekey", consent: "y\ny\n", decline: "n\n", second: "Proceed [y/N]: ",
			rig: func(t *testing.T, answers *m3b10cAnswers) *m3b11aDeleteRig {
				t.Helper()
				env, out, dir, f, before := rekeyInstance(t)
				master, err := datasphere.NewStore(f, testBucket, before)
				if err != nil {
					stepFailed(t, "datasphere.NewStore", err)
				}
				if err := master.Write(t.Context(), m3b10dLegacy, []byte("written by the operator before alpha existed")); err != nil {
					stepFailed(t, "master.Write", err)
				}
				kh := &fakeStateKeyholder{phase: "unsealed"}
				mustRotate(t, env, "prod", kh)
				out.Reset()
				errb, ok := env.Err.(*bytes.Buffer)
				if !ok {
					t.Fatal("the env's stderr is not a buffer")
				}
				errb.Reset()
				env.In = answers
				r := &m3b11aDeleteRig{env: env, out: out, err: errb, dir: dir, answers: answers,
					cloud: m3b11CloudFor(t, dir, "prod", f, answers.bytesRead), tokens: m3b11TokensFor(t, answers.bytesRead)}
				r.run = func(t *testing.T, yes, dryRun bool) error {
					return (&keyRekeyCommand{assumeYes: yes, dryRun: dryRun, newKeyholder: openerFor(kh)}).Run(t.Context(), r.env, []string{"prod"})
				}
				r.done = func(*testing.T) bool { return strings.Contains(r.out.String(), "rewritten: 3") }
				return r
			}},
	}
}

// m3b11aUngranted is prod's reader recorded and not verified read-only,
// which may not read the bucket; its state as the deletes show it.
func m3b11aUngranted(t *testing.T, dir config.Dir) {
	t.Helper()
	m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} })
}

// m3b11aOneWriterSession fails t unless the run resolved the storage token
// seam once, as the writer with consent, and opened one session, the
// writer's, with no reader's resolution or session.
func m3b11aOneWriterSession(t *testing.T, what string, r *m3b11aDeleteRig, consent devicekey.ConsentKind) {
	t.Helper()
	want := m3b11Tokens{id: kube.Writer, kind: sourceWriter, consent: consent}
	if got := r.tokens.Resolutions(); len(got) != 1 || got[0].Tokens != want || got[0].Scopes != kube.ScopesStorage {
		t.Errorf("%s resolved %v; want the writer alone, once, with consent %d", what, got, consent)
	}
	if got := r.cloud.sessions(); len(got) != 1 || got[0] != want {
		t.Errorf("%s opened the sessions %v; want the writer's alone", what, got)
	}
	if got := r.cloud.by(kube.Reader); len(got) != 0 {
		t.Errorf("%s made calls as the reader: %v", what, got)
	}
}

// m3b11aNothingOpened fails t unless the run resolved nothing and opened no
// session.
func m3b11aNothingOpened(t *testing.T, what string, r *m3b11aDeleteRig) {
	t.Helper()
	if got := r.tokens.Resolutions(); len(got) != 0 {
		t.Errorf("%s resolved %v; want nothing", what, got)
	}
	if got := r.cloud.sessions(); len(got) != 0 {
		t.Errorf("%s opened the sessions %v; want none", what, got)
	}
}

// Test 6 (E2, departure 6): for storage rm of one key, storage rm -r, secret
// rm and storage key rekey, with prod's reader recorded and not verified:
//   - in a terminal, rm and rekey ask msgReadAsWriterQuestion first, and
//     only on its yes open the writer, which lists; their own question, the
//     typed count or "Proceed", follows over that listing, and the delete
//     or the rewrite is made in the same session; secret rm asks its typed
//     name first and then the writer checks and deletes. One session, the
//     writer's, answered; no reader resolved.
//   - the first answer no prints "Aborted." and opens nothing.
//   - with no terminal and no --yes, msgDeleteNeedsAnswer, a usage error,
//     before anything is opened.
//
// Under --yes, with a reader that may read the bucket and with this one,
// one writer session, with --yes's consent, lists and deletes or rewrites,
// and no reader is opened. In a terminal, with a reader the record shows
// may read the bucket and whose read is refused at Google, the run is
// refused with the read's error and msgReaderReadFailed, nothing deleted
// and no writer opened. rekey --dry-run with no usable reader is refused in
// msgDryRunNeedsReader's words, --yes or not, before anything is opened; on
// a machine whose writer cannot open it reads as the reader. A writer on
// the uploaded-key route, none or the public-key route, and a missing
// credentials.yaml, are each refused before anything is opened, in a
// terminal with a reader that may read.
func TestM3b11DeletesReadAsTheWriterAfterConsent(t *testing.T) {
	for _, d := range m3b11aDeletes() {
		t.Run(d.name+"; no usable reader; consented in a terminal", func(t *testing.T) {
			setInteractive(t, true)
			r := d.rig(t, newM3b10cAnswers(d.consent))
			m3b11aUngranted(t, r.dir)
			if err := r.run(t, false, false); err != nil {
				t.Fatalf("%s: %s", d.name, m3b9dSaid(err))
			}
			m3b11aOneWriterSession(t, d.name, r, devicekey.ConsentAnswered)
			if !r.done(t) {
				t.Errorf("%s did not delete or rewrite:\n%s", d.name, printable(r.out.String()))
			}
			for _, c := range r.cloud.seen() {
				if c.Answered == 0 {
					t.Errorf("%s made %s before the first answer was read", d.name, c.Op)
					break
				}
			}
			shown := r.err.String()
			question := fmt.Sprintf(msgReadAsWriterQuestion, "prod", "not granted", d.word) + " [y/N]: "
			switch {
			case d.second == "":
				if strings.Contains(shown, "[y/N]") || !strings.Contains(shown, "Type the secret's name to confirm (TOKEN): ") {
					t.Errorf("%s asked other than its typed name alone:\n%s", d.name, printable(shown))
				}
			case !strings.HasPrefix(shown, question):
				t.Errorf("%s did not ask first to read as the writer:\n%s\nwant first %q", d.name, printable(shown), printable(question))
			case !strings.Contains(shown, d.second) || strings.Index(shown, d.second) < len(question):
				t.Errorf("%s did not ask %q after reading as the writer:\n%s", d.name, d.second, printable(shown))
			}
		})

		t.Run(d.name+"; no usable reader; declined in a terminal", func(t *testing.T) {
			setInteractive(t, true)
			r := d.rig(t, newM3b10cAnswers(d.decline))
			m3b11aUngranted(t, r.dir)
			if err := r.run(t, false, false); err != nil {
				t.Fatalf("%s: %s", d.name, m3b9dSaid(err))
			}
			if !strings.HasSuffix(r.err.String(), "Aborted.\n") {
				t.Errorf("%s did not say it aborted:\n%s", d.name, printable(r.err.String()))
			}
			if r.done(t) {
				t.Errorf("%s deleted or rewrote on a no", d.name)
			}
			m3b11aNothingOpened(t, d.name, r)
		})

		t.Run(d.name+"; no usable reader; neither a terminal nor --yes", func(t *testing.T) {
			setInteractive(t, false)
			r := d.rig(t, newM3b10cAnswers(""))
			m3b11aUngranted(t, r.dir)
			err := r.run(t, false, false)
			want := fmt.Sprintf(msgDeleteNeedsAnswer, "prod", "not granted")
			if _, usage := errors.AsType[*usageError](err); !usage || err.Error() != want {
				t.Errorf("%s = %s; want the usage error %q", d.name, m3b9dSaid(err), want)
			}
			m3b11aNothingOpened(t, d.name, r)
			if r.done(t) {
				t.Errorf("%s deleted or rewrote", d.name)
			}
		})

		for _, usable := range []bool{true, false} {
			name := d.name + "; --yes; a reader that may read"
			if !usable {
				name = d.name + "; --yes; no usable reader"
			}
			t.Run(name, func(t *testing.T) {
				setInteractive(t, false)
				r := d.rig(t, newM3b10cAnswers(""))
				if !usable {
					m3b11aUngranted(t, r.dir)
				}
				if err := r.run(t, true, false); err != nil {
					t.Fatalf("%s: %s", name, m3b9dSaid(err))
				}
				m3b11aOneWriterSession(t, name, r, devicekey.ConsentYes)
				if !r.done(t) {
					t.Errorf("%s did not delete or rewrite:\n%s", name, printable(r.out.String()))
				}
			})
		}

		t.Run(d.name+"; a reader whose read is refused at Google", func(t *testing.T) {
			setInteractive(t, true)
			r := d.rig(t, newM3b10cAnswers(d.consent))
			r.cloud.denyReader = "Validate"
			err := r.run(t, false, false)
			switch {
			case err == nil:
				t.Fatalf("%s went on past the reader's refused read", d.name)
			case !strings.HasSuffix(err.Error(), fmt.Sprintf(msgReaderReadFailed, "prod", "prod")):
				t.Errorf("%s refused in other words: %s", d.name, m3b9dSaid(err))
			case !errors.Is(err, datasphere.ErrPermissionDenied):
				t.Errorf("%s lost the read's error: %s", d.name, m3b9dSaid(err))
			}
			if r.done(t) {
				t.Errorf("%s deleted or rewrote", d.name)
			}
			if got := r.cloud.by(kube.Writer); len(got) != 0 || r.answers.bytesRead() != 0 {
				t.Errorf("%s opened the writer (%v) or read %d answer bytes", d.name, got, r.answers.bytesRead())
			}
			if got := r.tokens.Identities(); !slices.Equal(got, []kube.Identity{kube.Reader}) {
				t.Errorf("%s resolved %v; want the reader alone", d.name, got)
			}
		})

		for _, w := range []struct {
			name string
			edit func(t *testing.T, dir config.Dir)
			want string
		}{
			{"the writer on the uploaded-key route", func(t *testing.T, dir config.Dir) { m3b11aWriterOn(t, dir, config.RouteUploadedKey) },
				fmt.Sprintf(msgGoogleUploadedKey, "prod")},
			{"the writer on none", func(t *testing.T, dir config.Dir) { m3b11aWriterOn(t, dir, config.RouteNone) },
				fmt.Sprintf(msgGoogleNoWriter, "prod", deviceAddWriter("prod"))},
			{"the writer on the public-key route", func(t *testing.T, dir config.Dir) { m3b11aWriterOn(t, dir, config.RoutePublicKey) },
				fmt.Sprintf(msgGooglePublicKey, "prod")},
			{"no credentials.yaml", func(t *testing.T, dir config.Dir) {
				if err := os.Remove(installerKeyPath(dir, "prod")); err != nil {
					stepFailed(t, "os.Remove", err)
				}
			}, fmt.Sprintf(msgInstallerKeyMissing, "prod", "prod")},
		} {
			t.Run(d.name+"; "+w.name, func(t *testing.T) {
				setInteractive(t, true)
				r := d.rig(t, newM3b10cAnswers(d.consent))
				w.edit(t, r.dir)
				err := r.run(t, false, false)
				m3b9aRefused(t, d.name+" with "+w.name, err, w.want)
				m3b11aNothingOpened(t, d.name, r)
				if n := r.answers.bytesRead(); n != 0 {
					t.Errorf("%s read %d answer bytes", d.name, n)
				}
			})
		}
	}

	// rekey --dry-run never opens the writer: with no usable reader it is
	// refused, --yes or not; on a machine whose writer cannot open, a reader
	// that may read reads.
	for _, yes := range []bool{false, true} {
		name := "storage key rekey --dry-run; no usable reader"
		if yes {
			name += "; --yes"
		}
		t.Run(name, func(t *testing.T) {
			setInteractive(t, false)
			d := m3b11aDeletes()[3]
			r := d.rig(t, newM3b10cAnswers(""))
			m3b11aUngranted(t, r.dir)
			err := r.run(t, yes, true)
			want := fmt.Sprintf(msgDryRunNeedsReader, "prod", "not granted") + "; run 'farcast reader grant prod'"
			m3b9aRefused(t, name, err, want)
			m3b11aNothingOpened(t, name, r)
		})
	}
	t.Run("storage key rekey --dry-run; the writer on none", func(t *testing.T) {
		setInteractive(t, false)
		d := m3b11aDeletes()[3]
		r := d.rig(t, newM3b10cAnswers(""))
		m3b11aWriterOn(t, r.dir, config.RouteNone)
		if err := r.run(t, false, true); err != nil {
			t.Fatalf("rekey --dry-run with the writer on none: %s", m3b9dSaid(err))
		}
		if got := r.tokens.Identities(); !slices.Equal(got, []kube.Identity{kube.Reader}) {
			t.Errorf("rekey --dry-run resolved %v; want the reader alone", got)
		}
		if !strings.Contains(r.out.String(), "would rekey") {
			t.Errorf("rekey --dry-run did not report:\n%s", printable(r.out.String()))
		}
	})
}
