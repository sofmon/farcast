package catalog

import (
	"strings"
	"testing"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/technocore/pricing"
)

func model(name string) Model {
	return Model{Name: name, Class: pricing.ClassL4, GPUs: 1, GPUMemGiB: 24, CPUMilli: 3500, MemMiB: 12 << 10}
}

func TestWorkIsAnsweredAtItsDepthOrADeeperOne(t *testing.T) {
	const c, f, d = backend.Casual, backend.Focused, backend.Deep
	for name, x := range map[string]struct {
		depths map[backend.Depth]string
		want   map[backend.Depth]string // no entry is no answer
		deep   map[string]backend.Depth
	}{
		"each its own": {map[backend.Depth]string{c: "a", f: "b", d: "z"}, map[backend.Depth]string{c: "a", f: "b", d: "z"},
			map[string]backend.Depth{"a": c, "b": f, "z": d}},
		"one for two":    {map[backend.Depth]string{c: "a", f: "a"}, map[backend.Depth]string{c: "a", f: "a"}, map[string]backend.Depth{"a": f}},
		"a gap":          {map[backend.Depth]string{d: "z"}, map[backend.Depth]string{c: "z", f: "z", d: "z"}, map[string]backend.Depth{"z": d}},
		"never upwards":  {map[backend.Depth]string{c: "a"}, map[backend.Depth]string{c: "a"}, map[string]backend.Depth{"a": c, "b": "", "": ""}},
		"nothing at all": {nil, nil, map[string]backend.Depth{"a": "", "": ""}},
	} {
		cat := Catalog{Models: []Model{model("a"), model("b"), model("z")}, Depths: x.depths}
		if err := cat.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		for _, at := range backend.Depths {
			if m, ok := cat.For(at); ok != (x.want[at] != "") || m.Name != x.want[at] {
				t.Errorf("%s: %s is answered by %q", name, at, m.Name)
			}
		}
		if _, ok := cat.For("profound"); ok {
			t.Errorf("%s: a depth nobody knows is answered", name)
		}
		for m, want := range x.deep {
			if got := cat.Depth(m); got != want {
				t.Errorf("%s: model %q serves %q, want %q", name, m, got, want)
			}
		}
	}
}

func TestAMappingThatCannotBeServedIsRefused(t *testing.T) {
	incomplete := model("a")
	incomplete.GPUMemGiB = 0
	for say, c := range map[string]Catalog{
		"not a depth":    {Models: []Model{model("a")}, Depths: map[backend.Depth]string{"Casual": "a"}},
		"not in the":     {Models: []Model{model("a")}, Depths: map[backend.Depth]string{backend.Casual: "b"}},
		"there twice":    {Models: []Model{model("a"), model("a")}},
		"no accelerator": {Models: []Model{incomplete}},
		`model ""`:       {Models: []Model{model("")}},
	} {
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), say) {
			t.Errorf("%s: %v", say, err)
		}
	}
	if err := (Catalog{}).Validate(); err != nil {
		t.Errorf("an empty catalog, which is this version's: %v", err)
	}
}

// What nobody priced is never free, and never cheap.
func TestAModelCostsItsWholeMachine(t *testing.T) {
	l4, unknown := model("a"), model("b")
	unknown.Class = "a-gpu-of-next-year"
	if got := l4.HourlyUSD(); got < 0.8 || got > 1.2 {
		t.Errorf("one L4 costs $%.2f an hour", got)
	}
	if got := unknown.HourlyUSD(); got < l4.HourlyUSD() {
		t.Errorf("an unknown GPU costs $%.2f an hour, less than an L4", got)
	}
}
