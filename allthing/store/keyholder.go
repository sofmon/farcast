package store

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The keyholder's data path, mirrored from datasphere/keyholder: the modules
// mirror shapes and do not import each other. A test asserts that the two
// agree.
//
// A key travels in a header, base64, because its exact bytes are what the
// object is found by and a URL path would be cleaned on the way.
const (
	headerKey    = "X-Farcast-Key"
	headerPrefix = "X-Farcast-Prefix"
	headerScope  = "X-Farcast-Scope"
	headerCode   = "X-Farcast-Code"

	pathObject = "/v1/object"
	pathList   = "/v1/list"
	pathState  = "/v1/state"

	codeSealed    = "sealed"
	codeNotFound  = "not-found"
	codeIntegrity = "integrity"

	// phaseUnsealed is the one phase in which the keyholder serves.
	phaseUnsealed = "unsealed"

	// What a key may be. The keyholder refuses any other.
	maxKeyBytes    = 1024
	maxKeySegments = 30
)

// MaxObjectBytes is the largest object this client writes, and the largest
// answer it reads. The keyholder takes 64 MiB. The longest thing AllThing keeps
// is an answer, which is at most 16 MiB (../docs/wire.md), and one more leaves
// room for what is recorded beside it. The gateway holds each object whole in a
// small Pod, so a longer one, which AllThing never wrote, must not be read in.
const MaxObjectBytes = 17 << 20

const (
	// callTimeout bounds one call, its answer included, as the Go SDK's does.
	callTimeout = 30 * time.Second
	// dialTimeout is short because a Service with no ready Pod behind it may
	// drop packets rather than refuse them, and that is what a sealed instance
	// looks like. The question to the status port comes after it.
	dialTimeout = 5 * time.Second
	// statusTimeout bounds that question.
	statusTimeout = 5 * time.Second
)

// KeyholderConfig says where storage is, and who asks.
type KeyholderConfig struct {
	// DataURL is the keyholder's data path, https://host:port. StatusURL is its
	// status port, http://host:port: plain and unauthenticated, because it has
	// to answer while storage is sealed.
	DataURL   string
	StatusURL string

	// Instance names the keyholder this client accepts,
	// <instance>.datasphered.farcast, whatever address it was reached at.
	Instance string

	// CACertPEM is the instance's CA. The client leaf is AllThing's own,
	// farcast://<instance>/system/allthing.
	CACertPEM     []byte
	ClientCertPEM []byte
	ClientKeyPEM  []byte
}

// Keyholder is AllThing's scope over the keyholder's data path. It is safe for
// concurrent use.
//
// An error from Put or Delete does not say that nothing happened: a connection
// can break after the keyholder has done the work, and storage can seal in that
// moment. Both may be done again without harm.
type Keyholder struct {
	data   string
	status string
	http   *http.Client
}

var _ Objects = (*Keyholder)(nil)

