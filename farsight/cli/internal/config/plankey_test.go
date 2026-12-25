package config

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// testPlanKey is the plan key the fixtures' entries hold: the bytes 0 to 31.
const testPlanKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

// hostilePlanKeys are values that are not a plan key, "" aside, which is an
// entry begun without one.
var hostilePlanKeys = map[string]string{
	"one character short":  testPlanKey[1:],
	"one character long":   testPlanKey + "0",
	"a capital":            testPlanKey[:63] + "F",
	"a letter past f":      testPlanKey[:63] + "g",
	"a newline at its end": testPlanKey + "\n",
	"a newline in it":      testPlanKey[:63] + "\n",
	"a space first":        " " + testPlanKey[1:],
	"a prefix":             "0x" + testPlanKey[2:],
	"twice its length":     testPlanKey + testPlanKey,
	"its bytes, not hex":   string(make([]byte, 32)),
}

// W4: a plan key is 32 bytes of the random source it is given, in lowercase
// hex, in the shape a pending record holds it to; a source that ends before
// that gives none.
func TestNewPlanKey(t *testing.T) {
	src := &cycleReader{}
	k, err := NewPlanKey(src)
	if err != nil || string(k) != testPlanKey {
		t.Errorf("NewPlanKey of the bytes 0 to 31 = %q, %v; want %q", string(k), err, testPlanKey)
	}
	if src.next != planKeyBytes {
		t.Errorf("a draw read %d bytes; want %d", src.next, planKeyBytes)
	}
	a, aerr := NewPlanKey(rand.Reader)
	b, berr := NewPlanKey(rand.Reader)
	if aerr != nil || berr != nil || a == b || !planKeyShape.MatchString(string(a)) || !planKeyShape.MatchString(string(b)) {
		t.Errorf("two draws from crypto/rand: same %v, errors %v, %v; want two keys in their shape", a == b, aerr, berr)
	}
	if k, err := NewPlanKey(bytes.NewReader(make([]byte, planKeyBytes-1))); k != "" || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("NewPlanKey of 31 bytes = %q, %v; want no key and io.ErrUnexpectedEOF", string(k), err)
	}
	if k, err := NewPlanKey(nil); k != "" || err == nil {
		t.Errorf("NewPlanKey of no source = %q, %v; want no key and a refusal", string(k), err)
	}
}

// W4: a plan states its setup line by the line's HMAC-SHA-256 under the plan
// key's 32 bytes. The two answers are openssl's (openssl dgst -sha256 -mac
// HMAC -macopt hexkey:<key>), of lines that differ in the project's number
// alone. A key out of its shape, none included, gives no HMAC, and the
// refusal quotes neither it nor the line.
func TestPlanLineHMAC(t *testing.T) {
	const line = "s1 proj-test1 123456789012"
	for _, row := range []struct{ line, want string }{
		{line, "b4b4915cbb9790c30934cb1998af67ded98a3e1b65a0b90b38e1c4d66e5088a6"},
		{"s1 proj-test1 123456789013", "a4feea811d1994362781459d434a1e2c77f2dec0222ef2649a2cc1c21a1b0e48"},
	} {
		if got, err := PlanLineHMAC(testPlanKey, row.line); err != nil || got != row.want {
			t.Errorf("PlanLineHMAC(testPlanKey, %q) = %q, %v; want %q", row.line, got, err, row.want)
		}
	}
	other, err := NewPlanKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a, aerr := PlanLineHMAC(testPlanKey, line)
	b, berr := PlanLineHMAC(other, line)
	if aerr != nil || berr != nil || a == b {
		t.Errorf("one line under two keys: same %v, errors %v, %v; want two HMACs", a == b, aerr, berr)
	}
	refused := map[string]string{"no key": ""}
	for what, v := range hostilePlanKeys {
		refused[what] = v
	}
	for what, v := range refused {
		got, err := PlanLineHMAC(PlanKey(v), line)
		if got != "" || err == nil {
			t.Errorf("%s: PlanLineHMAC = %q, %v; want none and a refusal", what, got, err)
			continue
		}
		if v != "" && strings.Contains(err.Error(), v) || strings.Contains(err.Error(), "123456789012") {
			t.Errorf("%s: the refusal quotes the key or the line: %q", what, err)
		}
	}
}

