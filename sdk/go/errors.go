package farcast

import "errors"

// ErrNotImplemented is returned by capability methods whose implementation
// has not yet landed. Application code can compile and run against the full
// SDK surface early; capabilities light up as their build phases complete.
//
// Classify it with errors.Is:
//
//	if _, err := farcast.Storage().Read(ctx, key); errors.Is(err, farcast.ErrNotImplemented) {
//		// capability not available in this build
//	}
var ErrNotImplemented = errors.New("farcast: capability not implemented")

// Storage error sentinels.
//
// These are the classifications an application can actually act on, and the
// set is deliberately small: every sentinel here is inherited by every
// application ever written against this SDK, so one added carelessly can
// never be withdrawn.
//
// DataSphere's own vocabulary is wider (see datasphere/README.md). Sentinels
// that describe an operator's problem rather than an application's — a bucket
// proved to belong to another instance, a cloud retention policy still billing
// for deleted objects — deliberately do not cross into this module: an
// application cannot act on them, and an error it cannot act on is noise it
// may branch on wrongly.
var (
	// ErrStorageSealed reports that the instance's keyholder is running and
	// the data is intact, but no key material is loaded: the process
	// restarted, or an operator sealed it deliberately. Storage will work
	// again once the operator (or, from 5.4, a keeper device) unseals it.
	//
	// It is deliberately distinct from ErrNotImplemented, which means this
	// build never can, and from ErrObjectNotFound, which means there is no
	// such object — an application that read a seal as "no such object" and
	// started over would be silent data loss by a second route.
	//
	// The correct response is to wait and retry, or to fail the request
	// upward. It must never be answered by writing.
	ErrStorageSealed = errors.New("farcast: storage is sealed (no key material loaded)")

	// ErrObjectNotFound reports that no object exists under that logical key.
	// It means absence, and only absence.
	ErrObjectNotFound = errors.New("farcast: no such object")

	// ErrIntegrity reports that a stored object failed authentication —
	// modified, corrupted, truncated or swapped — or that it names key
	// material this instance does not hold. No plaintext was returned.
	//
	// Never treat it as absence and never "recover" by overwriting: the
	// object may be intact and the keyring merely stale, in which case a
	// write destroys recoverable data.
	ErrIntegrity = errors.New("farcast: stored object failed authentication")

	// ErrInvalidKey reports a malformed logical key — empty, over 1024
	// bytes, over 30 segments, an empty segment, or a trailing slash.
	ErrInvalidKey = errors.New("farcast: malformed object key")

	// ErrTooLarge reports that the object exceeds the size limit. AI uses it
	// too: the request, or the answer it needs, is longer than what may answer
	// it can take, or than the operator allows. Shorten it, or ask for less.
	ErrTooLarge = errors.New("farcast: over the size limit")

	// ErrPermission reports that the caller may not touch that key: one
	// outside the application's own scope. AI uses it too, for a task the
	// application's manifest does not declare.
	ErrPermission = errors.New("farcast: not permitted")

	// ErrStorageUnavailable reports that storage could not be reached, or
	// answered in a way this build does not understand.
	//
	// It exists so the wire mapping is total. Without a catch-all, an
	// unrecognized answer would have to collapse into some other sentinel,
	// and the two nearest — "never will work" and "no such object" — are
	// both wrong in ways that cost data.
	ErrStorageUnavailable = errors.New("farcast: storage is unavailable")
)

// Configuration error sentinels.
var (
	// ErrConfigMissing reports that a required configuration key was not
	// set, or was set to the empty string — which Config reads as absent,
	// because an empty value is what a mis-rendered template produces and
	// never what somebody meant to configure.
	ErrConfigMissing = errors.New("farcast: configuration key is not set")

	// ErrConfigReserved reports a read of the platform's own namespace
	// (FARCAST_*) through Config, which is refused.
	//
	// It is deliberately distinct from ErrConfigMissing: the variable is
	// very likely set, and an operator told "not set" would go and set it
	// again. Identity is farcast.AppName and farcast.InstanceID; the rest of
	// the namespace is wiring the capability accessors already expose, and
	// one entry of it is this application's egress credential.
	ErrConfigReserved = errors.New("farcast: configuration key belongs to the platform")
)

