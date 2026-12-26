package routes

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// rawOf writes a document that Marshal would refuse.
func rawOf(t testing.TB, d *Document) []byte {
	t.Helper()
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// swap replaces the one place of old in the golden record.
func swap(t *testing.T, old, with string) string {
	t.Helper()
	if n := strings.Count(goldenRecord, old); n != 1 {
		t.Fatalf("%q is in the record %d times, and this test needs it once", old, n)
	}
	return strings.Replace(goldenRecord, old, with, 1)
}

// Each of these is a record that encoding/json reads without a word, and that
// another reader could read differently.
func TestParseRefusesWhatTwoReadersCouldReadDifferently(t *testing.T) {
	for _, c := range []struct{ name, raw, want string }{
		{"a field twice at the top", swap(t, `"door_image"`, `"version": 1, "door_image"`), `"version" is written twice`},
		{"a field twice in the budget", swap(t, `"raised": 3`, `"raised": 3, "monthly_usd_cents": 900000`), `"monthly_usd_cents" is written twice`},
		{"a field twice in a route", swap(t, `"port": 443`, `"port": 443, "hostname": "other.example"`), `"hostname" is written twice`},
		{"a field twice in a path", swap(t, `"kind": "pages"`, `"kind": "pages", "namespace": "shop"`), `"namespace" is written twice`},
		{"a field twice in two spellings", swap(t, `"port": 443`, `"port": 443, "hostn\u0061me": "other.example"`), `"hostname" is written twice`},
		{"the routes twice", swap(t, `"routes"`, `"routes": [], "routes"`), `"routes" is written twice`},

		{"another case at the top", swap(t, `"door_image"`, `"Door_Image"`), `must be written "door_image"`},
		{"another case for the version", swap(t, `"version"`, `"Version"`), "which version"},
		{"the version in both cases", swap(t, `"version": 1`, `"version": 1, "Version": 2`), `must be written "version"`},
		{"another case in a route", swap(t, `"port": 443`, `"port": 443, "Hostname": "other.example"`), `must be written "hostname"`},
		{"another case in a path", swap(t, `"kind"`, `"KIND"`), `must be written "kind"`},
		{"a letter that folds to an s", swap(t, `"hostname"`, `"ho\u017ftname"`), `must be written "hostname"`},

		{"an unknown field at the top", swap(t, `"door_image"`, `"renewer_image": "x", "door_image"`), `"renewer_image", which version 1 does not have`},
		{"an unknown field in a route", swap(t, `"port": 443`, `"port": 443, "tls": false`), `"tls", which version 1 does not have`},
		{"an unknown field in a path", swap(t, `"kind"`, `"port": 8080, "kind"`), `"port", which version 1 does not have`},
		{"a field without a name", swap(t, `"port": 443`, `"port": 443, "": 1`), `the field "", which`},

		{"null for the budget", strings.Replace(goldenEmpty, "{\n    \"monthly_usd_cents\": 0,\n    \"raised\": 0\n  }", "null", 1), `"budget" is null`},
		{"null for the routes", strings.Replace(goldenEmpty, "[]", "null", 1), `"routes" is null`},
		{"null for a route", strings.Replace(goldenEmpty, "[]", "[null]", 1), `"routes" is null`},
		{"null for a flag", swap(t, `"waiting": false`, `"waiting": null`), `"waiting" is null`},
		{"null for the form", swap(t, `"waiting": false`, `"waiting": false, "form": null`), `"form" is null`},

		{"a second document", goldenRecord + goldenRecord, "not correct JSON"},
		{"a letter at the end", goldenRecord + "x", "not correct JSON"},
		{"a zero byte at the end", goldenRecord + "\x00", "not correct JSON"},
		{"bytes that are not UTF-8", swap(t, `"site.example"`, "\"site\xff.example\""), "not text"},
		{"half a character in an escape", swap(t, `"site.example"`, `"site\ud800.example"`), "hostname"},
		{"a byte order mark", "\ufeff" + goldenRecord, "not correct JSON"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, err := Parse([]byte(c.raw))
			if err == nil || d != nil {
				t.Fatalf("read as %+v (%v)", d, err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("the message is %q, and does not say %q", err, c.want)
			}
		})
	}
}

// A record without its routes would read as "nothing is public": `run` would
// then take the door away from a public site. Every field but the form's has to
// be there.
func TestParseRefusesARecordThatLacksAField(t *testing.T) {
	for field, raw := range map[string]string{
		"revision":          swap(t, "  \"revision\": 7,\n", ""),
		"since":             swap(t, "  \"since\": \"2026-12-24\",\n", ""),
		"budget":            swap(t, "  \"budget\": {\n    \"monthly_usd_cents\": 1000,\n    \"raised\": 3\n  },\n", ""),
		"monthly_usd_cents": swap(t, "    \"monthly_usd_cents\": 1000,\n", ""),
		"raised":            swap(t, "1000,\n    \"raised\": 3\n", "1000\n"),
		"door_image":        swap(t, "  \"door_image\": \""+testImage+"\",\n", ""),
		"routes":            strings.Replace(goldenEmpty, ",\n  \"routes\": []", "", 1),
		"carried_paths":     swap(t, "      \"carried_paths\": false,\n", ""),
		"origin":            swap(t, "          \"origin\": \""+originSite+"\",\n", ""),
		"waiting":           swap(t, ",\n          \"waiting\": false", ""),
	} {
		t.Run(field, func(t *testing.T) {
			d, err := Parse([]byte(raw))
			if err == nil || d != nil {
				t.Fatalf("read as %+v (%v)", d, err)
			}
			if want := "lacks the field \"" + field + "\""; !strings.Contains(err.Error(), want) {
				t.Errorf("the message is %q, and does not say %q", err, want)
			}
		})
	}
}

// A number can be as long as the record, and the message goes to a terminal.
func TestALongNumberIsNotInTheMessage(t *testing.T) {
	_, err := Parse([]byte(swap(t, `"port": 443`, `"port": `+strings.Repeat("9", 100_000))))
	if err == nil || len(err.Error()) > 400 {
		t.Errorf("the message is %.500v", err)
	}
}

func TestParseRefusesWhatIsNoRecord(t *testing.T) {
	for _, c := range []struct{ name, raw, want string }{
		{"nothing", "", "not correct JSON"},
		{"half a record", goldenRecord[:200], "not correct JSON"},
		{"null", "null", "not a JSON object"},
		{"a list", "[]", "not a JSON object"},
		{"a number too long for any type", "1e999", "not a JSON object"},
		{"no version", "{}", "which version"},
		{"a version that is null", `{"version": null}`, "version"},
		{"a version in quotes", `{"version": "1"}`, "version"},
		{"a version with a fraction", `{"version": 1.0}`, "version"},
		{"a version that is too long", `{"version": 99999999999999999999}`, "version"},
		{"a text for a number", swap(t, `"port": 443`, `"port": "443"`), `"routes.0.port" holds text in quotes`},
		{"a fraction of a cent", swap(t, "1000", "1000.5"), `"budget.monthly_usd_cents" holds a number of the wrong`},
		{"a number that is too long", swap(t, "1000", "99999999999999999999"), "holds a number of the wrong size"},
		{"an object for a list", strings.Replace(goldenEmpty, "[]", "{}", 1), `"routes" holds a group of fields`},
		{"a list for an object", swap(t, "{\n    \"total_mbps\": 10\n  }", "[]"), `"speed" holds a list`},
		{"a list that never ends", strings.Repeat("[", MaxBytes), "cannot be read"},
		{"objects in objects without end", strings.Repeat(`{"version":`, MaxBytes/11), "cannot be read"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, err := Parse([]byte(c.raw))
			if err == nil || d != nil {
				t.Fatalf("read as %+v (%v)", d, err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("the message is %q, and does not say %q", err, c.want)
			}
			if strings.Contains(err.Error(), "Go ") || strings.Contains(err.Error(), "unmarshal") {
				t.Errorf("the message speaks of Go: %q", err)
			}
		})
	}
}

// A newer farcast may have written the record, with fields this one does not
// know. That has to be told apart from a broken one.
func TestParseNamesAnotherVersionBeforeWhatItDoesNotKnow(t *testing.T) {
	for _, c := range []struct {
		raw   string
		found int
	}{
		{`{"version": 2, "sites": null, "routes": 7}`, 2},
		{`{"sites": {"a": {"b": 1e999}}, "version": 3}`, 3},
		{`{"version": 0}`, 0},
		{`{"version": -1}`, -1},
	} {
		_, err := Parse([]byte(c.raw))
		var version *VersionError
		if !errors.As(err, &version) || version.Found != c.found {
			t.Errorf("%s: the error is %v, want a VersionError for %d", c.raw, err, c.found)
		}
	}
	// Which version it is must be clear, in any version.
	_, err := Parse([]byte(`{"version": 1, "version": 2}`))
	var version *VersionError
	if err == nil || errors.As(err, &version) {
		t.Errorf("with two versions the error is %v, want a plain one", err)
	}
}

func TestParseReadsNoRecordAboveTheLimit(t *testing.T) {
	at := append([]byte(goldenRecord), bytes.Repeat([]byte(" "), MaxBytes-len(goldenRecord))...)
	if _, err := Parse(at); err != nil {
		t.Errorf("a record of exactly %d bytes is refused: %v", MaxBytes, err)
	}
	if _, err := Parse(append(at, ' ')); err == nil || !strings.Contains(err.Error(), "bytes long") {
		t.Errorf("a record one byte longer gives %v", err)
	}
	// The largest one that is right has room.
	d := testDocument()
	d.ACMEAccount = "https://dv.acme-v02.api.pki.goog/" + strings.Repeat("a", 160)
	d.Routes, d.Former = nil, nil
	for i := range MaxRoutes {
		path := webPath()
		path.Namespace, path.Application = "farcast-"+strings.Repeat("n", 55), strings.Repeat("a", 50)
		d.Routes = append(d.Routes, routeFor(fmt.Sprintf("n%d.%s", i, strings.Repeat(strings.Repeat("a", 49)+".", 4)+"example"), path))
	}
	if raw, err := d.Marshal(); err != nil || len(raw) > MaxBytes/2 {
		t.Errorf("the largest record has %d bytes: %v", len(raw), err)
	}
}

func FuzzParse(f *testing.F) {
	full, err := testDocument().Marshal()
	if err != nil {
		f.Fatal(err)
	}
	for _, seed := range []string{
		string(full), goldenRecord, goldenEmpty, "", "{}", "[]", "null", `{"version":1}`, `{"version":2,"x":{}}`,
		strings.Replace(goldenRecord, `"port"`, `"Port"`, 1),
		strings.Replace(goldenRecord, `"port": 443`, `"port": 443, "port": 443`, 1),
		strings.Replace(goldenRecord, `"pages"`, `"form", "form": {"addresses": ["/write"], "open": true, "daily": 5}`, 1),
		strings.Replace(goldenRecord, `"/"`, `"/docs"`, 1),
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		d, err := Parse(raw)
		if err != nil {
			if d != nil {
				t.Fatal("a document beside an error")
			}
			return
		}
		out, err := d.Marshal()
		if err != nil {
			t.Fatalf("read and cannot be written again: %v", err)
		}
		back, err := Parse(out)
		if err != nil {
			t.Fatalf("written and cannot be read again: %v\n%s", err, out)
		}
		sameDocument(t, back, d)
		// A reader without any of the checks here sees the same document.
		var plain Document
		if err := json.Unmarshal(raw, &plain); err != nil {
			t.Fatalf("encoding/json does not read it: %v", err)
		}
		sortRoutes(plain.Routes)
		slices.Sort(plain.Former)
		sameDocument(t, &plain, d)
	})
}

func sameDocument(t *testing.T, got, want *Document) {
	t.Helper()
	a, b := *got, *want
	if len(a.Routes) == 0 && len(b.Routes) == 0 {
		a.Routes, b.Routes = nil, nil
	}
	if len(a.Former) == 0 && len(b.Former) == 0 {
		a.Former, b.Former = nil, nil
	}
	if x, y := rawOf(t, &a), rawOf(t, &b); !bytes.Equal(x, y) {
		t.Fatalf("the document became\n%s\nfrom\n%s", x, y)
	}
}
