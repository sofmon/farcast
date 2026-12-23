// Package backend holds the words that every part of AllThing decides with:
// where content may go, how much thought work needs, and who a message is
// from.
//
// Phase 6.0 needs only these. The interface a model is reached through joins
// them in 6.1 (see ../README.md).
package backend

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
