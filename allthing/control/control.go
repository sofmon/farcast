// Package control is what the operator's machine and AllThing's gateway say to
// each other, on the gateway's control listener. Both ends import it.
//
// It is not the contract with applications (../docs/wire.md) and it is not
// frozen: farcast and the gateway it deployed come from one release. A field
// may be added. One that changes its meaning raises Version, and each end
// refuses a version it does not know.
//
// Nothing here goes to an application, and nothing here holds a prompt or an
// answer but the two documents that are for exactly that: a Task the operator
// wrote, and an Answer they asked to see.
package control

import (
	"time"

	"github.com/sofmon/farcast/allthing/backend"
)

// Version is the version of these documents.
const Version = 1

// The routes. A task is the operator's own, and is named by a DNS label.
const (
	PathState   = "/v1/state" // GET → State
	PathTasks   = "/v1/tasks" // GET → Tasks; under it, a task
	PathQuote   = "/v1/quote" // POST Task → Quote. It changes nothing
	PathHold    = "/v1/hold"  // PUT: no window opens. DELETE: they may again
	PathChat    = "/v1/chat"  // the applications' chat route, for the operator
	PathAnswers = "/answers"  // GET <PathTasks>/<task>/answers → Answers
	RouteTask   = "/v1/tasks/{task}"
)

// StreamRoute is the name of the FatLine stream route that reaches the control
// listener. Only the operator's certificate opens it.
const StreamRoute = "allthing"

// Error is the body of a refusal. The header X-Farcast-Code carries the same
// code. Text is fixed wording from the gateway's source.
type Error struct {
	Code string `json:"code"`
	Text string `json:"message"`
}

// Codes a control call can be refused with, beside the ones of ../docs/wire.md
// that fit: bad-request, permission, sealed, unsupported, too-large.
const (
	// CodeNoModel: no model serves the task's depth.
	CodeNoModel = "no-model"
	// CodeOverLimit: with this task the month would no longer fit the limit.
	CodeOverLimit = "over-limit"
	// CodeUnmetered: what the instance spends cannot be read, so nothing can
	// be said to fit.
	CodeUnmetered = "unmetered"
	// CodeExists: there is a task of this name already.
	CodeExists = "exists"
	// CodeNotFound: there is no task of this name.
	CodeNotFound = "not-found"
	// CodeDearer: the task costs more now than the quote that was accepted.
	CodeDearer = "dearer"
)

// State is everything the operator may see at once.
type State struct {
	Version  int       `json:"version"`
	At       time.Time `json:"at"`
	Instance string    `json:"instance"`

	// Depths says, for each of the three, which model serves it and what a
	// private question would get now.
	Depths []Depth `json:"depths"`
	// External is whether any public model is enabled. In this version it
	// never is.
	External bool `json:"external"`

	// Holds are the reasons no window may open now. Empty is none.
	Holds   []Hold `json:"holds"`
	Storage string `json:"storage"` // one of the words below
	// Loaded is whether the gateway has read its tasks since it started. Until
	// then Tasks, Next, Money.MonthUSD and the holds that it keeps in storage
	// are empty because nothing is known of them, and not because there are
	// none.
	Loaded bool `json:"loaded"`

	// Window is the one that is open, or null.
	Window *Window `json:"window"`
	// Next are the windows planned from the work that waits now, the soonest
	// first.
	Next []Window `json:"next"`

	Tasks []TaskState `json:"tasks"`
	Money Money       `json:"money"`
}

// What State.Storage can be.
const (
	StorageReady  = "ready"
	StorageSealed = "sealed"
	// StorageDamaged: it answers, and something AllThing keeps there cannot be
	// read.
	StorageDamaged = "damaged"
	// StorageAway: the keyholder does not answer AllThing, or the bucket behind
	// it does not.
	StorageAway = "unavailable"
)

// Depth is the condition of one depth.
type Depth struct {
	Depth backend.Depth `json:"depth"`
	Model string        `json:"model"` // "" for none
	// State is one of the status words of ../docs/wire.md: ready, starting,
	// asleep, held, absent.
	State string `json:"state"`
}

// Hold is one reason that no window may open.
type Hold struct {
	// Reason is cost, storage, runtime or operator, as in ../docs/wire.md.
	Reason string `json:"reason"`
	// Since is zero for cost and storage, which nobody watched.
	Since time.Time `json:"since,omitzero"`
	// Text says it in a sentence. It names no application's content.
	Text string `json:"text"`
	// MissingUSD is how much the money check fell short by, for a cost hold
	// that came from it.
	MissingUSD float64 `json:"missing_usd,omitempty"`
}

