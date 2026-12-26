// Package quiet keeps the words of strangers out of a program's log.
//
// Go's own libraries write some of what goes wrong to Go's standard logger. A
// few of those lines repeat what came over the network, or name an address. The
// programs of Concourse choose each word of their logs themselves, so there
// such a line is only counted.
package quiet

import (
	"io"
	stdlog "log"
	"log/slog"
	"sync/atomic"
)

// Libraries sends everything that Go's libraries write to the standard logger
// to log, as a number. It writes at the 1st, 2nd, 4th, 8th time and so on, so
// that nobody outside can fill the log.
func Libraries(log *slog.Logger) { stdlog.SetOutput(Counter(log)) }

// Counter is that as a writer.
func Counter(log *slog.Logger) io.Writer { return &counter{log: log} }

type counter struct {
	log   *slog.Logger
	times atomic.Uint64
}

func (c *counter) Write(line []byte) (int, error) {
	if n := c.times.Add(1); n&(n-1) == 0 {
		c.log.Warn("a library of this program had something to say. It can repeat what came from outside, so it is not shown", "times", n)
	}
	return len(line), nil
}
