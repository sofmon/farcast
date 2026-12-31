//go:build !(darwin || linux || freebsd || openbsd || netbsd || dragonfly)

package config

// This system has no flock, so a run holds nothing and none is ever seen at
// work: two farcasts at once are told apart by the looks at the record alone,
// as everywhere before this lock.
func lockRun(string) (letGo func(), err error) { return func() {}, nil }

func runLockHeld(string) bool { return false }
