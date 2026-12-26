package lots

import (
	"math/rand/v2"
	"testing"
	"time"
)

// TestEverybodyHasTheSameChance, the first and the last too.
func TestEverybodyHasTheSameChance(t *testing.T) {
	const places, crowd, rounds = 4, 20, 20000
	var stayed [crowd]int
	now := time.Now()
	for range rounds {
		l := Lots{Stay: time.Second}
		var in []int
		for i := range crowd {
			l.Came(now.Add(time.Duration(i) * time.Millisecond))
			switch {
			case len(in) < places:
				in = append(in, i)
			case l.Wins(places):
				in[rand.IntN(places)] = i
			}
		}
		for _, i := range in {
			stayed[i]++
		}
	}
	for i, n := range stayed {
		if want := rounds * places / crowd; n < want*9/10 || n > want*11/10 {
			t.Errorf("number %d of %d got a place %d times, want about %d", i+1, crowd, n, want)
		}
	}
}

func TestWhoCameEarlierDoesNotCount(t *testing.T) {
	l := Lots{Stay: time.Second}
	now := time.Now()
	for range 100 {
		l.Came(now)
	}
	l.Came(now.Add(time.Second))
	if len(l.came) != 101 {
		t.Errorf("%d are remembered, want all of the last second", len(l.came))
	}
	if l.Came(now.Add(time.Second + 1)); len(l.came) != 2 || !l.Wins(2) {
		t.Errorf("%d are remembered, want 2", len(l.came))
	}
}
