package routes

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// A Change is one thing that `farcast publish` or `farcast redeploy` does to
// the record.
type Change func(*Document) error

// Next is the record that a command writes in place of d: a copy, one revision
// higher, with these changes. d stays as it is, so a plan can compare the two.
//
// The result has passed [Document.Validate], and it is not stored yet. The
// command writes it at the version that it read, so two machines cannot
// overwrite each other (decision 2).
func (d *Document) Next(changes ...Change) (*Document, error) {
	next := *d
	next.Version = Version
	next.Revision++
	next.Routes = slices.Clone(d.Routes)
	for i := range next.Routes {
		next.Routes[i].Paths = slices.Clone(next.Routes[i].Paths)
	}
	next.Former = slices.Clone(d.Former)
	for _, change := range changes {
		if err := change(&next); err != nil {
			return nil, err
		}
	}
	if err := next.Validate(); err != nil {
		return nil, err
	}
	return &next, nil
}

// ErrNotOpen is a hostname that has no route.
var ErrNotOpen = errors.New("it is not open")

// ErrNeverPublished is a change that only an instance with something public can
// have.
var ErrNeverPublished = errors.New("nothing was ever public on this instance")

// Shared is what the first `publish add` settles for the whole instance.
type Shared struct {
	DoorImage   string
	Address     string
	AddressName string

	// ACMEAccount is used where the record has none yet. One that is there
	// stays: DNS may name it already, and only [Rekey] replaces it.
	ACMEAccount string

	// EntranceKey is a new key for the entrance, or "" to keep the one that is
	// in the record. A new one is needed when the private half is lost. That is
	// possible as long as nothing is open, because no door asks for it then.
	EntranceKey string
}

// Prepare fills in what all routes share, before the first of them is opened.
// It is for a record without a route: an open site's address, account or door
// is not changed by opening another one.
//
// An instance can get another address when nothing is open. Then no old
// hostname can lead to it, so the list of those is emptied.
func Prepare(s Shared, now time.Time) Change {
	return func(d *Document) error {
		if len(d.Routes) > 0 {
			return errors.New("something is public already, so what it shares stays as it is")
		}
		if d.Since == "" {
			d.Since = now.UTC().Format(time.DateOnly)
		}
		if d.Address != s.Address {
			d.Former = nil
		}
		d.Address, d.AddressName, d.DoorImage = s.Address, s.AddressName, s.DoorImage
		if d.ACMEAccount == "" {
			d.ACMEAccount = s.ACMEAccount
		}
		if s.EntranceKey != "" {
			d.EntranceKey = s.EntranceKey
		}
		return nil
	}
}

// SetBudget sets what public traffic may cost in a month and how fast all of it
// may be. It also asks the kernel to open a closed site again, which it does
// once for each call, so the amounts may be the same as before.
func SetBudget(monthlyUSDCents int64, totalMbps int) Change {
	return func(d *Document) error {
		if monthlyUSDCents <= 0 || totalMbps <= 0 {
			return errors.New("the monthly budget and the speed must be above zero. `farcast publish rm` closes a site")
		}
		d.Budget.MonthlyUSDCents, d.Speed.TotalMbps = monthlyUSDCents, totalMbps
		d.Budget.Raised++
		return nil
	}
}

// Announce puts a hostname into the list of the former ones, also when it was
// never open: its DNS record may lead to the instance's address, because `publish
// add` says what to set there before the route exists. Without that, nobody
// would look for it before the address is given back.
//
// It is the first thing that `publish add` writes, so that another command sees
// that one is on its way. [Open] takes the hostname out again. For one that is
// open, or in the list already, only the record's revision changes.
func Announce(hostname string) Change {
	return func(d *Document) error {
		if !d.published() {
			return ErrNeverPublished
		}
		if err := CheckHostname(hostname); err != nil {
			return err
		}
		if !slices.Contains(d.Former, hostname) &&
			!slices.ContainsFunc(d.Routes, func(r Route) bool { return r.Hostname == hostname }) {
			d.Former = append(d.Former, hostname)
		}
		return nil
	}
}

// Open opens a hostname for one application. One that is open already is
// refused, also for the same application: a caller looks first.
func Open(hostname string, to Path) Change {
	return func(d *Document) error {
		if slices.ContainsFunc(d.Routes, func(r Route) bool { return r.Hostname == hostname }) {
			return fmt.Errorf("%s is open already", show(hostname))
		}
		d.Routes = append(d.Routes, Route{Protocol: ProtocolHTTPS, Port: PortHTTPS, Hostname: hostname, OpenedIn: OpenedInPod, Paths: []Path{to}})
		d.Former = slices.DeleteFunc(d.Former, func(h string) bool { return h == hostname })
		return nil
	}
}

// Close closes a hostname, and remembers it: its DNS record may still lead to
// the instance's address. It gives [ErrNotOpen] for one without a route.
func Close(hostname string) Change {
	return func(d *Document) error {
		i := slices.IndexFunc(d.Routes, func(r Route) bool { return r.Hostname == hostname })
		if i < 0 {
			return fmt.Errorf("%s: %w", show(hostname), ErrNotOpen)
		}
		d.Routes = slices.Delete(d.Routes, i, i+1)
		d.Former = append(d.Former, hostname)
		return nil
	}
}

// Rekey asks the certificate renewer for new certificates, and to revoke the
// old ones. account is the new account at the certificate authority, or "" to
// keep the one there is.
func Rekey(account string) Change {
	return func(d *Document) error {
		if !d.published() {
			return ErrNeverPublished
		}
		d.Rekey++
		if account != "" {
			d.ACMEAccount = account
		}
		return nil
	}
}

// Replace has every public part start again, with this image of the app's door.
func Replace(doorImage string) Change {
	return func(d *Document) error {
		if !d.published() {
			return ErrNeverPublished
		}
		d.Replaced++
		d.DoorImage = doorImage
		return nil
	}
}

// published reports whether the record held something before [Document.Next]
// raised its revision.
func (d *Document) published() bool { return d.Since != "" }
