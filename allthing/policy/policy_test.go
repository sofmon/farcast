package policy

import (
	"math/rand/v2"
	"testing"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/internal/backends/fake"
)

// Over every privacy, depth, owner and mapping, in lists that are mixed up on
// purpose: a private request has no candidate outside, none is shallower than
// what was asked for, and the operator's order holds.
func TestNoCandidateOutsideForAPrivateRequest(t *testing.T) {
	rnd := rand.New(rand.NewPCG(6, 2))
	words := []backend.Privacy{backend.Private, backend.External, "", "External", "extern", "public"}
	depths := append([]backend.Depth{"", "Casual", "bottomless"}, backend.Depths...)
	left := 0
	for range 50000 {
		var private, external []backend.Backend
		for i := range rnd.IntN(7) {
			b := &fake.Backend{Where: words[rnd.IntN(2)], Deep: backend.Depths[rnd.IntN(3)]}
			// One in eight is in the wrong list.
			if (b.Where == backend.Private) != (rnd.IntN(8) == 0) {
				private = append(private, b)
			} else {
				external = append(external, b)
			}
			_ = i
		}
		p := Policy{First: map[backend.Depth]backend.Privacy{}, External: map[string]bool{"operator": rnd.IntN(2) == 0}}
		for _, d := range depths {
			p.First[d] = words[rnd.IntN(len(words))]
		}
		privacy, depth, owner := words[rnd.IntN(len(words))], depths[rnd.IntN(len(depths))], []string{"operator", "app/shop/web"}[rnd.IntN(2)]
		got := Candidates(privacy, depth, owner, p, private, external)
		may := privacy == backend.External && p.External[owner]
		inside, outside := 0, 0
		for _, b := range got {
			if !b.Depth().Serves(depth) {
				t.Fatalf("%q work was given to a %s model", depth, b.Depth())
			}
			if b.Privacy() == backend.External {
				if !may {
					t.Fatalf("a %q request of %s may leave under %+v", privacy, owner, p)
				}
				if p.First[depth] != backend.External && inside == 0 && len(serving(backend.Private, depth, private)) > 0 {
					t.Fatal("asked outside first, and the operator did not say so")
				}
				outside++
				left++
			} else {
				if p.First[depth] == backend.External && may && outside < len(serving(backend.External, depth, external)) {
					t.Fatal("asked inside first, and the operator said outside")
				}
				inside++
			}
		}
		if inside != len(serving(backend.Private, depth, private)) || may && outside != len(serving(backend.External, depth, external)) {
			t.Fatal("somebody who may answer is missing")
		}
	}
	if left == 0 {
		t.Fatal("nothing ever left: the test tested nothing")
	}
}
