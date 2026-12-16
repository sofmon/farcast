package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// ADR 0024 M3b.11, builder A: the fixtures the reader's storage reads are
// tested with. No failure message here quotes a path, an email, a key or a
// drawn ID, and no test reaches the GCS adapter: every record a session
// opens names a journaled fake registered for the test.

// grantReaderOn records, for instance name in dir, a reader on the
// uploaded-key route that 'reader grant' verified (as grantedReader does),
// its key beside it, and the record's registry and bucket granted to it as
// res names them (config.Reader's Repository and Bucket): the registry the
// record names for resourceRepository, its bucket for resourceBucket. A
// resource res does not name is recorded as not granted.
func grantReaderOn(t *testing.T, dir config.Dir, name string, res ...readerResource) {
	t.Helper()
	if _, err := dir.UpdateInstanceMetadata(name, func(m *config.InstanceMetadata) error {
		if m.Identity == nil {
			m.Identity = fallbackIdentity()
		}
		m.Identity.SetRoute(config.RoleReader, config.RouteUploadedKey)
		rd := &config.Reader{Email: readerEmail(name, m.Project), KeyID: readerTestKeyID, GrantedAt: readerGrantedAt, Scope: readerScopeMetered}
		if slices.Contains(res, resourceRepository) {
			rd.Repository = registryPrefix(m)
		}
		if slices.Contains(res, resourceBucket) && m.Storage != nil {
			rd.Bucket = m.Storage.Bucket
		}
		m.Reader = rd
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
	if err := dir.SaveReaderKey(name, []byte("not read"), []byte("not read")); err != nil {
		stepFailed(t, "dir.SaveReaderKey", err)
	}
}

// m3b11Tokens is the token source the storage token seam answers in these
// tests (m3b11TokensFor): it names the identity, the kind and the consent's
// kind of the role source it was resolved from, so a session opened with it
// says whose it is.
type m3b11Tokens struct {
	id      kube.Identity
	kind    roleSourceKind
	consent devicekey.ConsentKind
}

func (m3b11Tokens) Token(context.Context) (string, time.Time, error) {
	return "stand-in", time.Now().Add(time.Hour), nil
}

// String is the session's name in a journal: its identity, its kind and its
// consent's kind.
func (k m3b11Tokens) String() string {
	return fmt.Sprintf("%s/%s/%d", k.id, k.kind, k.consent)
}

// m3b11Resolution is one resolution of the storage token seam: the
// stand-in it answered, its scopes, and how many answer bytes had been read
// then.
type m3b11Resolution struct {
	Tokens   m3b11Tokens
	Scopes   kube.Scopes
	Answered int
}

// m3b11TokenJournal is every resolution m3b11TokensFor's seam saw.
type m3b11TokenJournal struct {
	mu   sync.Mutex
	seen []m3b11Resolution
}

// Resolutions is a copy of what the seam saw, in order.
func (j *m3b11TokenJournal) Resolutions() []m3b11Resolution {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.seen)
}

// Identities is the identity of each resolution, in order.
func (j *m3b11TokenJournal) Identities() []kube.Identity {
	var out []kube.Identity
	for _, r := range j.Resolutions() {
		out = append(out, r.Tokens.id)
	}
	return out
}

// m3b11TokensFor sets storageTokensDefault, for the rest of the test, to
// journal each resolution, with answered's count when it is not nil, tell
// each of also of it, and answer it with m3b11Tokens naming the source's
// identity (src.Identity), kind and consent; nothing is resolved for real,
// so no fixture key reaches kube.TokenSourceFor. A writer's source whose
// consent is not given is journaled and refused.
func m3b11TokensFor(t *testing.T, answered func() int, also ...func(m3b11Resolution)) *m3b11TokenJournal {
	t.Helper()
	j := &m3b11TokenJournal{}
	prev := storageTokensDefault
	storageTokensDefault = func(src roleSource) (datasphere.TokenSource, error) {
		r := m3b11Resolution{Tokens: m3b11Tokens{id: src.Identity(), kind: src.Kind(), consent: src.Consent().Kind()}, Scopes: src.scopes()}
		if answered != nil {
			r.Answered = answered()
		}
		j.mu.Lock()
		j.seen = append(j.seen, r)
		j.mu.Unlock()
		for _, tell := range also {
			tell(r)
		}
		if src.Kind() == sourceWriter && !src.Consent().Given() {
			return nil, fmt.Errorf("test: the storage writer was resolved as %s, with no consent given", r.Tokens)
		}
		return r.Tokens, nil
	}
	t.Cleanup(func() { storageTokensDefault = prev })
	return j
}

// m3b11Call is one call a session made of the bucket: the session's
// identity, its token's name, the call, and how many answer bytes had been
// read then.
type m3b11Call struct {
	ID       kube.Identity
	Session  string
	Op       string
	Answered int
}

// m3b11Cloud journals each call every session makes of one in-memory
// provider, under the identity of the session's token source (m3b11Tokens);
// a session opened with any other token source is the fixture's, kube's
// zero identity, and is journaled apart. When denyReader is set, a reader's
// session is refused at the call it names ("Validate" or "List") with
// datasphere.ErrPermissionDenied, as a reader whose grant is lost is.
type m3b11Cloud struct {
	inner    datasphere.Provider
	answered func() int

	mu         sync.Mutex
	calls      []m3b11Call
	denyReader string
	opened     []m3b11Tokens
}

// errM3b11Denied is a reader's refusal at Google, as m3b11Cloud answers it.
var errM3b11Denied = fmt.Errorf("cloud API error 403 PERMISSION_DENIED: the reader may not read the bucket (%w)", datasphere.ErrPermissionDenied)

// note journals a call of session's and reports whether it is refused.
func (c *m3b11Cloud) note(s *m3b11Session, op string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := 0
	if c.answered != nil {
		a = c.answered()
	}
	c.calls = append(c.calls, m3b11Call{ID: s.tokens.id, Session: s.name, Op: op, Answered: a})
	if s.tokens.id == kube.Reader && c.denyReader == op {
		return errM3b11Denied
	}
	return nil
}

// seen is every call a command's session made so far, the fixture's aside.
func (c *m3b11Cloud) seen() []m3b11Call {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []m3b11Call
	for _, call := range c.calls {
		if call.Session != m3b10dFixture {
			out = append(out, call)
		}
	}
	return out
}

// by is every call the identity's sessions made so far.
func (c *m3b11Cloud) by(id kube.Identity) []m3b11Call {
	var out []m3b11Call
	for _, call := range c.seen() {
		if call.ID == id {
			out = append(out, call)
		}
	}
	return out
}

// ops is every call of op a command's session made so far.
func (c *m3b11Cloud) ops(op string) []m3b11Call {
	var out []m3b11Call
	for _, call := range c.seen() {
		if call.Op == op {
			out = append(out, call)
		}
	}
	return out
}

// sessions is the token of each session a command opened so far, in order.
func (c *m3b11Cloud) sessions() []m3b11Tokens {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.opened)
}