// Window is one window, planned or open.
type Window struct {
	Open  time.Time `json:"open"`
	Model string    `json:"model"`
	// Phase is planned, starting, ready or closing.
	Phase string `json:"phase"`
	// Until is when it closes at the latest.
	Until time.Time `json:"until"`
	// USD is what the kernel will count for it if its work takes as long as
	// was estimated. It may take longer, and cost more.
	USD   float64  `json:"usd"`
	Tasks []string `json:"tasks"` // <owner>/<task>
	// Late says that some of its work starts after its deadline.
	Late bool `json:"late"`
}

// Money is what the gateway knows about spending.
type Money struct {
	// Metered is false when the kernel's status is missing, stale or
	// unreadable, and then Why says which and every figure is zero.
	Metered bool      `json:"metered"`
	Why     string    `json:"why,omitempty"`
	At      time.Time `json:"at,omitzero"`
	Level   string    `json:"level,omitempty"`

	LimitUSD float64 `json:"limit_usd"`
	SpentUSD float64 `json:"spent_usd"`
	// WindowsUSD is what windows have cost in this period, inside SpentUSD.
	WindowsUSD float64 `json:"windows_usd"`
	// FreeUSD is what a window may still cost now, and may be negative.
	FreeUSD   float64   `json:"free_usd"`
	PeriodEnd time.Time `json:"period_end,omitzero"`
	// MonthUSD is what the accepted tasks cost in a month of 30.4 days if each
	// uses all it may, as the kernel will count it.
	MonthUSD float64 `json:"month_usd"`
}

// Task is one of the operator's own: a prompt on a schedule.
type Task struct {
	Name  string        `json:"name"`
	Depth backend.Depth `json:"depth"`
	// Every, At and Within are the schedule, as a manifest writes it. Within
	// is a Go duration, or empty for the default.
	Every  string `json:"every"`
	At     string `json:"at,omitempty"`
	Within string `json:"within,omitempty"`
	// Zone is the time zone the schedule is read in, by its IANA name.
	Zone string `json:"zone"`
	// CeilingMinutes is how much model time it may use in one slot.
	CeilingMinutes int `json:"ceiling_minutes"`
	// Prompt is what it asks, every time.
	Prompt string `json:"prompt"`
}

// AddTask is the body of PUT <PathTasks>/<task>: the task, and the most the
// operator agreed that it adds to a month.
type AddTask struct {
	Task     Task    `json:"task"`
	AddsUSD  float64 `json:"adds_usd"`
	MonthUSD float64 `json:"month_usd"`
}

// Quote is what a task would add. It is computed from the windows that the
// task adds to the plan that is there, so one that shares a window costs only
// its own minutes.
type Quote struct {
	Version int `json:"version"`
	// Task is the task with its defaults filled in.
	Task  Task      `json:"task"`
	Model string    `json:"model"`
	First time.Time `json:"first"` // its first slot
	// AddsUSD is what it adds to a month, and MonthUSD what every accepted
	// task then costs together.
	AddsUSD  float64 `json:"adds_usd"`
	MonthUSD float64 `json:"month_usd"`
	// FreeUSD is what the limit leaves for windows in a month.
	FreeUSD float64 `json:"free_usd"`
	// Refused is why it would not be accepted: one of the codes above, or "".
	Refused string `json:"refused,omitempty"`
	Text    string `json:"text,omitempty"`
}

// TaskState is one task as it stands. An application's has no prompt here, and
// neither has the operator's: Task.Prompt is left empty.
type TaskState struct {
	Owner string    `json:"owner"`
	Task  Task      `json:"task"`
	Added time.Time `json:"added"`
	Next  time.Time `json:"next"` // its next slot
	// Waiting counts its unanswered work, of the operator's own a slot that has
	// come, and Behind the slots that work will still take after the next one.
	Waiting int `json:"waiting"`
	Behind  int `json:"behind"`
	// Last is when it was last done, and LastFailed that it then had no answer.
	Last       time.Time `json:"last,omitzero"`
	LastFailed bool      `json:"last_failed,omitempty"`
}

// Tasks answers GET PathTasks.
type Tasks struct {
	Version int         `json:"version"`
	Tasks   []TaskState `json:"tasks"`
}

// Answer is one answer of an operator's task.
type Answer struct {
	Slot       time.Time     `json:"slot"`
	AnsweredAt time.Time     `json:"answered_at"`
	Depth      backend.Depth `json:"depth"`
	// Failed is a code of ../docs/wire.md if there was no answer.
	Failed  string `json:"failed,omitempty"`
	Content string `json:"content"`
}

// Answers answers GET <PathTasks>/<task>/answers, the newest first. Reading
// them this way does not count as collecting them.
type Answers struct {
	Version int      `json:"version"`
	Task    Task     `json:"task"` // with its prompt
	Answers []Answer `json:"answers"`
	// Older counts the answers that are kept and are not here.
	Older int `json:"older"`
}
