package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

// dropTyped drops what the terminal f holds that nobody has read yet. Where
// the terminal refuses, it holds it still: the prompt then reads as any other.
func dropTyped(f *os.File) {
	conn, err := f.SyscallConn()
	if err != nil {
		return
	}
	_ = conn.Control(func(fd uintptr) { _ = unix.IoctlSetPointerInt(int(fd), unix.TIOCFLUSH, unix.TCIFLUSH) })
}
