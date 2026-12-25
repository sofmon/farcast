package lease

import (
	"encoding/json"
	"errors"
	"go/build"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/routes"
)

// marker stands for text that the other side chose. It must never come out of
// an error.
const marker = "zzmarkerzz"

var (
	testBoot   = Boot{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	testReport = Report{Version: 1, Boot: testBoot, GrantNumber: 7, Taken: 40, Allowed: 100, Connections: 3, Refused: 2, Revision: 5}
	testGrant  = Grant{Version: 1, Boot: testBoot, Number: 8, Allowed: 200, ValidForSeconds: 300, State: Open, SpeedMbps: 10}
	testMeter  = Meter{Version: 1, Sent: 41}
)

const (
	bootText   = "aebagbafaydqqcikbmga2dqpca"
	reportText = `{"version":1,"boot":"` + bootText + `","grant_number":7,"taken":40,"allowed":100,"connections":3,"refused":2,"revision":5}`
	grantText  = `{"version":1,"boot":"` + bootText + `","number":8,"allowed":200,"valid_for_seconds":300,"state":"open","speed_mbps":10}`
	meterText  = `{"version":1,"sent":41}`
)

// The kernel and the entrance may come from two releases, so the bytes
// themselves are pinned.
func TestTheFormOfEachMessage(t *testing.T) {
	raw, err := EncodeReport(testReport)
	if err != nil || string(raw) != reportText {
		t.Errorf("report\n got %s, %v\nwant %s", raw, err, reportText)
	}
	if raw, err = EncodeGrant(testGrant); err != nil || string(raw) != grantText {
		t.Errorf("grant\n got %s, %v\nwant %s", raw, err, grantText)
	}
	if raw, err = EncodeMeter(testMeter); err != nil || string(raw) != meterText {
		t.Errorf("meter\n got %s, %v\nwant %s", raw, err, meterText)
	}
}

func TestEachMessageComesBackAsItWas(t *testing.T) {
	raw, err := EncodeReport(testReport)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := DecodeReport(raw); err != nil || got != testReport {
		t.Errorf("report: got %+v, %v", got, err)
	}
	for _, state := range []State{Open, Resting, Closed} {
		g := testGrant
		g.State = state
		raw, err := EncodeGrant(g)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := DecodeGrant(raw); err != nil || got != g {
			t.Errorf("grant: got %+v, %v", got, err)
		}
	}
	if got, err := DecodeMeter([]byte(meterText)); err != nil || got != testMeter {
		t.Errorf("meter: got %+v, %v", got, err)
	}
	// The largest of everything still fits in a message, and arrives: whether it
	// is believed is not the decoder's business.
	const most = math.MaxUint64
	big := Report{Version: 1, Boot: testBoot, GrantNumber: most, Taken: most, Allowed: 1, Connections: most, Refused: most, Revision: most}
	if raw, err = EncodeReport(big); err != nil || len(raw) > MaxMessage {
		t.Fatalf("the largest report has %d bytes, %v", len(raw), err)
	}
	if got, err := DecodeReport(raw); err != nil || got != big {
		t.Errorf("the largest report: got %+v, %v", got, err)
	}
}

func TestDecodeRefusesEverySecondForm(t *testing.T) {
	decodeGrant := func(raw string) error { _, err := DecodeGrant([]byte(raw)); return err }
	replace := func(from, to string) string {
		if !strings.Contains(grantText, from) {
			t.Fatalf("the test's own message has no %s", from)
		}
		return strings.Replace(grantText, from, to, 1)
	}
	if err := decodeGrant(grantText); err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{
		"nothing":                    "",
		"null":                       "null",
		"a list":                     "[" + grantText + "]",
		"an empty object":            "{}",
		"text":                       marker,
		"half a message":             grantText[:len(grantText)-1],
		"an unknown field":           replace(`{`, `{"`+marker+`":1,`),
		"an unknown field with ns":   replace(`"speed_mbps":10`, `"speed_mbps":10,"`+marker+`":"`+marker+`"`),
		"a field twice":              replace(`"allowed":200`, `"allowed":200,"allowed":200`),
		"a field twice, larger":      replace(`"allowed":200`, `"allowed":200,"allowed":900`),
		"a field in capitals":        replace(`"allowed"`, `"Allowed"`),
		"a missing field":            replace(`"allowed":200,`, ``),
		"another order":              replace(`"number":8,"allowed":200`, `"allowed":200,"number":8`),
		"a second message":           grantText + grantText,
		"a newline after it":         grantText + "\n",
		"a space in it":              replace(`:200`, `: 200`),
		"a fraction":                 replace(`:200`, `:200.0`),
		"an exponent":                replace(`:200`, `:2e2`),
		"a negative number":          replace(`:200`, `:-200`),
		"minus zero":                 replace(`:200`, `:-0`),
		"a number in quotes":         replace(`:200`, `:"200"`),
		"a null number":              replace(`:200`, `:null`),
		"more than 64 bits":          replace(`:200`, `:18446744073709551616`),
		"an escaped letter":          replace(`"open"`, `"\u006fpen"`),
		"an unknown state":           replace(`"open"`, `"`+marker+`"`),
		"a state in capitals":        replace(`"open"`, `"OPEN"`),
		"no state":                   replace(`"open"`, `""`),
		"open without a speed":       replace(`"speed_mbps":10`, `"speed_mbps":0`),
		"a speed out of range":       replace(`"speed_mbps":10`, `"speed_mbps":10001`),
		"eleven minutes":             replace(`:300`, `:601`),
		"a time that wraps round":    replace(`:300`, `:18446744073709551`),
		"number zero":                replace(`"number":8`, `"number":0`),
		"no boot":                    replace(bootText, ""),
		"a zero boot":                replace(bootText, strings.Repeat("a", 26)),
		"a boot in capitals":         replace(bootText, strings.ToUpper(bootText)),
		"a boot spelled another way": replace(bootText, bootText[:25]+"b"),
		"a boot with a newline":      replace(bootText, bootText[:25]+`\n`),
		"a boot that is a word":      replace(bootText, marker),
		"a boot that is a list":      replace(`"`+bootText+`"`, `[1,2]`),
		"too long":                   grantText + strings.Repeat(" ", MaxMessage),
		"a very deep one":            replace(`:200`, `:`+strings.Repeat("[", 3000)),
	} {
		t.Run(name, func(t *testing.T) {
			err := decodeGrant(raw)
			if !errors.Is(err, ErrMessage) {
				t.Fatalf("got %v, want ErrMessage", err)
			}
			if !fixedText(err.Error()) {
				t.Errorf("the error is not in our own words: %v", err)
			}
		})
	}
}

func TestDecodeTakesNoMessageForAnother(t *testing.T) {
	for _, raw := range []string{reportText, grantText, meterText} {
		if _, err := DecodeReport([]byte(raw)); (err == nil) != (raw == reportText) {
			t.Errorf("as a report: %s: %v", raw, err)
		}
		if _, err := DecodeGrant([]byte(raw)); (err == nil) != (raw == grantText) {
			t.Errorf("as a grant: %s: %v", raw, err)
		}
		if _, err := DecodeMeter([]byte(raw)); (err == nil) != (raw == meterText) {
			t.Errorf("as a meter's answer: %s: %v", raw, err)
		}
	}
	none := strings.Replace(reportText, bootText, strings.Repeat("a", 26), 1)
	if _, err := DecodeReport([]byte(none)); !errors.Is(err, ErrMessage) {
		t.Errorf("a report of no start: got %v", err)
	}
}

// Another version has other fields. It must be named as another version, not
// as a broken message.
func TestAnotherVersionIsSaidToBeOne(t *testing.T) {
	for _, raw := range []string{`{"version":2}`, `{"version":2,"` + marker + `":{"a":[1]}}`, `{"version":-1}`} {
		_, err := DecodeReport([]byte(raw))
		if !errors.Is(err, errOtherVersion) || strings.Contains(err.Error(), marker) {
			t.Errorf("%s: got %v", raw, err)
		}
	}
}

func TestEncodeRefusesWhatTheOtherSideWould(t *testing.T) {
	grant := func(change func(*Grant)) error {
		g := testGrant
		change(&g)
		_, err := EncodeGrant(g)
		return err
	}
	for name, err := range map[string]error{
		"no version":     grant(func(g *Grant) { g.Version = 0 }),
		"no boot":        grant(func(g *Grant) { g.Boot = Boot{} }),
		"no state":       grant(func(g *Grant) { g.State = "" }),
		"eleven minutes": grant(func(g *Grant) { g.ValidForSeconds = 660 }),
		"no number":      grant(func(g *Grant) { g.Number = 0 }),
	} {
		if !errors.Is(err, ErrMessage) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// An entrance that was taken over can claim the highest number there is. Then
// it gets no grant, and nothing wraps round to a small one.
func TestNoGrantFollowsTheHighestNumber(t *testing.T) {
	r := testReport
	r.GrantNumber = math.MaxUint64
	g := r.NextGrant()
	g.State, g.SpeedMbps, g.Allowed = Open, 10, 100
	if _, err := EncodeGrant(g); !errors.Is(err, ErrMessage) {
		t.Errorf("got %v", err)
	}
	g = testReport.NextGrant()
	if g.Number != 8 || g.Boot != testBoot || g.Version != Version {
		t.Errorf("got %+v", g)
	}
}

func TestFollows(t *testing.T) {
	last := testReport
	with := func(change func(*Report)) Report {
		r := last
		change(&r)
		return r
	}
	for name, c := range map[string]struct {
		next Report
		want bool
	}{
		"the same again":           {last, true},
		"more was sent":            {with(func(r *Report) { r.Taken = 100 }), true},
		"a grant arrived":          {with(func(r *Report) { r.Allowed, r.GrantNumber = 300, 8 }), true},
		"less sent than before":    {with(func(r *Report) { r.Taken = 39 }), false},
		"less allowed than before": {with(func(r *Report) { r.Allowed, r.GrantNumber = 99, 8 }), true},
		"an older grant":           {with(func(r *Report) { r.GrantNumber = 6 }), false},
		"fewer connections":        {with(func(r *Report) { r.Connections = 2 }), false},
		"fewer refused":            {with(func(r *Report) { r.Refused = 1 }), false},
		"a new start from zero":    {Report{Version: 1, Boot: Boot{9}}, true},
	} {
		if got := c.next.Follows(last); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
	if !last.Follows(Report{}) {
		t.Error("the first report of a Pod must follow nothing")
	}
	if !last.Follows(Report{Boot: last.Boot, Taken: 40}) {
		t.Error("a count the caller did not keep was held against the report")
	}
}

func TestLiveUntilCountsTheWayToTheEntrance(t *testing.T) {
	sent := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	if got := testGrant.LiveUntil(sent).Sub(sent); got != 310*time.Second {
		t.Errorf("got %s, want five minutes and the longest way", got)
	}
}

// TechnoCore keeps the Boot in its checkpoint, outside a message.
func TestABootInAnotherDocument(t *testing.T) {
	type state struct {
		Boot Boot `json:"boot,omitzero"`
	}
	if raw, err := json.Marshal(state{}); err != nil || string(raw) != "{}" {
		t.Errorf("got %s, %v", raw, err)
	}
	raw, err := json.Marshal(state{testBoot})
	if err != nil {
		t.Fatal(err)
	}
	var got state
	if err := json.Unmarshal(raw, &got); err != nil || got.Boot != testBoot {
		t.Errorf("got %+v, %v", got, err)
	}
	for _, text := range []string{bootText[:25] + "b", bootText + "a", "", strings.ToUpper(bootText)} {
		if err := json.Unmarshal([]byte(`{"boot":"`+text+`"}`), &got); err == nil {
			t.Errorf("%q names a start too", text)
		}
	}
}

// Every speed the operator can choose must fit into a grant.
func TestEverySpeedOfTheRouteRecordFits(t *testing.T) {
	if MaxSpeedMbps < routes.MaxTotalMbps {
		t.Errorf("a grant holds %d Mbps, the route record %d", MaxSpeedMbps, routes.MaxTotalMbps)
	}
}

// The kernel, the entrance, the meter and farcast all link this package.
func TestOnlyTheStandardLibrary(t *testing.T) {
	pkg, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range pkg.Imports {
		if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") {
			t.Errorf("the package imports %s", path)
		}
		if path == "log" || path == "log/slog" || path == "os" {
			t.Errorf("the package imports %s, and it must not write anything", path)
		}
	}
}
