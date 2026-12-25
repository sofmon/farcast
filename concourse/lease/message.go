package lease

import (
	"bytes"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// What a message may hold.
const (
	// Version is the shape of the messages. The paths carry it too.
	Version = 1

	// MaxValidFor is the longest a grant may last. When the kernel dies, the
	// site must close within about ten minutes (decision 10), also if a
	// mistake in the kernel wrote a longer time.
	MaxValidFor = 10 * time.Minute

	// MaxSpeedMbps is the most the route record allows too.
	MaxSpeedMbps = 10_000
)

// ErrMessage is a message that this version neither sends nor accepts.
var ErrMessage = errors.New("lease: this is not a message TechnoCore and the visitors' entrance send each other")

// errOtherVersion is a message that names another version than ours.
var errOtherVersion = errors.New("lease: this message is of another version")

// State is what TechnoCore has decided about the public side.
type State string

const (
	// Open: visitors are served, within the allowance.
	Open State = "open"
	// Resting: a tenth of the month's budget was used today. TechnoCore opens
	// the site again after midnight UTC.
	Resting State = "resting"
	// Closed: only the operator opens the site again.
	Closed State = "closed"
)

// Boot names one start of the entrance's program: 16 random bytes, made by
// NewHolder. The entrance's count begins at zero with each one.
//
// It is an array and not a string, so it cannot carry text. Its 26 letters are
// still chosen by the entrance, so do not print them.
type Boot [16]byte

// Lower case like the origin label (package routes), without padding.
var bootLetters = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

const bootLength = 26

// IsZero reports whether b names no start at all.
func (b Boot) IsZero() bool { return b == Boot{} }

func (b Boot) String() string { return bootLetters.EncodeToString(b[:]) }

// MarshalText makes a Boot a string in JSON: here and in TechnoCore's own
// checkpoint.
func (b Boot) MarshalText() ([]byte, error) { return []byte(b.String()), nil }

// UnmarshalText accepts only the one spelling MarshalText writes. 26 letters
// hold two bits more than 16 bytes, so without the comparison four spellings
// would name one start.
func (b *Boot) UnmarshalText(text []byte) error {
	var got Boot
	if len(text) != bootLength {
		return ErrMessage
	}
	if n, err := bootLetters.Decode(got[:], text); err != nil || n != len(got) || got.String() != string(text) {
		return ErrMessage
	}
	*b = got
	return nil
}

// Report is what the visitors' entrance says about itself. Every field is the
// entrance's own word, and an entrance that was taken over lies.
//
// So a number may be anything a uint64 holds, and DecodeReport does not refuse
// one for being absurd. TechnoCore must see it: it believes a count only up to
// what it allowed itself, and a higher one is a reason to stop the entrance.
// Sums of these numbers must saturate and never wrap round.
type Report struct {
	Version int  `json:"version"`
	Boot    Boot `json:"boot"`
	// GrantNumber is the number of the last grant the entrance accepted, 0
	// before the first.
	GrantNumber uint64 `json:"grant_number"`
	// Taken is every byte the entrance has asked its lease for since Boot,
	// with the 4% for packet headers in it (Charge). An honest one is never
	// above Allowed.
	Taken uint64 `json:"taken"`
	// Allowed is the total of the last grant that opened the site, or Taken
	// where more was taken before that grant came. It goes down with a grant
	// that allows less.
	Allowed uint64 `json:"allowed"`
	// Connections and Refused count visitors' connections since Boot.
	Connections uint64 `json:"connections"`
	Refused     uint64 `json:"refused"`
	// Revision is the revision of the route record the entrance works with, 0
	// before it has read one. So TechnoCore and `farcast publish` see when a
	// change has arrived.
	Revision uint64 `json:"revision"`
}

// Grant is TechnoCore's permission to send. Begin one with Report.NextGrant.
type Grant struct {
	Version int  `json:"version"`
	Boot    Boot `json:"boot"`
	// Number orders the grants for one Boot. It is above that of every grant
	// before it.
	Number uint64 `json:"number"`
	// Allowed is how many bytes the entrance may send in total since Boot. It
	// may be less than in an earlier grant: the newest one counts. Where more
	// was taken already, nothing more may be sent. What the earlier one allowed
	// may still be used until this one has arrived, so TechnoCore counts the
	// higher of the two until a Report shows this number.
	Allowed uint64 `json:"allowed"`
	// ValidForSeconds is how long the grant lasts, counted by the entrance
	// from when it accepts it.
	ValidForSeconds uint64 `json:"valid_for_seconds"`
	State           State  `json:"state"`
	// SpeedMbps is the speed for all visitors together.
	SpeedMbps uint64 `json:"speed_mbps"`
}

// Meter is what the separate meter says.
type Meter struct {
	Version int `json:"version"`
	// Sent is every byte the Pod has sent since it started. The entrance's
	// program may have restarted since, the Pod has not. Like the entrance's
	// counts it may be any number, and TechnoCore decides what to believe.
	Sent uint64 `json:"sent"`
}

// NextGrant begins the grant that answers r: for the same start of the
// entrance, with the next number. The caller fills in the rest.
//
// The number comes from the report, so a kernel that lost its checkpoint can
// still close a site. One that remembers a higher number of its own sends one
// above that: its last grant may still be on its way, and of two grants with
// one number the first to arrive wins. The allowance is another matter: it
// comes from TechnoCore's own books. An entrance that was taken over would
// report whatever Allowed gets it the most.
func (r Report) NextGrant() Grant {
	return Grant{Version: Version, Boot: r.Boot, Number: r.GrantNumber + 1}
}

// Follows reports whether r can come after last, the previous report of the
// same Pod: with another Boot, or with no count lower than before. A report
// that does not follow counts as no answer. For a Pod's first report last is
// the zero Report, and a field of last that the caller did not keep may be 0.
//
// It says nothing about Allowed, which a newer grant may lower, and nothing
// about numbers that are too high.
func (r Report) Follows(last Report) bool {
	return r.Boot != last.Boot ||
		r.GrantNumber >= last.GrantNumber && r.Taken >= last.Taken &&
			r.Connections >= last.Connections && r.Refused >= last.Refused
}

// LiveUntil is the time after which nothing is sent under this grant any more,
// when TechnoCore began the call at sent. The entrance counts from when it
// accepts the grant. In the worst case that is twice Timeout later: the
// connection took nearly all of TechnoCore's time, and the grant then nearly
// all of the entrance's. The entrance refuses a grant that it reads later than
// that (Server.reply), so a process that stood still does not move this time.
func (g Grant) LiveUntil(sent time.Time) time.Time { return sent.Add(2*Timeout + g.validFor()) }

// validFor is safe after check, which bounds the seconds.
func (g Grant) validFor() time.Duration { return time.Duration(g.ValidForSeconds) * time.Second }

// message is one of the three. check says what is wrong with it, or nothing,
// in our own words: it never repeats a value.
type message interface {
	Report | Grant | Meter
	check() string
}

func (r Report) check() string {
	switch {
	case r.Version != Version:
		return "it has another version"
	case r.Boot.IsZero():
		return "it names no start of the entrance"
	}
	return ""
}

func (g Grant) check() string {
	switch {
	case g.Version != Version:
		return "it has another version"
	case g.Boot.IsZero():
		return "it names no start of the entrance"
	case g.Number == 0:
		// Also what comes after the highest number there is: an entrance that
		// claims to have seen that one gets no further grant.
		return "it has no number"
	case g.ValidForSeconds > uint64(MaxValidFor/time.Second):
		return "it lasts longer than ten minutes"
	case g.SpeedMbps > MaxSpeedMbps:
		return "its speed is out of range"
	}
	switch g.State {
	case Open:
		// Zero must not come to mean "no limit" in the entrance.
		if g.SpeedMbps == 0 {
			return "it opens the site with no speed limit"
		}
	case Resting, Closed:
	default:
		return "its state is none of open, resting and closed"
	}
	return ""
}

func (m Meter) check() string {
	if m.Version != Version {
		return "it has another version"
	}
	return ""
}

// EncodeReport, EncodeGrant and EncodeMeter write a message in its one form.
// They refuse one that the other side would refuse.
func EncodeReport(r Report) ([]byte, error) { return encode(r) }

// EncodeGrant writes a grant.
func EncodeGrant(g Grant) ([]byte, error) { return encode(g) }

// EncodeMeter writes the separate meter's answer.
func EncodeMeter(m Meter) ([]byte, error) { return encode(m) }

// DecodeReport, DecodeGrant and DecodeMeter read a message from the other
// side. The error never carries a byte of it.
func DecodeReport(raw []byte) (Report, error) { return decode[Report](raw) }

// DecodeGrant reads a grant.
func DecodeGrant(raw []byte) (Grant, error) { return decode[Grant](raw) }

// DecodeMeter reads the separate meter's answer.
func DecodeMeter(raw []byte) (Meter, error) { return decode[Meter](raw) }

func encode[M message](m M) ([]byte, error) {
	if wrong := m.check(); wrong != "" {
		return nil, fmt.Errorf("%w: %s", ErrMessage, wrong)
	}
	return json.Marshal(m)
}

// decode accepts a message only in the exact form encode writes it.
//
// So it writes what it read again and compares. That one comparison refuses an
// unknown field, a field written twice or in other letters, a missing field,
// anything after the message, and every second way to write a number or a
// string, without a rule for each. Both ends are this package, so there is no
// one to be lenient with.
func decode[M message](raw []byte) (M, error) {
	var none, m M
	if len(raw) > MaxMessage {
		return none, fmt.Errorf("%w: it is longer than 4 KiB", ErrMessage)
	}
	// The version first: another one has other fields, and "unknown field"
	// would send the operator looking for the wrong thing.
	var version struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(raw, &version) != nil || version.Version == 0 {
		return none, ErrMessage
	}
	if version.Version != Version {
		return none, errOtherVersion
	}
	// The library's error quotes what it read, so it goes no further.
	if json.Unmarshal(raw, &m) != nil {
		return none, ErrMessage
	}
	again, err := encode(m)
	if err != nil {
		return none, err
	}
	if !bytes.Equal(again, raw) {
		return none, fmt.Errorf("%w: it is not written the way FarCast writes it", ErrMessage)
	}
	return m, nil
}
