package farcast

import (
	"context"
	"sync"
	"time"
)

// Privacy says where a request's content may go, and in an answer where it
// went.
type Privacy string

const (
	// Private content stays inside the instance. The empty value means the
	// same, so a request that says nothing about privacy is private.
	Private Privacy = "private"
	// ExternalAllowed lets a public model outside the instance answer. It is
	// a permission and not a wish: the operator and the application's
	// manifest must both allow it too, and the answer may still be a private
	// one. In an answer's Served it means that content did leave.
	ExternalAllowed Privacy = "external"
)

// Depth says how much thought a request needs. It describes the work and not
// the model: which model answers each depth is the operator's choice.
//
// The depths are ordered, casual first. A request is answered at its own depth
// or a deeper one, never a shallower one.
type Depth string

const (
	// Casual is for sorting, tagging, extracting fields and short summaries.
	Casual Depth = "casual"
	// Focused is for drafting, longer summaries and questions with several
	// steps.
	Focused Depth = "focused"
	// Deep is for long reasoning over a lot of material. An instance may have
	// no model for it, and then refuses it.
	Deep Depth = "deep"
)

// Role says who a message is from.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message is one entry in a chat conversation.
type Message struct {
	Role    Role
	Content string
}

// ChatRequest is one request for an answer now.
//
// It has no field for a model, a provider or a price, and will not get one:
// those are the operator's.
type ChatRequest struct {
	// Privacy is whether the content may leave the instance. Left out, it may
	// not.
	Privacy Privacy
	// Depth is required. A request without one is refused rather than given
	// the lightest model.
	Depth Depth
	// Messages is the whole conversation: AllThing keeps none of it. After an
	// optional system message, user and assistant take turns, and the last
	// word is the user's.
	Messages []Message
}

// ChatResponse is a complete answer.
type ChatResponse struct {
	Content string
	// Served is where the content went, so an application can tell its user
	// the truth. ExternalAllowed means that some of it was, or may have been,
	// sent to a public model, also when a private one gave the answer in the
	// end. Private
	// means that none of it was. It is never empty.
	Served Privacy
	// Depth is the depth that answered: the one asked for, or a deeper one.
	// It may be a word this build has no constant for.
	Depth Depth
	Usage Usage
}

// Usage counts what an answer used. It is a count and not a cost.
type Usage struct {
	InputTokens  int
	OutputTokens int
}

// AIAPI provides access to AI through AllThing. The application asks, and
// AllThing answers with an open model the instance runs itself, or with a
// public one only where the application and the operator both allow it. The
// application never names a provider or holds a key.
//
// The two methods are frozen: applications implement this interface to fake
// AI in their own tests. Everything else arrives as a separate optional
// interface; see AITasksOf and AIStatusOf.
//
// A private model is up only while there is work for it, and a request does
// not start one. So the usual answer to Chat is ErrAIAsleep, at once. Work
// that can wait belongs in a task: submit it, and collect the answer later.
type AIAPI interface {
	// Chat returns a complete answer or an error, never part of an answer.
	Chat(ctx context.Context, req ChatRequest) (ChatResponse, error)
	// ChatStream returns the answer as it is written. ctx governs the whole
	// stream and not only its start.
	ChatStream(ctx context.Context, req ChatRequest) (Stream, error)
}

// Stream yields an answer incrementally. It is for one goroutine at a time,
// except for Close.
type Stream interface {
	// Recv returns the next piece of the answer, or io.EOF once the answer is
	// complete. Any other error means that what was received is not the whole
	// answer.
	Recv() (string, error)
	// Close ends the stream early. An application that stops before Recv
	// returned an error must call it. It may be called at any time, from any
	// goroutine and more than once.
	Close() error
}

// StreamSummary is what a finished stream knows besides its text.
type StreamSummary struct {
	Served Privacy
	Depth  Depth
	Usage  Usage
}

