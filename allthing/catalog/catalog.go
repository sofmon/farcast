// Package catalog says which model serves which depth, and what a model needs
// to run.
//
// Phase 6.1 has the types and no entry: nothing here names a real model, so on
// every instance every depth is absent. The entries come in 6.2, each a
// reviewed constant with its files, their hashes, its licence, its runtime
// image and its arguments (../README.md, Models).
package catalog

import (
	"fmt"
	"slices"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/technocore/pricing"
)

// Model is one entry: what the planner has to know about it.
type Model struct {
	Name string
	// Class is the accelerator it runs on, in FarCast's words
	// (pricing.ClassL4), and GPUs how many of them.
	Class string
	GPUs  int
	// GPUMemGiB is the memory of all of them together. It orders the classes:
	// what fits a smaller GPU may be answered on a larger one.
	GPUMemGiB int
	// CPUMilli and MemMiB are what its Pod requests. With the class they fix
	// the machine the provider bills.
	CPUMilli int
	MemMiB   int
}

// HourlyUSD is what the model costs while it is up: its whole machine, on
// demand. A class nobody priced costs as much as the dearest that is.
func (m Model) HourlyUSD() float64 {
	usd, _ := pricing.AcceleratedPodHourlyUSD(m.Class, m.GPUs, m.CPUMilli, m.MemMiB, false)
	return usd
}

// Catalog is what the operator deployed: the models, and the one each depth is
// mapped to. Two depths may name the same model, and a depth may have none.
type Catalog struct {
	Models []Model
	Depths map[backend.Depth]string
}

// Validate refuses a mapping that could never be served as it reads: a depth
// nobody knows, a model that is not there, two of the same name.
func (c Catalog) Validate() error {
	names := make([]string, 0, len(c.Models))
	for _, m := range c.Models {
		if m.Name == "" || m.Class == "" || m.GPUs < 1 || m.GPUMemGiB < 1 {
			return fmt.Errorf("catalog: model %q names no accelerator", m.Name)
		}
		if slices.Contains(names, m.Name) {
			return fmt.Errorf("catalog: model %q is there twice", m.Name)
		}
		names = append(names, m.Name)
	}
	for d, name := range c.Depths {
		if d.Rank() == 0 {
			return fmt.Errorf("catalog: %q is not a depth", d)
		}
		if !slices.Contains(names, name) {
			return fmt.Errorf("catalog: %s is mapped to %q, which is not in the catalog", d, name)
		}
	}
	return nil
}

// For is the model that answers work of depth d: the one mapped to it, or to
// the nearest deeper depth that has one.
func (c Catalog) For(d backend.Depth) (Model, bool) {
	for _, at := range backend.Depths {
		if !at.Serves(d) {
			continue
		}
		if m, ok := c.byName(c.Depths[at]); ok {
			return m, true
		}
	}
	return Model{}, false
}

// Depth is the deepest depth a model is mapped to, "" for one that serves
// none.
func (c Catalog) Depth(model string) backend.Depth {
	var deepest backend.Depth
	for _, at := range backend.Depths {
		if name, ok := c.Depths[at]; ok && name == model {
			deepest = at
		}
	}
	return deepest
}

func (c Catalog) byName(name string) (Model, bool) {
	for _, m := range c.Models {
		if m.Name == name && name != "" {
			return m, true
		}
	}
	return Model{}, false
}