// m3b11Session is the provider as one session sees it.
type m3b11Session struct {
	datasphere.Provider
	cloud  *m3b11Cloud
	name   string
	tokens m3b11Tokens
}

func (s *m3b11Session) Validate(ctx context.Context, ref datasphere.BucketRef) error {
	if err := s.cloud.note(s, "Validate"); err != nil {
		return err
	}
	return s.Provider.Validate(ctx, ref)
}

func (s *m3b11Session) EnsureBucket(ctx context.Context, spec datasphere.BucketSpec) (*datasphere.Bucket, error) {
	if err := s.cloud.note(s, "EnsureBucket"); err != nil {
		return nil, err
	}
	return s.Provider.EnsureBucket(ctx, spec)
}

func (s *m3b11Session) DeleteBucket(ctx context.Context, ref datasphere.BucketRef) error {
	if err := s.cloud.note(s, "DeleteBucket"); err != nil {
		return err
	}
	return s.Provider.DeleteBucket(ctx, ref)
}

func (s *m3b11Session) Put(ctx context.Context, bucket string, obj datasphere.Object) error {
	if err := s.cloud.note(s, "Put"); err != nil {
		return err
	}
	return s.Provider.Put(ctx, bucket, obj)
}

func (s *m3b11Session) Get(ctx context.Context, bucket, name string) (*datasphere.Object, error) {
	if err := s.cloud.note(s, "Get"); err != nil {
		return nil, err
	}
	return s.Provider.Get(ctx, bucket, name)
}

func (s *m3b11Session) List(ctx context.Context, bucket, prefix string) ([]datasphere.ObjectInfo, error) {
	if err := s.cloud.note(s, "List"); err != nil {
		return nil, err
	}
	return s.Provider.List(ctx, bucket, prefix)
}

func (s *m3b11Session) Delete(ctx context.Context, bucket, name string) error {
	if err := s.cloud.note(s, "Delete"); err != nil {
		return err
	}
	return s.Provider.Delete(ctx, bucket, name)
}

func (s *m3b11Session) PutStream(ctx context.Context, bucket string, obj datasphere.StreamObject) error {
	if err := s.cloud.note(s, "PutStream"); err != nil {
		return err
	}
	return s.Provider.PutStream(ctx, bucket, obj)
}

func (s *m3b11Session) GetStream(ctx context.Context, bucket, name string, offset, length int64) (io.ReadCloser, error) {
	if err := s.cloud.note(s, "GetStream"); err != nil {
		return nil, err
	}
	return s.Provider.GetStream(ctx, bucket, name, offset, length)
}

// m3b11CloudFor registers, under a name unique to the test, a provider
// whose factory hands each session a view of inner named by the session's
// token source (m3b11Tokens; any other is the fixture's), and records it as
// name's storage provider in dir. Each call is journaled with answered's
// count when it is not nil.
func m3b11CloudFor(t *testing.T, dir config.Dir, name string, inner datasphere.Provider, answered func() int) *m3b11Cloud {
	t.Helper()
	c := &m3b11Cloud{inner: inner, answered: answered}
	provider := fmt.Sprintf("m3b11-cloud-%d", dataCloudSeq.Add(1))
	datasphere.Register(provider, func(cfg datasphere.Config) (datasphere.Provider, error) {
		tok, ok := cfg.Tokens.(m3b11Tokens)
		if !ok {
			return &m3b11Session{Provider: c.inner, cloud: c, name: m3b10dFixture}, nil
		}
		c.mu.Lock()
		c.opened = append(c.opened, tok)
		c.mu.Unlock()
		return &m3b11Session{Provider: c.inner, cloud: c, name: tok.String(), tokens: tok}, nil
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
