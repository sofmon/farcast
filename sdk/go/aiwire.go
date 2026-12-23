package farcast

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Wire codes for the AI capability.
//
// They follow the storage capability's rules (see wire.go) and live in a file
// of their own because each list is mirrored by a different module: DataSphere
// mirrors wire.go, and AllThing's gateway mirrors this one. The code, not the
// HTTP status, is authoritative, whatever the status is: a "pending" answer is
// a 202, and is still not a result.
//
// The normative text is allthing/docs/wire.md, with the fixtures beside it. A
// code may be added, but never renamed or reused.
const (
	AICodeStarting    = "starting"
	AICodeAsleep      = "asleep"
	AICodePending     = "pending"
	AICodeHeld        = "held"
	AICodeRefused     = "refused"
	AICodeUndeclared  = "undeclared"
	AICodePermission  = "permission"
	AICodeSealed      = "sealed"
	AICodeFailed      = "failed"
	AICodeGone        = "gone"
	AICodeTooLarge    = "too-large"
	AICodeBadRequest  = "bad-request"
	AICodeUnsupported = "unsupported"
)

// aiErrors maps every wire code to the sentinel applications branch on.
var aiErrors = map[string]error{
	AICodeStarting:   ErrAIStarting,
	AICodeAsleep:     ErrAIAsleep,
	AICodePending:    ErrAIPending,
	AICodeHeld:       ErrAIHeld,
	AICodeRefused:    ErrAIRefused,
	AICodeUndeclared: ErrPermission,
	AICodePermission: ErrPermission,
	AICodeSealed:     ErrStorageSealed,
	AICodeFailed:     ErrAIFailed,
	AICodeGone:       ErrAIGone,
	AICodeTooLarge:   ErrTooLarge,
	AICodeBadRequest: ErrAIBadRequest,
	// The only answer that means "this instance never will": the gateway is
	// older than the call.
	AICodeUnsupported: ErrNotImplemented,
}

// aiSentinel classifies a wire code. The mapping is total: an unrecognized or
// empty code yields ErrAIUnavailable.
func aiSentinel(code string) error {
	if err, ok := aiErrors[code]; ok {
		return err
	}
	return ErrAIUnavailable
}

// Header names on AllThing's data path, beside headerCode.
//
// What a request is allowed to do travels in headers and what it says travels
// in the body, so the gateway can refuse a request without reading a word of
// its content.
const (
	headerPrivacy = "X-Farcast-Privacy"
	headerDepth   = "X-Farcast-Depth"

	headerRetryAfter = "Retry-After"
)

// The names of the events a streamed answer is made of.
const (
	aiEventState = "state" // something is still there; nothing else
	aiEventDelta = "delta"
	aiEventDone  = "done"
	aiEventError = "error"
)

// aiFailure is a classified answer from the gateway: the sentinel, the
// gateway's own words for it, and when asking again is worthwhile.
type aiFailure struct {
	sentinel   error
	detail     string
	retryAfter time.Duration
	retryKnown bool
}

func (e *aiFailure) Error() string {
	if e.detail == "" {
		return e.sentinel.Error()
	}
	return e.sentinel.Error() + ": " + e.detail
}

func (e *aiFailure) Unwrap() error { return e.sentinel }

// AIRetryAfter reports how long to wait before asking again, when err is an
// answer from AllThing that said so. After ErrAIAsleep that is the time until
// this application's own next window, so an application without a scheduled
// task has none. After ErrAIStarting and ErrAIPending it is an estimate.
//
// No answer promises that asking then will succeed.
func AIRetryAfter(err error) (wait time.Duration, known bool) {
	var f *aiFailure
	if errors.As(err, &f) && f.retryKnown {
		return f.retryAfter, true
	}
	return 0, false
}

// aiErrorBody is the body of a refusal, and the data of an error event.
type aiErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// maxAIErrorBody bounds what is read of a refusal's body.
const maxAIErrorBody = 64 << 10

// aiRefusal classifies a response that is not an answer.
func aiRefusal(resp *http.Response) error {
	f := &aiFailure{sentinel: aiSentinel(resp.Header.Get(headerCode))}
	// The header alone decides. The body only adds words, so one that cannot
	// be read costs nothing.
	var body aiErrorBody
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAIErrorBody)).Decode(&body); err == nil {
		f.detail = aiDetail(body.Message)
	}
	f.retryAfter, f.retryKnown = parseRetryAfter(resp.Header.Get(headerRetryAfter))
	return f
}

// parseRetryAfter reads a Retry-After of whole seconds, the only form
// AllThing sends.
func parseRetryAfter(v string) (time.Duration, bool) {
	secs, err := strconv.ParseUint(strings.TrimSpace(v), 10, 31)
	if err != nil {
		return 0, false
	}
	return time.Duration(secs) * time.Second, true
}

// aiDetail makes the gateway's words fit for an application's log: one line,
// printable, and short.
func aiDetail(s string) string {
	const max = 200
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == max {
			b.WriteString("…")
			break
		}
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			n++
		}
	}
	return strings.TrimSpace(b.String())
}