// W4: a plan key prints as fixed text, alone and in the Pending that holds
// it, by value and by pointer, under every fmt verb and in slog, and
// encoding/json leaves it out of a Pending.
func TestAPlanKeyIsNotPrinted(t *testing.T) {
	p := validPending("atlas")
	out := map[string]string{"String": p.PlanKey.String()}
	for what, v := range map[string]any{"the key": p.PlanKey, "a Pending": *p, "a *Pending": p, "a slice": []PlanKey{p.PlanKey}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%T"} {
			out[what+" under "+verb] = fmt.Sprintf(verb, v)
		}
		var text, js bytes.Buffer
		slog.New(slog.NewTextHandler(&text, nil)).Info("m", "v", v)
		out[what+" in slog's text"] = text.String()
		if what != "a slice" {
			slog.New(slog.NewJSONHandler(&js, nil)).Info("m", "v", v)
			out[what+" in slog's JSON"] = js.String()
		}
	}
	doc, err := json.Marshal(p)
	if err != nil || !bytes.Contains(doc, []byte(p.Project)) {
		t.Fatalf("a Pending in JSON = %s, %v; want one that names its project", doc, err)
	}
	out["a Pending in JSON"] = string(doc)
	for what, s := range out {
		low := strings.ToLower(s)
		if strings.Contains(low, testPlanKey) || strings.Contains(low, fmt.Sprintf("%x", testPlanKey)) {
			t.Errorf("%s holds the plan key: %s", what, s)
		}
	}
	for _, what := range []string{"String", "the key under %v", "the key under %#v", "the key under %x"} {
		if out[what] != planKeyText {
			t.Errorf("%s = %q; want %q", what, out[what], planKeyText)
		}
	}
	if s := out["a Pending under %+v"]; !strings.Contains(s, "PlanKey:"+planKeyText) {
		t.Errorf("a Pending does not say it holds a plan key: %s", s)
	}
}

// W4: a pending entry keeps its plan key in pending.yaml as plan_key, on
// both of install's routes, in every state, for an install and for an
// abandon that reads it; a key YAML could take for a number, its digits all
// decimal, an exponent or a binary number among them, comes back as it was.
// An entry begun without one holds no plan_key, and loads.
func TestPendingKeepsItsPlanKey(t *testing.T) {
	const decimal = "1234567890123456789012345678901234567890123456789012345678901234"
	keys := map[string]PlanKey{
		"testPlanKey": testPlanKey, "all decimal": decimal, "all zeros": PlanKey(strings.Repeat("0", 64)),
		"an exponent": PlanKey("1e" + decimal[:62]), "a binary number": PlanKey("0b" + strings.Repeat("10", 31)), "none": "",
	}
	for _, route := range []Route{RouteCertificate, RouteGoogleMadeKey} {
		for what, key := range keys {
			d := pendingDir(t)
			want := validPending("atlas")
			want.Route, want.PlanKey = route, key
			if err := d.CreatePending("atlas", want); err != nil {
				t.Fatalf("%s, %s: %v", route, what, err)
			}
			for _, state := range []PendingState{PendingKeysMade, PendingSetupShown, PendingCoordinatesReceived, PendingVerified} {
				want.State = state
				if err := d.SavePending("atlas", want); err != nil {
					t.Fatalf("%s, %s: save %s: %v", route, what, state, err)
				}
				for by, load := range map[string]func(string) (*Pending, error){"LoadPending": d.LoadPending, "LoadPendingToRemove": d.LoadPendingToRemove} {
					got, err := load("atlas")
					if err != nil {
						t.Fatalf("%s, %s: %s at %s: %v", route, what, by, state, err)
					}
					if got.PlanKey != key || !samePending(got, want) {
						t.Errorf("%s, %s: %s at %s gave the plan key %q; want %q", route, what, by, state, string(got.PlanKey), string(key))
					}
				}
				raw, err := os.ReadFile(filepath.Join(d.PendingDir(), "atlas", pendingFile))
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(raw, []byte("\nplan_key: ")) != (key != "") || !bytes.Contains(raw, []byte(key)) {
					t.Errorf("%s, %s: pending.yaml at %s = %s", route, what, state, raw)
				}
			}
		}
	}
}

