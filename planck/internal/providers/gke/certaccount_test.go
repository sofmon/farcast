package gke

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/sofmon/farcast/planck"
)

// aMacKey is 32 bytes that hold every kind of trouble for base64: letters that
// differ between its two alphabets, and a length that needs padding.
var aMacKey = []byte("\xfb\xff\xbf\x00\x10\x83\x10\x51\x87\x20\x92\x8b\x30\xd3\x8f\x41\x14\x93\x51\x55\x97\x61\x96\x9b\x71\xd7\x9f\x82\x18\xa3\x92\xfe")

func TestTheOneTimeSecret(t *testing.T) {
	text := base64.RawURLEncoding.EncodeToString(aMacKey)
	for name, wire := range map[string]string{
		"text in bytes":           base64.StdEncoding.EncodeToString([]byte(text)),
		"padded text in bytes":    base64.StdEncoding.EncodeToString([]byte(base64.URLEncoding.EncodeToString(aMacKey))),
		"text in unpadded bytes":  base64.RawURLEncoding.EncodeToString([]byte(text)),
		"the bytes":               base64.StdEncoding.EncodeToString(aMacKey),
		"the bytes, as gcloud":    text,
		"the bytes, with padding": base64.URLEncoding.EncodeToString(aMacKey),
	} {
		for _, staging := range []bool{false, true} {
			answer, err := json.Marshal(map[string]string{"name": "projects/1/locations/global/externalAccountKeys/k-1_A", "keyId": "k-1_A", "b64MacKey": wire})
			if err != nil {
				t.Fatal(err)
			}
			c, seen := newWireClient(t, jsonReply(http.StatusOK, string(answer)))
			got, err := (&provider{cfg: planck.Config{Project: "my-proj"}, regAPI: c}).NewCertificateAccountSecret(context.Background(), staging)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got.Name != "k-1_A" || !bytes.Equal(got.Key(), aMacKey) {
				t.Errorf("%s: the name %q and %d bytes, equal %v", name, got.Name, len(got.Key()), bytes.Equal(got.Key(), aMacKey))
			}
			want := capturedRequest{http.MethodPost, "https://publicca.example/v1/projects/my-proj/locations/global/externalAccountKeys", "{}"}
			if staging {
				want.url = "https://publicca-staging.example/v1/projects/my-proj/locations/global/externalAccountKeys"
			}
			if len(*seen) != 1 || (*seen)[0] != want {
				t.Errorf("%s: sent %+v, want %+v", name, *seen, want)
			}
		}
	}
}