// StreamSummaryAPI is the optional part of a Stream that says where the content
// went. Reach it with StreamSummaryOf.
type StreamSummaryAPI interface {
	Stream
	// Summary reports the finished answer. Until Recv has returned io.EOF it
	// returns an error, because until then nobody has said.
	Summary() (StreamSummary, error)
}

// StreamSummaryOf reports where the content of s went, once Recv has returned
// io.EOF. It returns ErrNotImplemented for a stream that cannot say, which is
// what a hand-written fake will normally be.
func StreamSummaryOf(s Stream) (StreamSummary, error) {
	if sum, ok := s.(StreamSummaryAPI); ok {
		return sum.Summary()
	}
	return StreamSummary{}, ErrNotImplemented
}

// WorkID names one piece of submitted work. It is opaque, and worth storing:
// it is the only way to collect the answer.
type WorkID string

// WorkRequest is work for a task that the application's manifest declares.
//
// It states no depth, schedule or privacy. Those are the task's, reviewed by
// the operator, and a request cannot widen them.
type WorkRequest struct {
	// Task is the name the manifest gives it.
	Task string
	// Messages follow the same rules as ChatRequest's.
	Messages []Message
}

// WorkResult is the answer to submitted work.
type WorkResult struct {
	ChatResponse
	AnsweredAt time.Time
}

// AITasksAPI is the optional part of AI for work that can wait, which is how
// an application uses a private model at a price its operator can afford. Reach
// it with AITasksOf.
//
// Answers are collected and never delivered: nothing calls the application
// back.
type AITasksAPI interface {
	AIAPI
	// Submit hands work to a task. It returns once the work is stored, which
	// needs unsealed storage. Whether the content may leave the instance is
	// fixed at this moment, by the task: a later change to the task does not
	// release work that is already waiting.
	//
	// When Submit fails with ErrAIUnavailable the work may have been stored
	// all the same, and submitting it again may do it twice.
	Submit(ctx context.Context, req WorkRequest) (WorkID, error)
	// Result returns the answer, or ErrAIPending until there is one. It may
	// be called again for an hour after it first returned an answer. An
	// answer nobody collects is kept for seven days.
	Result(ctx context.Context, id WorkID) (WorkResult, error)
	// Cancel gives up on work, waiting or answered, and deletes it with its
	// answer. It succeeds when there is nothing left to delete.
	Cancel(ctx context.Context, id WorkID) error
}

// AITasksOf returns a's tasks. For an a that has none, which is what a
// hand-written fake will normally be, every method reports ErrNotImplemented.
func AITasksOf(a AIAPI) AITasksAPI {
	if t, ok := a.(AITasksAPI); ok {
		return t
	}
	return aiWithoutTasks{a}
}

// aiWithoutTasks answers for a two-method AIAPI that was asked for tasks.
type aiWithoutTasks struct{ AIAPI }

func (aiWithoutTasks) Submit(context.Context, WorkRequest) (WorkID, error) {
	return "", ErrNotImplemented
}

func (aiWithoutTasks) Result(context.Context, WorkID) (WorkResult, error) {
	return WorkResult{}, ErrNotImplemented
}

func (aiWithoutTasks) Cancel(context.Context, WorkID) error { return ErrNotImplemented }

// AIState is the condition of the private models for one depth. Except for
// AIUnknown, each word stands for the answer a private Chat of that depth
// would get.
type AIState string

const (
	// AIReady means a model is up and answers.
	AIReady AIState = "ready"
	// AIStarting stands for ErrAIStarting.
	AIStarting AIState = "starting"
	// AIAsleep stands for ErrAIAsleep.
	AIAsleep AIState = "asleep"
	// AIHeld stands for ErrAIHeld. DepthStatus.Hold says why.
	AIHeld AIState = "held"
	// AIAbsent stands for ErrAIRefused: no private model serves this depth.
	AIAbsent AIState = "absent"
	// AIUnknown means that nobody said, or that this build did not understand
	// the word. It never means ready.
	AIUnknown AIState = "unknown"
)

