package kube

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// What the certificate renewer does to an application's Secret and to its own
// record (ADR 0026 decision 8).
func TestThePatchesOfTheRenewer(t *testing.T) {
	type request struct{ Method, Path, Query, Type, Body string }
	var got request
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = request{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Content-Type"), string(body)}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"metadata":{"name":"x","resourceVersion":"8"},"data":{"a.key":"aGVsbG8="}}`)
	}))
	defer srv.Close()
	kernel := client(t, srv.URL, "")
	c := kernel.As("concourse-renewer")

	secret, err := c.GetSecret(t.Context(), "shop", "farcast-certificate-web")
	if err != nil || string(secret.Data["a.key"]) != "hello" || secret.Metadata.ResourceVersion != "8" {
		t.Errorf("GetSecret = %+v, %v", secret, err)
	}
	if want := (request{"GET", "/api/v1/namespaces/shop/secrets/farcast-certificate-web", "", "", ""}); got != want {
		t.Errorf("the read is %+v", got)
	}

	now, err := c.PatchSecret(t.Context(), "shop", "farcast-certificate-web", "7", map[string][]byte{"a.key": []byte("hello"), "b.key": nil, "c.json": {}})
	if err != nil || now != "8" {
		t.Errorf("PatchSecret = %q, %v", now, err)
	}
	body := got.Body
	got.Body = ""
	if want := (request{"PATCH", "/api/v1/namespaces/shop/secrets/farcast-certificate-web", "fieldManager=concourse-renewer", "application/merge-patch+json", ""}); got != want {
		t.Errorf("the write is %+v", got)
	}
	same(t, body, `{"metadata":{"resourceVersion":"7"},"data":{"a.key":"aGVsbG8=","b.key":null,"c.json":""}}`)

	now, err = c.PatchConfigMap(t.Context(), "farcast-system", "farcast-certificates", "3", map[string]string{"certificates.json": "{}"})
	if err != nil || now != "8" {
		t.Errorf("PatchConfigMap = %q, %v", now, err)
	}
	if got.Method != "PATCH" || got.Path != "/api/v1/namespaces/farcast-system/configmaps/farcast-certificates" || got.Query != "fieldManager=concourse-renewer" {
		t.Errorf("the write is %+v", got)
	}
	same(t, got.Body, `{"metadata":{"resourceVersion":"3"},"data":{"certificates.json":"{}"}}`)

	// The kernel's own client still says who it is.
	if _, err := kernel.PatchConfigMap(t.Context(), "n", "m", "1", nil); err != nil || got.Query != "fieldManager=technocore" {
		t.Errorf("the kernel writes with %q, %v", got.Query, err)
	}

	// Without a version, somebody else's change would be overwritten unseen.
	got = request{}
	if _, err := c.PatchSecret(t.Context(), "n", "m", "", nil); err == nil || got.Method != "" {
		t.Errorf("a change without a version was sent: %+v, %v", got, err)
	}
	status = http.StatusConflict
	if _, err := c.PatchSecret(t.Context(), "n", "m", "1", nil); !errors.Is(err, ErrConflict) {
		t.Errorf("a changed object is %v", err)
	}
	status = http.StatusNotFound
	if _, err := c.PatchSecret(t.Context(), "n", "m", "1", nil); !errors.Is(err, ErrNotFound) || got.Method != "PATCH" {
		t.Errorf("a missing one is %v, and the last request was %+v", err, got)
	}
	if _, err := c.GetSecret(t.Context(), "n", "m"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing one is %v", err)
	}
}

func same(t *testing.T, got, want string) {
	t.Helper()
	var a, b any
	if err := errors.Join(json.Unmarshal([]byte(got), &a), json.Unmarshal([]byte(want), &b)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Errorf("the body is %s, want %s", got, want)
	}
}
