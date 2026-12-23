// Package schedule decides when a model is up, and for whose work.
//
// It is arithmetic on a clock and a list. Nothing here reads a store, a
// cluster or the time, so a month of schedules is planned in milliseconds in a
// test, and the plan a person was shown is the plan that runs.
package schedule

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Always is the rhythm of a model that is never let go.
const Always = "always"

// MinWithin is the least slack a task may have. A model takes minutes to
// start, so work that could not wait this long would always be late.
const MinWithin = 15 * time.Minute

// maxDefaultWithin caps the slack of a task that states neither a time nor a
// slack.
const maxDefaultWithin = 12 * time.Hour

// Rhythm is when a task's work falls due: how often, at what time of day, in
// which time zone, and how late it may start. Parse is the only way to one.
type Rhythm struct {
	every  string
	hours  int // every n hours; 0 for the others
	hour   int
	minute int
	hasAt  bool
	within time.Duration
	zone   *time.Location
}

// Parse reads a schedule as a manifest or the operator writes it.
//
// every is <n>h, day, week, month or always. Hours are counted from midnight,
// so only a number that divides the day is taken: "every 5 hours" from
// midnight would be four hours at the end of each day. at is HH:MM, for a day,
// a week (its Monday) or a month (its 1st). within is a Go duration, and its
// default is an hour for a task with a time, and otherwise half the period, at
// most twelve hours. zone is an IANA name.
func Parse(every, at, within, zone string) (Rhythm, error) {
	r := Rhythm{every: every}
	// "Local" would be the gateway's own, which is nobody's.
	if zone == "" || zone == "Local" {
		return Rhythm{}, errors.New("a schedule needs a time zone, such as Europe/Copenhagen")
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return Rhythm{}, errors.New("the time zone is not one this version knows; use a name such as Europe/Copenhagen")
	}
	r.zone = loc

	var period time.Duration
	switch every {
	case "day":
		period = 24 * time.Hour
	case "week":
		period = 7 * 24 * time.Hour
	case "month":
		period = 28 * 24 * time.Hour
	case Always:
		if at != "" || within != "" {
			return Rhythm{}, errors.New("a task that is always on has no time and no slack")
		}
		return r, nil
	default:
		n, err := strconv.Atoi(strings.TrimSuffix(every, "h"))
		if err != nil || !strings.HasSuffix(every, "h") || strconv.Itoa(n)+"h" != every || n < 1 || n > 12 || 24%n != 0 {
			return Rhythm{}, errors.New("how often must be 1h, 2h, 3h, 4h, 6h, 8h, 12h, day, week, month or always")
		}
		if at != "" {
			return Rhythm{}, errors.New("a time goes with day, week or month; hours are counted from midnight")
		}
		r.hours, period = n, time.Duration(n)*time.Hour
	}

	if at != "" {
		t, err := time.Parse("15:04", at)
		if err != nil || len(at) != len("15:04") {
			return Rhythm{}, errors.New("the time must be written as HH:MM, from 00:00 to 23:59")
		}
		r.hour, r.minute, r.hasAt = t.Hour(), t.Minute(), true
	}

	switch {
	case within != "":
		d, err := time.ParseDuration(within)
		if err != nil {
			return Rhythm{}, errors.New("how late it may start must be a duration, such as 30m or 3h")
		}
		if d < MinWithin || d > period {
			return Rhythm{}, fmt.Errorf("how late it may start must be from %s to %s", short(MinWithin), short(period))
		}
		r.within = d
	case r.hasAt:
		r.within = time.Hour
	default:
		r.within = min(period/2, maxDefaultWithin)
	}
	return r, nil
}

// Every, At, Within and Zone are the schedule as Parse reads it, with the
// defaults filled in.
func (r Rhythm) Every() string { return r.every }

func (r Rhythm) At() string {
	if !r.hasAt {
		return ""
	}
	return fmt.Sprintf("%02d:%02d", r.hour, r.minute)
}

func (r Rhythm) Within() time.Duration { return r.within }

func (r Rhythm) Zone() string {
	if r.zone == nil {
		return ""
	}
	return r.zone.String()
}

// Always reports a model that is never let go. It has no slots.
func (r Rhythm) Always() bool { return r.every == Always }

// Next is the first slot after t. It is the zero time for a rhythm that has
// none.
func (r Rhythm) Next(t time.Time) time.Time {
	var next time.Time
	for _, slot := range r.around(t) {
		if slot.After(t) && (next.IsZero() || slot.Before(next)) {
			next = slot
		}
	}
	return next
}

// Last is the newest slot at t or before it, the zero time for a rhythm that
// has none.
func (r Rhythm) Last(t time.Time) time.Time {
	var last time.Time
	for _, slot := range r.around(t) {
		if !slot.After(t) && slot.After(last) {
			last = slot
		}
	}
	return last
}

// around is every slot of the period t is in and of the ones on either side,
// in no order. Each is a time on the wall clock, so a day of 23 or 25 hours
// has its slots where a person would look for them. One that falls into the
// hour a clock skips is moved by it, and may then coincide with another.
func (r Rhythm) around(t time.Time) []time.Time {
	if r.zone == nil || r.Always() {
		return nil
	}
	local := t.In(r.zone)
	y, m, d := local.Date()
	at := func(m time.Month, d, hour int) time.Time {
		return time.Date(y, m, d, hour, r.minute, 0, 0, r.zone).UTC()
	}
	var out []time.Time
	for i := -1; i <= 1; i++ {
		switch r.every {
		case "day":
			out = append(out, at(m, d+i, r.hour))
		case "week":
			monday := d - (int(local.Weekday())+6)%7
			out = append(out, at(m, monday+7*i, r.hour))
		case "month":
			out = append(out, at(m+time.Month(i), 1, r.hour))
		default:
			for h := 0; h < 24; h += r.hours {
				out = append(out, at(m, d+i, h))
			}
		}
	}
	return out
}

// short writes a duration without its empty parts.
func short(d time.Duration) string {
	if d >= 48*time.Hour && d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%d days", d/(24*time.Hour))
	}
	s := strings.TrimSuffix(d.String(), "0s")
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