// Nothing of an answer that cannot be used is repeated: the secret may be in it.
func TestAnAnswerWithoutAUsableSecret(t *testing.T) {
	good := base64.StdEncoding.EncodeToString(aMacKey)
	for name, body := range map[string]string{
		"nothing":             `{}`,
		"no key":              `{"keyId":"k1"}`,
		"no name":             `{"b64MacKey":"` + good + `"}`,
		"a name with a quote": `{"keyId":"SECRET\"x","b64MacKey":"` + good + `"}`,
		"a long name":         `{"keyId":"` + strings.Repeat("S", 201) + `","b64MacKey":"` + good + `"}`,
		"a short key":         `{"keyId":"k1","b64MacKey":"U0VDUkVU"}`,
		"no base64":           `{"keyId":"k1","b64MacKey":"SECRET!SECRET!SECRET!SECRET!"}`,
		"a line in it":        `{"keyId":"k1","b64MacKey":"` + good[:20] + `\n` + good[20:] + `"}`,
		"not JSON":            `SECRET`,
	} {
		c, _ := newWireClient(t, jsonReply(http.StatusOK, body))
		got, err := (&provider{regAPI: c}).NewCertificateAccountSecret(context.Background(), false)
		if err == nil || got.Name != "" || got.Key() != nil {
			t.Errorf("%s: got %v, %v", name, got, err)
		} else if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), good[:20]) || errors.Is(err, planck.ErrCertificateAccountRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestARefusedOneTimeSecret(t *testing.T) {
	for status, refused := range map[int]bool{401: true, 403: true, 404: false, 429: false, 500: false} {
		c, seen := newWireClient(t, jsonReply(status, `{"error":{"code":`+fmt.Sprint(status)+`,"message":"no for writer@my-proj.iam.gserviceaccount.com","status":"X"}}`))
		_, err := (&provider{regAPI: c}).NewCertificateAccountSecret(context.Background(), false)
		if err == nil || errors.Is(err, planck.ErrCertificateAccountRefused) != refused {
			t.Errorf("%d: %v", status, err)
			continue
		}
		if strings.Contains(err.Error(), "@") || len(*seen) != 1 {
			t.Errorf("%d: %d calls, %v", status, len(*seen), err)
		}
	}
}

// The secret stays out of every way in which a value usually gets printed.
func TestTheOneTimeSecretIsNeverPrinted(t *testing.T) {
	s := planck.NewSecretOf("k1", []byte("HUSHHUSHHUSHHUSHHUSH"))
	type holder struct {
		S planck.CertificateAccountSecret
	}
	type hiding struct {
		s planck.CertificateAccountSecret
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d"} {
		for _, v := range []any{s, &s, holder{s}, &holder{s}, hiding{s}, &hiding{s}, []hiding{{s}}, map[string]hiding{"a": {s}}, []planck.CertificateAccountSecret{s}} {
			out := fmt.Sprintf(verb, v)
			for _, bad := range []string{"HUSH", "48555348", "72 85 83"} {
				if strings.Contains(out, bad) {
					t.Errorf("%s of %T prints the key: %s", verb, v, out)
				}
			}
		}
	}
	if out, err := json.Marshal(holder{s}); err == nil {
		t.Errorf("it can be written as JSON: %s", out)
	}
	if out, err := xml.Marshal(s); err == nil && strings.Contains(string(out), "HUSH") {
		t.Errorf("it can be written as XML: %s", out)
	}
	var log bytes.Buffer
	slog.New(slog.NewTextHandler(&log, nil)).Info("m", "v", hiding{s}, "w", s)
	if strings.Contains(log.String(), "HUSH") || strings.Contains(log.String(), "72 85 83") {
		t.Errorf("the log holds it: %s", &log)
	}
}

// The token goes to the host that was asked, and the secret comes from it. An
// answer that sends the client elsewhere is a failure like any other.
func TestAOneTimeSecretFromAnotherHost(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		away := jsonReply(status, "{}")
		away.Header.Set("Location", "https://elsewhere.example/x")
		c, seen := newWireClient(t, away)
		if got, err := (&provider{regAPI: c}).NewCertificateAccountSecret(context.Background(), false); err == nil || len(*seen) != 1 {
			t.Errorf("%d: got %v, %v, after %d calls", status, got, err, len(*seen))
		}
	}
	api, err := newRegistryClient(planck.Config{Project: "p", Tokens: unusedTokens{}})
	if err != nil {
		t.Fatal(err)
	}
	if follow := api.(*gkeRegistryClient).http.CheckRedirect; follow == nil || !errors.Is(follow(nil, nil), http.ErrUseLastResponse) {
		t.Error("the real client follows an answer to another host")
	}
}

// The real client asks at Google's real addresses, and at the test side's only
// when it is told to.
func TestWhereTheOneTimeSecretIsAsked(t *testing.T) {
	api, err := newRegistryClient(planck.Config{Project: "p", Tokens: unusedTokens{}})
	if err != nil {
		t.Fatal(err)
	}
	c := api.(*gkeRegistryClient)
	if c.caBase != "https://publicca.googleapis.com/v1/" || c.caStagingBase != "https://preprod-publicca.googleapis.com/v1/" {
		t.Errorf("%s and %s", c.caBase, c.caStagingBase)
	}
}
