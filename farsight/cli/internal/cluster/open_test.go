package cluster

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

const reviewPath = "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews"

// loopbackConfig is a kube.Config for one identity registered with s.
func loopbackConfig(t *testing.T, s *kubetest.Server, id string, identity kube.Identity) kube.Config {
	t.Helper()
	ep, err := kube.ParseEndpoint(s.Endpoint(), "", s.CAPEM())
	if err != nil {
		t.Fatal(err)
	}
	return kube.Config{Endpoint: ep, Credential: s.Credential(id), Identity: identity}
}

func openReader(t *testing.T, s *kubetest.Server, warnings io.Writer) *Client {
	t.Helper()
	c, err := Open(loopbackConfig(t, s, "reader", kube.Reader), warnings)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func namespace(name string, labels map[string]string) map[string]any {
	md := map[string]any{"name": name}
	if labels != nil {
		md["labels"] = labels
	}
	return map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": md}
}

// apiRequests is every request s saw but the token's.
func apiRequests(s *kubetest.Server) []kubetest.Request {
	var out []kubetest.Request
	for _, r := range s.Requests() {
		if r.Path != "/token" {
			out = append(out, r)
		}
	}
	return out
}

// openWriter opens the writer registered with s as id "writer".
func openWriter(t *testing.T, s *kubetest.Server, warnings io.Writer) *Client {
	t.Helper()
	c, err := Open(loopbackConfig(t, s, "writer", kube.Writer), warnings)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ADR 0023 M2.5 (A20-3), mutation 70a: Open builds an instance's reader or
// its writer, and nothing else. An identity that is neither is refused before
// kube.New, so a pairing kube would refuse is never what it is told; nothing
// reaches the server.
func TestOpenBuildsTheReaderOrTheWriter(t *testing.T) {
	s := kubetest.New(t)
	// unpaired is a Google credential to a loopback endpoint, which kube.New
	// refuses with ErrEndpointRefused.
	unpaired := func(identity kube.Identity) kube.Config {
		cfg := loopbackConfig(t, s, "unpaired", identity)
		cfg.Credential.Email = "unpaired@proj.iam.gserviceaccount.com"
		return cfg
	}
	const neither = `cluster: Open builds an instance's reader or writer, and %q is neither`
	for _, row := range []struct {
		name string
		cfg  kube.Config
		want string
	}{
		{"no identity", loopbackConfig(t, s, "id", ""), fmt.Sprintf(neither, "")},
		{"no identity, unpaired", unpaired(""), fmt.Sprintf(neither, "")},
		{"an identity an instance does not have", loopbackConfig(t, s, "admin", "admin"), fmt.Sprintf(neither, "admin")},
		{"an identity in another case", loopbackConfig(t, s, "writer", "Writer"), fmt.Sprintf(neither, "Writer")},
	} {
		c, err := Open(row.cfg, io.Discard)
		if c != nil || err == nil || err.Error() != row.want {
			t.Errorf("%s: Open built a client (%v), %v; want %q", row.name, c != nil, err, row.want)
		}
	}

	if r, err := Open(loopbackConfig(t, s, "reader", kube.Reader), nil); r == nil || err != nil {
		t.Fatalf("the reader: Open built a client (%v), %v", r != nil, err)
	}
	if w, err := Open(loopbackConfig(t, s, "writer", kube.Writer), nil); w == nil || err != nil {
		t.Fatalf("the writer: Open built a client (%v), %v", w != nil, err)
	}
	if got := s.Requests(); len(got) != 0 {
		t.Errorf("Open sent %d requests; it sends nothing", len(got))
	}
}

// ADR 0023 M2.5 (A20-4): a writer reads in-process, as the writer. Every
// read, CanI and NamespaceUID reach the API server with the writer's token.
func TestAWriterReadsInProcessAsTheWriter(t *testing.T) {
	s := kubetest.New(t)
	managed := map[string]string{"app.kubernetes.io/managed-by": "farcast"}
	s.Put(namespace("farcast-system", managed))
	s.Put(object("v1", "ConfigMap", "farcast-system", "datasphered-pin", map[string]any{"data": map[string]any{"pin": "x"}}))
	s.Put(rolloutState(1, 1, 1, 1, 1, 1, ""))
	s.Put(serviceWith(map[string]any{"ip": "203.0.113.5"}))
	s.Put(jobObject("fetch", []string{"git"}, map[string]any{"succeeded": 1}))
	s.Put(podObject("farcast-system", "fetch-abc", map[string]string{"job-name": "fetch"}, []string{"git"},
		map[string]string{kubetest.LogAnnotationPrefix + "git": "manifest\n"}))
	s.Put(workloadObject("Deployment", "apps", "api"))
	s.Put(podObject("apps", "api-1", map[string]string{"app": "api"}, []string{"app"},
		map[string]string{kubetest.LogAnnotationPrefix + "app": "log line\n"}))
	c := openWriter(t, s, nil)
	ctx := t.Context()
	var out bytes.Buffer
	for _, read := range []struct {
		name string
		call func() (bool, error)
	}{
		{"Namespaces", func() (bool, error) {
			names, err := c.Namespaces(ctx)
			return slices.Equal(names, []string{"farcast-system"}), err
		}},
		{"NamespacesLabelled", func() (bool, error) {
			names, err := c.NamespacesLabelled(ctx, "app.kubernetes.io/managed-by=farcast")
			return slices.Equal(names, []string{"farcast-system"}), err
		}},
		{"NamespaceUID", func() (bool, error) {
			uid, err := c.NamespaceUID(ctx, "farcast-system")
			return uid != "", err
		}},
		{"ConfigMapValue", func() (bool, error) {
			v, found, err := c.ConfigMapValue(ctx, "farcast-system", "datasphered-pin", "pin")
			return v == "x" && found, err
		}},
		{"ConfigMapData", func() (bool, error) {
			data, rv, found, err := c.ConfigMapData(ctx, "farcast-system", "datasphered-pin")
			return data["pin"] == "x" && rv != "" && found, err
		}},
		{"Workloads", func() (bool, error) {
			ws, err := c.Workloads(ctx, "apps")
			return len(ws) == 1 && ws[0].Name == "api", err
		}},
		{"RolloutStatus", func() (bool, error) {
			return true, c.RolloutStatus(ctx, "farcast-system", "fatline", time.Minute)
		}},
		{"WaitExternalIP", func() (bool, error) {
			ip, err := c.WaitExternalIP(ctx, "farcast-system", "fatline", time.Minute)
			return ip == "203.0.113.5", err
		}},
		{"WaitJob", func() (bool, error) {
			res, err := c.WaitJob(ctx, "farcast-system", "fetch", time.Minute)
			return res.Succeeded, err
		}},
		{"JobLogs", func() (bool, error) {
			logs, err := c.JobLogs(ctx, "farcast-system", "fetch", 0)
			return logs == "manifest\n", err
		}},
		{"Logs", func() (bool, error) {
			err := c.Logs(ctx, &out, "apps", "deployment/api", -1, false, false, false)
			return out.String() == "log line\n", err
		}},
		{"CanI", func() (bool, error) {
			_, err := c.CanI(ctx, kube.ResourceAttributes{Namespace: "farcast-system", Verb: "get", Resource: "configmaps"})
			return true, err
		}},
	} {
		if ok, err := read.call(); !ok || err != nil {
			t.Errorf("%s as the writer = %v, %v", read.name, ok, err)
		}
	}
	reqs := s.Requests()
	if len(reqs) < 13 || reqs[0].Path != "/token" {
		t.Fatalf("%d requests; want one mint, then a request or more for each of the 12 reads", len(reqs))
	}
	for _, r := range reqs {
		if r.As != "writer" {
			t.Errorf("%s %s as %q; want every request as the writer", r.Method, r.Path, r.As)
		}
	}
}

// A refused pairing is kube.New's, returned as it is: Open adds no path
// around the endpoint rule.
func TestOpenRefusesWhatKubeRefuses(t *testing.T) {
	s := kubetest.New(t)
	cfg := loopbackConfig(t, s, "reader", kube.Reader)
	cfg.Credential.Email = "reader@proj.iam.gserviceaccount.com"
	if c, err := Open(cfg, nil); c != nil || !errors.Is(err, kube.ErrEndpointRefused) {
		t.Errorf("a Google credential to a loopback endpoint: %v, %v; want ErrEndpointRefused", c, err)
	}
	if got := s.Requests(); len(got) != 0 {
		t.Errorf("a refused Open sent %d requests", len(got))
	}
}

// An Open'd reader lists namespaces in-process, as the reader: kube's list
// with the selector, paged, the names sorted, and every request carrying the
// reader's token and farcast's user agent.
func TestAnOpenedReaderListsNamespacesInProcess(t *testing.T) {
	s := kubetest.New(t)
	managed := map[string]string{"app.kubernetes.io/managed-by": "farcast"}
	for _, ns := range []map[string]any{
		namespace("web", managed),
		namespace("kube-system", nil),
		namespace("farcast-system", managed),
		namespace("api", managed),
	} {
		s.Put(ns)
	}
	c := openReader(t, s, nil)
	names, err := c.NamespacesLabelled(t.Context(), "app.kubernetes.io/managed-by=farcast")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"api", "farcast-system", "web"}; !slices.Equal(names, want) {
		t.Errorf("NamespacesLabelled = %q, want %q", names, want)
	}
	none, err := c.NamespacesLabelled(t.Context(), "tier=none")
	if err != nil || none == nil || len(none) != 0 {
		t.Errorf("no match = %#v, %v; want an empty, non-nil list", none, err)
	}

	reqs := s.Requests()
	if len(reqs) != 3 || reqs[0].Path != "/token" || reqs[0].As != "reader" {
		t.Fatalf("requests = %+v; want one mint as the reader, then two lists", reqs)
	}
	for _, r := range reqs[1:] {
		q, err := url.ParseQuery(r.RawQuery)
		if err != nil {
			t.Fatal(err)
		}
		if r.Method != http.MethodGet || r.Path != "/api/v1/namespaces" || r.As != "reader" || r.UserAgent != "farcast" ||
			q.Get("limit") != "500" || q.Get("labelSelector") == "" {
			t.Errorf("list request = %s %s?%s as %q (%q)", r.Method, r.Path, r.RawQuery, r.As, r.UserAgent)
		}
	}
}

// CanI is a SelfSubjectAccessReview as the client's own identity, in-process.
func TestAnOpenedReaderAsksCanI(t *testing.T) {
	s := kubetest.New(t, kubetest.WithAccess(func(id string, a kube.ResourceAttributes) bool {
		return id == "reader" && a.Verb == "get" && a.Resource == "secrets" && a.Namespace == "farcast-system"
	}))
	c := openReader(t, s, nil)
	ctx := t.Context()
	if ok, err := c.CanI(ctx, kube.ResourceAttributes{Namespace: "farcast-system", Verb: "get", Resource: "secrets"}); !ok || err != nil {
		t.Errorf("get secrets = %v, %v; want allowed", ok, err)
	}
	if ok, err := c.CanI(ctx, kube.ResourceAttributes{Namespace: "farcast-system", Verb: "create", Group: "apps", Resource: "deployments"}); ok || err != nil {
		t.Errorf("create deployments = %v, %v; want not allowed", ok, err)
	}
	s.Fail(http.MethodPost, reviewPath, http.StatusInternalServerError, kube.Status{})
	if ok, err := c.CanI(ctx, kube.ResourceAttributes{Verb: "list", Resource: "secrets"}); ok || err == nil {
		t.Errorf("a failed review = %v, %v; want an error and never allowed", ok, err)
	}
	reviews := 0
	for _, r := range apiRequests(s) {
		if r.Method != http.MethodPost || r.Path != reviewPath || r.As != "reader" {
			t.Errorf("request %s %s as %q; want only reviews as the reader", r.Method, r.Path, r.As)
		}
		reviews++
	}
	if reviews != 3 {
		t.Errorf("%d reviews sent, want 3", reviews)
	}
}

// ADR 0023 M2.4 (A18-2): a reader client refuses every write before anything
// is sent: no token is minted and no request reaches the server. Since ADR
// 0023 M2.5 the refusal keys on the identity: a writer writes
// (TestConfigMapWritesNeverApply).
func TestAReaderClientNeverWrites(t *testing.T) {
	s := kubetest.New(t)
	c := openReader(t, s, nil)
	ctx := t.Context()
	pin := []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"datasphered-pin","namespace":"farcast-system","resourceVersion":"7"},"data":{"pin":"x"}}`)
	web := []byte("apiVersion: v1\nkind: Namespace\nmetadata:\n  name: web\n")
	lineKey := []byte("apiVersion: v1\nkind: Secret\nmetadata:\n  name: line\n  namespace: farcast-system\n")
	for name, call := range map[string]func() error{
		"Apply":            func() error { return c.Apply(ctx, web) },
		"ApplyAt":          func() error { return c.ApplyAt(ctx, web, "") },
		"CreateConfigMap":  func() error { return c.CreateConfigMap(ctx, pin) },
		"ReplaceConfigMap": func() error { return c.ReplaceConfigMap(ctx, pin) },

		"CreateMissingConfigMap": func() error { _, err := c.CreateMissingConfigMap(ctx, pin); return err },
		"CreateMissing":          func() error { _, err := c.CreateMissing(ctx, lineKey); return err },
	} {
		if err := call(); err == nil || err.Error() != "cluster: a reader client never writes" {
			t.Errorf("%s: err = %v, want the reader's refusal", name, err)
		}
	}
	if got := s.Requests(); len(got) != 0 {
		t.Errorf("the refused writes sent %d requests", len(got))
	}
}

// Whether it made the ConfigMap decides whether `kernel deploy` warns that one
// was lost, so the answer of the API server goes through as it is.
func TestCreateMissingConfigMapSaysWhetherItMadeIt(t *testing.T) {
	s := kubetest.New(t)
	c := openWriter(t, s, nil)
	doc := []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"farcast-routes","namespace":"farcast-system"}}`)
	for _, want := range []bool{true, false} {
		if made, err := c.CreateMissingConfigMap(t.Context(), doc); made != want || err != nil {
			t.Errorf("made %v, %v; want %v", made, err, want)
		}
	}
}

