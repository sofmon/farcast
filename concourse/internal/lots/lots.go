// Package lots draws lots for places that too many want at the same moment. The
// visitors' entrance and the app's door give places to connections with it.
package lots

import (
	"math/rand/v2"
	"time"
)

// Lots remembers who came within the last moment. Its user has the lock.
type Lots struct {
	// Stay is how long that moment is.
	Stay time.Duration

	came []time.Time
}

// Came says that somebody came, whether there will be a place or not.
func (l *Lots) Came(now time.Time) {
	l.came = append(l.came, now)
	for now.Sub(l.came[0]) > l.Stay {
		l.came = l.came[1:]
	}
}

// Wins reports whether the one who came last gets one of so many places. If the
// place is then taken from one of the others by chance, all who came within
// Stay have had the same chance.
func (l *Lots) Wins(places int) bool { return rand.IntN(len(l.came)) < places }
