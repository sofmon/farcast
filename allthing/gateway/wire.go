//go:build go1.27

// Package gateway is AllThing's server: where applications and the operator
// ask, and where every request is answered or refused.
//
// Phase 6.0 is this file: the wire contract with applications, and how a
// request is read. ../docs/wire.md is the normative text, and the fixtures
// beside it are what both ends are tested against. The server that speaks it
// is 6.1.
package gateway

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
)

// Wire codes, mirroring sdk/go/aiwire.go, where each is AICode… instead.
//
// The SDK is a separate Go module with no dependencies, so it cannot import
// this package and the list exists twice on purpose. A test asserts that the
// two agree. If it fails, make them match and leave the assertion alone: an
// application deployed today must still classify correctly against a gateway
// built years later. A code may be added, but never renamed or reused.
const (
	CodeStarting   = "starting"
	CodeAsleep     = "asleep"
	CodePending    = "pending"
	CodeHeld       = "held"
	CodeRefused    = "refused"
	CodeUndeclared = "undeclared"
	CodePermission = "permission"
	CodeSealed     = "sealed"
	CodeFailed     = "failed"
	CodeGone       = "gone"
	CodeTooLarge   = "too-large"
	CodeBadRequest = "bad-request"
	// CodeUnsupported answers a call this gateway does not have.
	CodeUnsupported = "unsupported"
)

// CodeUpstream says that the model broke off or answered with nonsense. The
// SDK has no word for it on purpose: to an application it is one more way for
// AI to be unavailable, which is what an unknown code means there.
const CodeUpstream = "upstream"

// httpStatus is the status each code travels with. It is advice for whatever
// stands between the two ends; the code decides.
var httpStatus = map[string]int{
	CodeStarting:    http.StatusServiceUnavailable,
	CodeAsleep:      http.StatusServiceUnavailable,
	CodePending:     http.StatusAccepted,
	CodeHeld:        http.StatusServiceUnavailable,
	CodeRefused:     http.StatusForbidden,
	CodeUndeclared:  http.StatusForbidden,
	CodePermission:  http.StatusForbidden,
	CodeSealed:      http.StatusServiceUnavailable,
	CodeFailed:      http.StatusBadGateway,
	CodeGone:        http.StatusGone,
	CodeTooLarge:    http.StatusRequestEntityTooLarge,
	CodeBadRequest:  http.StatusBadRequest,
	CodeUnsupported: http.StatusNotFound,
	CodeUpstream:    http.StatusBadGateway,
}

// HTTPStatus is the status a code travels with, 500 for one nobody declared.
func HTTPStatus(code string) int {
	if s, ok := httpStatus[code]; ok {
		return s
	}
	return http.StatusInternalServerError
}

// Header names. What a request is allowed to do travels in headers and what it
// says travels in the body, so a request can be refused before a word of its
// content is read.
const (
	HeaderPrivacy = "X-Farcast-Privacy"
	HeaderDepth   = "X-Farcast-Depth"
	HeaderCode    = "X-Farcast-Code"
	// HeaderRetryAfter carries whole seconds, never a date.
	HeaderRetryAfter = "Retry-After"
)

// Event names of a streamed answer.
const (
	EventState = "state"
	EventDelta = "delta"
	EventDone  = "done"
	EventError = "error"
)

const (
	// MaxRequestBytes bounds the body of a request.
	MaxRequestBytes = 4 << 20
	// Heartbeat is the longest a stream stays silent. A client gives a stream
	// up after four of them.
	Heartbeat = 15 * time.Second
)

// Words of the status document: the condition of the private models for one
// depth, and why they are held down.
const (
	StateReady    = "ready"
	StateStarting = "starting"
	StateAsleep   = "asleep"
	StateHeld     = "held"
	StateAbsent   = "absent"

	HoldCost     = "cost"
	HoldStorage  = "storage"
	HoldRuntime  = "runtime"
	HoldOperator = "operator"
)