// ErrSecretNotFound reports that no secret exists under that name.
//
// It means absence, and only absence. A malformed name is not absence and
// does not report it, and neither does a sealed instance: secrets are served
// by the same keyholder as storage, so while it is sealed every read reports
// ErrStorageSealed and the correct response is to wait, not to proceed
// without the secret.
var ErrSecretNotFound = errors.New("farcast: no such secret")

// AI error sentinels.
//
// AllThing answers with models that are up only while there is work, so most
// of these are ordinary states of a healthy instance and not failures. They
// are apart because an application does something different for each one, and
// that is the only reason any of them exists: like the storage sentinels, one
// added carelessly can never be withdrawn.
//
// ErrStorageSealed, ErrTooLarge and ErrPermission are reused as they are.
// Some of these answers know when asking again is worthwhile; see
// AIRetryAfter.
var (
	// ErrAIStarting reports that a model that can answer this is starting
	// now. Ask again in a while. The request did not cause the start, and
	// asking more often does not hurry it.
	ErrAIStarting = errors.New("farcast: the model is starting")

	// ErrAIAsleep reports that no model of the stated depth or deeper is up,
	// and that a request does not start one: a GPU runs for scheduled work.
	// Submit the work to a task instead (see AITasksAPI), or wait for the
	// next window.
	ErrAIAsleep = errors.New("farcast: no model is up for this request")

	// ErrAIPending reports that submitted work has not been answered yet. It
	// is the usual answer to an early Result, and means only: ask later.
	ErrAIPending = errors.New("farcast: the work has not been answered yet")

	// ErrAIHeld reports that what could answer is held down: by the cost
	// limit, by sealed storage, by a model that will not run, by the operator,
	// or because this application used up what it may ask of a public model.
	// An application cannot clear it. For the private models AIStatusOf says
	// which it is. Work can still be submitted to a task meanwhile, unless
	// storage is sealed.
	ErrAIHeld = errors.New("farcast: AI is held on this instance")

	// ErrAIRefused reports that nothing on this instance is permitted to
	// answer this request: no model serves the stated depth, or the only one
	// that could is outside the instance and this request may not leave.
	//
	// It is never a reason to ask again with ExternalAllowed. Whether content
	// may leave is a decision about the content, and it does not change
	// because the private answer was not available.
	ErrAIRefused = errors.New("farcast: nothing on this instance may answer this request")

	// ErrAIFailed reports that there will be no answer: the model could not
	// finish it, or would not. Submitted work also fails when its input
	// cannot be read or its task is gone, and is not tried again. Asking for
	// the same again will most likely fail again.
	//
	// It is distinct from ErrAIUnavailable, which says nothing about the
	// work. An application that polls must be able to tell "stop waiting"
	// from "ask again".
	ErrAIFailed = errors.New("farcast: AI could not answer this")

	// ErrAIGone reports that there is no such work: it was cancelled, or its
	// answer was collected some time ago or expired, or it never was this
	// application's.
	ErrAIGone = errors.New("farcast: no such work")

	// ErrAIBadRequest reports a request that is malformed and will be refused
	// every time: no depth, an unknown word, messages out of order. It is a
	// fault in the application, so asking again does not help.
	ErrAIBadRequest = errors.New("farcast: malformed AI request")

	// ErrAIUnavailable reports that AllThing could not be reached or has no
	// room now, for this call or for more work of this task, that the answer
	// broke off, or that it was not understood. Asking again later is right. No
	// part of an answer is returned with it as if it were whole.
	//
	// It is the catch-all that makes the wire mapping total: an answer this
	// build does not understand must not read as "never will work", and must
	// not read as a refusal.
	ErrAIUnavailable = errors.New("farcast: AI is unavailable")
)
