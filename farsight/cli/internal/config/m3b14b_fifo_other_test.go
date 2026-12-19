//go:build !unix

package config

import "testing"

// m3b14Fifo skips t where there is no FIFO to make (m3b14b_fifo_unix_test.go).
func m3b14Fifo(t *testing.T, _ string) string {
	t.Helper()
	t.Skip("no FIFO on this platform")
	return ""
}
