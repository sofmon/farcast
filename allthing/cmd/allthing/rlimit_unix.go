//go:build unix

package main

import "syscall"

// disableCoreDumps sets the size of a core file to zero. It needs no
// privilege, so the process does it for itself, and does not trust the node to
// have been set up that way.
func disableCoreDumps() error {
	return syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{Cur: 0, Max: 0})
}