// NewKeyholder checks the configuration and returns a client. It calls nobody.
func NewKeyholder(cfg KeyholderConfig) (*Keyholder, error) {
	data, err := origin(cfg.DataURL, "https")
	if err != nil {
		return nil, fmt.Errorf("store: the storage URL %w", err)
	}
	status, err := origin(cfg.StatusURL, "http")
	if err != nil {
		return nil, fmt.Errorf("store: the storage status URL %w", err)
	}
	if cfg.Instance == "" {
		return nil, errors.New("store: the instance's name is required; the keyholder is verified by it")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(cfg.CACertPEM) {
		return nil, errors.New("store: the instance CA holds no certificate, so the keyholder cannot be verified")
	}
	leaf, err := tls.X509KeyPair(cfg.ClientCertPEM, cfg.ClientKeyPEM)
	if err != nil {
		// Without the cause: this function is handed a private key, and a
		// malformed one must not reach a log.
		return nil, errors.New("store: the client certificate and key are not a valid pair")
	}
	return &Keyholder{
		data:   data,
		status: status,
		http: &http.Client{
			// A redirect would take AllThing's requests to a host nobody
			// configured. It is returned as the answer it is, and refused.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			// Proxy stays nil, so no environment variable can put a third
			// party on this path.
			Transport: &http.Transport{
				DialContext: (&net.Dialer{Timeout: dialTimeout}).DialContext,
				TLSClientConfig: &tls.Config{
					MinVersion:   tls.VersionTLS13,
					MaxVersion:   tls.VersionTLS13,
					RootCAs:      pool,
					ServerName:   cfg.Instance + ".datasphered.farcast",
					Certificates: []tls.Certificate{leaf},
				},
				TLSHandshakeTimeout: dialTimeout,
				// Connections are kept, because a listing is followed by a read
				// of each object it names. The default keeps two.
				MaxIdleConnsPerHost: 8,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}, nil
}

// origin reads a URL that may name a scheme, a host and a port, and nothing
// else. The refusal completes a sentence.
func origin(raw, scheme string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != scheme || u.Hostname() == "" || u.User != nil ||
		strings.TrimSuffix(raw, "/") != scheme+"://"+u.Host {
		return "", fmt.Errorf("must be %s://host:port and nothing more", scheme)
	}
	return scheme + "://" + u.Host, nil
}

// Get reads one object whole. One longer than MaxObjectBytes is ErrDamaged: it
// is there, and reading it again will not help.
func (k *Keyholder) Get(ctx context.Context, key string) ([]byte, error) {
	if err := checkKey("get", key, key); err != nil {
		return nil, err
	}
	data, whole, err := k.call(ctx, "get", http.MethodGet, pathObject, headerKey, key, nil)
	if err != nil {
		return nil, err
	}
	if !whole {
		return nil, fmt.Errorf("%w: it is longer than %d bytes, so AllThing did not write it", ErrDamaged, MaxObjectBytes)
	}
	return data, nil
}

// Put writes one object whole. It refuses one that Get would.
func (k *Keyholder) Put(ctx context.Context, key string, data []byte) error {
	if err := checkKey("put", key, key); err != nil {
		return err
	}
	if len(data) > MaxObjectBytes {
		return fmt.Errorf("store: put: an object may have at most %d bytes, and this one has %d", MaxObjectBytes, len(data))
	}
	_, _, err := k.call(ctx, "put", http.MethodPut, pathObject, headerKey, key, data)
	return err
}

// Delete removes one object.
func (k *Keyholder) Delete(ctx context.Context, key string) error {
	if err := checkKey("delete", key, key); err != nil {
		return err
	}
	_, _, err := k.call(ctx, "delete", http.MethodDelete, pathObject, headerKey, key, nil)
	return err
}

// List gives every key that begins with prefix, or an error. The keyholder does
// not say which object it could not name, so one that is damaged fails the
// whole listing with ErrDamaged. Nothing here answers "no objects" when the
// truth is "could not look".
func (k *Keyholder) List(ctx context.Context, prefix string) ([]string, error) {
	// A prefix may end in a slash and a key may not. The other rules hold for
	// both: a prefix that breaks one begins no key, and would list nothing.
	if err := checkKey("list", prefix, strings.TrimSuffix(prefix, "/")); err != nil {
		return nil, err
	}
	body, whole, err := k.call(ctx, "list", http.MethodGet, pathList, headerPrefix, prefix, nil)
	if err != nil {
		return nil, err
	}
	if !whole {
		return nil, fmt.Errorf("store: list: the listing is longer than %d bytes; ask for a narrower prefix", MaxObjectBytes)
	}
	var out struct {
		Keys []string `json:"keys"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Keys == nil {
		return nil, errors.New("store: list: the keyholder's listing cannot be understood")
	}
	return out.Keys, nil
}

// checkKey refuses, before anything is sent, what is not AllThing's and what
// the keyholder would refuse as malformed: asked is what the caller gave, and
// key the part of it a key's rules apply to. The reason names the rule and
// never the key, which holds the names of an application and a task.
func checkKey(op, asked, key string) error {
	segments := strings.Split(key, "/")
	rule := ""
	switch {
	case !strings.HasPrefix(asked, Prefix):
		rule = "must begin with " + Prefix
	case !utf8.ValidString(key):
		rule = "must be UTF-8"
	case len(key) > maxKeyBytes:
		rule = fmt.Sprintf("may have at most %d bytes", maxKeyBytes)
	case len(segments) > maxKeySegments:
		rule = fmt.Sprintf("may have at most %d segments", maxKeySegments)
	case slices.Contains(segments, ""):
		rule = "must not have an empty segment"
	default:
		return nil
	}
	return fmt.Errorf("store: %s: a key %s", op, rule)
}

// call makes one request and returns the answer's body. whole is false when the
// body is longer than MaxObjectBytes, and then nothing of it is returned.
func (k *Keyholder) call(ctx context.Context, op, method, path, header, value string, body []byte) (answer []byte, whole bool, err error) {
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, method, k.data+path, bytes.NewReader(body))
	if err != nil {
		return nil, false, fmt.Errorf("store: %s: the request could not be made", op)
	}
	req.Header.Set(header, base64.StdEncoding.EncodeToString([]byte(value)))
	req.Header.Set(headerScope, Scope)
	// Every call may be made twice without harm, so one that meets a kept
	// connection the keyholder has since closed is sent again on a new one.
	// net/http reads this empty entry and does not send it.
	req.Header["Idempotency-Key"] = nil

	resp, err := k.http.Do(req)
	if err != nil {
		return nil, false, k.explain(ctx, op, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return nil, false, k.refusal(op, resp)
	}
	answer, err = io.ReadAll(io.LimitReader(resp.Body, MaxObjectBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, fmt.Errorf("store: %s: %w", op, ctx.Err())
		}
		return nil, false, fmt.Errorf("store: %s: the keyholder's answer broke off", op)
	}
	if len(answer) > MaxObjectBytes {
		return nil, false, nil
	}
	return answer, true, nil
}

// refusal reads the keyholder's code, which decides, and not the HTTP status:
// several conditions share one. The message beside it is not repeated.
func (k *Keyholder) refusal(op string, resp *http.Response) error {
	// Read to its end first: an answer closed before that gives its connection
	// back only some time after, too late for the next call to use it, and for
	// CloseIdleConnections to close it.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	code := resp.Header.Get(headerCode)
	switch code {
	case codeSealed:
		// This connection leads to a replica that is sealed, and the other may
		// be serving. The next call goes to whichever is ready.
		k.http.CloseIdleConnections()
		return ErrSealed
	case codeNotFound:
		return ErrNotFound
	case codeIntegrity:
		return ErrDamaged
	case "":
		return fmt.Errorf("store: %s: the keyholder answered %d without a code; its log says why", op, resp.StatusCode)
	}
	if !isCode(code) {
		code = "a code that is not one"
	}
	return fmt.Errorf("store: %s: the keyholder refused: %s (%d)", op, code, resp.StatusCode)
}

// isCode reports whether s has the shape of a wire code. Anything else is not
// repeated: no key has this shape, because every key has a slash.
func isCode(s string) bool {
	return len(s) <= 32 && strings.Trim(s, "abcdefghijklmnopqrstuvwxyz-") == ""
}

// explain says what it means that the data path did not answer.
//
// Its Service sends only to replicas that are unsealed. With all of them sealed
// there is nobody to connect to, so a seal arrives here and not as an answer.
// The status port is asked, as the Go SDK asks it, and its word is used for
// this one distinction: it is not authenticated.
func (k *Keyholder) explain(ctx context.Context, op string, cause error) error {
	if ctx.Err() != nil {
		// The caller stopped waiting, which says nothing about storage.
		return fmt.Errorf("store: %s: %w", op, ctx.Err())
	}
	if k.sealed(ctx) {
		return ErrSealed
	}
	return fmt.Errorf("store: %s: the keyholder did not answer: %s", op, transportCause(cause))
}

// sealed asks the status port. A phase this build does not know counts as
// sealed; no answer, or one that is not a state, does not.
func (k *Keyholder) sealed(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.status+pathState, nil)
	if err != nil {
		return false
	}
	resp, err := k.http.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var state struct {
		Phase string `json:"phase"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&state); err != nil {
		return false
	}
	return state.Phase != phaseUnsealed
}

// transportCause says why a connection failed, in words that cannot hold
// anything that was sent or answered. The two kinds repeated here speak of
// addresses, names and certificates. net/http's own errors can quote what the
// other side sent, so they are not.
func transportCause(err error) string {
	var (
		verify  *tls.CertificateVerificationError
		op      *net.OpError
		timeout net.Error
	)
	switch {
	case errors.As(err, &verify):
		return verify.Error()
	case errors.As(err, &op):
		return op.Error()
	case errors.As(err, &timeout) && timeout.Timeout():
		return "it took too long"
	default:
		return "the connection broke"
	}
}
