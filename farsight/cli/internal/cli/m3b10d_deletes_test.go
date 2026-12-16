package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.10, builder D: storage rm, secret rm and storage key rekey
// each open two sessions (D3, D4). What they read before their question,
// the bucket and -r's listing, whether the secret exists, rekey's listing
// and its keyholder gate, is read first (R, the storage read, the
// instance's reader's since ADR 0024 M3b.11); the deletes and the rewrites
// are the instance's writer's (W), opened only after the answer, with that
// consent. Under --yes, since M3b.11 (E2), one session, the writer's with
// --yes's consent, reads and deletes or rewrites. Every rm that finds an
// object asks, one key's too. rekey refuses a keyring changed between the
// two sessions, and rewrites each object through W's store of the key
// space that named it. On the certificate route all three run as their
// role. No failure message here quotes a path, an email or a key: what
// a command said is shown through printable. No test here reaches the GCS
// adapter: every record a session opens names a journaled fake registered for
// the test.

// m3b10dTokens is the token source the storage token seam answers in these
// tests (m3b10dTokensFor): it names the kind of the role source it was
// resolved from, so the provider a session was opened with says which
// session it serves.
type m3b10dTokens struct{ kind roleSourceKind }

func (m3b10dTokens) Token(context.Context) (string, time.Time, error) {
	return "stand-in", time.Now().Add(time.Hour), nil
}

// m3b10dFixture names a session a test opened for itself (dataSession and
// the like), with a token source that is not m3b10dTokens.
const m3b10dFixture = "fixture"

// m3b10dCall is one call of the bucket: the session that made it (the kind
// of its role source, or m3b10dFixture), the call, and how many answer bytes
// had been read when it was made.
type m3b10dCall struct {
	Session  string
	Op       string
	Answered int
}

// m3b10dCloud journals each call every session makes of one in-memory
// provider, by the session that makes it. When failDelete is n > 0, the
// nth Delete a command's session makes fails and deletes nothing.
type m3b10dCloud struct {
	inner    datasphere.Provider
	answered func() int

	mu         sync.Mutex
	calls      []m3b10dCall
	failDelete int
	deletes    int
}

// errM3b10dDeleteFault is what a Delete failDelete names answers.
var errM3b10dDeleteFault = errors.New("connection reset by peer")

// deleteFails counts a Delete the session named makes, the fixture's
// aside, and reports whether it is the one failDelete names.
func (c *m3b10dCloud) deleteFails(session string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if session == m3b10dFixture {
		return false
	}
	c.deletes++
	return c.failDelete > 0 && c.deletes == c.failDelete
}

func (c *m3b10dCloud) note(session, op string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := 0
	if c.answered != nil {
		a = c.answered()
	}
	c.calls = append(c.calls, m3b10dCall{session, op, a})
}

// seen is every call so far but the fixture's own.
func (c *m3b10dCloud) seen() []m3b10dCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []m3b10dCall
	for _, call := range c.calls {
		if call.Session != m3b10dFixture {
			out = append(out, call)
		}
	}
	return out
}

// ops is every call of op so far but the fixture's.
func (c *m3b10dCloud) ops(op string) []m3b10dCall {
	var out []m3b10dCall
	for _, call := range c.seen() {
		if call.Op == op {
			out = append(out, call)
		}
	}
	return out
}

// by is every call so far the session named made.
func (c *m3b10dCloud) by(session string) []m3b10dCall {
	var out []m3b10dCall
	for _, call := range c.seen() {
		if call.Session == session {
			out = append(out, call)
		}
	}
	return out
}

// m3b10dSession is the provider as one session sees it: each call journaled
// under the session's name, then made of the shared provider.
type m3b10dSession struct {
	datasphere.Provider
	cloud *m3b10dCloud
	name  string
}

func (s *m3b10dSession) Validate(ctx context.Context, ref datasphere.BucketRef) error {
	s.cloud.note(s.name, "Validate")
	return s.Provider.Validate(ctx, ref)
}

func (s *m3b10dSession) EnsureBucket(ctx context.Context, spec datasphere.BucketSpec) (*datasphere.Bucket, error) {
	s.cloud.note(s.name, "EnsureBucket")
	return s.Provider.EnsureBucket(ctx, spec)
}

func (s *m3b10dSession) DeleteBucket(ctx context.Context, ref datasphere.BucketRef) error {
	s.cloud.note(s.name, "DeleteBucket")
	return s.Provider.DeleteBucket(ctx, ref)
}

func (s *m3b10dSession) Put(ctx context.Context, bucket string, obj datasphere.Object) error {
	s.cloud.note(s.name, "Put")
	return s.Provider.Put(ctx, bucket, obj)
}

func (s *m3b10dSession) Get(ctx context.Context, bucket, name string) (*datasphere.Object, error) {
	s.cloud.note(s.name, "Get")
	return s.Provider.Get(ctx, bucket, name)
}

func (s *m3b10dSession) List(ctx context.Context, bucket, prefix string) ([]datasphere.ObjectInfo, error) {
	s.cloud.note(s.name, "List")
	return s.Provider.List(ctx, bucket, prefix)
}

func (s *m3b10dSession) Delete(ctx context.Context, bucket, name string) error {
	s.cloud.note(s.name, "Delete")
	if s.cloud.deleteFails(s.name) {
		return errM3b10dDeleteFault
	}
	return s.Provider.Delete(ctx, bucket, name)
}

func (s *m3b10dSession) PutStream(ctx context.Context, bucket string, obj datasphere.StreamObject) error {
	s.cloud.note(s.name, "PutStream")
	return s.Provider.PutStream(ctx, bucket, obj)
}

func (s *m3b10dSession) GetStream(ctx context.Context, bucket, name string, offset, length int64) (io.ReadCloser, error) {
	s.cloud.note(s.name, "GetStream")
	return s.Provider.GetStream(ctx, bucket, name, offset, length)
}

// m3b10dCloudFor registers, under a name unique to the test, a provider
// whose factory hands each session a view of inner named by the session's
// token source, and records it as name's storage provider in dir. Each call
// is journaled with answered's count.
func m3b10dCloudFor(t *testing.T, dir config.Dir, name string, inner datasphere.Provider, answered func() int) *m3b10dCloud {
	t.Helper()
	c := &m3b10dCloud{inner: inner, answered: answered}
	provider := fmt.Sprintf("m3b10d-cloud-%d", dataCloudSeq.Add(1))
	datasphere.Register(provider, func(cfg datasphere.Config) (datasphere.Provider, error) {
		session := m3b10dFixture
		if tok, ok := cfg.Tokens.(m3b10dTokens); ok {
			session = tok.kind.String()
		}
		return &m3b10dSession{Provider: c.inner, cloud: c, name: session}, nil
	})
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	meta.Storage.Provider = provider
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	return c
}

// m3b10dTokensFor sets storageTokensDefault, for the rest of the test, to
// journal each resolution with answered's count and answer it with
// m3b10dTokens naming the source's kind; nothing is resolved for real. When
// atWriter is not nil it is called as the writer's source is resolved,
// before the answer: after the reads, before the writer's session opens.
func m3b10dTokensFor(t *testing.T, answered func() int, atWriter func()) *storageTokenJournal {
	t.Helper()
	j := &storageTokenJournal{answers: answered}
	prev := storageTokensDefault
	storageTokensDefault = func(src roleSource) (datasphere.TokenSource, error) {
		r := storageResolution{Kind: src.Kind(), Consent: src.Consent().Kind(), Scopes: src.scopes()}
		if j.answers != nil {
			r.Answered = j.answers()
		}
		j.mu.Lock()
		j.seen = append(j.seen, r)
		j.mu.Unlock()
		if r.Kind == sourceWriter && atWriter != nil {
			atWriter()
		}
		return m3b10dTokens{kind: r.Kind}, nil
	}
	t.Cleanup(func() { storageTokensDefault = prev })
	return j
}

// m3b10dResolved fails t unless the journal holds the storage read's
// resolution first, with no consent and Cloud Storage's scopes, before any
// answer was read; then, when writer is a consent's kind, the writer's,
// with that consent and Cloud Storage's scopes, after the answer when
// answered and with none read otherwise; and nothing else. writer 0 is no
// writer at all.
func m3b10dResolved(t *testing.T, what string, got []storageResolution, writer devicekey.ConsentKind, answered bool) {
	t.Helper()
	want := 1
	if writer != 0 {
		want = 2
	}
	read := storageResolution{Kind: sourceStorageRead, Scopes: kube.ScopesStorage}
	switch {
	case len(got) != want:
	case got[0] != read:
	case writer != 0 && (got[1].Kind != sourceWriter || got[1].Consent != writer || got[1].Scopes != kube.ScopesStorage ||
		(got[1].Answered > 0) != answered):
	default:
		return
	}
	if writer == 0 {
		t.Errorf("%s resolved %v; want the storage read alone, with no consent and before any answer", what, got)
		return
	}
	t.Errorf("%s resolved %v; want the storage read, with no consent and before any answer, then the writer with consent %d, %s",
		what, got, writer, map[bool]string{true: "after the answer", false: "with no answer read"}[answered])
}

// m3b10dWriterAlone fails t unless the journal holds the writer's
// resolution alone, with consent and Cloud Storage's scopes: the one
// session of a delete under --yes (ADR 0024 M3b.11, E2), which opens no
// reader.
func m3b10dWriterAlone(t *testing.T, what string, got []storageResolution, consent devicekey.ConsentKind) {
	t.Helper()
	if len(got) != 1 || got[0].Kind != sourceWriter || got[0].Consent != consent || got[0].Scopes != kube.ScopesStorage {
		t.Errorf("%s resolved %v; want the writer alone, with consent %d and Cloud Storage's scopes", what, got, consent)
	}
}

// m3b10dOnTheWriter fails t unless the cloud saw n calls of op, every one
// made by the writer's session and, when answered, after the answer.
func m3b10dOnTheWriter(t *testing.T, what string, cloud *m3b10dCloud, op string, n int, answered bool) {
	t.Helper()
	calls := cloud.ops(op)
	if len(calls) != n {
		t.Errorf("%s made %d calls of %s; want %d", what, len(calls), op, n)
	}
	for _, c := range calls {
		if c.Session != sourceWriter.String() || (answered && c.Answered == 0) {
			t.Errorf("%s made %s on the %s's session with %d answer bytes read; want each on the writer's%s; the calls were %v",
				what, op, c.Session, c.Answered, map[bool]string{true: ", after the answer", false: ""}[answered], cloud.seen())
			return
		}
	}
}

// m3b10dNoWriter fails t unless the cloud saw nothing of the writer's
// session and no call of any of ops.
func m3b10dNoWriter(t *testing.T, what string, cloud *m3b10dCloud, ops ...string) {
	t.Helper()
	if got := cloud.by(sourceWriter.String()); len(got) != 0 {
		t.Errorf("%s opened the writer's session: %v", what, got)
	}
	for _, op := range ops {
		if got := cloud.ops(op); len(got) != 0 {
			t.Errorf("%s made %v", what, got)
		}
	}
}

// m3b10dReadFirst fails t unless every call the storage read's session made
// came before any answer was read, and it made at least one.
func m3b10dReadFirst(t *testing.T, what string, cloud *m3b10dCloud) {
	t.Helper()
	calls := cloud.by(sourceStorageRead.String())
	if len(calls) == 0 {
		t.Errorf("%s read nothing of the bucket before its question", what)
	}
	for _, c := range calls {
		if c.Answered != 0 {
			t.Errorf("%s read %s after the answer: %v", what, c.Op, calls)
			return
		}
	}
}

// m3b10dRig is newDataEnv's "prod", seeded, its storage a journaled cloud
// over the seeded bucket and every resolution of the storage token seam
// journaled; both count the bytes of answers read, which is stdin.
type m3b10dRig struct {
	env      *Env
	out, err *bytes.Buffer
	dir      config.Dir
	cloud    *m3b10dCloud
	tokens   *storageTokenJournal
	answers  *m3b10cAnswers
}

func newM3b10dRig(t *testing.T, objects map[string][]byte, answers *m3b10cAnswers) *m3b10dRig {
	t.Helper()
	env, out, errb, dir, f := newDataEnv(t, output.ModeHuman)
	seedData(t, dataSession(t, env), objects)
	env.In = answers
	return &m3b10dRig{
		env: env, out: out, err: errb, dir: dir, answers: answers,
		cloud:  m3b10dCloudFor(t, dir, "prod", f, answers.bytesRead),
		tokens: m3b10dTokensFor(t, answers.bytesRead, nil),
	}
}

// remaining is every key the bucket still holds, read through a session of
// the test's own.
func (r *m3b10dRig) remaining(t *testing.T) []string {
	t.Helper()
	return storedKeys(t, dataSession(t, r.env), "")
}