// Bodies.
type (
	// MessagesBody is what a request says: the body of a chat and of
	// submitted work alike.
	MessagesBody struct {
		Messages []backend.Message `json:"messages"`
	}

	// Usage counts what an answer used.
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	}

	// Served is what every finished answer says about itself. No field is
	// ever left empty. It is the data of a done event.
	//
	// Its first field is where the content went and not who wrote the answer:
	// external as soon as any of it was sent to a public model, also when a
	// private one answered in the end.
	Served struct {
		Served backend.Privacy `json:"served"`
		Depth  backend.Depth   `json:"depth"`
		Usage  Usage           `json:"usage"`
	}

	// StateData is the data of a state event.
	StateData struct{}

	// DeltaData is the data of a delta event.
	DeltaData struct {
		Content string `json:"content"`
	}

	// ErrorBody is the body of every refusal, and the data of an error event.
	// The message is fixed text from this package's source. It never holds a
	// piece of a prompt, a name, or what a model or a provider said.
	ErrorBody struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}

	// AcceptedBody answers submitted work.
	AcceptedBody struct {
		ID string `json:"id"`
	}

	// ResultBody is the answer to submitted work.
	ResultBody struct {
		Content string `json:"content"`
		Served
		AnsweredAt Moment `json:"answered_at"`
	}

	// StatusBody is the condition of AllThing for the application that asks.
	// It names no model, provider or price.
	StatusBody struct {
		Depths map[backend.Depth]DepthState `json:"depths"`
	}

	// DepthState is the condition of one depth.
	DepthState struct {
		Private  string `json:"private"`
		Hold     string `json:"hold,omitempty"`
		External bool   `json:"external"`
	}
)

// Moment is a time as the contract writes it: RFC 3339, in UTC, in whole
// seconds.
type Moment struct{ time.Time }

// MarshalJSON implements json.Marshaler. Without it the embedded time would
// write its own zone and its nanoseconds.
func (m Moment) MarshalJSON() ([]byte, error) {
	return []byte(`"` + m.UTC().Format(time.RFC3339) + `"`), nil
}

// Refusal is an answer given instead of serving a request: the code an
// application acts on, and fixed text for whoever reads its log.
type Refusal struct {
	Code    string
	Message string
}

func (r *Refusal) Error() string { return r.Code + ": " + r.Message }

func badRequest(message string) *Refusal { return &Refusal{Code: CodeBadRequest, Message: message} }

// Terms is what a request to answer now may do: whether its content may leave
// the instance, and how much thought it needs.
type Terms struct {
	Privacy backend.Privacy
	Depth   backend.Depth
}

// ReadTerms reads the terms of a chat from its headers.
func ReadTerms(h http.Header) (Terms, error) {
	if err := knownHeaders(h, HeaderPrivacy, HeaderDepth); err != nil {
		return Terms{}, err
	}
	privacy, err := parsePrivacy(h)
	if err != nil {
		return Terms{}, err
	}
	depth, err := parseDepth(h)
	if err != nil {
		return Terms{}, err
	}
	return Terms{Privacy: privacy, Depth: depth}, nil
}

// NoTerms is for every other call, which has none to state: work has the
// privacy and the depth of its task. A request that states one anyway is
// refused. Its sender may believe that it kept something private.
func NoTerms(h http.Header) error { return knownHeaders(h) }

// knownHeaders refuses a header of FarCast's own that a call does not have,
// for the reason ReadMessages refuses a field: the sender meant something by
// it, and must not find out later that it was ignored.
func knownHeaders(h http.Header, known ...string) error {
	const prefix = "X-Farcast-"
next:
	for name := range h {
		if len(name) < len(prefix) || !strings.EqualFold(name[:len(prefix)], prefix) {
			continue
		}
		for _, k := range known {
			if name == k {
				continue next
			}
		}
		return badRequest("the request has a header this call does not know")
	}
	return nil
}

