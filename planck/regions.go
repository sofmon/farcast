package planck

import "slices"

// Continent is one of the six groups a catalogue's regions are listed in.
type Continent string

// The continents, by the words the wire carries.
const (
	Africa       Continent = "africa"
	AsiaPacific  Continent = "asia_pacific"
	Europe       Continent = "europe"
	MiddleEast   Continent = "middle_east"
	NorthAmerica Continent = "north_america"
	SouthAmerica Continent = "south_america"
)

// Continents returns the six, in the order a list shows them.
func Continents() []Continent {
	return []Continent{Africa, AsiaPacific, Europe, MiddleEast, NorthAmerica, SouthAmerica}
}

// RegionAccess says who a provider opens a region to: anyone, or why not.
type RegionAccess string

const (
	// AccessOpen is a region any customer may use.
	AccessOpen RegionAccess = "open"
	// AccessInvoicedBillingOnly is a region the provider opens only to
	// customers on invoiced billing, or who buy through its reseller there.
	AccessInvoicedBillingOnly RegionAccess = "invoiced_billing_only"
)

// The services of a provider an instance uses, each in the instance's own
// region.
const (
	ServiceCluster  = "cluster"  // the managed cluster
	ServiceRegistry = "registry" // the instance's image registry
	ServiceStorage  = "storage"  // the instance's bucket
)

// Region is one region a provider's catalogue lists: its public name, and
// where it is. Nothing here is read from an account.
type Region struct {
	// ID is the provider's public name for it, as "europe-west4".
	ID string
	// Place is the provider's own name for where it is, and Country its
	// country, both in English.
	Place, Country string
	Continent      Continent
	// Lat and Lon are the place's public coordinates in whole degrees,
	// about 100 km: an area, never a site.
	Lat, Lon int
	Access   RegionAccess
	// TimeZones are the tz database's names this region is the default of:
	// the nearest open region to the place the database gives the zone. A
	// region that is not open is no zone's default.
	TimeZones []string
}

// Regions is a provider's catalogue: the regions a release of FarCast knows,
// checked by hand against the provider's public pages when it was cut. It is
// compiled in, and nothing fetches it, so it can lack a region the provider
// has added since: what checks a region against it warns, and never refuses.
type Regions struct {
	// AsOf is the day the table was checked, as "2026-12-23".
	AsOf string
	// Default is the region an install takes when it is given none.
	Default string
	// Services are what every region listed offers. A region that lacks one
	// is not listed.
	Services []string
	// Regions are sorted by ID.
	Regions []Region
}

// Region is the catalogue's entry for id.
func (r Regions) Region(id string) (Region, bool) {
	i := slices.IndexFunc(r.Regions, func(e Region) bool { return e.ID == id })
	if i < 0 {
		return Region{}, false
	}
	return r.Regions[i], true
}

// clone is a copy that shares nothing with r, so no caller can change the
// registered table.
func (r Regions) clone() Regions {
	r.Services = slices.Clone(r.Services)
	r.Regions = slices.Clone(r.Regions)
	for i := range r.Regions {
		r.Regions[i].TimeZones = slices.Clone(r.Regions[i].TimeZones)
	}
	return r
}

var regionTables = map[string]Regions{}

// RegisterRegions adds a provider's catalogue under name. An adapter calls it
// from its init(), beside Register. It panics on an empty name, a catalogue
// that does not list its own default, or a duplicate: programmer errors.
func RegisterRegions(name string, r Regions) {
	if name == "" {
		panic("planck: RegisterRegions requires a non-empty name")
	}
	if _, listed := r.Region(r.Default); !listed {
		panic("planck: provider " + name + "'s catalogue does not list its default region")
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, dup := regionTables[name]; dup {
		panic("planck: duplicate region catalogue for provider " + name)
	}
	regionTables[name] = r.clone()
}

// RegionsOf is the catalogue registered under name, a copy, and whether there
// is one: an adapter need not have one.
func RegionsOf(name string) (Regions, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	r, ok := regionTables[name]
	return r.clone(), ok
}