// Test 31 (PLAN:681, D3): storage rm, of one key and with -r, reads before
// its question and deletes as the writer only after the answer. A wrong
// count prints "Aborted." having resolved the read alone; the right count
// opens the writer once, after the answer, with the answered consent and
// Cloud Storage's scopes, and every delete is made on the writer's session;
// --yes lists and deletes in one session, the writer's, with --yes's
// consent (ADR 0024 M3b.11, E2); with no terminal and no --yes the refusal
// is a usage error, exit 2, after the read and with no writer. A -r listing with nothing under its prefix says "nothing
// to delete" and neither asks nor opens the writer.
func TestM3b10dTheWriterInRmOpensOnlyAfterTheQuestion(t *testing.T) {
	seeded := map[string][]byte{"a/1": []byte("1"), "a/2": []byte("2"), "b/1": []byte("3")}
	for _, sh := range []struct {
		name      string
		operands  []string
		recursive bool
		count     string
		left      []string
	}{
		{"one key", []string{"prod:a/1"}, false, "1", []string{"a/2", "b/1"}},
		{"-r", []string{"prod:a/"}, true, "2", []string{"b/1"}},
	} {
		for _, row := range []struct {
			name        string
			interactive bool
			yes         bool
			input       string
			writer      devicekey.ConsentKind
			usage       bool
		}{
			{"a wrong count", true, false, "9\n", 0, false},
			{"the right count", true, false, sh.count + "\n", devicekey.ConsentAnswered, false},
			{"--yes", false, true, "", devicekey.ConsentYes, false},
			{"no terminal and no --yes", false, false, "", 0, true},
		} {
			t.Run(sh.name+"; "+row.name, func(t *testing.T) {
				setInteractive(t, row.interactive)
				r := newM3b10dRig(t, seeded, newM3b10cAnswers(row.input))
				err := (&storageRmCommand{recursive: sh.recursive, assumeYes: row.yes}).Run(t.Context(), r.env, sh.operands)
				what := sh.name + "; " + row.name
				switch _, usage := errors.AsType[*usageError](err); {
				case row.usage && !usage:
					t.Fatalf("%s = %s; want a usage error (exit 2)", what, m3b9dSaid(err))
				case !row.usage && err != nil:
					t.Fatalf("%s: %s", what, m3b9dSaid(err))
				}
				if row.yes {
					// One session, the writer's (ADR 0024 M3b.11, E2).
					m3b10dWriterAlone(t, what, r.tokens.Resolutions(), devicekey.ConsentYes)
				} else {
					m3b10dResolved(t, what, r.tokens.Resolutions(), row.writer, row.interactive)
					m3b10dReadFirst(t, what, r.cloud)
				}
				left := []string{"a/1", "a/2", "b/1"}
				if row.writer != 0 {
					m3b10dOnTheWriter(t, what, r.cloud, "Delete", len(left)-len(sh.left), row.interactive)
					left = sh.left
				} else {
					m3b10dNoWriter(t, what, r.cloud, "Delete")
				}
				if row.writer == 0 && row.interactive && !strings.HasSuffix(r.err.String(), "Aborted.\n") {
					t.Errorf("%s did not say it aborted:\n%s", what, printable(r.err.String()))
				}
				if got := r.remaining(t); !slices.Equal(got, left) {
					t.Errorf("%s left %v; want %v", what, got, left)
				}
			})
		}
	}

	t.Run("nothing to delete", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b10dRig(t, seeded, newM3b10cAnswers("0\n"))
		if err := (&storageRmCommand{recursive: true}).Run(t.Context(), r.env, []string{"prod:z/"}); err != nil {
			t.Fatalf("an empty prefix: %s", m3b9dSaid(err))
		}
		if !strings.Contains(r.out.String(), "nothing to delete") || r.answers.bytesRead() != 0 || strings.Contains(r.err.String(), "Type the number") {
			t.Errorf("an empty prefix asked, or read %d answer bytes, or did not say there was nothing to delete:\n%s\n%s",
				r.answers.bytesRead(), printable(r.out.String()), printable(r.err.String()))
		}
		m3b10dResolved(t, "an empty prefix", r.tokens.Resolutions(), 0, false)
		m3b10dNoWriter(t, "an empty prefix", r.cloud, "Delete")
	})
}

// Test 32 (D3; departure 20): a single-key rm asks as -r does, for the
// count, 1; with no terminal and no --yes it is refused, exit 2, in the
// words its help has always given for -r. Every key it lists is quoted as
// the terminal shows it (terminalText): with -r the keys come from a listing
// an application in the instance can write, and the list is now the
// writer's consent, so a key holding control bytes is shown escaped, never
// raw.
func TestM3b10dASingleKeyRmAsksForOne(t *testing.T) {
	seeded := map[string][]byte{"a/1": []byte("1"), "a/2": []byte("2")}

	t.Run("in a terminal", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b10dRig(t, seeded, newM3b10cAnswers("1\n"))
		if err := (&storageRmCommand{}).Run(t.Context(), r.env, []string{"prod:a/1"}); err != nil {
			t.Fatalf("one key, answered 1: %s", m3b9dSaid(err))
		}
		const prompt = "Type the number of objects to delete (1): "
		if !strings.Contains(r.err.String(), "  a/1\n") || !strings.Contains(r.err.String(), prompt) || r.answers.bytesRead() == 0 {
			t.Errorf("one key did not list it and ask for 1:\n%s", printable(r.err.String()))
		}
		if got := r.remaining(t); !slices.Equal(got, []string{"a/2"}) {
			t.Errorf("one key, answered 1, left %v; want [a/2]", got)
		}
	})

	t.Run("with no terminal", func(t *testing.T) {
		setInteractive(t, false)
		r := newM3b10dRig(t, seeded, newM3b10cAnswers(""))
		out, errOut, code := farcastIn(t, r.dir, "storage", "rm", "prod:a/1")
		const want = "refusing to delete 1 object(s) without confirmation; pass --yes"
		if code != 2 || out != "" || !strings.Contains(errOut, want) {
			t.Errorf("one key with no terminal: exit %d, stdout of %d bytes, stderr %q; want exit 2 and %q", code, len(out), printable(errOut), want)
		}
		m3b10dNoWriter(t, "one key with no terminal", r.cloud, "Delete")
		if got := r.remaining(t); !slices.Equal(got, []string{"a/1", "a/2"}) {
			t.Errorf("one key with no terminal left %v; want both", got)
		}
	})

	t.Run("a listed key holding control bytes", func(t *testing.T) {
		setInteractive(t, true)
		const odd = "a/\x1b[2J\rlook"
		if terminalText(odd) == odd {
			t.Fatal("terminalText leaves the key as it is; the test shows nothing")
		}
		r := newM3b10dRig(t, map[string][]byte{odd: []byte("x"), "a/1": []byte("1")}, newM3b10cAnswers("9\n"))
		if err := (&storageRmCommand{recursive: true}).Run(t.Context(), r.env, []string{"prod:a/"}); err != nil {
			t.Fatalf("-r, answered a wrong count: %s", m3b9dSaid(err))
		}
		shown := r.err.String()
		if !strings.Contains(shown, "  "+terminalText(odd)+"\n") || strings.ContainsAny(shown, "\x1b\r") {
			t.Errorf("-r listed a key with control bytes other than quoted:\n%q", shown)
		}
		m3b10dNoWriter(t, "-r, answered a wrong count", r.cloud, "Delete")
	})
}

// newM3b10dSecretRig is newM3b10dRig with the scope of apps/api in the
// keyring and its secret TOKEN stored. atWriter, when not nil, is called as
// the writer's source is resolved.
func newM3b10dSecretRig(t *testing.T, answers *m3b10cAnswers, atWriter func(dir config.Dir)) *m3b10dRig {
	t.Helper()
	env, out, errb, dir, f := newDataEnv(t, output.ModeHuman)
	mintAppScopes(t, env, "apps", "api")
	session := dataSession(t, env)
	if err := spaceFor(t, session, m3b10dSecretKey).Write(t.Context(), m3b10dSecretKey, []byte("hunter2")); err != nil {
		stepFailed(t, "store.Write", err)
	}
	env.In = answers
	var hook func()
	if atWriter != nil {
		hook = func() { atWriter(dir) }
	}
	return &m3b10dRig{
		env: env, out: out, err: errb, dir: dir, answers: answers,
		cloud:  m3b10dCloudFor(t, dir, "prod", f, answers.bytesRead),
		tokens: m3b10dTokensFor(t, answers.bytesRead, hook),
	}
}

// m3b10dSecretKey is where apps/api's secret TOKEN is stored.
const m3b10dSecretKey = "app/apps/api/secrets/TOKEN"

// Test 33 (D3): secret rm reads whether the secret exists before it asks,
// and deletes as the writer only after the name is typed or --yes: the
// name typed opens the writer once, after the answer, answered, and the
// delete is made on its session; another name typed prints "Aborted." with
// the read alone resolved; --yes reads, then opens the writer with --yes's
// consent; with no terminal and no --yes it is a usage error, exit 2, with
// no writer; a secret that is not there is refused at the read, with no
// writer, in a terminal under --yes and, before the consent's mode (fix
// round 7, M3), with no terminal and no --yes.
func TestM3b10dSecretRmOpensTheWriterAfterTheName(t *testing.T) {
	for _, row := range []struct {
		name        string
		interactive bool
		yes         bool
		input       string
		secret      string
		writer      devicekey.ConsentKind
		refusal     string
		usage       bool
	}{
		{"the name typed", true, false, "TOKEN\n", "TOKEN", devicekey.ConsentAnswered, "", false},
		{"another name typed", true, false, "NOPE\n", "TOKEN", 0, "", false},
		{"--yes", false, true, "", "TOKEN", devicekey.ConsentYes, "", false},
		{"no terminal and no --yes", false, false, "", "TOKEN", 0, `refusing to delete apps/api's "TOKEN" without confirmation; pass --yes`, true},
		{"a missing secret", true, true, "", "GONE", 0, `apps/api has no secret named "GONE"`, false},
		{"a missing secret; no terminal and no --yes", false, false, "", "GONE", 0, `apps/api has no secret named "GONE"`, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.interactive)
			r := newM3b10dSecretRig(t, newM3b10cAnswers(row.input), nil)
			err := (&secretRmCommand{assumeYes: row.yes}).Run(t.Context(), r.env, []string{"prod", "apps/api", row.secret})
			_, usage := errors.AsType[*usageError](err)
			switch {
			case row.refusal == "" && err != nil:
				t.Fatalf("%s: %s", row.name, m3b9dSaid(err))
			case row.refusal != "" && (err == nil || err.Error() != row.refusal || usage != row.usage):
				t.Fatalf("%s = %s (usage %t); want %q (usage %t)", row.name, m3b9dSaid(err), usage, row.refusal, row.usage)
			}
			if row.yes {
				// One session, the writer's, which checks and deletes (ADR
				// 0024 M3b.11, E2).
				m3b10dWriterAlone(t, row.name, r.tokens.Resolutions(), devicekey.ConsentYes)
			} else {
				m3b10dResolved(t, row.name, r.tokens.Resolutions(), row.writer, row.interactive && !row.yes)
				m3b10dReadFirst(t, row.name, r.cloud)
			}
			_, kept := m3b10cStored(t, r.env, m3b10dSecretKey)
			if row.yes && row.writer == 0 {
				if got := r.cloud.ops("Delete"); len(got) != 0 || !kept {
					t.Errorf("%s made %v, kept the secret %t; want no delete", row.name, got, kept)
				}
				return
			}
			if row.writer != 0 {
				m3b10dOnTheWriter(t, row.name, r.cloud, "Delete", 1, row.interactive)
				if kept {
					t.Errorf("%s kept the secret", row.name)
				}
				return
			}
			m3b10dNoWriter(t, row.name, r.cloud, "Delete")
			if !kept {
				t.Errorf("%s deleted the secret", row.name)
			}
			if row.name == "another name typed" && !strings.HasSuffix(r.err.String(), "Aborted.\n") {
				t.Errorf("%s did not say it aborted:\n%s", row.name, printable(r.err.String()))
			}
		})
	}
}

// Fix round 9, P3 (R9-C3): secret rm warns before it reads the typed name.
// In a terminal, on newM3b10dSecretRig's apps/api TOKEN, stderr at the
// first read of the answer is exactly the warning line and then the prompt,
// whether TOKEN or another name is then typed. TOKEN deletes the secret;
// another name keeps it and says "Aborted.".
func TestM3b10dSecretRmWarnsBeforeTheTypedName(t *testing.T) {
	const warned = `Deleting apps/api's "TOKEN" is immediate and final, and it will fail to start without it.` + "\n" +
		`Type the secret's name to confirm (TOKEN): `
	for _, row := range []struct {
		name, answer string
		deleted      bool
	}{
		{"TOKEN typed", "TOKEN\n", true},
		{"another name typed", "NOPE\n", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, true)
			answers := newM3b10cAnswers(row.answer)
			r := newM3b10dSecretRig(t, answers, nil)
			atRead, asked := "", false
			answers.at = func() { atRead, asked = r.err.String(), true }
			if err := (&secretRmCommand{}).Run(t.Context(), r.env, []string{"prod", "apps/api", "TOKEN"}); err != nil {
				t.Fatalf("%s: %s", row.name, m3b9dSaid(err))
			}
			if !asked || atRead != warned {
				t.Errorf("%s: when the typed name was first read (%t), stderr held\n%q\nwant\n%q", row.name, asked, printable(atRead), printable(warned))
			}
			_, kept := m3b10cStored(t, r.env, m3b10dSecretKey)
			switch {
			case row.deleted && kept:
				t.Errorf("%s kept the secret", row.name)
			case !row.deleted && (!kept || r.err.String() != warned+"Aborted.\n"):
				t.Errorf("%s kept the secret: %t, and said %q; want it kept, and Aborted. after the prompt", row.name, kept, printable(r.err.String()))
			}
		})
	}
}

// Fix round 9, P3 (R9-C5): rm -r over twelve objects, in a terminal, lists
// ten of them and says how many more go. stderr at the first read of the
// count is exactly the first ten keys, "  … and 2 more", the warning and the
// prompt for 12. Typing 12 deletes all twelve.
func TestM3b10dRmOfMoreThanTenObjectsSaysHowManyMore(t *testing.T) {
	objects := map[string][]byte{}
	want := ""
	for i := 1; i <= 12; i++ {
		key := fmt.Sprintf("a/%02d", i)
		objects[key] = []byte("x")
		if i <= 10 {
			want += "  " + key + "\n"
		}
	}
	want += "  … and 2 more\n" +
		"Deletes are immediate and final — soft delete is disabled on this bucket by design,\n" +
		"and stored data derives from nothing.\n" +
		"Type the number of objects to delete (12): "
	setInteractive(t, true)
	answers := newM3b10cAnswers("12\n")
	r := newM3b10dRig(t, objects, answers)
	atRead, asked := "", false
	answers.at = func() { atRead, asked = r.err.String(), true }
	if err := (&storageRmCommand{recursive: true}).Run(t.Context(), r.env, []string{"prod:a/"}); err != nil {
		t.Fatalf("rm -r of twelve objects: %s", m3b9dSaid(err))
	}
	if !asked || atRead != want {
		t.Errorf("when the count was first read (%t), stderr held\n%q\nwant\n%q", asked, printable(atRead), printable(want))
	}
	if got := r.remaining(t); len(got) != 0 {
		t.Errorf("rm -r of twelve objects, answered 12, left %v; want none", got)
	}
}

// m3b10dRekeyRig is rekeyInstance's "prod" (the scopes of demo/alpha and
// demo/beta, each holding one object), with an object the master wrote
// under alpha's prefix before the scope existed, rotated, its keyholder's
// replicas holding the new keys; then its storage a journaled cloud over the
// bucket and every resolution of the storage token seam journaled, both
// counting what was read of answers, which is stdin. atWriter, when not nil,
// is called as the writer's source is resolved.
type m3b10dRekeyRig struct {
	*m3b10dRig
	f      *fakeObjectStore
	master datasphere.Keyring
	kh     *fakeStateKeyholder
}

