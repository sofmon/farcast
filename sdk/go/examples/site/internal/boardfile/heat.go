package boardfile

import (
	"math"
	"slices"
	"strings"
	"time"
)

const (
	halfLife     = 7   // days after which a post, or a person, counts half
	personCounts = 2.0 // how many posts a person counts for
)

// Heat says how lively a conversation is on a day, from the names of its
// posts. The liveliest conversation stands first in the list, and the summary
// of the whole board is made from the few at the top.
//
//	heat = the sum over the posts of ½^(age/7) + 2 × the sum over the people of ½^(age/7)
//
// The age is in days, and a person's is that of their latest post. So three
// things count: how many posts there are, how many people wrote them, and how
// long ago. A person counts more than a post, because two who talk are more
// of a conversation than one who writes twice.
//
// Everything cools at the same pace. So the order of two conversations
// changes only when somebody writes, or a post is taken away, and never
// because a day went by: a reader who turns the page finds the same list.
//
// For that, two that are equally warm must get the very same number on every
// day. A sum of rounded parts does not do that, so what is an exact half, a
// quarter and so on is added up exactly, one sum for each step between two
// halves, and those few sums are put together at the end.
//
// It is a number about a conversation and never about a person, it is shown
// to nobody, and nothing keeps it.
func Heat(posts []PostName, on time.Time) float64 {
	latest := slices.Clone(posts)
	slices.SortFunc(latest, func(a, b PostName) int {
		if c := b.Day.Compare(a.Day); c != 0 {
			return c
		}
		return strings.Compare(a.Mark, b.Mark)
	})
	var steps [halfLife]float64
	people := map[string]bool{}
	for _, p := range latest {
		counts := 1.0
		if !people[p.Mark] {
			people[p.Mark] = true
			counts += personCounts
		}
		age := max(0, int(on.Sub(p.Day).Hours()/24))
		steps[age%halfLife] += math.Ldexp(counts, -(age / halfLife))
	}
	heat := 0.0
	for step, sum := range steps {
		heat += sum * math.Exp2(-float64(step)/halfLife)
	}
	return heat
}