// errorTexts is every text err and what it unwraps to can be printed as.
func errorTexts(err error) []string {
	if err == nil {
		return nil
	}
	out := []string{err.Error(), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err)}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		out = append(out, errorTexts(u.Unwrap())...)
	case interface{ Unwrap() []error }:
		for _, e := range u.Unwrap() {
			out = append(out, errorTexts(e)...)
		}
	}
	return out
}

// W4: no error of a broken pending.yaml quotes it. The plan key is planted
// beside a fault, in one, and in place of every other value the file holds;
// every call that reads the file refuses it, the hand-off's two included,
// whose errors install prints as they are, and neither an error nor anything
// it unwraps to holds the plan key or the project's number. A file that does
// not parse is refused by its path and ParseFault's fault, which ParseFault
// still reads. Where a case says the YAML library's own error quotes the
// key, it is held to that, so the case proves something.
func TestNoErrorQuotesAPlanKey(t *testing.T) {
	const number = "123456789012"
	p := validPending("atlas")
	p.State, p.ProjectNumber = PendingVerified, number
	good := string(mustMarshal(t, p))
	field := "plan_key: " + testPlanKey
	if strings.Count(good, field) != 1 || strings.Count(good, number) != 1 {
		t.Fatalf("the fixture does not hold its plan key and its number once each:\n%s", good)
	}
	type broken struct {
		raw    string
		quotes bool // the YAML library's own error quotes the key
	}
	cases := map[string]broken{
		"a syntax error below it":   {good + "broken: [unclosed\n", true},
		"a syntax error in it":      {strings.Replace(good, field, "plan_key: '"+testPlanKey, 1), true},
		"a field given twice":       {good + "state: keys_made\n", true},
		"the key given twice":       {good + field + "\n", true},
		"a list of it":              {strings.Replace(good, field, "plan_key: ["+testPlanKey+"]", 1), true},
		"an unknown field below it": {good + "extra: 1\n", true},
		"it as a field's name":      {good + testPlanKey + ": 1\n", true},
		"an alias of its name":      {good + "<<: *" + testPlanKey + "\n", true},
		"a write cut inside it":     {good[:strings.Index(good, field)+len(field)-9] + "\n", false},
		"it in capitals":            {strings.Replace(good, field, "plan_key: "+strings.ToUpper(testPlanKey), 1), false},
	}
	for line := range strings.Lines(good) {
		name, value, ok := strings.Cut(strings.TrimSpace(line), ": ")
		if !ok || name == "plan_key" {
			continue
		}
		cases["it as the value of "+name] = broken{strings.Replace(good, line, strings.Replace(line, value, testPlanKey, 1), 1), false}
	}
	if len(cases) < 25 {
		t.Fatalf("%d cases; the fixture's values were not read", len(cases))
	}
	// config holds these to no shape, so an entry with the key there loads.
	accepted := map[string]bool{}
	for _, name := range []string{"provider", "region", "currency", "period", "created_at"} {
		accepted["it as the value of "+name] = true
	}
	for what, c := range cases {
		d := pendingDir(t)
		must(t, d.CreatePending("atlas", validPending("atlas")))
		must(t, d.CreateInstance("atlas"))
		must(t, d.SaveInstanceMetadata("atlas", adoptMeta("atlas")))
		must(t, os.WriteFile(filepath.Join(d.PendingDir(), "atlas", pendingFile), []byte(c.raw), 0o600))

		var into Pending
		lib := yaml.UnmarshalWithOptions([]byte(c.raw), &into, yaml.Strict())
		if c.quotes && (lib == nil || !strings.Contains(lib.Error(), testPlanKey)) {
			t.Errorf("%s: the YAML library no longer quotes the key; the case proves nothing: %v", what, lib)
		}
		for call, run := range map[string]func() error{
			"LoadPending":         func() error { _, err := d.LoadPending("atlas"); return err },
			"LoadPendingToRemove": func() error { _, err := d.LoadPendingToRemove("atlas"); return err },
			"AdoptPending":        func() error { return d.AdoptPending("atlas", adoptMeta("atlas")) },
			"ResumeAdoption":      func() error { return d.ResumeAdoption("atlas") },
		} {
			err := run()
			for _, text := range errorTexts(err) {
				if strings.Contains(strings.ToLower(text), testPlanKey) || strings.Contains(text, number) {
					t.Errorf("%s: %s's error quotes the file: %q", what, call, text)
				}
			}
			if accepted[what] {
				continue
			}
			if err == nil {
				t.Errorf("%s: %s took it", what, call)
				break
			}
			if lib == nil {
				if !errors.Is(err, ErrPendingRecord) {
					t.Errorf("%s: %s = %v; want ErrPendingRecord", what, call, err)
				}
				continue
			}
			fault, ok := ParseFault(err)
			libFault, libOK := ParseFault(lib)
			if fault != libFault || ok != libOK {
				t.Errorf("%s: ParseFault of %s's error = %q, %v; want the library error's %q, %v", what, call, fault, ok, libFault, libOK)
			}
			want := "parse pending/atlas/pending.yaml: a YAML error"
			if ok {
				want = "parse pending/atlas/pending.yaml: " + fault
			}
			if err.Error() != want {
				t.Errorf("%s: %s = %q; want %q", what, call, err, want)
			}
		}
	}
}