// m3b10dLegacy is the object the master wrote under alpha's prefix.
const m3b10dLegacy = "app/demo/alpha/legacy"

func newM3b10dRekeyRig(t *testing.T, answers *m3b10cAnswers, atWriter func(dir config.Dir)) *m3b10dRekeyRig {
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
	var hook func()
	if atWriter != nil {
		hook = func() { atWriter(dir) }
	}
	return &m3b10dRekeyRig{
		m3b10dRig: &m3b10dRig{
			env: env, out: out, err: errb, dir: dir, answers: answers,
			cloud:  m3b10dCloudFor(t, dir, "prod", f, answers.bytesRead),
			tokens: m3b10dTokensFor(t, answers.bytesRead, hook),
		},
		f: f, master: before, kh: kh,
	}
}

// Test 34 (D4): rekey lists and gates on the storage read before its
// question, and rewrites as the writer only after "Proceed" or --yes:
// --dry-run and a no never open the writer and rewrite nothing; a yes opens
// it once, after the answer, answered; --yes lists and rewrites in one
// session, the writer's, with --yes's consent (ADR 0024 M3b.11, E2). Every rewrite is made on the writer's session, through
// its store of the key space that named the object, so the object the
// master wrote under alpha's prefix is rewritten through the master's store
// and still reads; and an unchanged keys.yaml passes the comparison of the
// two sessions' keyrings, which pins Marshal's determinism. With nothing
// under the operand to rewrite (D-4, fix round 1), in a terminal and under
// --yes, it prints "nothing to rekey", neither warns nor asks and reads no
// answer; in a terminal it never resolves the writer, and under --yes the
// writer is the session that listed.
func TestM3b10dRekeyOpensTheWriterAfterProceed(t *testing.T) {
	for _, row := range []struct {
		name        string
		interactive bool
		input       string
		cmd         keyRekeyCommand
		writer      devicekey.ConsentKind
		operand     string
		nothing     bool
	}{
		{"--dry-run", false, "", keyRekeyCommand{dryRun: true}, 0, "prod", false},
		{"answered no", true, "n\n", keyRekeyCommand{}, 0, "prod", false},
		{"answered yes", true, "y\n", keyRekeyCommand{}, devicekey.ConsentAnswered, "prod", false},
		{"--yes", false, "", keyRekeyCommand{assumeYes: true}, devicekey.ConsentYes, "prod", false},
		{"nothing to rewrite; in a terminal", true, "y\n", keyRekeyCommand{}, 0, "prod:app/nothing/", true},
		{"nothing to rewrite; --yes", false, "", keyRekeyCommand{assumeYes: true}, 0, "prod:app/nothing/", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.interactive)
			r := newM3b10dRekeyRig(t, newM3b10cAnswers(row.input), nil)
			before := r.f.snapshot()
			cmd := row.cmd
			cmd.newKeyholder = openerFor(r.kh)
			if err := cmd.Run(t.Context(), r.env, []string{row.operand}); err != nil {
				t.Fatalf("%s: %s", row.name, m3b9dSaid(err))
			}
			switch {
			case row.cmd.assumeYes:
				// One session, the writer's, which lists and rewrites (ADR
				// 0024 M3b.11, E2), with something to rewrite or not.
				m3b10dWriterAlone(t, row.name, r.tokens.Resolutions(), devicekey.ConsentYes)
			default:
				m3b10dResolved(t, row.name, r.tokens.Resolutions(), row.writer, row.interactive)
				m3b10dReadFirst(t, row.name, r.cloud)
			}
			if row.nothing {
				if n := r.answers.bytesRead(); n != 0 {
					t.Errorf("%s read %d bytes of its answer; want no question asked", row.name, n)
				}
				if said := r.err.String(); strings.Contains(said, "Proceed") || strings.Contains(said, "rewrites") || strings.Contains(said, "Rotation is nonce hygiene") {
					t.Errorf("%s warned or asked on stderr:\n%s", row.name, printable(said))
				}
				if got := r.out.String(); got != "nothing to rekey\n" {
					t.Errorf("%s printed %q; want %q", row.name, printable(got), "nothing to rekey\n")
				}
			}
			if row.writer == 0 {
				if row.cmd.assumeYes {
					// The writer listed, in its one session, and wrote nothing.
					for _, op := range []string{"PutStream", "Put"} {
						if got := r.cloud.ops(op); len(got) != 0 {
							t.Errorf("%s made %v", row.name, got)
						}
					}
				} else {
					m3b10dNoWriter(t, row.name, r.cloud, "PutStream", "Put")
				}
				if diff := changedBlobs(before, r.f.snapshot()); len(diff) != 0 {
					t.Errorf("%s rewrote %d objects", row.name, len(diff))
				}
				return
			}
			m3b10dOnTheWriter(t, row.name, r.cloud, "PutStream", 3, row.interactive)
			if !strings.Contains(r.out.String(), "rewritten: 3") {
				t.Errorf("%s did not rewrite both applications' objects and the master's:\n%s", row.name, printable(r.out.String()))
			}
			current, err := datasphere.NewStore(r.f, testBucket, liveKeyring(t, r.dir, "prod"))
			if err != nil {
				stepFailed(t, "datasphere.NewStore", err)
			}
			if got, err := current.Read(t.Context(), m3b10dLegacy); err != nil || !strings.HasPrefix(string(got), "written by the operator") {
				t.Errorf("%s: the master's object under alpha's prefix no longer reads: %s", row.name, m3b9dSaid(err))
			}
			old, err := datasphere.NewStore(r.f, testBucket, r.master)
			if err != nil {
				stepFailed(t, "datasphere.NewStore", err)
			}
			if _, err := old.Read(t.Context(), m3b10dLegacy); !errors.Is(err, datasphere.ErrUnknownKey) {
				t.Errorf("%s: the master's keyring from before the rotation still opens its object: %s", row.name, m3b9dSaid(err))
			}
		})
	}
}

// Test 35 (departure 15; S-2): a keyring changed between rekey's listing and
// the writer's open, while the writer's source is resolved, by a scope
// added, or (D-3, fix round 1) by every scope's key rotated or a key added
// to the instance's own key space, which leave the scopes' names and
// prefixes as they were, is refused before anything is rewritten, in
// msgRekeyKeyringChanged's words, plan_changed after a terminal's yes, whose
// question the listing answered. Its remedy names the operand as given, so
// a run over a prefix is told to rekey that prefix again, never the whole
// bucket. Under --yes there is one session, the writer's, which lists and
// rewrites over one keyring (ADR 0024 M3b.11, E2), so nothing changes
// between two.
func TestM3b10dRekeyRefusesAKeyringChangedSinceTheListing(t *testing.T) {
	const remedy = `instance "prod"'s storage keyring changed between the listing and the writer's open; nothing was rewritten; ` +
		`run 'farcast storage key rekey %s' again`
	addScope := func(t *testing.T, dir config.Dir) { m3b10cAddScope(t, dir, "prod", "demo", "gamma") }
	for _, row := range []struct {
		name        string
		interactive bool
		input       string
		yes         bool
		operand     string
		kind        string
		change      func(t *testing.T, dir config.Dir)
	}{
		{"answered yes", true, "y\n", false, "prod", kindPlanChanged, addScope},
		{"answered yes over a prefix", true, "y\n", false, "prod:app/demo/alpha/", kindPlanChanged, addScope},
		{"every scope's key rotated; answered yes", true, "y\n", false, "prod", kindPlanChanged, m3b10dRotateScopes},
		{"a key added to the instance's own key space; answered yes", true, "y\n", false, "prod", kindPlanChanged, m3b10dAddMasterKEK},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, row.interactive)
			r := newM3b10dRekeyRig(t, newM3b10cAnswers(row.input), func(dir config.Dir) {
				row.change(t, dir)
			})
			listed, err := r.dir.LoadInstanceKeyring("prod")
			if err != nil {
				stepFailed(t, "dir.LoadInstanceKeyring", err)
			}
			before := r.f.snapshot()
			err = (&keyRekeyCommand{assumeYes: row.yes, newKeyholder: openerFor(r.kh)}).Run(t.Context(), r.env, []string{row.operand})
			want := fmt.Sprintf(remedy, row.operand)
			switch {
			case err == nil:
				t.Fatalf("%s rekeyed over a keyring changed since its listing", row.name)
			case err.Error() != want:
				t.Errorf("%s refused in other words\n got %q\nwant %q", row.name, m3b9dSaid(err), want)
			case kindOf(classified(err)) != row.kind:
				t.Errorf("%s refused with kind %s; want %s", row.name, kindOf(classified(err)), row.kind)
			}
			if now, err := r.dir.LoadInstanceKeyring("prod"); err != nil || bytes.Equal(now, listed) {
				t.Fatal("the keyring did not change between the listing and the writer; the test shows nothing")
			}
			m3b10dResolved(t, row.name, r.tokens.Resolutions(), map[bool]devicekey.ConsentKind{true: devicekey.ConsentYes, false: devicekey.ConsentAnswered}[row.yes], row.interactive)
			if got := append(r.cloud.ops("PutStream"), r.cloud.ops("Put")...); len(got) != 0 {
				t.Errorf("%s wrote %v", row.name, got)
			}
			if diff := changedBlobs(before, r.f.snapshot()); len(diff) != 0 {
				t.Errorf("%s rewrote %d objects", row.name, len(diff))
			}
		})
	}
}

// Test 36 (departure 6; ADR 0024 M3b.11, E2): on the certificate route
// storage rm, secret rm and storage key rekey under --yes list and delete or
// rewrite as the federated writer, in one session, and rekey's --dry-run
// reads as the federated reader alone, through the router: the bucket is
// opened once, with that role's federated token source for Cloud Storage's
// scopes, resolved for real; nothing is sent to the federation while it is
// built; and credentials.yaml is never read.
func TestM3b10dDeletesOnTheCertificateRouteRunAsTheirRole(t *testing.T) {
	for _, row := range []struct {
		name string
		args []string
		as   kube.Identity
	}{
		{"storage rm -y", []string{"storage", "rm", "atlas:key", "-y"}, kube.Writer},
		{"storage rm -r -y", []string{"storage", "rm", "-r", "atlas:app/", "-y"}, kube.Writer},
		{"secret rm -y", []string{"secret", "rm", "atlas", "apps/api", "TOKEN", "-y"}, kube.Writer},
		{"storage key rekey -y", []string{"storage", "key", "rekey", "atlas", "-y"}, kube.Writer},
		{"storage key rekey --dry-run", []string{"storage", "key", "rekey", "atlas", "--dry-run"}, kube.Reader},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir, cloud, _, fake := m3b10cCertificateRecord(t, nil)
			reads := observeConfigReads(t)
			farcastIn(t, dir, append([]string{"-o", "json"}, row.args...)...)
			configs := cloud.opened()
			if len(configs) != 1 {
				t.Fatalf("%s opened the bucket %d times; want once", row.name, len(configs))
			}
			rt, ok := configs[0].Tokens.(*kube.RoleTokens)
			if !ok || rt == nil || !rt.Federated() || rt.Role() != row.as || rt.Scopes() != kube.ScopesStorage ||
				len(configs[0].Credentials) != 0 || configs[0].Ambient {
				t.Errorf("%s opened the bucket with %T; want the federated %s's token source for Cloud Storage's scopes alone", row.name, configs[0].Tokens, row.as)
			}
			if got := fake.Requests(); len(got) != 0 {
				t.Errorf("%s sent %d requests to the federation", row.name, len(got))
			}
			if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Errorf("%s read credentials.yaml on the certificate route", row.name)
			}
		})
	}
}

// m3b10dRotateScopes rotates every scope's key-encryption key in prod's
// keyring in dir, as 'farcast storage key rotate' would.
func m3b10dRotateScopes(t *testing.T, dir config.Dir) {
	t.Helper()
	data, err := dir.LoadInstanceKeyring("prod")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceKeyring", err)
	}
	keyring, err := datasphere.ParseKeyring(data)
	if err != nil {
		stepFailed(t, "datasphere.ParseKeyring", err)
	}
	rotated, _, err := keyring.RotateScopeKEKs()
	if err != nil {
		stepFailed(t, "keyring.RotateScopeKEKs", err)
	}
	encoded, err := rotated.Marshal()
	if err != nil {
		stepFailed(t, "keyring.Marshal", err)
	}
	if err := dir.SaveInstanceKeyring("prod", data, encoded); err != nil {
		stepFailed(t, "dir.SaveInstanceKeyring", err)
	}
}

// m3b10dAddMasterKEK adds a fresh key-encryption key to the instance's own
// key space in prod's keyring in dir, as the master's half of 'farcast
// storage key rotate' does; every scope is as it was.
func m3b10dAddMasterKEK(t *testing.T, dir config.Dir) {
	t.Helper()
	data, err := dir.LoadInstanceKeyring("prod")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceKeyring", err)
	}
	keyring, err := datasphere.ParseKeyring(data)
	if err != nil {
		stepFailed(t, "datasphere.ParseKeyring", err)
	}
	entry, err := datasphere.NewKey()
	if err != nil {
		stepFailed(t, "datasphere.NewKey", err)
	}
	encoded, err := keyring.AddKEK(entry).Marshal()
	if err != nil {
		stepFailed(t, "keyring.Marshal", err)
	}
	if err := dir.SaveInstanceKeyring("prod", data, encoded); err != nil {
		stepFailed(t, "dir.SaveInstanceKeyring", err)
	}
}

// m3b10dSpaceStore is the store of one of prod's key spaces in dir's
// keyring as it is now, over f: scope's, or the instance's own for "".
func m3b10dSpaceStore(t *testing.T, dir config.Dir, f *fakeObjectStore, scope string) *datasphere.Store {
	t.Helper()
	keyring := liveKeyring(t, dir, "prod")
	if scope != "" {
		s, ok := keyring.ScopeNamed(scope)
		if !ok {
			t.Fatalf("prod's keyring holds no scope %s", scope)
		}
		keyring = s.Keyring()
	}
	store, err := datasphere.NewStore(f, testBucket, keyring)
	if err != nil {
		stepFailed(t, "datasphere.NewStore", err)
	}
	return store
}

