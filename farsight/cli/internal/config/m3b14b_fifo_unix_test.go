//go:build unix

package config

import (
	"syscall"
	"testing"
)

// m3b14Fifo makes a FIFO at p, which an open blocks on until a writer opens
// it, and returns "": T-B1's rows that hold a read or a removal to refuse
// one before it opens anything (ADR 0024 M3b.14).
func m3b14Fifo(t *testing.T, p string) string {
	t.Helper()
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	return ""
}
