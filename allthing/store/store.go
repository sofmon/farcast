// Package store is what AllThing keeps, and where: tasks, waiting work,
// answers, and what it must remember across a restart. All of it rests in
// DataSphere, in a scope of AllThing's own, so the provider sees neither a
// prompt nor the name of an application or a task.
//
// Everything is a small object written once. Nothing is appended to, and
// nothing is changed under a reader: the keyholder has no conditional write,
// and AllThing runs one replica, which is the only writer.
//
// What the planner needs is in the names. A listing gives every task's waiting
// work with its age and its estimated length, so a window can be planned
// without a single prompt in memory (ID).
package store

import (
	"context"
	"errors"
)

// Prefix is the part of the instance's key space AllThing owns, and Scope the
// name of the storage scope that owns it. They mirror
// datasphere.SystemScopePrefix and SystemScopeName; a test asserts it.
const (
	Prefix = "system/allthing/"
	Scope  = "system-allthing"
)

var (
	// ErrSealed: storage is sealed, so nothing was read or written.
	ErrSealed = errors.New("store: storage is sealed")
	// ErrNotFound: there is no such object.
	ErrNotFound = errors.New("store: not found")
	// ErrDamaged: the object is there and cannot be read, and reading it again
	// will not help.
	ErrDamaged = errors.New("store: an object cannot be read")
)

// Objects is AllThing's scope as the keyholder serves it. Every key begins
// with Prefix. An error that is none of the three above means that storage did
// not answer.
type Objects interface {
	Get(ctx context.Context, key string) ([]byte, error)
	// Put writes the object whole, over whatever was there.
	Put(ctx context.Context, key string, data []byte) error
	// Delete of a key that is not there succeeds.
	Delete(ctx context.Context, key string) error
	// List gives every key that begins with prefix, sorted.
	List(ctx context.Context, prefix string) ([]string, error)
}
