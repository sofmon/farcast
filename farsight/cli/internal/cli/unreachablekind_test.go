package cli

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// unparsableBearer is the token the raw cluster's /token mints, which each of
// its malformed answers echoes.
const unparsableBearer = "LEAK-BEARER-cli-0123456789abcdef"

// TestAnswersKubeCannotParseKeepTheirKinds: what kube's own client returns
// when net/http cannot parse the API server's answer, which it once described
// in the server's bytes, keeps its kind. A malformed status line is
// unreachable, "no readable answer", so cluster_unreachable; a redirect whose
// Location does not parse is the 302 itself, an APIError, so
// cluster_rejected. Neither text, which is the envelope's, carries the bearer
// the answer echoed.
//
// The attempt's own deadline (kube's unreachable, "no answer within 60s") is
// not driven from here: its 60 s attempt and 30 s header bound cannot be
// shortened outside package kube. Package kube pins that error's cause as
// context.DeadlineExceeded beside ErrUnreachable (TestUnreachableKeepsOnlyGosOwnWords),
// and TestClusterKindIsFoundByErrorsIs's row "an attempt past its deadline,
// which is unreachable too" is that tree, read as timeout.
func TestAnswersKubeCannotParseKeepTheirKinds(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cred := kube.Credential{Email: "writer@kubetest.invalid", PrivateKeyPEM: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})}

	for _, row := range []struct {
		name string
		raw  func(auth string) string
		text string
		want string
	}{
		{"a malformed status line", func(auth string) string { return auth + "\r\n\r\n" },
			"kube: GET /api/v1/namespaces: the API server could not be reached: no readable answer", kindClusterUnreachable},
		{"an unparsable Location", func(auth string) string {
			return "HTTP/1.1 302 Found\r\nLocation: http://[" + auth + "\r\nContent-Length: 0\r\n\r\n"
		}, "kube: GET /api/v1/namespaces: 302 Found", kindClusterRejected},
	} {
		t.Run(row.name, func(t *testing.T) {
			var mu sync.Mutex
			var seen string
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"access_token":"`+unparsableBearer+`","token_type":"Bearer","expires_in":3600}`)
					return
				}
				auth := r.Header.Get("Authorization")
				mu.Lock()
				seen = auth
				mu.Unlock()
				_, _ = io.Copy(io.Discard, r.Body)
				conn, buf, err := http.NewResponseController(w).Hijack()
				if err != nil {
					http.Error(w, "no hijack", http.StatusInternalServerError)
					return
				}
				_, _ = buf.WriteString(row.raw(auth))
				_ = buf.Flush()
				_ = conn.Close()
			}))
			srv.Config.ErrorLog = log.New(io.Discard, "", 0)
			srv.StartTLS()
			defer srv.Close()

			ep, err := kube.ParseEndpoint(srv.Listener.Addr().String(), "", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
			if err != nil {
				t.Fatal(err)
			}
			cl, err := kube.New(kube.Config{Endpoint: ep, Credential: cred, Identity: kube.Writer})
			if err != nil {
				t.Fatal(err)
			}
			_, err = cl.ListNamespaces(t.Context(), "")
			mu.Lock()
			saw := seen
			mu.Unlock()
			if saw != "Bearer "+unparsableBearer {
				t.Fatalf("the server saw Authorization %q; the echo is not the bearer", saw)
			}
			if err == nil {
				t.Fatal("err = nil")
			}
			if err.Error() != row.text {
				t.Errorf("err = %q, want %q", err, row.text)
			}
			if got := clusterKind(err); got != row.want {
				t.Errorf("clusterKind = %q, want %q", got, row.want)
			}
			c := classified(err)
			if got := kindOf(c); got != row.want {
				t.Errorf("classified's kind = %q, want %q", got, row.want)
			}
			if strings.Contains(c.Error(), unparsableBearer) {
				t.Errorf("the envelope's text carries the bearer: %q", c)
			}
			if row.want == kindClusterRejected && errors.Is(err, kube.ErrUnreachable) {
				t.Errorf("a 302 reads as unreachable: %v", err)
			}
		})
	}
}