// m3b10dHeld is what one key space of prod holds at key, read through a
// store of the test's own, or "" with ok false when the read is
// not-found.
func m3b10dHeld(t *testing.T, r *m3b10dRekeyRig, scope, key string) (string, bool) {
	t.Helper()
	got, err := m3b10dSpaceStore(t, r.dir, r.f, scope).Read(t.Context(), key)
	switch {
	case errors.Is(err, datasphere.ErrObjectNotFound):
		return "", false
	case err != nil:
		stepFailed(t, "store.Read", err)
	}
	return string(got), true
}

// m3b10dCopies writes, beside newM3b10dRekeyRig's objects, "master copy" at
// m3b10dLegacy through the instance's own key space and, when scoped,
// "scope copy" at the same key through alpha's scope.
func m3b10dCopies(t *testing.T, r *m3b10dRekeyRig, scoped bool) {
	t.Helper()
	if err := m3b10dSpaceStore(t, r.dir, r.f, "").Write(t.Context(), m3b10dLegacy, []byte("master copy")); err != nil {
		stepFailed(t, "master.Write", err)
	}
	if !scoped {
		return
	}
	if err := m3b10dSpaceStore(t, r.dir, r.f, "app-demo-alpha").Write(t.Context(), m3b10dLegacy, []byte("scope copy")); err != nil {
		stepFailed(t, "scope.Write", err)
	}
}

// m3b10dSpaced is one object of newM3b10dRekeyRig: its key space, its key.
type m3b10dSpaced struct{ scope, key string }

// D-2 (fix round 1, departure 22): rm deletes each object it listed, in the
// key space that listed it. With the instance's own copy and alpha's copy
// of one key under alpha's prefix, rm -r over app/demo/, answered 4, lists
// four lines in key order, each with its key space, and asks for 4; after
// it every listed object reads not-found in its own space, and the four
// deletes were the writer's, after the answer. A single-key rm of that key
// lists both copies with their spaces, asks for 2, and leaves neither, the
// applications' own objects kept. With the instance's own copy alone, the
// single key, -r over alpha's prefix, -r over app/demo/ and -r over the
// whole bucket, where every key space lists every object and fails to name
// the others', under --yes each delete 1, 2, 3 and 3 objects, and the copy
// reads not-found afterwards. A -r listing of one key space, beta's, shows
// its line with no space after it.
func TestM3b10dRmDeletesWhatItListedInItsOwnKeySpace(t *testing.T) {
	const (
		own   = "  (the instance's own key space)"
		alpha = "  (scope app-demo-alpha)"
		beta  = "  (scope app-demo-beta)"
	)
	every := []m3b10dSpaced{
		{"app-demo-alpha", "app/demo/alpha/data"}, {"", m3b10dLegacy}, {"app-demo-alpha", m3b10dLegacy}, {"app-demo-beta", "app/demo/beta/data"},
	}

	t.Run("-r over a prefix holding both copies", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b10dRekeyRig(t, newM3b10cAnswers("4\n"), nil)
		m3b10dCopies(t, r, true)
		if err := (&storageRmCommand{recursive: true}).Run(t.Context(), r.env, []string{"prod:app/demo/"}); err != nil {
			t.Fatalf("rm -r, answered 4: %s", m3b9dSaid(err))
		}
		listed := "  app/demo/alpha/data" + alpha + "\n" +
			"  " + m3b10dLegacy + own + "\n" +
			"  " + m3b10dLegacy + alpha + "\n" +
			"  app/demo/beta/data" + beta + "\n" +
			"Deletes are immediate and final"
		if shown := r.err.String(); !strings.Contains(shown, listed) || !strings.Contains(shown, "Type the number of objects to delete (4): ") {
			t.Errorf("rm -r did not list the four objects, each with its key space, and ask for 4:\n%s", printable(shown))
		}
		if !strings.Contains(r.out.String(), "✓ deleted 4 object(s)") {
			t.Errorf("rm -r said:\n%s", printable(r.out.String()))
		}
		m3b10dOnTheWriter(t, "rm -r", r.cloud, "Delete", 4, true)
		for _, o := range every {
			if _, held := m3b10dHeld(t, r, o.scope, o.key); held {
				t.Errorf("rm -r left the object %s %s", o.key, keySpaceLabel(o.scope))
			}
		}
	})

	t.Run("one key held in both key spaces", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b10dRekeyRig(t, newM3b10cAnswers("2\n"), nil)
		m3b10dCopies(t, r, true)
		if err := (&storageRmCommand{}).Run(t.Context(), r.env, []string{"prod:" + m3b10dLegacy}); err != nil {
			t.Fatalf("rm of one key, answered 2: %s", m3b9dSaid(err))
		}
		listed := "  " + m3b10dLegacy + own + "\n" + "  " + m3b10dLegacy + alpha + "\n"
		if shown := r.err.String(); !strings.Contains(shown, listed) || !strings.Contains(shown, "Type the number of objects to delete (2): ") {
			t.Errorf("rm of one key did not list both copies, each with its key space, and ask for 2:\n%s", printable(shown))
		}
		m3b10dOnTheWriter(t, "rm of one key", r.cloud, "Delete", 2, true)
		for _, o := range every {
			_, held := m3b10dHeld(t, r, o.scope, o.key)
			if want := o.key != m3b10dLegacy; held != want {
				t.Errorf("rm of one key: the object %s %s is held %t; want %t", o.key, keySpaceLabel(o.scope), held, want)
			}
		}
	})

	for _, row := range []struct {
		name      string
		recursive bool
		operand   string
		deleted   int
	}{
		{"the instance's own copy alone; one key", false, "prod:" + m3b10dLegacy, 1},
		{"the instance's own copy alone; -r over alpha's prefix", true, "prod:app/demo/alpha/", 2},
		{"the instance's own copy alone; -r over app/demo/", true, "prod:app/demo/", 3},
		{"the instance's own copy alone; -r over the whole bucket", true, "prod:", 3},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, false)
			r := newM3b10dRekeyRig(t, newM3b10cAnswers(""), nil)
			m3b10dCopies(t, r, false)
			if err := (&storageRmCommand{recursive: row.recursive, assumeYes: true}).Run(t.Context(), r.env, []string{row.operand}); err != nil {
				t.Fatalf("%s: %s", row.name, m3b9dSaid(err))
			}
			if want := fmt.Sprintf("✓ deleted %d object(s)", row.deleted); !strings.Contains(r.out.String(), want) {
				t.Errorf("%s said:\n%s\nwant %q", row.name, printable(r.out.String()), want)
			}
			if _, held := m3b10dHeld(t, r, "", m3b10dLegacy); held {
				t.Errorf("%s left the instance's own copy under alpha's prefix", row.name)
			}
		})
	}

	t.Run("-r over one key space", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b10dRekeyRig(t, newM3b10cAnswers("9\n"), nil)
		m3b10dCopies(t, r, true)
		if err := (&storageRmCommand{recursive: true}).Run(t.Context(), r.env, []string{"prod:app/demo/beta/"}); err != nil {
			t.Fatalf("rm -r over beta's prefix, answered a wrong count: %s", m3b9dSaid(err))
		}
		if shown := r.err.String(); !strings.Contains(shown, "  app/demo/beta/data\n") || strings.Contains(shown, "(scope") {
			t.Errorf("rm -r over one key space did not list its object as before:\n%s", printable(shown))
		}
		m3b10dNoWriter(t, "rm -r over beta's prefix, answered a wrong count", r.cloud, "Delete")
	})
}

// D-1 and G-1 (fix round 1, departures 22 and 23): a keyring changed
// between the read and the writer's open, a scope minted or the scopes'
// keys rotated while the writer's source is resolved, refuses storage rm of
// one key, storage rm -r and secret rm before any delete, in their words,
// plan_changed after a typed answer. The writer was resolved with that
// consent, no Delete was made, and every object's bytes are as before the
// run. Under --yes there is one session, the writer's, so nothing changes
// between two (ADR 0024 M3b.11, E2).
func TestM3b10dRmAndSecretRmRefuseAKeyringChangedSinceTheRead(t *testing.T) {
	const (
		rmWords = `instance "prod"'s storage keyring changed between the listing and the writer's open; ` +
			`nothing was deleted; run the same 'farcast storage rm' again`
		secretWords = `instance "prod"'s storage keyring changed between the secret's check and the writer's open; ` +
			`nothing was deleted; run the same 'farcast secret rm' again`
	)
	for _, hook := range []struct {
		name string
		at   func(t *testing.T, dir config.Dir)
	}{
		{"a scope minted", func(t *testing.T, dir config.Dir) { m3b10cAddScope(t, dir, "prod", "demo", "gamma") }},
		{"the scopes' keys rotated", m3b10dRotateScopes},
	} {
		for _, mode := range []struct {
			name    string
			yes     bool
			kind    string
			consent devicekey.ConsentKind
		}{
			{"answered", false, kindPlanChanged, devicekey.ConsentAnswered},
		} {
			for _, sh := range []struct {
				name      string
				recursive bool
				operand   string
				count     string
			}{
				{"storage rm of one key", false, "prod:" + m3b10dLegacy, "1\n"},
				{"storage rm -r", true, "prod:app/demo/", "3\n"},
			} {
				what := sh.name + "; " + hook.name + "; " + mode.name
				t.Run(what, func(t *testing.T) {
					setInteractive(t, !mode.yes)
					input := sh.count
					if mode.yes {
						input = ""
					}
					r := newM3b10dRekeyRig(t, newM3b10cAnswers(input), func(dir config.Dir) { hook.at(t, dir) })
					keys := keyringBytes(t, r.dir, "prod")
					before := r.f.snapshot()
					err := (&storageRmCommand{recursive: sh.recursive, assumeYes: mode.yes}).Run(t.Context(), r.env, []string{sh.operand})
					m3b10dRefusedUnchanged(t, what, err, rmWords, mode.kind)
					if bytes.Equal(keys, keyringBytes(t, r.dir, "prod")) {
						t.Fatal("the keyring did not change between the read and the writer; the test shows nothing")
					}
					m3b10dResolved(t, what, r.tokens.Resolutions(), mode.consent, !mode.yes)
					if got := r.cloud.ops("Delete"); len(got) != 0 {
						t.Errorf("%s made %v", what, got)
					}
					if diff := changedBlobs(before, r.f.snapshot()); len(diff) != 0 {
						t.Errorf("%s changed %d objects", what, len(diff))
					}
				})
			}
			what := "secret rm; " + hook.name + "; " + mode.name
			t.Run(what, func(t *testing.T) {
				setInteractive(t, !mode.yes)
				input := "TOKEN\n"
				if mode.yes {
					input = ""
				}
				r := newM3b10dSecretRig(t, newM3b10cAnswers(input), func(dir config.Dir) { hook.at(t, dir) })
				keys := keyringBytes(t, r.dir, "prod")
				err := (&secretRmCommand{assumeYes: mode.yes}).Run(t.Context(), r.env, []string{"prod", "apps/api", "TOKEN"})
				m3b10dRefusedUnchanged(t, what, err, secretWords, mode.kind)
				if bytes.Equal(keys, keyringBytes(t, r.dir, "prod")) {
					t.Fatal("the keyring did not change between the read and the writer; the test shows nothing")
				}
				m3b10dResolved(t, what, r.tokens.Resolutions(), mode.consent, !mode.yes)
				if got := r.cloud.ops("Delete"); len(got) != 0 {
					t.Errorf("%s made %v", what, got)
				}
				if got, kept := m3b10cStored(t, r.env, m3b10dSecretKey); !kept || got != "hunter2" {
					t.Errorf("%s did not keep the secret as it was", what)
				}
			})
		}
	}
}

// m3b10dRefusedUnchanged fails t unless err is words, of kind.
func m3b10dRefusedUnchanged(t *testing.T, what string, err error, words, kind string) {
	t.Helper()
	switch {
	case err == nil:
		t.Errorf("%s deleted over a keyring changed since its read", what)
	case err.Error() != words:
		t.Errorf("%s refused in other words\n got %q\nwant %q", what, m3b9dSaid(err), words)
	case kindOf(classified(err)) != kind:
		t.Errorf("%s refused with kind %s; want %s", what, kindOf(classified(err)), kind)
	}
}