// W4: the plan key goes with the pending entry. After a hand-off, one that
// ran through and one that stopped before its last removal and was resumed,
// on both of install's routes, and after an abandon's removal, no file under
// the config directory holds it, the instance's record included.
func TestThePlanKeyGoesWithTheEntry(t *testing.T) {
	holding := func(d Dir) (files []string) {
		for path, content := range tree(t, string(d)) {
			if strings.Contains(content, testPlanKey) {
				files = append(files, d.rel(path))
			}
		}
		return files
	}
	verified := func(t *testing.T, d Dir) { verifiedEntry(t, d, "atlas") }
	staged := func(t *testing.T, d Dir) { stagedEntry(t, d, "atlas") }
	for _, route := range []struct {
		name  string
		begin func(*testing.T, Dir)
		meta  func(string) *InstanceMetadata
	}{{"the certificate route", verified, adoptMeta}, {"fallback 3", staged, fb3Meta}} {
		for _, end := range []struct {
			name string
			run  func(*testing.T, Dir) error
		}{
			{"a hand-off", func(t *testing.T, d Dir) error { return d.AdoptPending("atlas", route.meta("atlas")) }},
			{"a hand-off resumed", func(t *testing.T, d Dir) error {
				clear := stopBefore(t, adoptRemove)
				if err := d.AdoptPending("atlas", route.meta("atlas")); !errors.Is(err, errInjected) {
					t.Fatal(err)
				}
				clear()
				if got := holding(d); len(got) != 1 {
					t.Errorf("a hand-off stopped before its removal left the plan key in %v", got)
				}
				return d.ResumeAdoption("atlas")
			}},
			{"an abandon", func(t *testing.T, d Dir) error { return d.RemovePending("atlas") }},
		} {
			t.Run(route.name+", "+end.name, func(t *testing.T) {
				d := pendingDir(t)
				route.begin(t, d)
				if got := holding(d); len(got) != 1 || got[0] != "pending/atlas/pending.yaml" {
					t.Fatalf("before it, the plan key is in %v; want pending.yaml alone", got)
				}
				if err := end.run(t, d); err != nil {
					t.Fatal(err)
				}
				if got := holding(d); len(got) != 0 {
					t.Errorf("after it, the plan key is still in %v", got)
				}
			})
		}
	}
}
