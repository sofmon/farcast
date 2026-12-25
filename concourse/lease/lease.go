// Package lease is what TechnoCore and the visitors' entrance say to each
// other: how much the entrance may send, and how much it has sent
// ([ADR 0026] decision 10).
//
// The entrance serves only while it holds a lease: permission for a stated
// number of bytes, for a few minutes. TechnoCore calls the entrance, and the
// entrance never calls TechnoCore. With no lease the entrance sends nothing,
// so a kernel that is dead, cut off or out of budget closes the site, and
// nobody has to do anything for that.
//
// # Who is on the other side
//
// The entrance faces strangers, so TechnoCore treats it as already taken over.
// An answer has a size limit and one deadline for the whole call. What comes
// out of it is numbers and one identifier of fixed length: no error in this
// package carries a byte that the other side chose. The numbers may still be
// lies (Report).
//
// The entrance's port is reachable by whoever gets past its NetworkPolicy. So
// each side accepts only the other's exact certificate, compared byte for
// byte. No name, no date and no authority is looked at, because none of them
// says more than that.
//
// # One round
//
//	TechnoCore                         the visitors' entrance
//	POST /v1/report              ->
//	                             <-    Report: this start's Boot, bytes taken
//	(settles, writes it down)
//	POST /v1/grant, Grant        ->    Holder.Accept
//	                             <-    Report: the grant is in force
//	                                   Holder.Take before every send
//
// A separate meter, with its own key and port, answers POST /v1/meter with
// what the Pod has really sent.
//
// # Why nothing is given twice
//
// Allowed is a total since the entrance started, never "so many more". So a
// grant that is sent again after a lost answer allows nothing new. Every grant
// has a number, one above the number in the Report it answers, and an entrance
// refuses a number it has passed. So a late or repeated grant can neither open
// a site that a newer one closed nor close one that a newer one opened. A
// newer grant always wins, also when it allows less than the one before. The
// Boot ties a grant to one start of the entrance: after a restart the count is
// zero and every earlier grant is refused, so a restart refills nothing.
//
// # Why a grant says "for so long" and not "until"
//
// A grant carries a duration, and the entrance counts it on its own monotonic
// clock from the moment it accepts the grant. The two run on different
// machines. If the grant named a time of day, an entrance whose clock was an
// hour slow would keep a lease an hour too long, and nobody would notice. The
// price is the time a grant is on its way, a few seconds at most.
// Grant.LiveUntil adds it, on TechnoCore's side, where the money is counted.
//
// The package logs nothing. It uses only Go's standard library, so the kernel,
// the entrance, the meter and farcast, which makes the keys, can all link it.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package lease

import (
	"context"
	"errors"
	"time"
)

const (
	// LeasePort is where the visitors' entrance answers TechnoCore.
	LeasePort = 10446
	// MeterPort is where the separate meter answers TechnoCore. The meter runs
	// in the entrance's Pod with a key and a certificate of its own, which the
	// entrance cannot read.
	MeterPort = 10447

	// Timeout is the longest one call may take, from the first packet to the
	// last byte of the answer. It is one deadline and not a pause between
	// bytes, so an answer that drips does not extend it. Both sides keep it.
	Timeout = 5 * time.Second

	// MaxMessage is the most a message may be, each way.
	MaxMessage = 4 << 10

	// maxWire is the most either side reads from one connection, encryption
	// and certificates included. A whole call needs about 5 KiB, and at most
	// 4 KiB more. Without this, Go's TLS would hold up to 256 KiB of
	// certificates for a peer that has proved nothing.
	maxWire = 32 << 10
)

// Why a call to the entrance or to the meter failed. A *CallError carries one
// of them, found with errors.Is.
//
// They are whole sentences together with the name of the part, because the
// kernel publishes them and the operator reads them. They are fixed: what the
// other side said is never part of them.
var (
	ErrUnreachable = errors.New("cannot be reached: nothing accepts a connection at its address")
	ErrTimeout     = errors.New("did not answer completely within 5 seconds")
	ErrNoAnswer    = errors.New("closed the connection without an answer. It does that while it starts or stops, and when too many others connect to it at once. TechnoCore asks again at its next look")
	ErrCertificate = errors.New("showed another certificate than the one TechnoCore has for it, so TechnoCore told it nothing. `farcast redeploy` makes new ones for all parts")
	// ErrOwnCertificate is the same from the other side: it does not know
	// TechnoCore's certificate.
	ErrOwnCertificate = errors.New("expects another certificate than TechnoCore's, so it told TechnoCore nothing. `farcast redeploy` makes new ones for all parts")
	ErrRefused        = errors.New("refused the grant, because it had restarted or had already taken a newer grant")
	ErrUnable         = errors.New("answered that it cannot read its own count")
	ErrAnswer         = errors.New("gave an answer that FarCast's own part never gives, and TechnoCore ignored it")
	ErrVersion        = errors.New("comes from another version of FarCast and does not understand this one. `farcast redeploy` replaces it")

	// ErrGaveUp is a call that TechnoCore's own context ended before the 5
	// seconds were over, so it says nothing about the other side. errors.Is
	// finds it as context.Canceled too.
	ErrGaveUp error = gaveUp{}
)

type gaveUp struct{}

func (gaveUp) Error() string        { return "had not answered yet when TechnoCore itself ended the call" }
func (gaveUp) Is(target error) bool { return target == context.Canceled }

// CallError is a call that brought no usable answer.
//
// After a failed Grant nobody knows whether the entrance took it: the answer
// may be what was lost. So TechnoCore counts the grant as given.
type CallError struct {
	// Part is the name of what was called: "the visitors' entrance" or "the
	// separate meter".
	Part string
	// Err is one of the errors above.
	Err error
}

func (e *CallError) Error() string { return e.Part + " " + e.Err.Error() }
func (e *CallError) Unwrap() error { return e.Err }