// D-6 (fix round 1, departure 22): rm asks once for each object it finds,
// and names a key that holds none. A key given twice is listed once, asks
// for 1, and is deleted once; -r over a prefix and a key under it asks for
// 2 and deletes both; a key holding nothing is named on stderr before the
// list and on stdout before the count, as "no object at <instance>:<key>,
// skipped", and is not counted, under --yes too. With every key holding
// nothing rm says so, then "nothing to delete", reads no answer, resolves
// the storage read alone and deletes nothing; a key holding control bytes
// is named as the terminal shows it; and --output json, with no --yes,
// exits 0 and gives the keys under "missing".
func TestM3b10dRmAsksForEachObjectOnceAndSkipsAKeyHoldingNone(t *testing.T) {
	seeded := map[string][]byte{"a/1": []byte("1"), "a/2": []byte("2")}
	for _, row := range []struct {
		name      string
		operands  []string
		recursive bool
		yes       bool
		input     string
		ask       int
		missing   string
		deleted   int
		left      []string
	}{
		{"a key given twice", []string{"prod:a/1", "prod:a/1"}, false, false, "1\n", 1, "", 1, []string{"a/2"}},
		{"-r over a prefix and a key under it", []string{"prod:a/", "prod:a/1"}, true, false, "2\n", 2, "", 2, nil},
		{"a key holding nothing", []string{"prod:a/1", "prod:a/typo"}, false, false, "1\n", 1, "a/typo", 1, []string{"a/2"}},
		{"a key holding nothing; --yes", []string{"prod:a/typo", "prod:a/2"}, false, true, "", 0, "a/typo", 1, []string{"a/1"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			setInteractive(t, !row.yes)
			r := newM3b10dRig(t, seeded, newM3b10cAnswers(row.input))
			if err := (&storageRmCommand{recursive: row.recursive, assumeYes: row.yes}).Run(t.Context(), r.env, row.operands); err != nil {
				t.Fatalf("%s: %s", row.name, m3b9dSaid(err))
			}
			shown := r.err.String()
			if row.ask > 0 {
				if want := fmt.Sprintf("Type the number of objects to delete (%d): ", row.ask); !strings.Contains(shown, want) {
					t.Errorf("%s did not ask for %d:\n%s", row.name, row.ask, printable(shown))
				}
				if n := strings.Count(shown, "  a/1\n"); n != 1 {
					t.Errorf("%s listed a/1 %d times:\n%s", row.name, n, printable(shown))
				}
			}
			result := fmt.Sprintf("✓ deleted %d object(s) — immediate and final\n", row.deleted)
			if row.missing != "" {
				skipped := "no object at prod:" + row.missing + ", skipped\n"
				if row.ask > 0 && !strings.Contains(shown, skipped+"  a/1\n") {
					t.Errorf("%s did not name the key holding nothing before the list:\n%s", row.name, printable(shown))
				}
				result = skipped + result
			}
			if got := r.out.String(); got != result {
				t.Errorf("%s said\n%s\nwant\n%s", row.name, printable(got), printable(result))
			}
			m3b10dOnTheWriter(t, row.name, r.cloud, "Delete", row.deleted, !row.yes)
			if got := r.remaining(t); !slices.Equal(got, row.left) {
				t.Errorf("%s left %v; want %v", row.name, got, row.left)
			}
		})
	}

	const odd = "b/\x1b[2Jgone"
	t.Run("every key holding nothing", func(t *testing.T) {
		setInteractive(t, true)
		r := newM3b10dRig(t, seeded, newM3b10cAnswers("1\n"))
		if err := (&storageRmCommand{}).Run(t.Context(), r.env, []string{"prod:a/typo", "prod:" + odd}); err != nil {
			t.Fatalf("every key holding nothing: %s", m3b9dSaid(err))
		}
		want := "no object at prod:a/typo, skipped\nno object at " + terminalText("prod:"+odd) + ", skipped\nnothing to delete\n"
		if got := r.out.String(); got != want {
			t.Errorf("every key holding nothing said\n%q\nwant\n%q", printable(got), printable(want))
		}
		if r.answers.bytesRead() != 0 || strings.Contains(r.err.String(), "Type the number") {
			t.Errorf("every key holding nothing asked, or read %d answer bytes:\n%s", r.answers.bytesRead(), printable(r.err.String()))
		}
		m3b10dResolved(t, "every key holding nothing", r.tokens.Resolutions(), 0, false)
		m3b10dNoWriter(t, "every key holding nothing", r.cloud, "Delete")
		if got := r.remaining(t); !slices.Equal(got, []string{"a/1", "a/2"}) {
			t.Errorf("every key holding nothing left %v", got)
		}
	})

	t.Run("every key holding nothing; --output json", func(t *testing.T) {
		r := newM3b10dRig(t, seeded, newM3b10cAnswers(""))
		out, errOut, code := farcastIn(t, r.dir, "-o", "json", "storage", "rm", "prod:a/typo", "prod:b/gone")
		var got struct {
			Deleted int      `json:"deleted"`
			Status  string   `json:"status"`
			Missing []string `json:"missing"`
		}
		if code != 0 || errOut != "" || json.Unmarshal([]byte(out), &got) != nil {
			t.Fatalf("every key holding nothing; --output json: exit %d, stdout %s, stderr %s", code, printable(out), printable(errOut))
		}
		if got.Deleted != 0 || got.Status != "nothing to delete" || !slices.Equal(got.Missing, []string{"a/typo", "b/gone"}) {
			t.Errorf("every key holding nothing; --output json, gave %s", printable(out))
		}
		m3b10dResolved(t, "every key holding nothing; --output json", r.tokens.Resolutions(), 0, false)
		m3b10dNoWriter(t, "every key holding nothing; --output json", r.cloud, "Delete")
	})
}

// D-5 (fix round 1, departure 22): an rm -r --yes whose second Delete
// fails stops there and says where and how many it had deleted, in those
// words; the first object is gone and the other two are kept, and nothing
// is printed on stdout.
func TestM3b10dRmThatFailsPartwaySaysHowManyItDeleted(t *testing.T) {
	setInteractive(t, false)
	r := newM3b10dRig(t, map[string][]byte{"a/1": []byte("1"), "a/2": []byte("2"), "a/3": []byte("3")}, newM3b10cAnswers(""))
	r.cloud.failDelete = 2
	err := (&storageRmCommand{recursive: true, assumeYes: true}).Run(t.Context(), r.env, []string{"prod:a/"})
	const want = `rm stopped at "a/2" after 1 deleted: connection reset by peer; the deletes before it are final`
	if err == nil || err.Error() != want || !errors.Is(err, errM3b10dDeleteFault) {
		t.Errorf("rm -r, its second delete failing, = %s\nwant %q", m3b9dSaid(err), want)
	}
	if got := r.remaining(t); !slices.Equal(got, []string{"a/2", "a/3"}) {
		t.Errorf("rm -r, its second delete failing, left %v; want [a/2 a/3]", got)
	}
	if r.out.Len() != 0 {
		t.Errorf("rm -r, its second delete failing, printed %s", printable(r.out.String()))
	}
}

// Fix round 7, M3 (the order sweep): secret rm and storage key rekey check
// their operands in their order. Through the router in JSON mode
// (m3b10aRefusedThroughTheRouter), from an empty working directory, on
// m3b10aMisnamed's records: secret rm of prod and badref, and of prod,
// ns/app, NAME and extra, are refused in the count's words; of prod, badref
// and NAME under -y, prod's record naming staging, in the malformed
// application's; and storage key rekey of nope: and prod in its count's
// words. Each is a usage error, exit 2, prints exactly that, reads no
// credentials.yaml, resolves nothing, opens staging's bucket's provider 0
// times and leaves the tree as it was.
func TestM3b10dSecretRmAndRekeyCheckTheirOperandsInTheirOrder(t *testing.T) {
	const count = "secret rm takes an instance, a <namespace>/<application> and a name"
	m3b10aRefusedThroughTheRouter(t, []m3b10aRouted{
		m3b10aUsageRow("secret rm of two operands", []string{"secret", "rm", "prod", "badref"}, "secret", count),
		m3b10aUsageRow("secret rm of four operands", []string{"secret", "rm", "prod", "ns/app", "NAME", "extra"}, "secret", count),
		m3b10aUsageRow("secret rm of a malformed application; prod's record names staging", []string{"secret", "rm", "prod", "badref", "NAME", "-y"}, "secret",
			`name the application as <namespace>/<application> (for example "my-platform/api"), not "badref"`),
		m3b10aUsageRow("storage key rekey of two operands", []string{"storage", "key", "rekey", "nope:", "prod"}, "storage",
			"storage key rekey takes one <instance>[:<prefix>] argument"),
	})
}

// Fix round 7, M3 (the order sweep): storage key rekey prints
// rotationScopeWarning before its consent's mode refuses: with no terminal
// and no --yes, over prod's three objects (newM3b10dRekeyRig), it is
// refused as a usage error, exit 2, in its words, and the warning is all it
// prints on stderr; nothing is read of its answer, nothing is printed on
// stdout, the read alone is resolved, the writer's session makes no call
// and nothing is rewritten.
func TestM3b10dRekeyWarnsBeforeItsConsentsMode(t *testing.T) {
	setInteractive(t, false)
	r := newM3b10dRekeyRig(t, newM3b10cAnswers(""), nil)
	before := r.f.snapshot()
	err := (&keyRekeyCommand{newKeyholder: openerFor(r.kh)}).Run(t.Context(), r.env, []string{"prod"})
	const want = "refusing to rekey 3 object(s) without confirmation; pass --yes"
	if _, usage := errors.AsType[*usageError](err); err == nil || !usage || err.Error() != want || exitCodeOf(err) != 2 {
		t.Fatalf("rekey with no terminal and no --yes = %s (usage %t); want %q, a usage error, exit 2", m3b9dSaid(err), usage, want)
	}
	if got := r.err.String(); got != rotationScopeWarning+"\n" {
		t.Errorf("rekey printed on stderr:\n%s\nwant the rotation warning alone:\n%s", printable(got), printable(rotationScopeWarning))
	}
	if got := r.out.String(); got != "" {
		t.Errorf("rekey printed on stdout: %q", printable(got))
	}
	if n := r.answers.bytesRead(); n != 0 {
		t.Errorf("rekey read %d bytes of its answer; want none", n)
	}
	m3b10dResolved(t, "rekey with no terminal and no --yes", r.tokens.Resolutions(), 0, false)
	m3b10dNoWriter(t, "rekey with no terminal and no --yes", r.cloud, "PutStream", "Put")
	if diff := changedBlobs(before, r.f.snapshot()); len(diff) != 0 {
		t.Errorf("rekey rewrote %d objects", len(diff))
	}
}

// m3b10dModeRow is one row of fix round 8's mode sweep (N4) for a delete:
// its arguments and flags, what prepares the rig, how many storage reads
// it resolves before it ends (0 or 1), and how it ends in each mode.
type m3b10dModeRow struct {
	name    string
	flags   []string
	args    []string
	prepare func(t *testing.T, r *m3b10dRekeyRig)
	reads   int
	want    func(m m3b10cMode) m3b10cOutcome
}

// m3b10dRunModes runs each row in each of m3b10cModes, its terminal's
// answer yes or no, on the rig rig makes, and fails t unless the run ends
// as the row says with no byte of the answer read, the row's storage reads
// resolved and nothing else, nothing of the writer's session and no delete
// or write made, and the configuration directory as it was; under --yes a
// row that reads resolves the writer alone instead, which reads in its one
// session (ADR 0024 M3b.11, E2) and writes nothing. run makes the command
// with its flags.
func m3b10dRunModes(t *testing.T, rows []m3b10dModeRow, yes, no string, rig func(t *testing.T, answers *m3b10cAnswers) *m3b10dRekeyRig,
	run func(t *testing.T, flags []string) Command) {
	t.Helper()
	for _, row := range rows {
		for _, mode := range m3b10cModes() {
			t.Run(row.name+"; "+mode.name, func(t *testing.T) {
				t.Chdir(t.TempDir())
				setInteractive(t, mode.terminal)
				answers := newM3b10cAnswers(mode.answer(yes, no))
				r := rig(t, answers)
				r.env.Printer.Mode = mode.output()
				if row.prepare != nil {
					row.prepare(t, r)
				}
				cmd := run(t, mode.flags(row.flags...))
				before := treeOf(t, r.dir.Path())
				err := cmd.Run(t.Context(), r.env, row.args)
				m3b10cEnded(t, row.name, err, r.out, r.err, row.want(mode))
				if n := answers.bytesRead(); n != 0 {
					t.Errorf("%s read %d bytes of the answer", row.name, n)
				}
				switch {
				case row.reads == 0:
					if got := r.tokens.Resolutions(); len(got) != 0 {
						t.Errorf("%s resolved %v; want nothing", row.name, got)
					}
					if got := r.cloud.seen(); len(got) != 0 {
						t.Errorf("%s called the bucket: %v", row.name, got)
					}
					m3b10dNoWriter(t, row.name, r.cloud, "Delete", "Put", "PutStream")
				case mode.yes && !slices.Contains(row.flags, "--dry-run"):
					// Under --yes the writer reads, in its one session (ADR 0024
					// M3b.11, E2), and writes nothing here; --dry-run reads as
					// the reader whatever --yes.
					m3b10dWriterAlone(t, row.name, r.tokens.Resolutions(), devicekey.ConsentYes)
					for _, op := range []string{"Delete", "Put", "PutStream"} {
						if got := r.cloud.ops(op); len(got) != 0 {
							t.Errorf("%s made %v", row.name, got)
						}
					}
				default:
					m3b10dResolved(t, row.name, r.tokens.Resolutions(), 0, false)
					m3b10dNoWriter(t, row.name, r.cloud, "Delete", "Put", "PutStream")
				}
				sameTree(t, row.name, before, treeOf(t, r.dir.Path()))
			})
		}
	}
}

// m3b10dDataRig is newM3b10dRig over a/1, a/2 and b/1, as a rekey rig.
func m3b10dDataRig(t *testing.T, answers *m3b10cAnswers) *m3b10dRekeyRig {
	t.Helper()
	return &m3b10dRekeyRig{m3b10dRig: newM3b10dRig(t, map[string][]byte{"a/1": []byte("1"), "a/2": []byte("2"), "b/1": []byte("3")}, answers)}
}

// m3b10dEditRecord is a row's preparation that edits prod's record with
// edit (m3b10cMisnamedNoIdentity, m3b10cMisnamed, m3b10cWriterUploaded,
// m3b10cNoInstallerKey).
func m3b10dEditRecord(edit func(t *testing.T, dir config.Dir, name string)) func(t *testing.T, r *m3b10dRekeyRig) {
	return func(t *testing.T, r *m3b10dRekeyRig) {
		t.Helper()
		edit(t, r.dir, "prod")
	}
}

// m3b10dRecordRows are the rows every delete shares: a record naming
// another instance and no identity route, one naming another instance, a
// writer on the uploaded-key route and no credentials.yaml, each refused
// before anything is read, args the command's.
func m3b10dRecordRows(args ...string) []m3b10dModeRow {
	return []m3b10dModeRow{
		{"a record naming staging and no identity route", nil, args, m3b10dEditRecord(m3b10cMisnamedNoIdentity), 0,
			m3b10cSame(m3b10cRefusal(fmt.Sprintf(msgNoIdentityRoute, "prod"), kindCredentialMissing, 1))},
		{"a record naming staging", nil, args, m3b10dEditRecord(m3b10cMisnamed), 0,
			m3b10cSame(m3b10cRefusal(`instance "prod"'s record names the instance "staging"; farcast renders nothing from it`, kindCredentialMissing, 1))},
		{"a writer on the uploaded-key route", nil, args, m3b10dEditRecord(m3b10cWriterUploaded), 0,
			m3b10cSame(m3b10cRefusal(fmt.Sprintf(msgGoogleUploadedKey, "prod"), kindCredentialMissing, 1))},
		{"no credentials.yaml", nil, args, m3b10dEditRecord(m3b10cNoInstallerKey), 0,
			m3b10cSame(m3b10cRefusal(fmt.Sprintf(msgInstallerKeyMissing, "prod", "prod"), kindCredentialMissing, 1))},
	}
}

