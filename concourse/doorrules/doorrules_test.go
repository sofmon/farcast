package doorrules

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/concourse/internal/strictjson"
	"github.com/sofmon/farcast/concourse/routes"
)

func entranceKey(t testing.TB) string {
	t.Helper()
	_, public, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return public
}

func sample(t testing.TB) *Rules {
	return &Rules{
		Version: Version, EntranceKeys: []string{entranceKey(t)},
		Hostnames: []Hostname{{"www.site.example", routes.KindPages}, {"site.example", routes.KindPages}},
	}
}

func TestWhatIsWrittenIsReadBack(t *testing.T) {
	r := sample(t)
	raw, err := r.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Hostname{{"site.example", "pages"}, {"www.site.example", "pages"}}; !slices.Equal(got.Hostnames, want) {
		t.Errorf("the hostnames are %v", got.Hostnames)
	}
	if again, err := got.Marshal(); err != nil || !bytes.Equal(again, raw) {
		t.Errorf("the same rules have other bytes: %v", err)
	}
	// This text is in the clusters of running instances. A change here needs a
	// new version, or a door that keeps its old rules.
	want := fmt.Sprintf(`{
  "version": 1,
  "entrance_keys": [
    %q
  ],
  "hostnames": [
    {
      "hostname": "site.example",
      "kind": "pages"
    },
    {
      "hostname": "www.site.example",
      "kind": "pages"
    }
  ]
}
`, r.EntranceKeys[0])
	if string(raw) != want {
		t.Errorf("written as\n%s", raw)
	}
	if r.Hostnames[0].Hostname != "www.site.example" {
		t.Error("writing the rules changed them")
	}

	none := &Rules{Version: Version, EntranceKeys: r.EntranceKeys}
	if raw, err = none.Marshal(); err != nil || !strings.Contains(string(raw), `"hostnames": []`) {
		t.Errorf("without a hostname: %s, %v", raw, err)
	}
	if _, err := Parse(raw); err != nil {
		t.Errorf("without a hostname: %v", err)
	}
}

func TestTheLongestRules(t *testing.T) {
	r := &Rules{Version: Version, EntranceKeys: []string{entranceKey(t), entranceKey(t)}}
	label := strings.Repeat("a", 61)
	for i := range routes.MaxRoutes {
		r.Hostnames = append(r.Hostnames, Hostname{fmt.Sprintf("%s.%s.%s.%s%02d", label, label, label, label, i), routes.KindPages})
	}
	if raw, err := r.Marshal(); err != nil {
		t.Errorf("%d hostnames of the longest kind do not fit: %v", routes.MaxRoutes, err)
	} else if _, err := Parse(raw); err != nil {
		t.Error(err)
	}
	r.Hostnames = append(r.Hostnames, Hostname{"one.more.example", routes.KindPages})
	if _, err := r.Marshal(); err == nil {
		t.Error("one more than a record can have")
	}
}

func TestRulesThatAreRefused(t *testing.T) {
	key := entranceKey(t)
	for what, c := range map[string]struct {
		change func(*Rules)
		want   string
	}{
		"no key":             {func(r *Rules) { r.EntranceKeys = nil }, "0 keys of the entrance"},
		"three keys":         {func(r *Rules) { r.EntranceKeys = []string{key, entranceKey(t), entranceKey(t)} }, "3 keys of the entrance"},
		"a key twice":        {func(r *Rules) { r.EntranceKeys = []string{key, key} }, "twice"},
		"not a key":          {func(r *Rules) { r.EntranceKeys = []string{"AAAA"} }, "not one that farcast wrote"},
		"a hostname twice":   {func(r *Rules) { r.Hostnames[1] = r.Hostnames[0] }, "there twice"},
		"capital letters":    {func(r *Rules) { r.Hostnames[0].Hostname = "Site.example" }, "capital letters"},
		"an unknown kind":    {func(r *Rules) { r.Hostnames[0].Kind = "blog" }, `unknown kind "blog"`},
		"no kind":            {func(r *Rules) { r.Hostnames[0].Kind = "" }, "unknown kind"},
		"a line in the name": {func(r *Rules) { r.Hostnames[0].Hostname = "a\nb.example" }, `a\nb.example`},
	} {
		r := sample(t)
		c.change(r)
		_, err := r.Marshal()
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: writing gives %v, want %q", what, err, c.want)
		}
		raw, _ := json.Marshal(r)
		if _, err := Parse(raw); err == nil {
			t.Errorf("%s: is read", what)
		}
	}

	for _, kind := range []string{routes.KindForm, routes.KindApp} {
		r := sample(t)
		r.Hostnames[0].Kind = kind
		var later *routes.LaterError
		if _, err := r.Marshal(); !errors.As(err, &later) || later.Form != (kind == routes.KindForm) {
			t.Errorf("the kind %s: %v", kind, err)
		}
	}
	r := sample(t)
	r.Version = 2
	raw, _ := json.Marshal(r)
	var other *strictjson.VersionError
	if _, err := Parse(raw); !errors.As(err, &other) || other.Found != 2 {
		t.Errorf("another version: %v", err)
	}
	if _, err := r.Marshal(); err == nil {
		t.Error("another version was written")
	}

	good, _ := sample(t).Marshal()
	for what, text := range map[string]string{
		"nothing":            "",
		"a list":             "[]",
		"null":               "null",
		"two documents":      string(good) + "{}",
		"a missing field":    strings.Replace(string(good), `"version": 1,`, `"version": 1, "extra": 1,`, 1),
		"a field twice":      strings.Replace(string(good), `"version": 1,`, `"version": 1, "version": 1,`, 1),
		"another spelling":   strings.Replace(string(good), `"hostnames"`, `"Hostnames"`, 1),
		"no hostnames":       `{"version": 1, "entrance_keys": ["` + key + `"]}`,
		"null for hostnames": `{"version": 1, "entrance_keys": ["` + key + `"], "hostnames": null}`,
		"too long":           string(good) + strings.Repeat(" ", 64<<10),
		"not text":           strings.Replace(string(good), "site.example", "site\xff.example", 1),
	} {
		if _, err := Parse([]byte(text)); err == nil {
			t.Errorf("%s: is read", what)
		}
	}
}

func TestADoorsKey(t *testing.T) {
	private, public, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	key, err := ParseKey(private)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := routes.EncodeDoorKey(&key.PublicKey); err != nil || again != public {
		t.Errorf("the two halves do not belong together: %v", err)
	}
	if _, other, _ := NewKey(); other == public {
		t.Error("two doors got the same key")
	}

	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(p384)
	for what, file := range map[string][]byte{
		"nothing":            nil,
		"text":               []byte("a key"),
		"half":               private[:len(private)/2],
		"text in front":      append([]byte("# key\n"), private...),
		"two keys":           append(bytes.Clone(private), private...),
		"another curve":      pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}),
		"another name":       bytes.ReplaceAll(private, []byte("PRIVATE KEY"), []byte("EC PRIVATE KEY")),
		"rubbish in a frame": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("secret")}),
	} {
		if _, err := ParseKey(file); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", what, err)
		}
	}
}

func FuzzParse(f *testing.F) {
	good, _ := sample(f).Marshal()
	f.Add(good)
	f.Add([]byte(`{"version":1}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		r, err := Parse(raw)
		if err != nil {
			return
		}
		again, err := r.Marshal()
		if err != nil {
			t.Fatalf("read, and cannot be written: %v", err)
		}
		if _, err := Parse(again); err != nil {
			t.Fatalf("written, and cannot be read: %v", err)
		}
	})
}
