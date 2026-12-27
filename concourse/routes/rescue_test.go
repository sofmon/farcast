package routes

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

var rescueDay = time.Date(2027, 2, 3, 23, 30, 0, 0, time.UTC)

// A record with one wrong thing in it keeps everything else, and nothing in it
// is open any more.
func TestRescueKeepsWhatIsRight(t *testing.T) {
	want := testDocument()
	want.Revision, want.Routes = 8, nil
	want.Former = []string{"blog.site.example", "old.example", "site.example"}

	for name, raw := range map[string]string{
		"a right record":             goldenRecord,
		"a field nobody knows":       swap(t, `"rekey": 2,`, `"rekey": 2, "more": 1,`),
		"a field twice":              swap(t, `"rekey": 2,`, `"rekey": 2, "rekey": 2,`),
		"another version":            swap(t, `"version": 1`, `"version": 2`),
		"a later kind":               swap(t, `"kind": "pages"`, `"kind": "tcp"`),
		"a route that is no route":   swap(t, `"port": 443`, `"port": "all"`),
		"a hostname open and former": swap(t, `"old.example"`, `"old.example", "site.example"`),
	} {
		if _, err := Parse([]byte(raw)); err == nil && name != "a right record" {
			t.Errorf("%s: this record can be read, so it tests nothing", name)
		}
		sameDocument(t, Rescue([]byte(raw), Known{Today: rescueDay}), want)
	}
}

// Whatever the old record is, the new one can be written, says that something
// was public, has nothing open, and can be changed again.
func TestRescueGivesARecordThatCanBeUsed(t *testing.T) {
	known := Known{Today: rescueDay, Revision: 41, Raised: 9, Rekey: 4, Account: testACME, Address: testIP, AddressName: testIPName,
		Hostnames: []string{"site.example", "not a name", "site.example"}}
	want := &Document{Version: 1, Revision: 42, Since: "2027-02-03", Budget: Budget{Raised: 9}, Rekey: 4, ACMEAccount: testACME, Address: testIP, AddressName: testIPName, Former: []string{"site.example"}}
	for name, raw := range map[string]string{
		"nothing": "", "no JSON": "{", "a list": "[]", "null": "null", "an empty object": "{}",
		"values of other kinds": `{"revision":"7","since":7,"budget":[],"speed":"","door_image":{},"acme_account":[],"address":1,"address_name":2,"entrance_key":3,"rekey":{},"replaced":"","routes":{},"former":{"a":1}}`,
		"values that are wrong": `{"revision":-7,"since":"yesterday","budget":{"monthly_usd_cents":-1,"raised":-1},"speed":{"total_mbps":-1},"door_image":"web:latest","acme_account":"http://other.example/1","address":"10.0.0.1","address_name":"x","entrance_key":"k","rekey":-1,"replaced":-1,"routes":[null,{"hostname":"\u001b[2J"}],"former":[null,7,"UPPER"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			sameDocument(t, Rescue([]byte(raw), known), want)
		})
	}

	// TechnoCore still knows the first day. The record's own word comes first, and
	// a day that is none is nobody's word.
	for _, row := range []struct{ raw, since, want string }{
		{"", "2026-12-24", "2026-12-24"},
		{`{"since":""}`, "2026-12-24", "2026-12-24"},
		{`{"since":"2026-12-01"}`, "2026-12-24", "2026-12-01"},
		{"", "24 December", "2027-02-03"},
	} {
		if got := Rescue([]byte(row.raw), Known{Today: rescueDay, Since: row.since}); got.Since != row.want {
			t.Errorf("%q beside %q: published since %s, want %s", row.raw, row.since, got.Since, row.want)
		}
	}

	// Numbers that would soon overflow, and more hostnames than there is room
	// for.
	d := testDocument()
	d.Revision, d.Rekey, d.Replaced, d.Budget.Raised = math.MaxInt64, math.MaxInt64, math.MaxInt64, math.MaxInt64
	d.Former = many(2 * MaxRoutes)
	got := Rescue(rawOf(t, d), Known{Today: rescueDay})
	if got.Revision != 1 || got.Rekey != 0 || got.Replaced != 0 || got.Budget.Raised != 0 {
		t.Errorf("the numbers are %d, %d, %d and %d", got.Revision, got.Rekey, got.Replaced, got.Budget.Raised)
	}
	if len(got.Former) != MaxRoutes || !slices.Contains(got.Former, "site.example") {
		t.Errorf("the hostnames that were open are not among the %d former ones", len(got.Former))
	}
	if _, err := got.Next(Prepare(shared(), rescueDay), SetBudget(1000, 10), Rekey(""), Replace(testImage)); err != nil {
		t.Errorf("the record cannot be changed again: %v", err)
	}
}

func FuzzRescue(f *testing.F) {
	f.Add([]byte(goldenRecord))
	f.Add([]byte(strings.Replace(goldenRecord, `"revision": 7`, `"revision": 4611686018427387904`, 1)))
	f.Fuzz(func(t *testing.T, raw []byte) {
		d := Rescue(raw, Known{Today: rescueDay})
		if err := d.Validate(); err != nil {
			t.Fatal(err)
		}
		if len(d.Routes) > 0 || !d.EverPublished() {
			t.Fatal("something is open, or the record says that nothing ever was")
		}
		if _, err := d.Next(); err != nil {
			t.Fatal(err)
		}
	})
}