// Fix round 8, N4 (the mode sweep): storage rm, of one key and with -r,
// checks each of its steps before its question in every consent mode, each
// run's Run called directly, from an empty working directory, on
// newM3b10dRig's "prod" holding a/1, a/2 and b/1: in a terminal
// (setInteractive) whose answer would consent and one whose answer would
// decline, under --yes, and with neither a terminal nor --yes, in human
// output and under -o json. No operand, one naming no instance and a local
// path; without -r the whole bucket and a prefix; a record naming another
// instance and no identity route, one naming another instance, a writer on
// the uploaded-key route and no credentials.yaml are each refused in their
// words before anything is read. With -r, a listing that names less than
// the prefix holds (newM3b10dRekeyRig, an object with no header under
// alpha's prefix) is refused in msgRmListingFailed's wrap after the read.
// A key, or a prefix, holding nothing is reported, after the read, as
// nothing to delete, and asks nothing. In every row nothing else is
// printed, no byte of the answer is read, nothing but the storage read is
// resolved, nothing of the writer's session and no delete is made, and the
// configuration directory is as it was.
func TestM3b10dRmChecksItsStepsBeforeTheQuestionInEveryMode(t *testing.T) {
	rm := func(recursive bool) func(t *testing.T, flags []string) Command {
		return func(t *testing.T, flags []string) Command {
			if recursive {
				flags = append([]string{"-r"}, flags...)
			}
			return withFlags(t, &storageRmCommand{}, flags...)
		}
	}
	shared := func(operand string) []m3b10dModeRow {
		return append([]m3b10dModeRow{
			{"no operand", nil, nil, nil, 0, m3b10cSame(m3b10cUsage("storage rm requires at least one <instance>:<key>"))},
			{"an operand naming no instance", nil, []string{"nope:x"}, nil, 0,
				m3b10cSame(m3b10cRefusal(`no such instance "nope" (and no local file "nope:x")`, kindInternal, 1))},
			{"a local path", nil, []string{"notes"}, nil, 0, m3b10cSame(m3b10cUsage(`"notes" is not an <instance>:<key>`))},
		}, m3b10dRecordRows(operand)...)
	}
	t.Run("one key", func(t *testing.T) {
		rows := append(shared("prod:a/1"),
			m3b10dModeRow{"the whole bucket", nil, []string{"prod:"}, nil, 0,
				m3b10cSame(m3b10cUsage("refusing to delete all of prod: without -r; nothing was read or deleted"))},
			m3b10dModeRow{"a prefix", nil, []string{"prod:a/"}, nil, 0,
				m3b10cSame(m3b10cUsage(fmt.Sprintf("refusing to delete prod:a/: %v; nothing was read or deleted; to delete everything under a prefix, pass -r",
					datasphere.ValidateKey("a/"))))},
			m3b10dModeRow{"a key holding nothing", nil, []string{"prod:zzz"}, nil, 1, func(m m3b10cMode) m3b10cOutcome {
				if m.json {
					return m3b10cOutcome{stdout: `{"instance":"prod","bucket":"` + dataBucket + `","deleted":0,"missing":["zzz"],"status":"nothing to delete"}` + "\n"}
				}
				return m3b10cOutcome{stdout: "no object at prod:zzz, skipped\nnothing to delete\n"}
			}})
		m3b10dRunModes(t, rows, "1\n", "9\n", m3b10dDataRig, rm(false))
	})
	t.Run("-r", func(t *testing.T) {
		rows := append(shared("prod:a/"),
			m3b10dModeRow{"a prefix holding nothing", nil, []string{"prod:zzz/"}, nil, 1, func(m m3b10cMode) m3b10cOutcome {
				if m.json {
					return m3b10cOutcome{stdout: `{"instance":"prod","bucket":"` + dataBucket + `","deleted":0,"status":"nothing to delete"}` + "\n"}
				}
				return m3b10cOutcome{stdout: "nothing to delete\n"}
			}})
		m3b10dRunModes(t, rows, "2\n", "9\n", m3b10dDataRig, rm(true))
		var failure error
		listing := []m3b10dModeRow{{"a listing that names less than the prefix holds", nil, []string{"prod:app/demo/alpha/"},
			func(t *testing.T, r *m3b10dRekeyRig) {
				m3b10gBroken(t, r, "app/demo/alpha/broken")
				_, failure = m3b10dSpaceStore(t, r.dir, r.f, "").ListEntries(t.Context(), "app/demo/alpha/")
				if failure == nil {
					t.Fatal("the instance's own key space lists alpha's prefix with no failure; the row shows nothing")
				}
			}, 1, func(m3b10cMode) m3b10cOutcome {
				return m3b10cRefusal("rm -r of prod:app/demo/alpha/ could not list every object under it, so nothing was asked or deleted: "+failure.Error(), kindInternal, 1)
			}}}
		m3b10dRunModes(t, listing, "2\n", "9\n", func(t *testing.T, answers *m3b10cAnswers) *m3b10dRekeyRig { return newM3b10dRekeyRig(t, answers, nil) }, rm(true))
	})
}

// Fix round 8, N4 (the mode sweep): secret rm checks each of its steps
// before its question in every consent mode, each run's Run called
// directly on newM3b10dSecretRig's "prod" (apps/api's TOKEN stored): in a
// terminal whose answer would type the name and one whose answer would
// not, under --yes, and with neither a terminal nor --yes, in human output
// and under -o json. Two operands and four, a malformed application, a
// record naming another instance and no identity route, one naming
// another instance, a writer on the uploaded-key route and no
// credentials.yaml are each refused in their words before anything is
// read; an application with no scope, a name the store refuses and a
// secret that is not there after the read. In every row nothing else is
// printed, no byte of the answer is read, nothing but the storage read is
// resolved, nothing of the writer's session and no delete is made, and the
// configuration directory is as it was.
func TestM3b10dSecretRmChecksItsStepsBeforeTheQuestionInEveryMode(t *testing.T) {
	const count = "secret rm takes an instance, a <namespace>/<application> and a name"
	rows := append([]m3b10dModeRow{
		{"two operands", nil, []string{"prod", "apps/api"}, nil, 0, m3b10cSame(m3b10cUsage(count))},
		{"four operands", nil, []string{"prod", "apps/api", "TOKEN", "extra"}, nil, 0, m3b10cSame(m3b10cUsage(count))},
		{"a malformed application", nil, []string{"prod", "badref", "TOKEN"}, nil, 0,
			m3b10cSame(m3b10cUsage(`name the application as <namespace>/<application> (for example "my-platform/api"), not "badref"`))},
	}, m3b10dRecordRows("prod", "apps/api", "TOKEN")...)
	rows = append(rows,
		m3b10dModeRow{"an application with no scope", nil, []string{"prod", "apps/nope", "TOKEN"}, nil, 1,
			m3b10cSame(m3b10cRefusal("instance \"prod\" has no storage scope for apps/nope, so it has nowhere to keep a secret.\n"+
				"A scope is minted when the application is deployed: run 'farcast run prod <repository>' first.", kindInternal, 1))},
		m3b10dModeRow{"a name the store refuses", nil, []string{"prod", "apps/api", "BAD/NAME"}, nil, 1,
			m3b10cSame(m3b10cRefusal(datasphere.ValidateSecretName("BAD/NAME").Error(), kindInternal, 1))},
		m3b10dModeRow{"a secret that is not there", nil, []string{"prod", "apps/api", "GONE"}, nil, 1,
			m3b10cSame(m3b10cRefusal(`apps/api has no secret named "GONE"`, kindInternal, 1))})
	m3b10dRunModes(t, rows, "TOKEN\n", "NOPE\n", func(t *testing.T, answers *m3b10cAnswers) *m3b10dRekeyRig {
		return &m3b10dRekeyRig{m3b10dRig: newM3b10dSecretRig(t, answers, nil)}
	}, func(t *testing.T, flags []string) Command { return withFlags(t, &secretRmCommand{}, flags...) })
}

// m3b10dRekeyModes are m3b10cModes and --dry-run, asked of a terminal whose
// answer would consent.
func m3b10dRekeyModes() []struct {
	m3b10cMode
	dryRun bool
} {
	var modes []struct {
		m3b10cMode
		dryRun bool
	}
	for _, m := range m3b10cModes() {
		modes = append(modes, struct {
			m3b10cMode
			dryRun bool
		}{m, false})
	}
	return append(modes, struct {
		m3b10cMode
		dryRun bool
	}{m3b10cMode{name: "--dry-run in a terminal that would consent", terminal: true, consents: true}, true})
}

// m3b10dRekeyBytes is the bytes rekey of prefix on r's instance would read
// and rewrite, its listing read through a session of the test's own.
func m3b10dRekeyBytes(t *testing.T, r *m3b10dRekeyRig, prefix string) (int, int64) {
	t.Helper()
	entries, err := listKeySpaces(t.Context(), dataSession(t, r.env), prefix)
	if err != nil {
		stepFailed(t, "listKeySpaces", err)
	}
	var n int64
	for _, e := range entries {
		n += e.Size
	}
	return len(entries), n
}

// Fix round 8, N4 (the mode sweep): storage key rekey checks each of its
// steps before its question in every consent mode and under --dry-run,
// each run's Run called directly, from an empty working directory, on
// newM3b10dRekeyRig's "prod" (three objects, rotated, its keyholder's
// replicas holding the new keys): in a terminal (setInteractive) whose
// answer would consent and one whose answer would decline, under --yes,
// with neither a terminal nor --yes, in human output and under -o json, and
// --dry-run in a terminal. No operand, two, one naming no instance and a
// local path; a record naming another instance and no identity route, one
// naming another instance, a writer on the uploaded-key route and no
// credentials.yaml are each refused in their words before anything is
// read, but for --dry-run, which never opens the writer and reads the last
// two as the reader (ADR 0024 M3b.11, E2). Under --yes a row that reads
// resolves the writer alone, which lists in its one session. A replica that
// is restart-sealed refuses the rekey in the gate's
// words, after the read, before the rotation warning, and --dry-run
// reports it in its result. Nothing under the operand is "nothing to
// rekey" after the read, and --dry-run reports 0 objects. In every row
// nothing else is printed, no byte of the answer is read, nothing but the
// storage read is resolved, nothing of the writer's session and no write
// is made, and the configuration directory is as it was.
func TestM3b10dRekeyChecksItsStepsBeforeTheQuestionInEveryMode(t *testing.T) {
	const count = "storage key rekey takes one <instance>[:<prefix>] argument"
	const gate = "rekey moves nothing until this machine's newest keys are the ones every keyholder replica holds and uses:\n" +
		"  - replica 1 is restart-sealed\nRun:\n\n  farcast storage unseal prod\n\nthen rekey again"
	type row struct {
		name    string
		args    []string
		prepare func(t *testing.T, r *m3b10dRekeyRig)
		reads   int
		want    func(t *testing.T, r *m3b10dRekeyRig, m m3b10cMode, dryRun bool) m3b10cOutcome
	}
	same := func(o m3b10cOutcome) func(*testing.T, *m3b10dRekeyRig, m3b10cMode, bool) m3b10cOutcome {
		return func(*testing.T, *m3b10dRekeyRig, m3b10cMode, bool) m3b10cOutcome { return o }
	}
	rows := []row{
		{"no operand", nil, nil, 0, same(m3b10cUsage(count))},
		{"two operands", []string{"prod", "prod"}, nil, 0, same(m3b10cUsage(count))},
		{"an operand naming no instance", []string{"nope"}, nil, 0, same(m3b10cRefusal(`no such instance "nope"`, kindInternal, 1))},
		{"a local path", []string{"./notes"}, nil, 0, same(m3b10cUsage(`storage key rekey takes an instance, not a local path: "./notes"`))},
	}
	for _, r := range m3b10dRecordRows("prod") {
		rows = append(rows, row{r.name, r.args, r.prepare, 0, same(r.want(m3b10cMode{}))})
	}
	dry := func(t *testing.T, r *m3b10dRekeyRig, m m3b10cMode, prefix, blocked string) m3b10cOutcome {
		t.Helper()
		n, size := m3b10dRekeyBytes(t, r, prefix)
		scopes := 0
		if n > 0 {
			scopes = 2
		}
		if m.json {
			res := keyRekeyResult{Instance: "prod", Candidates: n, Bytes: size, Scopes: scopes, DryRun: true, Blocked: blocked, Status: "would rekey"}
			b, err := json.Marshal(res)
			if err != nil {
				stepFailed(t, "json.Marshal", err)
			}
			return m3b10cOutcome{stdout: string(b) + "\n"}
		}
		out := fmt.Sprintf("would rekey %d object(s) across %d application scope(s), reading and rewriting %s\n", n, scopes, humanBytes(size))
		if blocked != "" {
			out += "\nbut a real run would refuse: " + blocked + "\n"
		}
		return m3b10cOutcome{stdout: out}
	}
	rows = append(rows,
		row{"a replica that is restart-sealed", []string{"prod"}, func(t *testing.T, r *m3b10dRekeyRig) { r.kh.replica(1).phase = "restart-sealed" }, 1,
			func(t *testing.T, r *m3b10dRekeyRig, m m3b10cMode, dryRun bool) m3b10cOutcome {
				if dryRun {
					return dry(t, r, m, "", gate)
				}
				return m3b10cRefusal(gate, kindInternal, 1)
			}},
		row{"nothing under the operand", []string{"prod:zzz/"}, nil, 1,
			func(t *testing.T, r *m3b10dRekeyRig, m m3b10cMode, dryRun bool) m3b10cOutcome {
				switch {
				case dryRun:
					return dry(t, r, m, "zzz/", "")
				case m.json:
					return m3b10cOutcome{stdout: `{"instance":"prod","candidates":0,"rewritten":0,"skipped":0,"bytes":0,"scopes":0,"status":"nothing to rekey"}` + "\n"}
				}
				return m3b10cOutcome{stdout: "nothing to rekey\n"}
			}})
	for _, row := range rows {
		for _, mode := range m3b10dRekeyModes() {
			t.Run(row.name+"; "+mode.name, func(t *testing.T) {
				t.Chdir(t.TempDir())
				setInteractive(t, mode.terminal)
				answers := newM3b10cAnswers(mode.answer("y\n", "n\n"))
				r := newM3b10dRekeyRig(t, answers, nil)
				r.env.Printer.Mode = mode.output()
				reads := row.reads
				var readerDry *m3b10cOutcome
				if mode.dryRun && (row.name == "a writer on the uploaded-key route" || row.name == "no credentials.yaml") {
					// --dry-run never opens the writer, so the writer's route
					// and key are not its to check (ADR 0024 M3b.11, E2): it
					// reads as the reader, which may read the bucket. Its
					// result is read before the record is edited, by a session
					// of the test's own, the writer's.
					o := dry(t, r, mode.m3b10cMode, "", "")
					readerDry, reads = &o, 1
				}
				if row.prepare != nil {
					row.prepare(t, r)
				}
				want := row.want(t, r, mode.m3b10cMode, mode.dryRun)
				if readerDry != nil {
					want = *readerDry
				}
				flags := mode.flags()
				if mode.dryRun {
					flags = append(flags, "--dry-run")
				}
				cmd := withFlags(t, &keyRekeyCommand{}, flags...)
				cmd.newKeyholder = openerFor(r.kh)
				calls := len(r.cloud.seen())
				resolved := len(r.tokens.Resolutions())
				before := treeOf(t, r.dir.Path())
				err := cmd.Run(t.Context(), r.env, row.args)
				m3b10cEnded(t, row.name, err, r.out, r.err, want)
				if n := answers.bytesRead(); n != 0 {
					t.Errorf("%s read %d bytes of the answer", row.name, n)
				}
				got := r.tokens.Resolutions()[resolved:]
				switch {
				case reads == 0:
					if len(got) != 0 || len(r.cloud.seen()) != calls {
						t.Errorf("%s resolved %v and called the bucket %v; want neither", row.name, got, r.cloud.seen()[calls:])
					}
					m3b10dNoWriter(t, row.name, r.cloud, "Delete", "Put", "PutStream")
				case mode.yes && !mode.dryRun:
					// Under --yes the writer lists, in its one session (ADR 0024
					// M3b.11, E2), and writes nothing here.
					m3b10dWriterAlone(t, row.name, got, devicekey.ConsentYes)
					for _, op := range []string{"Delete", "Put", "PutStream"} {
						if w := r.cloud.ops(op); len(w) != 0 {
							t.Errorf("%s made %v", row.name, w)
						}
					}
				default:
					m3b10dResolved(t, row.name, got, 0, false)
					m3b10dNoWriter(t, row.name, r.cloud, "Delete", "Put", "PutStream")
				}
				sameTree(t, row.name, before, treeOf(t, r.dir.Path()))
			})
		}
	}
}

