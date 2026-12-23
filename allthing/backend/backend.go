// Package backend holds the words that every part of AllThing decides with:
// where content may go, how much thought work needs, and who a message is
// from. And it holds the one interface a model is reached through.
package backend

import (
	"context"
	"errors"
)

// Privacy is where content goes when a request is answered. It mirrors the
// SDK's Privacy word for word; a test in ../gateway asserts it.
type Privacy string

const (
	// Private content stays inside the instance.
	Private Privacy = "private"
	// External content leaves the instance, by declared policy.
	External Privacy = "external"
)

// Depth is how much thought work needs. The depths are ordered, casual first,
// and work is answered at its own depth or a deeper one.
type Depth string

const (
	Casual  Depth = "casual"
	Focused Depth = "focused"
	Deep    Depth = "deep"
)

// Depths is every depth, the shallowest first.
var Depths = []Depth{Casual, Focused, Deep}

// Rank orders the depths: 1 for casual, 3 for deep, and 0 for a word that is
// not a depth.
func (d Depth) Rank() int {
	for i, known := range Depths {
		if d == known {
			return i + 1
		}
	}
	return 0
}

// Serves reports whether something of depth d may answer work that needs the
// other. A word that is not a depth serves nothing and is served by nothing.
func (d Depth) Serves(need Depth) bool {
	return need.Rank() > 0 && d.Rank() >= need.Rank()
}

// Role is who a message is from.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message is one entry in a conversation.
type Message struct {
	Role    Role   `json:"role"`
	Content string `json:"content"`
}

// Backend is somewhere a request can be answered.
//
// It answers one request incrementally. There is no second method for a
// complete answer to keep in step with the first: that is a fold over Chat.
type Backend interface {
	// Name is for the operator. It never crosses to an application.
	Name() string
	// Privacy is where the content goes, fixed when the backend is built.
	Privacy() Privacy
	// Depth is the deepest depth the operator mapped to it.
	Depth() Depth
	// Chat answers. It calls emit for each piece, in order, and exactly once
	// with Done set, last, if and only if it returns nil. An error from emit
	// ends the call and is returned. No error it returns holds any content.
	Chat(ctx context.Context, req Request, emit func(Chunk) error) error
}

// Request is what a backend is asked.
type Request struct {
	// Owner is whose request it is, from the caller's certificate. The private
	// runtime salts its cache with it, so that timing does not show one owner
	// what another asked.
	Owner    string
	Messages []Message
	// MaxTokens bounds the answer. 0 leaves it to the backend.
	MaxTokens int
}

// Chunk is a piece of an answer, or its end.
type Chunk struct {
	Content string
	Done    bool
	Usage   Usage // with Done
}

// Usage counts what an answer used.
type Usage struct {
	InputTokens  int
	OutputTokens int
}

// What went wrong, for whoever decides what to do about it. Any other error
// from Chat means that the backend broke off, and the same may work later.
var (
	// ErrTooLarge: the request, or the answer it needs, is longer than this
	// backend can take. An answer cut off by a length limit is this too.
	ErrTooLarge = errors.New("backend: longer than the model can take")
	// ErrUnfinished: the model or a provider's filter stopped the answer. The
	// same again will most likely stop again.
	ErrUnfinished = errors.New("backend: the model would not finish the answer")
)
