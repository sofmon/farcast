package routes

import (
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var firstDay = time.Date(2026, 12, 24, 23, 30, 0, 0, time.FixedZone("", -3600)) // the 25th in UTC

func shared() Shared {
	return Shared{DoorImage: testImage, Address: testIP, AddressName: testIPName, ACMEAccount: testACME, EntranceKey: keyEntrance}
}

// next applies the changes and checks what holds for each of them: the old
// record stays, the revision goes up by one, and the new one can be stored and
// read back.
func next(t *testing.T, d *Document, changes ...Change) *Document {
	t.Helper()
	before := reflect.ValueOf(*d).Interface().(Document)
	before.Routes, before.Former = slices.Clone(d.Routes), slices.Clone(d.Former)
	n, err := d.Next(changes...)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*d, before) {
		t.Errorf("the old record changed: %+v", d)
	}
	if n.Revision != d.Revision+1 {
		t.Errorf("the revision went from %d to %d", d.Revision, n.Revision)
	}
	raw, err := n.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(raw); err != nil {
		t.Fatal(err)
	}
	return n
}

func hostnames(d *Document) (open []string) {
	for _, r := range d.Routes {
		open = append(open, r.Hostname)
	}
	slices.Sort(open)
	return open
}

// The life of an instance's public side, from the empty record on.
func TestTheRecordsLife(t *testing.T) {
	d := &Document{Version: Version}
	d = next(t, d, Prepare(shared(), firstDay), SetBudget(1000, 10))
	if d.Since != "2026-12-25" || d.Budget != (Budget{1000, 1}) || d.Speed.TotalMbps != 10 || !d.EverPublished() || len(d.Routes) != 0 {
		t.Fatalf("prepared: %+v", d)
	}

	// The command stopped there and runs again on another machine, which has an
	// account of its own. The one in the record stays, and so does the
	// entrance's key, unless there is a new one.
	other := shared()
	other.ACMEAccount, other.EntranceKey = testACME+"5", ""
	if d = next(t, d, Prepare(other, firstDay.AddDate(0, 1, 0))); d.ACMEAccount != testACME || d.EntranceKey != keyEntrance || d.Since != "2026-12-25" {
		t.Fatalf("prepared again: %+v", d)
	}
	other.EntranceKey = keyDocs
	if d = next(t, d, Prepare(other, firstDay)); d.EntranceKey != keyDocs {
		t.Fatalf("prepared with a new key for the entrance: %+v", d)
	}

	// It is on its way: nothing is open, and its DNS record may be there.
	d = next(t, d, Announce("www.example"))
	d = next(t, d, Announce("www.example"))
	if len(d.Routes) != 0 || !slices.Equal(d.Former, []string{"www.example"}) {
		t.Fatalf("announced twice: %+v", d)
	}
	if d = next(t, d); !slices.Equal(d.Former, []string{"www.example"}) {
		t.Fatalf("a revision without a change: %+v", d)
	}

	d = next(t, d, Open("www.example", webPath()))
	d = next(t, d, Open("site.example", webPath()))
	if got := hostnames(d); !slices.Equal(got, []string{"site.example", "www.example"}) || len(d.Former) != 0 {
		t.Fatalf("open: %v, former %v", got, d.Former)
	}
	if d = next(t, d, Announce("www.example")); len(d.Former) != 0 || len(d.Routes) != 2 {
		t.Fatalf("one that is open was announced: %+v", d)
	}
	d = next(t, d, SetBudget(1000, 10))
	if d.Budget != (Budget{1000, 2}) {
		t.Errorf("the same budget again asks for nothing: %+v", d.Budget)
	}
	d = next(t, d, Rekey(""))
	if d.Rekey != 1 || d.ACMEAccount != testACME {
		t.Errorf("after a rekey: %+v", d)
	}
	if d = next(t, d, Rekey(testACME+"5")); d.Rekey != 2 || d.ACMEAccount != testACME+"5" {
		t.Errorf("after a rekey with another account: %+v", d)
	}
	newer := strings.Replace(testImage, "0123", "4567", 1)
	if d = next(t, d, Replace(newer)); d.Replaced != 1 || d.DoorImage != newer {
		t.Errorf("after a redeploy: %+v", d)
	}

	d = next(t, d, Close("www.example"))
	d = next(t, d, Open("www.example", webPath())) // and it is no former one any more
	d = next(t, d, Close("site.example"))
	d = next(t, d, Close("www.example"))
	if len(d.Routes) != 0 || !slices.Equal(d.Former, []string{"site.example", "www.example"}) || d.Since == "" || d.Address != testIP {
		t.Fatalf("after the last one closed: %+v", d)
	}

	// Opened again. The address is the same, so the old names may lead there.
	same := next(t, d, Prepare(shared(), firstDay))
	if !slices.Equal(same.Former, d.Former) || same.DoorImage != testImage {
		t.Errorf("with the same address: %+v", same)
	}
	moved := shared()
	moved.Address = "203.0.113.8"
	if d = next(t, d, Prepare(moved, firstDay)); d.Address != "203.0.113.8" || len(d.Former) != 0 {
		t.Errorf("with another address: %+v", d)
	}
}

