package cli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// The README's table of error kinds is the contract; this list is the code's.
// They are held to each other, so a kind cannot ship undocumented, and a
// documented one cannot be dropped.
func TestTheREADMEDocumentsEveryErrorKind(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(raw)
	start := strings.Index(readme, "### Error kinds")
	if start < 0 {
		t.Fatal("the README has no Error kinds section")
	}
	section := readme[start:]
	if end := strings.Index(section[len("### Error kinds"):], "\n### "); end > 0 {
		section = section[:end+len("### Error kinds")]
	}
	var documented []string
	for _, line := range strings.Split(section, "\n") {
		if strings.HasPrefix(line, "| `") {
			documented = append(documented, strings.Trim(strings.SplitN(line, "|", 3)[1], " `"))
		}
	}
	if fmt.Sprint(documented) != fmt.Sprint(errorKinds) {
		t.Errorf("the README documents %v\nthe code has         %v", documented, errorKinds)
	}
	if strings.Contains(section, "| `usage`") {
		t.Error("usage is not a kind: exit 2 has no envelope")
	}
}

// Every command that loads an instance record that is not there reports
// not_found — inferred by the router, since none of them named it.
func TestAMissingRecordIsNotFoundForEveryCommand(t *testing.T) {
	dir := vectorConfigDir(t)
	for _, args := range [][]string{{"ps", "nowhere"}, {"costs", "nowhere"}, {"usage", "nowhere"}, {"world", "nowhere"}} {
		out, code := runRouter(t, append([]string{"--config", dir.Path(), "-o", "json"}, args...)...)
		var env struct {
			Error struct {
				Kind string `json:"kind"`
				Code int    `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(out, &env); err != nil {
			t.Fatalf("%v: not an envelope: %v\n%s", args, err, out)
		}
		if env.Error.Kind != kindNotFound || env.Error.Code != code || code != 1 {
			t.Errorf("%v: kind %q code %d exit %d", args, env.Error.Kind, env.Error.Code, code)
		}
	}
}

// Exit 2 has no envelope, in JSON mode as in human mode.
func TestUsageErrorsHaveNoEnvelope(t *testing.T) {
	dir := vectorConfigDir(t)
	for _, args := range [][]string{{"world"}, {"world", "--no-such-flag", "x"}, {"frobnicate"}, {"instances", "extra"}} {
		out, code := runRouter(t, append([]string{"--config", dir.Path(), "-o", "json"}, args...)...)
		if code != 2 || len(out) != 0 {
			t.Errorf("%v: exit %d, stdout %q; want exit 2 and nothing on stdout", args, code, out)
		}
	}
}

func TestKindsAreFoundThroughWrapping(t *testing.T) {
	err := fmt.Errorf("outer: %w", withKind(kindTimeout, errors.New("inner")))
	if kindOf(err) != kindTimeout || err.Error() != "outer: inner" {
		t.Errorf("kind %q, text %q", kindOf(err), err)
	}
	if kindOf(errors.New("plain")) != kindInternal || withKind(kindTimeout, nil) != nil {
		t.Error("a plain error is internal, and a nil one stays nil")
	}
	// A named kind is never overridden by the router's inference.
	named := withKind(kindRecordUnreadable, fmt.Errorf("x: %w", config.ErrNoInstanceRecord))
	if kindOf(classified(named)) != kindRecordUnreadable {
		t.Error("the router overrode a kind a command named")
	}
	// Nor is either kind of install's cluster: a create stopped at its bound
	// is create_unfinished though the call the bound cut short ends as a
	// deadline does, which alone is a timeout; and a cluster install cannot
	// finish is cluster_failed, and one that is another's cluster_foreign,
	// though what found it is a rejection.
	for _, row := range []struct {
		kind, alone string
		cause       error
	}{
		{kindCreateUnfinished, kindTimeout, context.DeadlineExceeded},
		{kindClusterFailed, kindClusterRejected, &kube.APIError{Method: "GET", Path: "/x", Status: kube.Status{Status: tkube.Status{Code: http.StatusConflict}}}},
		{kindClusterForeign, kindClusterRejected, &kube.APIError{Method: "GET", Path: "/x", Status: kube.Status{Status: tkube.Status{Code: http.StatusConflict}}}},
	} {
		cause := fmt.Errorf("x: %w", row.cause)
		if got := kindOf(classified(cause)); got != row.alone {
			t.Errorf("%v alone is %q, want %q; the row proves nothing", cause, got, row.alone)
		}
		if got := kindOf(classified(withKind(row.kind, cause))); got != row.kind {
			t.Errorf("the router made %q of an error named %q", got, row.kind)
		}
	}
}

// ADR 0024 M3b.2 and M3b.7: the refusals of the installer's key that a
// command does not kind itself, because a package beneath the cli makes
// them, are credential_missing, the kind the cli's own refusals of the key
// name, wherever they are wrapped: config's refusal of a blank key, and
// storage.Open's refusals of a read with the reader on any route but the
// uploaded-key route and the certificate route (storage.ErrReaderRoute,
// ADR 0024 M3b.11) and of the writer on any route but the certificate route
// and the Google-made-key route, or of a record that names none
// (storage.ErrWriterRoute). Kinding changes none's text.
func TestTheInstallerKeysRefusalsBeneathTheCLIAreCredentialMissing(t *testing.T) {
	for _, row := range []struct {
		name string
		err  error
	}{
		{"a blank key", fmt.Errorf("load credentials for %q: %w", "atlas", config.ErrNoServiceAccountKey)},
		{"storage.Open's read on another reader route", fmt.Errorf("x: %w", storage.ErrReaderRoute)},
		{"storage.Open's own wrapping of another reader route", fmt.Errorf("instance %q's %w", "atlas", storage.ErrReaderRoute)},
		{"storage.Open on another writer route", fmt.Errorf("x: %w", storage.ErrWriterRoute)},
		{"storage.Open's own wrapping of another writer route", fmt.Errorf("instance %q's %w", "atlas", storage.ErrWriterRoute)},
		{"storage.Open's refusal, wrapped twice", fmt.Errorf("storage: %w", fmt.Errorf("instance %q's %w", "atlas", storage.ErrWriterRoute))},
		// ADR 0024 M3b.11: the cli's own refusal of a reader not granted the
		// bucket it reads.
		{"the storage read's refusal of a reader not granted the bucket",
			fmt.Errorf("x: %w", refuse(errCredentialMissing, msgReaderResourceUngranted, "atlas", "gs://farcast-atlas-0badc0de", "run 'farcast reader grant atlas'"))},
	} {
		t.Run(row.name, func(t *testing.T) {
			got := classified(row.err)
			if kindOf(got) != kindCredentialMissing {
				t.Errorf("classified's kind = %q, want %q", kindOf(got), kindCredentialMissing)
			}
			if got.Error() != row.err.Error() {
				t.Error("classifying changed the error's text")
			}
		})
	}
	// storage.Open's refusals of its own options (ADR 0024 M3b.10) are
	// farcast's bug, kinded internal like any error nothing names.
	for _, err := range []error{storage.ErrNoTokens, storage.ErrNoRole, storage.ErrMintNeedsWriter} {
		if got := kindOf(classified(fmt.Errorf("x: %w", err))); got != kindInternal {
			t.Errorf("classified kinds %q as %q; want %q", err, got, kindInternal)
		}
	}
}

// The costs report reads the same checkpoint the same way, and its version
// refusal now carries the kind world reports.
func TestCostsAndWorldShareTheCheckpointReader(t *testing.T) {
	_, _, err := decodeCheckpoint(`{"version":99}`)
	if kindOf(err) != kindVersionSkew || !strings.Contains(err.Error(), "ledger version 99 and this build reads versions 1 to 2") {
		t.Errorf("version: %v (%s)", err, kindOf(err))
	}
	if _, _, err := decodeCheckpoint(`not json`); kindOf(err) != kindDocumentUnreadable || !strings.HasPrefix(err.Error(), "decode the kernel's ledger") {
		t.Errorf("garbage: %v (%s)", err, kindOf(err))
	}
	if got := notMeteredFacts(); len(got) != 5 || !strings.Contains(got[3], "$37/month") {
		t.Errorf("not metered: %q", got)
	}
}

// Design §8.1, mutation 61, and A37-6, mutation 196: a kind once shipped
// keeps its meaning, so the six retired (five at M2, not_migrated at M2.9a)
// are never emitted again and never reused. No
// kind in errorKinds is one of them, and no kind* constant in kinds.go holds
// one, read from the source so a constant added outside errorKinds is caught
// too.
func TestRetiredKindsAreNeverReused(t *testing.T) {
	if want := []string{"kubectl_missing", "kubectl_failed", "gcloud_mismatch", "gcloud_signed_out", "auth_tool_missing", "not_migrated"}; !slices.Equal(retiredKinds, want) {
		t.Errorf("retiredKinds = %q, want %q", retiredKinds, want)
	}
	for _, k := range errorKinds {
		if slices.Contains(retiredKinds, k) {
			t.Errorf("errorKinds holds the retired kind %q", k)
		}
	}
	if len(errorKinds) != 32 {
		t.Errorf("errorKinds holds %d kinds, want the 32 since cluster_foreign of 2026-12-30", len(errorKinds))
	}
	f, err := parser.ParseFile(token.NewFileSet(), "kinds.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	consts := 0
	ast.Inspect(f, func(n ast.Node) bool {
		decl, ok := n.(*ast.GenDecl)
		if !ok || decl.Tok != token.CONST {
			return true
		}
		for _, spec := range decl.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "kind") || i >= len(vs.Values) {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue // kindInternal = output.KindInternal
				}
				v, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				consts++
				if slices.Contains(retiredKinds, v) {
					t.Errorf("the constant %s holds the retired kind %q", name.Name, v)
				}
			}
		}
		return false
	})
	if consts < 19 {
		t.Fatalf("read %d kind constants from kinds.go; the walk proves nothing", consts)
	}
}

// Design §8.1 and A18-9: every row of clusterKind's mapping, from wrapped
// errors, from the refusal type openCluster returns, and from what kube's
// own client returns against kubetest; in its order, and through classified,
// which gives an envelope its kind.
func TestClusterKindIsFoundByErrorsIs(t *testing.T) {
	apiError := func(code int, status bool) error {
		return fmt.Errorf("read: %w", &kube.APIError{Method: "GET", Path: "/api/v1/namespaces/farcast-system/configmaps/x",
			Status: kube.Status{Status: tkube.Status{Code: code}}, KubernetesStatus: status})
	}
	for _, row := range []struct {
		name string
		err  error
		want string
	}{
		{"a context that ended", fmt.Errorf("kube: GET x: %w", context.DeadlineExceeded), kindTimeout},
		{"a wait that ran out", fmt.Errorf("deployment a/b: %w", kube.ErrTimedOut), kindTimeout},
		{"an attempt past its deadline, which is unreachable too", errors.Join(kube.ErrUnreachable, context.DeadlineExceeded), kindTimeout},
		{"a refusal of the reader", refuse(errCredentialMissing, "instance %q has no reader identity", "atlas"), kindCredentialMissing},
		{"a key that is not one", fmt.Errorf("x: %w", kube.ErrCredentialInvalid), kindCredentialMissing},
		{"an environment that would print a secret", fmt.Errorf("x: %w", kube.ErrUnsafeEnvironment), kindUnsafeEnvironment},
		{"that environment, before the endpoint", errors.Join(kube.ErrEndpointRefused, kube.ErrUnsafeEnvironment), kindUnsafeEnvironment},
		{"no endpoint", refuse(kube.ErrEndpointRefused, "instance %q records no cluster endpoint", "atlas"), kindEndpointRefused},
		{"a mint refused", fmt.Errorf("x: %w", kube.ErrTokenRefused), kindCredentialRefused},
		// ADR 0024 M3b.12: an anchor on this machine that has expired.
		{"an expired anchor", refuse(errCredentialExpired, "instance %q's reader anchor has expired", "atlas"), kindCredentialExpired},
		{"an expired anchor beside a mint refused", errors.Join(refuse(errCredentialExpired, "x"), kube.ErrTokenRefused), kindCredentialRefused},
		{"nothing answered", fmt.Errorf("x: %w", kube.ErrUnreachable), kindClusterUnreachable},
		{"a token refused", apiError(http.StatusUnauthorized, true), kindUnauthorized},
		{"tkube's unauthorized", fmt.Errorf("x: %w", tkube.ErrUnauthorized), kindUnauthorized},
		{"RBAC's refusal", apiError(http.StatusForbidden, true), kindForbidden},
		{"the endpoint's refusal", apiError(http.StatusForbidden, false), kindForbidden},
		// Mutation O11: a chain holding a 401 and a 403, as logs' joined
		// namespace failures can when two namespaces answer differently in
		// one run, is unauthorized, whatever came first (§8.1's order).
		{"a 401 joined before a 403", errors.Join(apiError(http.StatusUnauthorized, true), apiError(http.StatusForbidden, true)), kindUnauthorized},
		{"a 403 joined before a 401", errors.Join(apiError(http.StatusForbidden, true), apiError(http.StatusUnauthorized, true)), kindUnauthorized},
		{"namespaces that answered 403 and 401", namespaceErrors{fmt.Errorf("a: %w", apiError(http.StatusForbidden, true)), fmt.Errorf("b: %w", apiError(http.StatusUnauthorized, true))}, kindUnauthorized},
		{"a document that does not read", fmt.Errorf("x: %w", kube.ErrUnreadable), kindDocumentUnreadable},
		{"a stalled rollout", fmt.Errorf("x: %w", kube.ErrRolloutStalled), kindRolloutStalled},
		{"a document farcast refused", fmt.Errorf("x: %w", kube.ErrRefusedDocument), kindInternal},
		// ADR 0024 M3b.6: an IAM refusal with no status is no 401 or 403.
		{"an IAM refusal that carries no status", fmt.Errorf("x: %w", kube.ErrIAMRefused), kindClusterRejected},
		{"a 500", apiError(http.StatusInternalServerError, true), kindClusterRejected},
		{"a 404", apiError(http.StatusNotFound, true), kindClusterRejected},
		{"a 409", apiError(http.StatusConflict, true), kindClusterRejected},
		{"a 429", apiError(http.StatusTooManyRequests, true), kindClusterRejected},
		{"a kind a command named", withKind(kindVersionSkew, errors.New("x")), kindVersionSkew},
		{"a sentinel under a named kind", withKind(kindNotConnected, refuse(kube.ErrEndpointRefused, "x")), kindEndpointRefused},
		{"anything else", errors.New("plain"), ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := clusterKind(row.err); got != row.want {
				t.Errorf("clusterKind = %q, want %q", got, row.want)
			}
			var k interface{ ErrorKind() string }
			if errors.As(row.err, &k) {
				return // classified honours a kind a command named
			}
			want := row.want
			if want == "" {
				want = kindInternal
			}
			if got := kindOf(classified(row.err)); got != want {
				t.Errorf("classified's kind = %q, want %q", got, want)
			}
			if classified(row.err).Error() != row.err.Error() {
				t.Error("classifying changed the error's text")
			}
		})
	}

	// And what kube itself returns, read through openCluster as the reader.
	read := func(t *testing.T, opts ...kubetest.Option) (*kubetest.Server, func() error) {
		t.Helper()
		s := kubetest.New(t, opts...)
		dir, meta := readerInstance(t, s, "atlas", true)
		cl, err := openCluster(clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader})
		if err != nil {
			t.Fatal(err)
		}
		return s, func() error {
			_, _, err := cl.ConfigMapValue(t.Context(), "farcast-system", "technocore-checkpoint", "checkpoint.json")
			return err
		}
	}
	const path = "/api/v1/namespaces/farcast-system/configmaps/technocore-checkpoint"
	for _, row := range []struct {
		name string
		fail func(s *kubetest.Server)
		opts []kubetest.Option
		want string
	}{
		{"403", func(s *kubetest.Server) { s.Fail(http.MethodGet, path, http.StatusForbidden, kube.Status{}) }, nil, kindForbidden},
		{"401 after a fresh token", func(s *kubetest.Server) {
			s.Fail(http.MethodGet, path, http.StatusUnauthorized, kube.Status{})
			s.Fail(http.MethodGet, path, http.StatusUnauthorized, kube.Status{})
		}, nil, kindUnauthorized},
		{"500", func(s *kubetest.Server) { s.Fail(http.MethodGet, path, http.StatusInternalServerError, kube.Status{}) }, nil, kindClusterRejected},
		{"a mint refused", nil, []kubetest.Option{kubetest.WithTokenAnswer(func(string) (int, []byte, bool) {
			return http.StatusBadRequest, []byte(`{"error":"invalid_grant"}`), true
		})}, kindCredentialRefused},
		{"a server that is gone", func(s *kubetest.Server) { s.Close() }, nil, kindClusterUnreachable},
	} {
		t.Run("kube/"+row.name, func(t *testing.T) {
			s, call := read(t, row.opts...)
			if row.fail != nil {
				row.fail(s)
			}
			err := call()
			if got := clusterKind(err); got != row.want {
				t.Errorf("clusterKind(%v) = %q, want %q", err, got, row.want)
			}
			if got := kindOf(classified(err)); got != row.want {
				t.Errorf("classified's kind = %q, want %q", got, row.want)
			}
		})
	}

	// ADR 0024 M3b.6: and what kube's IAM reader returns, reading a provider
	// as the reader against kubetest's IAM API fake. IAM's refusals
	// (kube.ErrIAMRefused) are kinded by their status, as the cluster API's
	// are; an IAM API that does not answer is cluster_unreachable.
	iamErrs := map[string]error{}
	for _, row := range []struct {
		name     string
		opts     []kubetest.FederationOption
		viewer   bool
		provider string
		dead     bool
		status   int
		want     string
	}{
		{"403, no pool viewer grant", nil, false, "provreader1", false, http.StatusForbidden, kindForbidden},
		{"401 after a fresh token", []kubetest.FederationOption{kubetest.WithIAMAPIAnswer(http.StatusUnauthorized, `{"error":{"code":401,"status":"UNAUTHENTICATED"}}`)},
			true, "provreader1", false, http.StatusUnauthorized, kindUnauthorized},
		{"404, no such provider", nil, true, "provabsent1", false, http.StatusNotFound, kindClusterRejected},
		{"500", []kubetest.FederationOption{kubetest.WithIAMAPIAnswer(http.StatusInternalServerError, `{"error":{"code":500,"status":"INTERNAL"}}`)},
			true, "provreader1", false, http.StatusInternalServerError, kindClusterRejected},
		{"no answer", nil, true, "provreader1", true, 0, kindClusterUnreachable},
	} {
		t.Run("iam/"+row.name, func(t *testing.T) {
			err := iamProviderRead(t, row.viewer, row.provider, row.dead, row.opts...)
			var fe *kube.FederationError
			if !errors.As(err, &fe) || fe.Step != kube.StepProviderGet || fe.Status != row.status || errors.Is(err, kube.ErrIAMRefused) == row.dead {
				t.Fatalf("the read's error is not IAM's answer the row names: %v", err)
			}
			iamErrs[row.name] = err
			if got := clusterKind(err); got != row.want {
				t.Errorf("clusterKind(%v) = %q, want %q", err, got, row.want)
			}
			if got := kindOf(classified(err)); got != row.want {
				t.Errorf("classified's kind = %q, want %q", got, row.want)
			}
			if classified(err).Error() != err.Error() {
				t.Error("classifying changed the error's text")
			}
		})
	}
	// IAM's refusals joined or wrapped: a 401 is unauthorized and a 403
	// forbidden wherever they stand, as §8.1 orders the cluster API's. Joined
	// with an error of another row, an IAM refusal takes the row a cluster
	// API answer of its status would: a 404 is no 401 or 403, so a cluster
	// API 401 or 403 beside it decides, and so does a document that does not
	// read, a stalled rollout or one farcast refused; an IAM 403 beside a
	// cluster API 401 is unauthorized, as two cluster API answers are
	// (mutation O11). The rows before kube.ErrUnreachable's, and the named
	// kind's row after the rejection's, hold their place against IAM's
	// refusals as against a cluster API answer: an IAM 401 beside no answer
	// is cluster_unreachable (mutant K03, an IAM 401 row moved before
	// kube.ErrUnreachable's), an IAM 404 beside a refused mint is
	// credential_refused, and an IAM 404 beside a kind a command named is
	// cluster_rejected (mutant K05b, IAM's rejection moved after the named
	// kind's row).
	forbidden, unauthorized, absent := iamErrs["403, no pool viewer grant"], iamErrs["401 after a fresh token"], iamErrs["404, no such provider"]
	if forbidden == nil || unauthorized == nil || absent == nil {
		t.Fatal("an IAM row gave no error to join")
	}
	for _, row := range []struct {
		name string
		err  error
		want string
	}{
		{"a 403, wrapped", fmt.Errorf("read the reader's provider: %w", forbidden), kindForbidden},
		{"a 403 joined before a 401", errors.Join(forbidden, unauthorized), kindUnauthorized},
		{"a 404 joined before a 403", errors.Join(absent, forbidden), kindForbidden},
		{"a 404 joined before a 401, wrapped", fmt.Errorf("x: %w", errors.Join(absent, fmt.Errorf("y: %w", unauthorized))), kindUnauthorized},
		{"a 404 joined before a cluster API 401", errors.Join(absent, apiError(http.StatusUnauthorized, true)), kindUnauthorized},
		{"a 403 joined before a cluster API 401", errors.Join(forbidden, apiError(http.StatusUnauthorized, true)), kindUnauthorized},
		{"a 404 joined before a cluster API 403", errors.Join(absent, apiError(http.StatusForbidden, true)), kindForbidden},
		{"a 404 joined before a document farcast refused", errors.Join(absent, fmt.Errorf("x: %w", kube.ErrRefusedDocument)), kindInternal},
		{"a 404 joined before a document that does not read", errors.Join(absent, fmt.Errorf("x: %w", kube.ErrUnreadable)), kindDocumentUnreadable},
		{"a 404 joined before a stalled rollout", errors.Join(absent, fmt.Errorf("x: %w", kube.ErrRolloutStalled)), kindRolloutStalled},
		{"a 401 joined before no answer", errors.Join(unauthorized, fmt.Errorf("x: %w", kube.ErrUnreachable)), kindClusterUnreachable},
		{"a 404 joined before a mint refused", errors.Join(absent, fmt.Errorf("x: %w", kube.ErrTokenRefused)), kindCredentialRefused},
		{"a 404 joined before a kind a command named", errors.Join(absent, withKind(kindVersionSkew, errors.New("y"))), kindClusterRejected},
	} {
		t.Run("iam/"+row.name, func(t *testing.T) {
			if got := clusterKind(row.err); got != row.want {
				t.Errorf("clusterKind = %q, want %q", got, row.want)
			}
			var k interface{ ErrorKind() string }
			if errors.As(row.err, &k) {
				return // classified honours a kind a command named
			}
			if got := kindOf(classified(row.err)); got != row.want {
				t.Errorf("classified's kind = %q, want %q", got, row.want)
			}
		})
	}
}

// iamProviderRead reads provider as a reader enrolled by devicekey, through
// kube's IAM reader, against a kubetest federation started with opts, whose
// reader provider, provreader1, is added for the reader and bound to its
// account, which the pool viewer role is granted when viewer. With dead, the
// IAM API's address is one nothing listens on. It returns the read's error.
func iamProviderRead(t *testing.T, viewer bool, provider string, dead bool, opts ...kubetest.FederationOption) error {
	t.Helper()
	const number, pool = "123456789012", "pool1234"
	const account = "farcast-reader-0a1b2c3d@proj-0001.iam.gserviceaccount.com"
	_, ids, err := devicekey.Enrol(rand.Reader, filepath.Join(t.TempDir(), "identity"), []devicekey.Role{devicekey.Reader}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	reader := ids[0]
	fake := kubetest.NewFederation(t, opts...)
	fake.AddProvider(number, pool, "provreader1", reader.AnchorDER(), reader.ID().Hex())
	fake.Bind(reader.ID().Hex(), account)
	if viewer {
		fake.GrantPoolViewer(account)
	}
	iamAPI := fake.IAMAPIAddr()
	if dead {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		iamAPI = l.Addr().String()
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
	}
	fed, err := kube.NewLoopbackFederation(fake.STSAddr(), fake.IAMAddr(), iamAPI, fake.Roots())
	if err != nil {
		t.Fatal(err)
	}
	aud, err := kube.Audience(number, pool, "provreader1")
	if err != nil {
		t.Fatal(err)
	}
	cred, err := kube.NewFederatedCredential(fed, aud, kube.NewClientIdentity([][]byte{reader.LeafDER()}, reader.Signer()), account, kube.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ir, err := kube.NewIAMReader(cred)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ir.GetProvider(t.Context(), number, pool, provider)
	return err
}

// Design §3.5 and §8.1, mutation 63: no endpoint recorded is endpoint_refused,
// never not_connected, which means no FatLine is recorded: in world's
// cluster sections, while its tunnel sections read, and in the envelopes of
// ps and costs. Nothing is sent.
func TestAMissingEndpointIsEndpointRefused(t *testing.T) {
	f := newWorldFixture(t)
	// A connected instance that records no cluster endpoint: the fixture's
	// install records one (since ADR 0024 M3b.8, fix round 4), so it is
	// cleared here.
	if _, err := f.dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error {
		m.Endpoint = ""
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if m, err := f.dir.LoadInstanceMetadata("atlas"); err != nil || m.Endpoint != "" {
		t.Fatalf("guard: the fixture records the endpoint %q (%v)", m.Endpoint, err)
	}
	f.cmd.newCluster = nil // openCluster, as farcast runs it
	doc, raw := f.run(t)
	wantSections(t, doc.Sections, map[string]string{
		"spend": kindEndpointRefused, "apps": kindEndpointRefused, "policy": kindEndpointRefused,
		"network": "read", "seal": "read",
	})
	if msg := sectionMessage(t, raw, "apps"); msg != `instance "atlas" records no cluster endpoint; 'farcast install' records one; nothing was sent` {
		t.Errorf("apps: %q", msg)
	}
	for _, cmd := range []string{"ps", "costs"} {
		out, code := runRouter(t, "--config", f.dir.Path(), "-o", "json", cmd, "atlas")
		var env struct {
			Error struct {
				Kind string `json:"kind"`
			} `json:"error"`
		}
		if err := json.Unmarshal(out, &env); err != nil || code != 1 {
			t.Fatalf("%s: exit %d, not an envelope (%v):\n%s", cmd, code, err, out)
		}
		if env.Error.Kind != kindEndpointRefused {
			t.Errorf("%s: kind %q, want %q", cmd, env.Error.Kind, kindEndpointRefused)
		}
	}
}
