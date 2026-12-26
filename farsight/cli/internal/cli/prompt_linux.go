package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

// dropTyped is prompt_darwin.go's, in Linux's words.
func dropTyped(f *os.File) {
	conn, err := f.SyscallConn()
	if err != nil {
		return
	}
	_ = conn.Control(func(fd uintptr) { _ = unix.IoctlSetInt(int(fd), unix.TCFLSH, unix.TCIFLUSH) })
}