// What the record cannot become.
func TestChangesThatAreRefused(t *testing.T) {
	open := testDocument()
	without := *open
	without.Routes, without.Budget, without.Speed = nil, Budget{}, Speed{}
	bad := shared()
	bad.DoorImage = "concourse-door:latest"
	form := webPath()
	form.Kind = KindForm
	elsewhere := webPath()
	elsewhere.DoorKey = keyEntrance
	for _, c := range []struct {
		name   string
		from   *Document
		change Change
		says   string
	}{
		{"new shared values under an open site", open, Prepare(shared(), firstDay), "public already"},
		{"an image without a digest", &without, Prepare(bad, firstDay), "image of the app's door"},
		{"no budget", open, SetBudget(0, 10), "above zero"},
		{"no speed", open, SetBudget(1000, 0), "above zero"},
		{"a budget that is too large", open, SetBudget(MaxMonthlyUSDCents+1, 10), "monthly budget"},
		{"a site without a budget", &without, Open("new.example", webPath()), "no monthly budget"},
		{"a hostname that is open", open, Open(open.Routes[0].Hostname, webPath()), "is open already"},
		{"what is no hostname", open, Open("New.example", webPath()), "New.example"},
		{"a form, which is for later", open, Open("new.example", form), "form"},
		{"another door for the same application", open, Open("new.example", elsewhere), "two different door keys"},
		{"a hostname that is not open", open, Close("new.example"), ErrNotOpen.Error()},
		{"what is no hostname, announced", open, Announce("New.example"), "New.example"},
		{"a hostname on its way, on an empty record", &Document{Version: Version}, Announce("new.example"), ErrNeverPublished.Error()},
		{"a rekey on an empty record", &Document{Version: Version}, Rekey(""), ErrNeverPublished.Error()},
		{"new parts on an empty record", &Document{Version: Version}, Replace(testImage), ErrNeverPublished.Error()},
		{"an account at another authority", open, Rekey("https://acme.example/account/1"), "authority"},
	} {
		if d, err := c.from.Next(c.change); err == nil || d != nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if _, err := open.Next(Close("new.example")); !errors.Is(err, ErrNotOpen) {
		t.Errorf("closing what is not open: %v", err)
	}
	// Numbers that somebody else wrote do not run over.
	for _, last := range []func(*Document){
		func(d *Document) { d.Revision = math.MaxInt64 },
		func(d *Document) { d.Budget.Raised = math.MaxInt64 },
		func(d *Document) { d.Rekey = math.MaxInt64 },
		func(d *Document) { d.Replaced = math.MaxInt64 },
	} {
		d := testDocument()
		last(d)
		if n, err := d.Next(SetBudget(1000, 10), Rekey(""), Replace(testImage)); err == nil {
			t.Errorf("a number ran over: %+v", n)
		}
	}
}

// Closing never needs more room than there is, and a full record says so when
// another hostname is opened.
func TestAFullRecord(t *testing.T) {
	d := testDocument()
	d.Routes, d.Former = nil, nil
	for i, h := range many(MaxRoutes) {
		if i%2 == 0 {
			d.Routes = append(d.Routes, routeFor(h, webPath()))
		} else {
			d.Former = append(d.Former, h)
		}
	}
	if _, err := d.Next(Open("one-more.example", webPath())); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("one more: %v", err)
	}
	next(t, d, Open(d.Former[0], webPath()))
	next(t, d, Close(d.Routes[0].Hostname))
}

// A plan compares the record with the one that would take its place, so no
// change reaches into the old one.
func TestNextLeavesTheOldRecordAlone(t *testing.T) {
	d := testDocument()
	was := d.Routes[0].Paths[0]
	now := was
	now.Application += "2"
	got := next(t, d, func(d *Document) error { d.Routes[0].Paths[0] = now; return nil })
	if d.Routes[0].Paths[0] != was || got.Routes[0].Paths[0] != now {
		t.Errorf("the old record holds %+v, the new one %+v", d.Routes[0].Paths[0], got.Routes[0].Paths[0])
	}
}
