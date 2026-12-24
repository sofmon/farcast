package planck

import (
	"reflect"
	"slices"
	"testing"
)

// twoRegions is a catalogue a provider could register: a default anyone may
// use, and a region that is not open.
func twoRegions() Regions {
	return Regions{
		AsOf:     "2026-12-23",
		Default:  "aa-east1",
		Services: []string{ServiceCluster, ServiceStorage},
		Regions: []Region{
			{ID: "aa-east1", Place: "Here", Country: "This", Continent: Europe, Lat: 1, Lon: 2,
				Access: AccessOpen, TimeZones: []string{"Etc/Here", "Etc/There"}},
			{ID: "bb-west1", Place: "There", Country: "That", Continent: Africa, Lat: -3, Lon: -4,
				Access: AccessInvoicedBillingOnly},
		},
	}
}

func TestRegisterRegionsAndRegionsOf(t *testing.T) {
	RegisterRegions(t.Name(), twoRegions())
	got, ok := RegionsOf(t.Name())
	if !ok || !reflect.DeepEqual(got, twoRegions()) {
		t.Errorf("RegionsOf = %+v, %v, want what was registered", got, ok)
	}
}

func TestRegionsOfUnknownProvider(t *testing.T) {
	// A provider can be registered and have no catalogue.
	Register(t.Name(), func(Config) (Provider, error) { return fakeProvider{}, nil })
	for _, name := range []string{"", "nope-" + t.Name(), t.Name()} {
		got, ok := RegionsOf(name)
		if ok || !reflect.DeepEqual(got, Regions{}) {
			t.Errorf("RegionsOf(%q) = %+v, %v, want nothing", name, got, ok)
		}
	}
}

func TestRegisterRegionsPanics(t *testing.T) {
	unlisted := twoRegions()
	unlisted.Default = "cc-south1"
	noDefault := twoRegions()
	noDefault.Default = ""
	RegisterRegions(t.Name()+"/taken", twoRegions())

	for _, c := range []struct {
		what, name string
		table      Regions
	}{
		{"an empty name", "", twoRegions()},
		{"a default it does not list", t.Name() + "/unlisted", unlisted},
		{"no default", t.Name() + "/none", noDefault},
		{"no regions", t.Name() + "/empty", Regions{}},
		{"a duplicate", t.Name() + "/taken", twoRegions()},
	} {
		t.Run(c.what, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("RegisterRegions accepted %s", c.what)
				}
			}()
			RegisterRegions(c.name, c.table)
		})
	}
	// A refused catalogue registers nothing, and the lock is free again.
	if _, ok := RegionsOf(t.Name() + "/unlisted"); ok {
		t.Error("a refused catalogue was registered")
	}
}

// Neither the adapter's own table nor a copy a caller changed reaches the
// next caller.
func TestRegionsAreCopiedEachWay(t *testing.T) {
	spoil := func(r Regions) {
		r.Services[0] = "spoiled"
		r.Regions[0].ID = "spoiled"
		r.Regions[0].TimeZones[0] = "spoiled"
	}
	given := twoRegions()
	RegisterRegions(t.Name(), given)
	spoil(given)
	first, _ := RegionsOf(t.Name())
	if !reflect.DeepEqual(first, twoRegions()) {
		t.Errorf("a change to the registered value reached the catalogue: %+v", first)
	}
	spoil(first)
	if second, _ := RegionsOf(t.Name()); !reflect.DeepEqual(second, twoRegions()) {
		t.Errorf("a change to a caller's copy reached the catalogue: %+v", second)
	}
}

func TestRegionByID(t *testing.T) {
	c := twoRegions()
	for _, want := range c.Regions {
		if got, ok := c.Region(want.ID); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("Region(%q) = %+v, %v", want.ID, got, ok)
		}
	}
	for _, id := range []string{"", "aa-east", "AA-EAST1", "aa-east1-b"} {
		if got, ok := c.Region(id); ok || !reflect.DeepEqual(got, Region{}) {
			t.Errorf("Region(%q) = %+v, %v, want nothing", id, got, ok)
		}
	}
}

func TestContinents(t *testing.T) {
	got := Continents()
	want := []Continent{"africa", "asia_pacific", "europe", "middle_east", "north_america", "south_america"}
	if !slices.Equal(got, want) {
		t.Errorf("Continents() = %v, want %v", got, want)
	}
}