// Fix round 8, N4 (the mode sweep): storage key rekey says its warnings
// before its question, in every consent mode, each run's Run called
// directly on newM3b10dRekeyRig's "prod": the rotation warning alone, and,
// with an object under alpha's prefix whose header does not read, the
// listing's warning, then the rotation warning. In a terminal, whose answer
// would consent or decline, stderr at the first read of the answer is
// exactly the warnings, then the bytes line and Proceed. Under --yes stderr
// begins with exactly the warnings. With neither a terminal nor --yes, in
// human output and under -o json, stderr is exactly the warnings and the
// rekey is refused in its usage words, no byte of the answer read.
// --dry-run says the listing's warning alone and its result, no byte of
// the answer read.
func TestM3b10dRekeySaysItsWarningsBeforeTheQuestionInEveryMode(t *testing.T) {
	for _, broken := range []bool{false, true} {
		name := "the rotation warning"
		if broken {
			name = "a listing warning and the rotation warning"
		}
		for _, mode := range m3b10dRekeyModes() {
			t.Run(name+"; "+mode.name, func(t *testing.T) {
				setInteractive(t, mode.terminal)
				answers := newM3b10cAnswers(mode.answer("y\n", "n\n"))
				r := newM3b10dRekeyRig(t, answers, nil)
				r.env.Printer.Mode = mode.output()
				if broken {
					m3b10gBroken(t, r, "app/demo/alpha/broken")
				}
				entries, failure := listKeySpaces(t.Context(), dataSession(t, r.env), "")
				warned := ""
				switch {
				case broken && failure == nil:
					t.Fatal("the listing reads with no failure; the row shows nothing")
				case broken:
					warned = "Warning: " + output.ErrorText(failure.Error()) + "\n"
				case failure != nil:
					stepFailed(t, "listKeySpaces", failure)
				}
				n, size := len(entries), int64(0)
				for _, e := range entries {
					size += e.Size
				}
				said := ""
				answers.at = func() { said = r.err.String() }
				flags := mode.flags()
				if mode.dryRun {
					flags = append(flags, "--dry-run")
				}
				cmd := withFlags(t, &keyRekeyCommand{}, flags...)
				cmd.newKeyholder = openerFor(r.kh)
				err := cmd.Run(t.Context(), r.env, []string{"prod"})
				warnings := warned + rotationScopeWarning + "\n"
				switch {
				case mode.dryRun:
					if err != nil || r.err.String() != warned || !strings.HasPrefix(r.out.String(), "would rekey ") && !strings.HasPrefix(r.out.String(), `{"instance":"prod"`) {
						t.Errorf("--dry-run = %s, stderr %q, stdout %q; want the listing's warning alone and the result", m3b9dSaid(err), printable(r.err.String()), printable(r.out.String()))
					}
				case mode.terminal:
					want := warnings + fmt.Sprintf("This reads and rewrites %d object(s), %s in total.\n", n, humanBytes(size)) + "Proceed [y/N]: "
					if said != want {
						t.Errorf("stderr at the first read of the answer was\n%q\nwant\n%q", printable(said), printable(want))
					}
				case mode.yes:
					if !strings.HasPrefix(r.err.String(), warnings) {
						t.Errorf("--yes said\n%q\nwant it to begin with\n%q", printable(r.err.String()), printable(warnings))
					}
				default:
					m3b10cEnded(t, "a rekey with neither a terminal nor --yes", err, r.out, r.err,
						m3b10cOutcome{err: fmt.Sprintf("refusing to rekey %d object(s) without confirmation; pass --yes", n), kind: kindInternal, code: 2, stderr: warnings})
				}
				if !mode.terminal || mode.dryRun {
					if k := answers.bytesRead(); k != 0 {
						t.Errorf("%s read %d bytes of the answer", mode.name, k)
					}
				}
			})
		}
	}
}

// m3b10dCell is one cell of fix round 9's dimension sweep (P4) a delete's or
// a rekey's row runs in: an edit of prod's record, or of this machine's
// keyring, made before the row's own preparation.
type m3b10dCell struct {
	name string
	edit func(t *testing.T, r *m3b10dRekeyRig)
}

// m3b10dCells are the records the deletes' and rekey's order depends on:
// the writer on the certificate route (setTestRoutes, its store opened
// through useCertificateSeams), no bucket recorded (its storage naming its
// provider and no bucket), a bucket recorded without CreatedAt, and no
// keyring here.
func m3b10dCells() []m3b10dCell {
	return []m3b10dCell{
		{"the certificate route", func(t *testing.T, r *m3b10dRekeyRig) {
			useCertificateSeams(t, kubetest.NewFederation(t))
			m3b10cRecordEdit(t, r.dir, "prod", func(m *config.InstanceMetadata) {
				setTestRoutes(t, r.dir, m, testRoutes{Writer: config.RouteCertificate})
			})
		}},
		{"no bucket recorded", func(t *testing.T, r *m3b10dRekeyRig) {
			m3b10cRecordEdit(t, r.dir, "prod", func(m *config.InstanceMetadata) { m.Storage.Bucket, m.Storage.CreatedAt = "", time.Time{} })
		}},
		{"a bucket recorded without CreatedAt", func(t *testing.T, r *m3b10dRekeyRig) {
			m3b10cRecordEdit(t, r.dir, "prod", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} })
		}},
		{"no keyring here", func(t *testing.T, r *m3b10dRekeyRig) {
			if err := os.Remove(r.dir.InstanceKeyringPath("prod")); err != nil {
				stepFailed(t, "os.Remove", err)
			}
		}},
	}
}

// m3b10dCellRows are rows, each in each cell its refusal or its result is
// the same in: the record rows in every cell but the certificate route,
// where the row naming staging stays and a record naming staging whose
// identity config refuses is added (since ADR 0024 M3b.11 the read there is
// the reader's, and is no refusal); each row of reading in a bucket recorded
// without CreatedAt alone.
func m3b10dCellRows(args []string, reading []m3b10dModeRow) []m3b10dModeRow {
	var refused error
	var rows []m3b10dModeRow
	for _, c := range m3b10dCells() {
		in := func(row m3b10dModeRow) m3b10dModeRow {
			prepare := row.prepare
			row.name += "; " + c.name
			row.prepare = func(t *testing.T, r *m3b10dRekeyRig) {
				t.Helper()
				c.edit(t, r)
				if prepare != nil {
					prepare(t, r)
				}
			}
			return row
		}
		for _, row := range m3b10dRecordRows(args...) {
			if c.name == "the certificate route" && row.name != "a record naming staging" {
				continue
			}
			rows = append(rows, in(row))
		}
		switch c.name {
		case "the certificate route":
			rows = append(rows,
				in(m3b10dModeRow{"a record naming staging whose identity config refuses", nil, args, func(t *testing.T, r *m3b10dRekeyRig) {
					m3b10cRecordEdit(t, r.dir, "prod", func(m *config.InstanceMetadata) {
						m.Name = "staging"
						m.Identity.Pool = ""
						_, refused = config.CheckedIdentity(m)
					})
				}, 0, func(m3b10cMode) m3b10cOutcome {
					return m3b10cRefusal(fmt.Sprintf(msgIdentityRefused, "prod", refused), kindCredentialMissing, 1)
				}}))
		case "a bucket recorded without CreatedAt":
			for _, row := range reading {
				rows = append(rows, in(row))
			}
		}
	}
	return rows
}

// m3b10dAskedCell runs run's command on rig's "prod" in the cell named by
// cell ("" for none) and each of a terminal that answers no, and neither a
// terminal nor --yes in human output and under -o json, with args; and fails
// t unless a terminal shows exactly asked on stderr, all of it said at the
// first read of the answer, then "Aborted.", reading the answer no, and with neither a terminal nor --yes the run is refused in
// refusal's words with exactly refusedErr on stderr, reading nothing; in
// each, nothing but the storage read is resolved, nothing of the writer's
// session and no delete or write is made, and the configuration directory is
// as it was.
func m3b10dAskedCell(t *testing.T, cell, no string, args []string, rig func(t *testing.T, answers *m3b10cAnswers) *m3b10dRekeyRig,
	run func(t *testing.T, flags []string) Command, asked func(t *testing.T, r *m3b10dRekeyRig) string, refusal, refusedErr string) {
	t.Helper()
	for _, mode := range []m3b10cMode{{name: "a terminal that would decline", terminal: true}, {name: "neither a terminal nor --yes"},
		{name: "neither a terminal nor --yes; -o json", json: true}} {
		name := "asked; " + mode.name
		if cell != "" {
			name = "asked; " + cell + "; " + mode.name
		}
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			setInteractive(t, mode.terminal)
			answers := newM3b10cAnswers(no)
			r := rig(t, answers)
			r.env.Printer.Mode = mode.output()
			// asked may read the bucket through a session of the test's own,
			// whose open records CreatedAt: so it is said before the cell's
			// edit.
			want := m3b10cOutcome{err: refusal, kind: kindInternal, code: 2, stderr: refusedErr}
			read := 0
			if mode.terminal {
				want = m3b10cOutcome{stderr: asked(t, r) + "Aborted.\n"}
				read = len(no)
			}
			for _, c := range m3b10dCells() {
				if c.name == cell {
					c.edit(t, r)
				}
			}
			atRead := ""
			answers.at = func() { atRead = r.err.String() }
			before := treeOf(t, r.dir.Path())
			err := run(t, nil).Run(t.Context(), r.env, args)
			m3b10cEnded(t, "the run", err, r.out, r.err, want)
			if n := answers.bytesRead(); n != read {
				t.Errorf("the run read %d bytes of the answer; want %d", n, read)
			}
			if mode.terminal && atRead+"Aborted.\n" != want.stderr {
				t.Errorf("the run had said %q at the first read of the answer; want all but Aborted.", printable(atRead))
			}
			m3b10dResolved(t, "the run", r.tokens.Resolutions(), 0, false)
			m3b10dNoWriter(t, "the run", r.cloud, "Delete", "Put", "PutStream")
			sameTree(t, "the run", before, treeOf(t, r.dir.Path()))
		})
	}
}

