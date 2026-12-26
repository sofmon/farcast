//go:build !darwin && !linux

package cli

import "os"

// dropTyped drops nothing here: Windows is parked (ADR 0023, M4), and would need
// a call of its own.
func dropTyped(*os.File) {}
