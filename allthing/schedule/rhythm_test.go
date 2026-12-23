package schedule

import (
	"strings"
	"testing"
	"time"
)

func rhythm(t testing.TB, every, at, within, zone string) Rhythm {
	t.Helper()
	r, err := Parse(every, at, within, zone)
	if err != nil {
		t.Fatalf("Parse(%q, %q, %q, %q): %v", every, at, within, zone, err)
	}
	return r
}

func when(t testing.TB, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func TestASlotIsWhereAPersonWouldLookForIt(t *testing.T) {
	for _, c := range []struct{ every, at, zone, after, want string }{
		{"6h", "", "UTC", "2026-12-23T05:59:00Z", "2026-12-23T06:00:00Z"},
		{"6h", "", "UTC", "2026-12-23T18:00:00Z", "2026-12-24T00:00:00Z"},
		// Midnight is the task's own, not Greenwich's.
		{"12h", "", "Asia/Kolkata", "2026-12-23T00:00:00Z", "2026-12-23T06:30:00Z"},
		{"day", "07:00", "Europe/Copenhagen", "2026-12-23T07:00:00Z", "2026-12-24T06:00:00Z"},
		{"day", "", "Europe/Copenhagen", "2026-12-23T12:00:00Z", "2026-12-23T23:00:00Z"},
		// A week's Monday and a month's first.
		{"week", "", "UTC", "2026-12-23T12:00:00Z", "2026-12-28T00:00:00Z"},
		{"week", "08:30", "UTC", "2026-12-28T08:29:00Z", "2026-12-28T08:30:00Z"},
		{"week", "08:30", "UTC", "2026-12-27T23:00:00Z", "2026-12-28T08:30:00Z"},
		{"month", "09:00", "UTC", "2026-12-01T09:00:00Z", "2027-01-01T09:00:00Z"},
		// The hour a clock skips in spring, and the one it repeats in autumn:
		// seven in the morning stays seven in the morning.
		{"day", "07:00", "Europe/Copenhagen", "2027-03-27T12:00:00Z", "2027-03-28T05:00:00Z"},
		{"day", "07:00", "Europe/Copenhagen", "2027-10-30T12:00:00Z", "2027-10-31T06:00:00Z"},
	} {
		got := rhythm(t, c.every, c.at, "", c.zone).Next(when(t, c.after))
		if !got.Equal(when(t, c.want)) {
			t.Errorf("every %s at %q in %s, after %s: %s, want %s", c.every, c.at, c.zone, c.after, got.Format(time.RFC3339), c.want)
		}
	}
}

// Next and Last agree on what the slots are, and none is lost or doubled where
// a clock is changed.
func TestSlotsOfAYear(t *testing.T) {
	for _, zone := range []string{"UTC", "Europe/Copenhagen", "America/New_York", "Australia/Lord_Howe", "Asia/Kolkata"} {
		for _, c := range []struct {
			every, at string
			want      int
			slack     int
		}{
			{"1h", "", 8760, 1}, {"6h", "", 1460, 0}, {"12h", "", 730, 0}, {"day", "02:30", 365, 0}, {"day", "", 365, 0},
			{"week", "02:30", 52, 1}, {"month", "", 12, 0},
		} {
			r := rhythm(t, c.every, c.at, "", zone)
			from, to := when(t, "2027-01-10T00:07:00Z"), when(t, "2028-01-10T00:07:00Z")
			n := 0
			for at := r.Next(from); at.Before(to); at = r.Next(at) {
				if last := r.Last(at); !last.Equal(at) {
					t.Fatalf("%s every %s: Last(%s) = %s", zone, c.every, at, last)
				}
				if before := r.Last(at.Add(-time.Second)); !before.Before(at) || !r.Next(before).Equal(at) {
					t.Fatalf("%s every %s: the slot before %s is %s, whose next is %s", zone, c.every, at, before, r.Next(before))
				}
				n++
			}
			if n < c.want-c.slack || n > c.want+c.slack {
				t.Errorf("%s every %s: %d slots in a year, want %d", zone, c.every, n, c.want)
			}
		}
	}
}

func TestTheDefaultSlack(t *testing.T) {
	for _, c := range []struct {
		every, at, within string
		want              time.Duration
	}{
		{"day", "07:00", "", time.Hour}, {"week", "07:00", "", time.Hour},
		{"1h", "", "", 30 * time.Minute}, {"6h", "", "", 3 * time.Hour},
		{"day", "", "", 12 * time.Hour}, {"month", "", "", 12 * time.Hour},
		{"day", "07:00", "3h", 3 * time.Hour},
	} {
		if got := rhythm(t, c.every, c.at, c.within, "UTC").Within(); got != c.want {
			t.Errorf("every %s at %q within %q: %s, want %s", c.every, c.at, c.within, got, c.want)
		}
	}
}

func TestAScheduleThatIsNotOneIsRefused(t *testing.T) {
	for _, c := range [][4]string{
		{"", "", "", "UTC"}, {"5h", "", "", "UTC"}, {"24h", "", "", "UTC"}, {"0h", "", "", "UTC"}, {"-6h", "", "", "UTC"},
		{"06h", "", "", "UTC"}, {"+6h", "", "", "UTC"}, {"6", "", "", "UTC"}, {"6hh", "", "", "UTC"}, {"Day", "", "", "UTC"}, {"6h", "07:00", "", "UTC"},
		{"day", "7:00", "", "UTC"}, {"day", "24:00", "", "UTC"}, {"day", "07:60", "", "UTC"}, {"day", "07:00:00", "", "UTC"},
		{"1h", "", "2h", "UTC"}, {"1h", "", "14m", "UTC"}, {"day", "", "-1h", "UTC"}, {"day", "", "soon", "UTC"},
		{"always", "07:00", "", "UTC"}, {"always", "", "1h", "UTC"},
		{"day", "", "", ""}, {"day", "", "", "Local"}, {"day", "", "", "Mars/Olympus"}, {"day", "", "", "../../etc/passwd"},
	} {
		_, err := Parse(c[0], c[1], c[2], c[3])
		if err == nil {
			t.Errorf("Parse%q was accepted", c)
			continue
		}
		// These sentences travel to the operator's terminal and into logs.
		if strings.Contains(err.Error(), "passwd") || strings.Contains(err.Error(), "Olympus") || strings.Contains(err.Error(), "soon") {
			t.Errorf("Parse%q repeats what it was given: %v", c, err)
		}
	}
	if r := rhythm(t, "always", "", "", "UTC"); !r.Always() || !r.Next(time.Now()).IsZero() || !r.Last(time.Now()).IsZero() {
		t.Error("always has slots")
	}
}