// HoldReason is why models are held down. None of them is the application's to
// clear.
type HoldReason string

const (
	// HoldNone is the zero value, for a depth that is not held.
	HoldNone HoldReason = ""
	// HoldCost means the cost limit has no room, or that nobody can tell
	// whether it has.
	HoldCost HoldReason = "cost"
	// HoldStorage means storage is sealed, so waiting work cannot be read.
	HoldStorage HoldReason = "storage"
	// HoldRuntime means the model could not be started or would not run.
	HoldRuntime HoldReason = "runtime"
	// HoldOperator means the operator holds it down.
	HoldOperator HoldReason = "operator"
)

// DepthStatus is the condition of one depth, for the application that asked.
type DepthStatus struct {
	// Private is the condition of the instance's own models.
	Private AIState
	// Hold is set when Private is AIHeld. A word this build does not know is
	// passed on as it came.
	Hold HoldReason
	// External is whether a public model would answer this application's
	// requests of this depth now, when they say ExternalAllowed. False also
	// means that an allowance is used up, or that nobody can tell.
	External bool
}

// AIStatus reports AllThing's condition without asking it anything. It is a
// struct so that fields can be added.
type AIStatus struct {
	// Depths holds one entry for each depth. Read it through At, which
	// answers for a depth that is missing too.
	Depths map[Depth]DepthStatus
}

// At reports the condition of one depth, AIUnknown when nothing was said about
// it.
func (s AIStatus) At(d Depth) DepthStatus {
	if st, ok := s.Depths[d]; ok {
		return st
	}
	return DepthStatus{Private: AIUnknown}
}

// AIStatusAPI is the optional part of AI that reports its condition. Reach it
// with AIStatusOf.
type AIStatusAPI interface {
	AIAPI
	Status(ctx context.Context) (AIStatus, error)
}

// AIStatusOf reports a's condition when a can, and ErrNotImplemented when it
// cannot, which is what a hand-written fake will normally do.
//
// Asking is never required. Every call reports its own state with a sentinel,
// and a status can be out of date by the next call.
func AIStatusOf(ctx context.Context, a AIAPI) (AIStatus, error) {
	if st, ok := a.(AIStatusAPI); ok {
		return st.Status(ctx)
	}
	return AIStatus{}, ErrNotImplemented
}

// AI returns the AI capability.
//
// It is configured from the environment on first use. Outside a FarCast
// instance, and on one where the platform gave this application no AI, the
// methods yield ErrNotImplemented.
func AI() AIAPI {
	aiOnce.Do(func() { aiCapability = newAIFromEnv() })
	return aiCapability
}

var (
	aiOnce       sync.Once
	aiCapability AIAPI
)

// aiUnwired answers every call with one error. It is the capability when no AI
// is configured (ErrNotImplemented), and when what is configured cannot be
// used (ErrAIUnavailable, with the cause).
//
// The two are kept apart for storage's reason: "this build never can" and
// "something is misconfigured" send an operator to different places.
type aiUnwired struct{ err error }

var (
	_ AITasksAPI  = aiUnwired{}
	_ AIStatusAPI = aiUnwired{}
)

func (a aiUnwired) Chat(context.Context, ChatRequest) (ChatResponse, error) {
	return ChatResponse{}, a.err
}

func (a aiUnwired) ChatStream(context.Context, ChatRequest) (Stream, error) { return nil, a.err }

func (a aiUnwired) Submit(context.Context, WorkRequest) (WorkID, error) { return "", a.err }

func (a aiUnwired) Result(context.Context, WorkID) (WorkResult, error) { return WorkResult{}, a.err }

func (a aiUnwired) Cancel(context.Context, WorkID) error { return a.err }

func (a aiUnwired) Status(context.Context) (AIStatus, error) { return AIStatus{}, a.err }