// parsePrivacy reads whether a request's content may leave the instance.
//
// Saying nothing means private. A word that is not one of the two is refused
// and never read as the nearer one: "External" is a mistake to report, not a
// permission. So is saying it twice, because then two readers may each see a
// different answer. The spaces around a header's value are not part of it, in
// all of HTTP, and are gone before this is reached.
func parsePrivacy(h http.Header) (backend.Privacy, error) {
	switch v := h.Values(HeaderPrivacy); {
	case len(v) == 0:
		return backend.Private, nil
	case len(v) > 1:
		return "", badRequest("privacy is stated more than once")
	case v[0] == "", v[0] == string(backend.Private):
		return backend.Private, nil
	case v[0] == string(backend.External):
		return backend.External, nil
	default:
		return "", badRequest("privacy must be private or external")
	}
}

// parseDepth reads how much thought a request needs. A request that does not
// say is refused, so nobody gets the lightest model by forgetting.
func parseDepth(h http.Header) (backend.Depth, error) {
	switch v := h.Values(HeaderDepth); {
	case len(v) == 0 || len(v) == 1 && v[0] == "":
		return "", badRequest("no depth is stated")
	case len(v) > 1:
		return "", badRequest("depth is stated more than once")
	default:
		switch d := backend.Depth(v[0]); d {
		case backend.Casual, backend.Focused, backend.Deep:
			return d, nil
		}
		return "", badRequest("depth must be casual, focused or deep")
	}
}

// ReadMessages reads the body of a chat or of submitted work.
//
// It is strict, because a contract can be loosened later and never tightened.
// A field it does not know is refused, a name in other capitals or given twice
// among them: a newer application that sent one meant something by it, and
// must not find out from the bill that it was ignored. Text that is not UTF-8
// is refused rather than repaired, so a model reads what was written.
//
// It takes the whole exchange because of the size limit. A client that is
// still sending when the connection closes never sees the refusal, and would
// send the same again. So a body that states its length is refused unread, and
// MaxBytesReader has the server wait for the rest of one that does not.
func ReadMessages(w http.ResponseWriter, r *http.Request) ([]backend.Message, error) {
	tooLarge := &Refusal{Code: CodeTooLarge, Message: "the request is larger than 4 MiB"}
	if r.ContentLength > MaxRequestBytes {
		return nil, tooLarge
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxRequestBytes))
	if err != nil {
		if over := (*http.MaxBytesError)(nil); errors.As(err, &over) {
			return nil, tooLarge
		}
		return nil, badRequest("the body could not be read")
	}
	var body MessagesBody
	if err := jsonv2.Unmarshal(raw, &body, jsonv2.RejectUnknownMembers(true), oneAtATime); err != nil {
		if refusal := (*Refusal)(nil); errors.As(err, &refusal) {
			return nil, refusal
		}
		return nil, badRequest("the body is not a list of messages this gateway understands")
	}
	if err := checkTurns(body.Messages); err != nil {
		return nil, err
	}
	return body.Messages, nil
}

// oneAtATime refuses an empty message as soon as it is read. A body of nothing
// but empty ones would otherwise take thirty times its size in memory before
// anyone looked at it.
var oneAtATime = jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(
	func(dec *jsontext.Decoder, m *backend.Message) error {
		type plain backend.Message
		if err := jsonv2.UnmarshalDecode(dec, (*plain)(m)); err != nil {
			return err
		}
		if m.Role == "" {
			return badRequest("a message does not say whose it is")
		}
		if m.Content == "" {
			return badRequest("a message is empty")
		}
		return nil
	}))

// checkTurns holds a conversation to the shape every model accepts: after an
// optional system message, user and assistant take turns, and the last word is
// the user's.
func checkTurns(messages []backend.Message) error {
	if len(messages) == 0 {
		return badRequest("there are no messages")
	}
	turns := messages
	if turns[0].Role == backend.RoleSystem {
		turns = turns[1:]
	}
	if len(turns)%2 == 0 {
		return badRequest("the last message must be the user's")
	}
	for i, m := range turns {
		want := backend.RoleUser
		if i%2 == 1 {
			want = backend.RoleAssistant
		}
		if m.Role != want {
			return badRequest("after an optional system message, user and assistant must take turns")
		}
	}
	return nil
}
