package routes

import (
	"encoding/json"
	"slices"
	"time"
)

// Known is what other places say about an instance's public side: the parts of
// Concourse, TechnoCore, and the machine that a command runs on. Any of it may
// be empty.
type Known struct {
	// Since is the first day on which something was public, as TechnoCore keeps
	// it, or "". Today is the day for [Document.Since] when neither the damaged
	// record nor this names one.
	Since string
	Today time.Time
	// Revision, Raised and Rekey are numbers that only go up, as somebody last
	// saw them. Whoever saw one takes a lower one for old news.
	Revision, Raised, Rekey int64

	Account              string
	Address, AddressName string
	Hostnames            []string // that were open
}

// Rescue makes the record that takes the place of one which [Parse] refuses, or
// of one that is gone. Nothing is open in it. `farcast publish rm --everything`
// alone uses it: to close is right whatever the old record said, and without a
// new record nothing could be closed or opened again.
//
// It keeps each value of the old record that is right by itself, and takes one
// from known where there is none. Every hostname that it finds goes into the
// list of the former ones. The result has passed [Document.Validate].
func Rescue(raw []byte, known Known) *Document {
	// A record that is no JSON, or not an object, leaves this empty.
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)

	d := &Document{Version: Version, Since: known.Today.UTC().Format(time.DateOnly), Revision: 1}
	// keep changes the record, unless that makes it wrong.
	keep := func(change func(*Document)) bool {
		next := *d
		next.Former = slices.Clone(d.Former)
		change(&next)
		if next.Validate() != nil {
			return false
		}
		*d = next
		return true
	}
	// highest is the higher one. One so high that adding to it would soon
	// overflow was never written by farcast.
	highest := func(here, seen int64) int64 {
		if here >= 1<<62 {
			here = 0
		}
		return max(here, seen, 0)
	}

	keep(func(d *Document) { d.Since = known.Since })
	keep(func(d *Document) { d.Since = valueOf[string](fields["since"]) })
	d.Revision = highest(valueOf[int64](fields["revision"]), known.Revision) + 1
	d.Rekey = highest(valueOf[int64](fields["rekey"]), known.Rekey)
	d.Replaced = highest(valueOf[int64](fields["replaced"]), 0)

	budget := valueOf[Budget](fields["budget"])
	keep(func(d *Document) { d.Budget.MonthlyUSDCents = budget.MonthlyUSDCents })
	d.Budget.Raised = highest(budget.Raised, known.Raised)
	keep(func(d *Document) { d.Speed = valueOf[Speed](fields["speed"]) })
	keep(func(d *Document) { d.DoorImage = valueOf[string](fields["door_image"]) })
	keep(func(d *Document) { d.EntranceKey = valueOf[string](fields["entrance_key"]) })
	for _, account := range []string{valueOf[string](fields["acme_account"]), known.Account} {
		if account != "" && keep(func(d *Document) { d.ACMEAccount = account }) {
			break
		}
	}
	for _, a := range [][2]string{
		{valueOf[string](fields["address"]), valueOf[string](fields["address_name"])},
		{known.Address, known.AddressName},
	} {
		if a[0] != "" && keep(func(d *Document) { d.Address, d.AddressName = a[0], a[1] }) {
			break
		}
	}

	var names []string
	for _, route := range valueOf[[]json.RawMessage](fields["routes"]) {
		names = append(names, valueOf[struct {
			Hostname string `json:"hostname"`
		}](route).Hostname)
	}
	for _, former := range valueOf[[]json.RawMessage](fields["former"]) {
		names = append(names, valueOf[string](former))
	}
	for _, h := range append(names, known.Hostnames...) {
		// One that is there already, that is no hostname, or for which there is
		// no room, is left out.
		keep(func(d *Document) { d.Former = append(d.Former, h) })
	}
	slices.Sort(d.Former)
	return d
}

// valueOf is the value in raw, or an empty one when raw holds something else.
func valueOf[T any](raw json.RawMessage) T {
	var v T
	if json.Unmarshal(raw, &v) != nil {
		var none T
		return none
	}
	return v
}
