// Package meter counts what the visitors' entrance has sent, by a second way
// that the entrance itself cannot change ([ADR 0026] decision 10).
//
// It runs as a container of its own in the entrance's Pod. The containers of a
// Pod share one network, so the operating system's own count of that network
// holds everything that the entrance has sent, and also what it does not count
// itself. TechnoCore compares the two and charges the higher one.
//
// One thing it does not see: the network card cuts a large block into packets
// after Linux has counted it, with the header of one [inf]. How many packets a
// block becomes is the visitor's choice. So the entrance adds that itself, and
// the first walk compares both counts with Google's bill.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package meter

import (
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
)

// Path is where Linux keeps the count. There is no second place that is asked
// when this one cannot be read: a change from one to the other could make the
// number fall.
const Path = "/proc/net/dev"

// ErrCount says that there is no count. It is never answered with a zero, or
// with the last number: TechnoCore would take either for a quiet minute.
var ErrCount = errors.New("the operating system's count of what was sent cannot be read")

const (
	// sent is where the bytes that were sent stand behind the interface's name:
	// eight numbers about what came in are before it.
	sent = 8

	// numbers is how many there are for each interface.
	numbers = 16
)

// Counter reads the count from a file.
type Counter struct{ Path string }

// Sent is how many bytes every interface but the machine's way to itself has
// sent since the Pod's network was made.
func (c Counter) Sent() (uint64, error) {
	raw, err := os.ReadFile(c.Path)
	if err != nil {
		return 0, ErrCount
	}
	return read(string(raw))
}

// read adds up a table like this one:
//
//	Inter-|   Receive                                                |  Transmit
//	 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs ...
//	    lo:     100       1    0    0    0     0          0         0      100       1    0 ...
//	  eth0:    2000      20    0    0    0     0          0         0     3000      30    0 ...
//
// A line that is not like that means that the whole table is not understood.
func read(table string) (uint64, error) {
	lines := strings.Split(strings.TrimSuffix(table, "\n"), "\n")
	if len(lines) < 3 || !strings.HasPrefix(strings.TrimSpace(lines[1]), "face |bytes") ||
		!strings.Contains(lines[1], "multicast|bytes") {
		return 0, ErrCount
	}
	total, found := uint64(0), false
	for _, line := range lines[2:] {
		name, rest, ok := strings.Cut(line, ":")
		values := strings.Fields(rest)
		if !ok || len(values) != numbers {
			return 0, ErrCount
		}
		n, err := strconv.ParseUint(values[sent], 10, 64)
		if err != nil {
			return 0, ErrCount
		}
		if strings.TrimSpace(name) == "lo" {
			continue
		}
		if n > math.MaxUint64-total {
			return 0, ErrCount
		}
		total, found = total+n, true
	}
	if !found {
		return 0, ErrCount
	}
	return total, nil
}
