// Package policy decides who may answer a request. It is one pure function, so
// that the promise it keeps can be tested over every policy there is: private
// content is never given to a backend outside the instance.
package policy

import "github.com/sofmon/farcast/allthing/backend"

// Policy is what the operator allows. The zero value keeps everything inside.
type Policy struct {
	// First is where a request that may leave goes first, for each depth. A
	// depth that is not here stays inside if it can.
	First map[backend.Depth]backend.Privacy
	// External holds the owners whose requests may leave: the applications
	// whose reason the operator accepted, and the operator.
	External map[string]bool
}

// Candidates returns the backends that may answer, in the order they are to be
// tried. For a private request it never returns an external one, whatever the
// policy says, and it never returns one of a shallower depth. A privacy it
// does not know is private. Empty means that nothing may answer.
func Candidates(privacy backend.Privacy, depth backend.Depth, owner string, p Policy, private, external []backend.Backend) []backend.Backend {
	inside := serving(backend.Private, depth, private)
	if privacy != backend.External || !p.External[owner] {
		return inside
	}
	outside := serving(backend.External, depth, external)
	if p.First[depth] == backend.External {
		return append(outside, inside...)
	}
	return append(inside, outside...)
}

// serving asks each backend itself where it is, and does not take the list's
// word for it.
func serving(where backend.Privacy, depth backend.Depth, all []backend.Backend) []backend.Backend {
	var out []backend.Backend
	for _, b := range all {
		if b.Privacy() == where && b.Depth().Serves(depth) {
			out = append(out, b)
		}
	}
	return out
}