// Each distinct Warning text an answer carried is written once, after the
// call that saw it, in the order first seen; one that would not print as it
// is, is written quoted; and a nil writer discards them.
func TestAnOpenedClientWritesEachWarningOnce(t *testing.T) {
	warn := func(r kubetest.Request) []string {
		switch {
		case r.Path == "/api/v1/namespaces" && strings.Contains(r.RawQuery, "denied"):
			return []string{"d"}
		case r.Path == "/api/v1/namespaces":
			return []string{"a", "b"}
		case r.Path == reviewPath:
			return []string{"b", "c", "flip \u202e here"}
		case r.Path == "/api/v1/namespaces/farcast-system/configmaps/ledger":
			return []string{"e"}
		case strings.HasPrefix(r.Path, "/apis/apps/v1/namespaces/web/"):
			return []string{"f"}
		}
		return nil
	}
	s := kubetest.New(t, kubetest.WithWarnings(warn))
	var w bytes.Buffer
	c := openReader(t, s, &w)
	ctx := t.Context()

	if _, err := c.NamespacesLabelled(ctx, "x=y"); err != nil {
		t.Fatal(err)
	}
	if got, want := w.String(), "Warning (cluster): a\nWarning (cluster): b\n"; got != want {
		t.Errorf("after the first list: %q, want %q", got, want)
	}
	if _, err := c.NamespacesLabelled(ctx, "x=y"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CanI(ctx, kube.ResourceAttributes{Verb: "get", Resource: "pods"}); err != nil {
		t.Fatal(err)
	}
	want := "Warning (cluster): a\nWarning (cluster): b\nWarning (cluster): c\nWarning (cluster): \"flip \\u202e here\"\n"
	if got := w.String(); got != want {
		t.Errorf("after a second list and a review: %q, want %q", got, want)
	}

	// A refused answer's warnings are written too.
	s.Fail(http.MethodGet, "/api/v1/namespaces", http.StatusForbidden, kube.Status{})
	if _, err := c.NamespacesLabelled(ctx, "denied=yes"); err == nil {
		t.Fatal("an injected 403 read as a list")
	}
	if got := strings.TrimPrefix(w.String(), want); got != "Warning (cluster): d\n" {
		t.Errorf("after a refused list: %q appended, want the 403's own warning", got)
	}

	// The reads of M2.4 write theirs too: an absent ConfigMap's 404, and the
	// two lists of Workloads, whose shared text is written once.
	want = w.String()
	if _, found, err := c.ConfigMapValue(ctx, "farcast-system", "ledger", "ledger.json"); found || err != nil {
		t.Fatalf("an absent ConfigMap = %v, %v", found, err)
	}
	if _, err := c.Workloads(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimPrefix(w.String(), want); got != "Warning (cluster): e\nWarning (cluster): f\n" {
		t.Errorf("after a ConfigMap read and a Workloads list: %q appended", got)
	}

	quiet := kubetest.New(t, kubetest.WithWarnings(warn))
	qc := openReader(t, quiet, nil)
	if _, err := qc.NamespacesLabelled(ctx, "x=y"); err != nil {
		t.Errorf("a nil warnings writer: %v", err)
	}
}

// ADR 0023 M2.5 (A20-4): a writer's create and replace of a ConfigMap write
// the warnings their answers carried, a refused create's included, after the
// call and before it returns.
func TestAWritersConfigMapWritesWriteTheirWarnings(t *testing.T) {
	s := kubetest.New(t, kubetest.WithWarnings(func(r kubetest.Request) []string {
		switch {
		case r.Method == http.MethodPost && r.Path == "/api/v1/namespaces/farcast-system/configmaps":
			return []string{"created " + strconv.Itoa(len(r.Body))}
		case r.Method == http.MethodPut:
			return []string{"replaced"}
		}
		return nil
	}))
	var w bytes.Buffer
	c := openWriter(t, s, &w)
	ctx := t.Context()

	created := renderPin(t, `{"pin":1}`, "")
	if err := c.CreateConfigMap(ctx, created); err != nil {
		t.Fatal(err)
	}
	if got, want := w.String(), "Warning (cluster): created "+strconv.Itoa(len(created))+"\n"; got != want {
		t.Errorf("after the create: %q, want %q", got, want)
	}
	_, rv, _, err := c.ConfigMapData(ctx, "farcast-system", "datasphered-pin")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ReplaceConfigMap(ctx, renderPin(t, `{"pin":2}`, rv)); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimPrefix(w.String(), "Warning (cluster): created "+strconv.Itoa(len(created))+"\n"); got != "Warning (cluster): replaced\n" {
		t.Errorf("after the replace: %q appended", got)
	}
	again := renderPin(t, `{"pin":10}`, "")
	before := w.String()
	if err := c.CreateConfigMap(ctx, again); !errors.Is(err, tkube.ErrConflict) {
		t.Fatalf("a create over the pin = %v", err)
	}
	if got := strings.TrimPrefix(w.String(), before); got != "Warning (cluster): created "+strconv.Itoa(len(again))+"\n" {
		t.Errorf("after a refused create: %q appended, want its own warning", got)
	}
}

// ADR 0026 P3: CreateMissing makes exactly one object, says whether it did, and
// writes the warnings of both answers.
func TestCreateMissingMakesOneObject(t *testing.T) {
	const path = "/api/v1/namespaces/farcast-system/secrets"
	s := kubetest.New(t, countedWarnings(path))
	var w bytes.Buffer
	c := openWriter(t, s, &w)
	one := "apiVersion: v1\nkind: Secret\nmetadata:\n  name: line\n  namespace: farcast-system\n"
	for i, want := range []bool{true, false} {
		if made, err := c.CreateMissing(t.Context(), []byte(one)); err != nil || made != want {
			t.Errorf("call %d: made %v, %v", i+1, made, err)
		}
		if n := strings.Count(w.String(), "\n"); n != i+1 {
			t.Errorf("after call %d: %d warnings", i+1, n)
		}
	}
	for name, stream := range map[string]string{"nothing": "", "two objects": one + "---\n" + one} {
		before := len(s.Requests())
		if made, err := c.CreateMissing(t.Context(), []byte(stream)); made || err == nil || len(s.Requests()) != before {
			t.Errorf("%s: made %v, %v, with %d requests", name, made, err, len(s.Requests())-before)
		}
	}
}

// ADR 0023 M2.8 (design §33, A33-31, row 122): DeleteSecret is the writer's
// only. A reader client refuses it before anything is sent, its token
// included, and the Secret stays. A writer deletes it on the uid it read: one
// DELETE, as the writer, preconditioned on that uid, the warning its answer
// carried written after it; a uid that is no longer the stored one is a 409
// that unwraps to tkube.ErrConflict, and an absent Secret a 404.
func TestDeleteSecretIsTheWritersOnly(t *testing.T) {
	secrets, ok := kube.KindOf("v1", "Secret")
	if !ok {
		t.Fatal("no Secret kind")
	}
	const path = "/api/v1/namespaces/farcast-system/secrets/repo-git"
	s := kubetest.New(t, kubetest.WithWarnings(func(r kubetest.Request) []string {
		if r.Method == http.MethodDelete {
			return []string{"deleted"}
		}
		return nil
	}))
	s.Put(map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{
		"name": "repo-git", "namespace": "farcast-system", "uid": "00000000-0000-4000-8000-0000000000e1"}})
	ctx := t.Context()

	reader := openReader(t, s, nil)
	if err := reader.DeleteSecret(ctx, "farcast-system", "repo-git", "00000000-0000-4000-8000-0000000000e1"); !errors.Is(err, errNeverWrites) {
		t.Errorf("a reader's DeleteSecret = %v; want the reader's refusal", err)
	}
	if got := s.Requests(); len(got) != 0 {
		t.Fatalf("the refused delete sent %d requests, the token's included", len(got))
	}

	var w bytes.Buffer
	writer := openWriter(t, s, &w)
	if _, err := writer.GetMeta(ctx, secrets, "farcast-system", "repo-git"); err != nil {
		t.Fatalf("the Secret is gone after a reader's refused delete: %v", err)
	}
	if err := writer.DeleteSecret(ctx, "farcast-system", "repo-git", "00000000-0000-4000-8000-0000000000e2"); !errors.Is(err, tkube.ErrConflict) {
		t.Errorf("a delete on another uid = %v; want tkube.ErrConflict", err)
	}
	if err := writer.DeleteSecret(ctx, "farcast-system", "repo-git", "00000000-0000-4000-8000-0000000000e1"); err != nil {
		t.Fatalf("the writer's delete on the uid it read: %v", err)
	}
	var deletes []kubetest.Request
	for _, r := range apiRequests(s) {
		if r.As != "writer" {
			t.Errorf("%s %s was sent as %q, not the writer", r.Method, r.Path, r.As)
		}
		if r.Method == http.MethodDelete {
			deletes = append(deletes, r)
		}
	}
	const body = `{"apiVersion":"v1","kind":"DeleteOptions","preconditions":{"uid":"00000000-0000-4000-8000-0000000000e1"}}`
	if len(deletes) != 2 || deletes[1].Path != path || deletes[1].RawQuery != "" || string(deletes[1].Body) != body {
		t.Errorf("the deletes sent: %+v; want two, the last %s with no query and %s", deletes, path, body)
	}
	if got := w.String(); got != "Warning (cluster): deleted\n" {
		t.Errorf("the deletes' warnings: %q, want the one text once", got)
	}
	if _, err := writer.GetMeta(ctx, secrets, "farcast-system", "repo-git"); !errors.Is(err, tkube.ErrNotFound) {
		t.Errorf("after the delete, the Secret's read = %v; want tkube.ErrNotFound", err)
	}
	if err := writer.DeleteSecret(ctx, "farcast-system", "repo-git", "00000000-0000-4000-8000-0000000000e1"); !errors.Is(err, tkube.ErrNotFound) {
		t.Errorf("a delete of an absent Secret = %v; want tkube.ErrNotFound", err)
	}
}