// Fix round 9, P4 (the dimension sweep): storage rm, of one key and with -r,
// and secret rm check each of their steps before their question on each
// record their order depends on (m3b10dCells), in each mode of
// m3b10cModes, through m3b10dRunModes. A record naming another instance
// with no identity route, one naming another instance, a writer on the
// uploaded-key route and a missing credentials.yaml are each refused in
// their words with no bucket recorded, with a bucket recorded without
// CreatedAt and with no keyring here; on the certificate route a record
// naming another instance, one naming another instance whose identity
// config refuses (in msgIdentityRefused's words), and the storage read are
// refused in theirs. With a bucket recorded without
// CreatedAt, rm of a key, and of a prefix, holding nothing reports nothing
// to delete, rm -r of alpha's prefix where an object with no header names
// less than the prefix holds is refused in msgRmListingFailed's wrap, and secret rm of an application with no scope, of a name the
// store refuses and of a secret that is not there is refused in its words,
// each after the read. An rm that finds an object, and a secret rm of a
// secret that is there, on the rig as it is and with a bucket recorded
// without CreatedAt, and a keyed rm of two keys and one holding nothing:
// in a terminal that answers no, stderr is exactly the missing key's line,
// the list, the warning and the prompt (rm) or the warning and the prompt
// (secret rm), then "Aborted."; with neither a terminal nor --yes, in human
// output and under -o json, the run is refused in its words, nothing
// printed; in each, nothing but the storage read is resolved and nothing
// of the writer's session is made.
func TestM3b10dDeletesCheckTheirStepsInEveryRecord(t *testing.T) {
	rm := func(recursive bool) func(t *testing.T, flags []string) Command {
		return func(t *testing.T, flags []string) Command {
			if recursive {
				flags = append([]string{"-r"}, flags...)
			}
			return withFlags(t, &storageRmCommand{}, flags...)
		}
	}
	const warning = "Deletes are immediate and final — soft delete is disabled on this bucket by design,\n" +
		"and stored data derives from nothing.\n"
	t.Run("one key", func(t *testing.T) {
		m3b10dRunModes(t, m3b10dCellRows([]string{"prod:a/1"}, []m3b10dModeRow{
			{"a key holding nothing", nil, []string{"prod:zzz"}, nil, 1, func(m m3b10cMode) m3b10cOutcome {
				if m.json {
					return m3b10cOutcome{stdout: `{"instance":"prod","bucket":"` + dataBucket + `","deleted":0,"missing":["zzz"],"status":"nothing to delete"}` + "\n"}
				}
				return m3b10cOutcome{stdout: "no object at prod:zzz, skipped\nnothing to delete\n"}
			}}}), "1\n", "9\n", m3b10dDataRig, rm(false))
		for _, cell := range []string{"", "a bucket recorded without CreatedAt"} {
			m3b10dAskedCell(t, cell, "9\n", []string{"prod:a/1"}, m3b10dDataRig, rm(false),
				func(*testing.T, *m3b10dRekeyRig) string {
					return "  a/1\n" + warning + "Type the number of objects to delete (1): "
				}, "refusing to delete 1 object(s) without confirmation; pass --yes", "")
		}
		// Two keys found and one holding nothing: the missing key's line,
		// then the list, the warning and the prompt.
		t.Run("two keys and one holding nothing", func(t *testing.T) {
			m3b10dAskedCell(t, "", "9\n", []string{"prod:a/1", "prod:a/2", "prod:zzz"}, m3b10dDataRig, rm(false),
				func(*testing.T, *m3b10dRekeyRig) string {
					return "no object at prod:zzz, skipped\n  a/1\n  a/2\n" + warning + "Type the number of objects to delete (2): "
				}, "refusing to delete 2 object(s) without confirmation; pass --yes", "")
		})
	})
	t.Run("-r", func(t *testing.T) {
		m3b10dRunModes(t, m3b10dCellRows([]string{"prod:a/"}, []m3b10dModeRow{
			{"a prefix holding nothing", nil, []string{"prod:zzz/"}, nil, 1, func(m m3b10cMode) m3b10cOutcome {
				if m.json {
					return m3b10cOutcome{stdout: `{"instance":"prod","bucket":"` + dataBucket + `","deleted":0,"status":"nothing to delete"}` + "\n"}
				}
				return m3b10cOutcome{stdout: "nothing to delete\n"}
			}}}), "2\n", "9\n", m3b10dDataRig, rm(true))
		// The listing's refusal (rmListingFailed), with a bucket recorded
		// without CreatedAt: an object under alpha's prefix whose header does
		// not read.
		var failure error
		m3b10dRunModes(t, []m3b10dModeRow{{"a listing that names less than the prefix holds; a bucket recorded without CreatedAt", nil,
			[]string{"prod:app/demo/alpha/"}, func(t *testing.T, r *m3b10dRekeyRig) {
				m3b10cRecordEdit(t, r.dir, "prod", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} })
				m3b10gBroken(t, r, "app/demo/alpha/broken")
				_, failure = m3b10dSpaceStore(t, r.dir, r.f, "").ListEntries(t.Context(), "app/demo/alpha/")
				if failure == nil {
					t.Fatal("the instance's own key space lists alpha's prefix with no failure; the row shows nothing")
				}
			}, 1, func(m3b10cMode) m3b10cOutcome {
				return m3b10cRefusal("rm -r of prod:app/demo/alpha/ could not list every object under it, so nothing was asked or deleted: "+failure.Error(), kindInternal, 1)
			}}}, "2\n", "9\n", func(t *testing.T, answers *m3b10cAnswers) *m3b10dRekeyRig { return newM3b10dRekeyRig(t, answers, nil) }, rm(true))
		for _, cell := range []string{"", "a bucket recorded without CreatedAt"} {
			m3b10dAskedCell(t, cell, "9\n", []string{"prod:a/"}, m3b10dDataRig, rm(true),
				func(*testing.T, *m3b10dRekeyRig) string {
					return "  a/1\n  a/2\n" + warning + "Type the number of objects to delete (2): "
				}, "refusing to delete 2 object(s) without confirmation; pass --yes", "")
		}
	})
	t.Run("secret rm", func(t *testing.T) {
		secretRig := func(t *testing.T, answers *m3b10cAnswers) *m3b10dRekeyRig {
			return &m3b10dRekeyRig{m3b10dRig: newM3b10dSecretRig(t, answers, nil)}
		}
		srm := func(t *testing.T, flags []string) Command { return withFlags(t, &secretRmCommand{}, flags...) }
		m3b10dRunModes(t, m3b10dCellRows([]string{"prod", "apps/api", "TOKEN"}, []m3b10dModeRow{
			{"an application with no scope", nil, []string{"prod", "apps/nope", "TOKEN"}, nil, 1,
				m3b10cSame(m3b10cRefusal("instance \"prod\" has no storage scope for apps/nope, so it has nowhere to keep a secret.\n"+
					"A scope is minted when the application is deployed: run 'farcast run prod <repository>' first.", kindInternal, 1))},
			{"a name the store refuses", nil, []string{"prod", "apps/api", "BAD/NAME"}, nil, 1,
				m3b10cSame(m3b10cRefusal(datasphere.ValidateSecretName("BAD/NAME").Error(), kindInternal, 1))},
			{"a secret that is not there", nil, []string{"prod", "apps/api", "GONE"}, nil, 1,
				m3b10cSame(m3b10cRefusal(`apps/api has no secret named "GONE"`, kindInternal, 1))}}), "TOKEN\n", "NOPE\n", secretRig, srm)
		for _, cell := range []string{"", "a bucket recorded without CreatedAt"} {
			m3b10dAskedCell(t, cell, "NOPE\n", []string{"prod", "apps/api", "TOKEN"}, secretRig, srm,
				func(*testing.T, *m3b10dRekeyRig) string {
					return "Deleting apps/api's \"TOKEN\" is immediate and final, and it will fail to start without it.\n" +
						"Type the secret's name to confirm (TOKEN): "
				}, `refusing to delete apps/api's "TOKEN" without confirmation; pass --yes`, "")
		}
	})
}

// Fix round 9, P4 (the dimension sweep): storage key rekey checks each of
// its steps before its question on each record its order depends on
// (m3b10dCells), in each mode of m3b10cModes, through m3b10dRunModes on
// newM3b10dRekeyRig's "prod": the record rows as the deletes' are, and,
// with a bucket recorded without CreatedAt, a replica that is
// restart-sealed refused in the gate's words, and nothing under the operand
// reported, after the read. On the rig as it is and with a bucket recorded
// without CreatedAt, in a terminal that answers no, stderr is exactly the
// rotation warning, the bytes line and Proceed, then "Aborted."; with
// neither a terminal nor --yes, in human output and under -o json, the run
// is refused in its words with the rotation warning alone on stderr; in
// each, nothing but the storage read is resolved and nothing of the
// writer's session is made. With a bucket recorded without CreatedAt and an
// object under alpha's prefix whose header does not read, the listing's
// warning comes first, before the rotation warning; and under --dry-run, in
// every mode, a replica that is restart-sealed is reported in the dry
// run's report, and nothing under the operand is reported as nothing to
// move, after the read.
func TestM3b10dRekeyChecksItsStepsInEveryRecord(t *testing.T) {
	const gate = "rekey moves nothing until this machine's newest keys are the ones every keyholder replica holds and uses:\n" +
		"  - replica 1 is restart-sealed\nRun:\n\n  farcast storage unseal prod\n\nthen rekey again"
	rig := func(t *testing.T, answers *m3b10cAnswers) *m3b10dRekeyRig { return newM3b10dRekeyRig(t, answers, nil) }
	var kh *fakeStateKeyholder
	run := func(t *testing.T, flags []string) Command {
		cmd := withFlags(t, &keyRekeyCommand{}, flags...)
		cmd.newKeyholder = openerFor(kh)
		return cmd
	}
	keyed := func(t *testing.T, answers *m3b10cAnswers) *m3b10dRekeyRig {
		r := rig(t, answers)
		kh = r.kh
		return r
	}
	m3b10dRunModes(t, m3b10dCellRows([]string{"prod"}, []m3b10dModeRow{
		{"a replica that is restart-sealed", nil, []string{"prod"}, func(t *testing.T, r *m3b10dRekeyRig) { r.kh.replica(1).phase = "restart-sealed" }, 1,
			m3b10cSame(m3b10cRefusal(gate, kindInternal, 1))},
		{"nothing under the operand", nil, []string{"prod:zzz/"}, nil, 1, func(m m3b10cMode) m3b10cOutcome {
			if m.json {
				return m3b10cOutcome{stdout: `{"instance":"prod","candidates":0,"rewritten":0,"skipped":0,"bytes":0,"scopes":0,"status":"nothing to rekey"}` + "\n"}
			}
			return m3b10cOutcome{stdout: "nothing to rekey\n"}
		}}}), "y\n", "n\n", keyed, run)
	for _, cell := range []string{"", "a bucket recorded without CreatedAt"} {
		m3b10dAskedCell(t, cell, "n\n", []string{"prod"}, keyed, run,
			func(t *testing.T, r *m3b10dRekeyRig) string {
				count, size := m3b10dRekeyBytes(t, r, "")
				return rotationScopeWarning + "\n" + fmt.Sprintf("This reads and rewrites %d object(s), %s in total.\n", count, humanBytes(size)) + "Proceed [y/N]: "
			}, "refusing to rekey 3 object(s) without confirmation; pass --yes", rotationScopeWarning+"\n")
	}
	// The listing's warning, before the rotation warning, with an object
	// under alpha's prefix whose header does not read, in a bucket recorded
	// without CreatedAt: in a terminal that answers no, stderr is exactly
	// the warnings, the bytes line and Proceed, then "Aborted."; with neither
	// a terminal nor --yes, in human output and under -o json, the warnings
	// alone, and the run is refused in its words.
	for _, mode := range []m3b10cMode{{name: "a terminal that would decline", terminal: true}, {name: "neither a terminal nor --yes"},
		{name: "neither a terminal nor --yes; -o json", json: true}} {
		t.Run("a listing that warns; a bucket recorded without CreatedAt; "+mode.name, func(t *testing.T) {
			setInteractive(t, mode.terminal)
			answers := newM3b10cAnswers("n\n")
			r := keyed(t, answers)
			r.env.Printer.Mode = mode.output()
			m3b10gBroken(t, r, "app/demo/alpha/broken")
			entries, failure := listKeySpaces(t.Context(), dataSession(t, r.env), "")
			if failure == nil {
				t.Fatal("the listing reads with no failure; the row shows nothing")
			}
			var size int64
			for _, e := range entries {
				size += e.Size
			}
			m3b10cRecordEdit(t, r.dir, "prod", func(m *config.InstanceMetadata) { m.Storage.CreatedAt = time.Time{} })
			warnings := "Warning: " + output.ErrorText(failure.Error()) + "\n" + rotationScopeWarning + "\n"
			want := m3b10cOutcome{err: fmt.Sprintf("refusing to rekey %d object(s) without confirmation; pass --yes", len(entries)), kind: kindInternal,
				code: 2, stderr: warnings}
			read := 0
			if mode.terminal {
				want = m3b10cOutcome{stderr: warnings + fmt.Sprintf("This reads and rewrites %d object(s), %s in total.\n", len(entries), humanBytes(size)) +
					"Proceed [y/N]: Aborted.\n"}
				read = len("n\n")
			}
			atRead := ""
			answers.at = func() { atRead = r.err.String() }
			before := treeOf(t, r.dir.Path())
			err := run(t, nil).Run(t.Context(), r.env, []string{"prod"})
			m3b10cEnded(t, "the run", err, r.out, r.err, want)
			if n := answers.bytesRead(); n != read {
				t.Errorf("the run read %d bytes of the answer; want %d", n, read)
			}
			if mode.terminal && atRead+"Aborted.\n" != want.stderr {
				t.Errorf("the run had said %q at the first read of the answer; want all but Aborted.", printable(atRead))
			}
			m3b10dNoWriter(t, "the run", r.cloud, "Delete", "Put", "PutStream")
			sameTree(t, "the run", before, treeOf(t, r.dir.Path()))
		})
	}
	// --dry-run, in a bucket recorded without CreatedAt: a replica that is
	// restart-sealed is reported in the dry run's report, and nothing under
	// the operand is reported as nothing to move, in every mode.
	dry := func(t *testing.T, n int, size int64, m m3b10cMode, blocked string) m3b10cOutcome {
		t.Helper()
		scopes := 0
		if n > 0 {
			scopes = 2
		}
		if m.json {
			b, err := json.Marshal(keyRekeyResult{Instance: "prod", Candidates: n, Bytes: size, Scopes: scopes, DryRun: true, Blocked: blocked, Status: "would rekey"})
			if err != nil {
				stepFailed(t, "json.Marshal", err)
			}
			return m3b10cOutcome{stdout: string(b) + "\n"}
		}
		out := fmt.Sprintf("would rekey %d object(s) across %d application scope(s), reading and rewriting %s\n", n, scopes, humanBytes(size))
		if blocked != "" {
			out += "\nbut a real run would refuse: " + blocked + "\n"
		}
		return m3b10cOutcome{stdout: out}
	}
	var whole int
	var wholeSize int64
	dryRig := func(t *testing.T, answers *m3b10cAnswers) *m3b10dRekeyRig {
		r := keyed(t, answers)
		whole, wholeSize = m3b10dRekeyBytes(t, r, "")
		return r
	}
	for _, c := range m3b10dCells() {
		if c.name != "a bucket recorded without CreatedAt" {
			continue
		}
		m3b10dRunModes(t, []m3b10dModeRow{
			{"--dry-run; a replica that is restart-sealed; " + c.name, []string{"--dry-run"}, []string{"prod"},
				func(t *testing.T, r *m3b10dRekeyRig) { c.edit(t, r); r.kh.replica(1).phase = "restart-sealed" }, 1,
				func(m m3b10cMode) m3b10cOutcome { return dry(t, whole, wholeSize, m, gate) }},
			{"--dry-run; nothing under the operand; " + c.name, []string{"--dry-run"}, []string{"prod:zzz/"},
				func(t *testing.T, r *m3b10dRekeyRig) { c.edit(t, r) }, 1,
				func(m m3b10cMode) m3b10cOutcome { return dry(t, 0, 0, m, "") }},
		}, "y\n", "n\n", dryRig, run)
	}
}
