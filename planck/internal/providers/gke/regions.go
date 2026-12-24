package gke

import "github.com/sofmon/farcast/planck"

// regionsAsOf is the day the table below was checked by hand against
// Google's public pages. Move it only with the check.
const regionsAsOf = "2026-12-23"

func init() {
	planck.RegisterRegions(providerName, planck.Regions{
		AsOf:     regionsAsOf,
		Default:  defaultLocation,
		Services: []string{planck.ServiceCluster, planck.ServiceRegistry, planck.ServiceStorage},
		Regions:  regionTable(),
	})
}

// regionTable is Google's public regions, sorted by ID, each with the time
// zones it is the default of. A region that lacks one of the three services
// is left out, and one Google has added since regionsAsOf is missing: an
// install warns about a region it does not find here, and never refuses it.
func regionTable() []planck.Region {
	regions := []planck.Region{
		{ID: "africa-south1", Place: "Johannesburg", Country: "South Africa", Continent: planck.Africa, Lat: -26, Lon: 28, Access: planck.AccessOpen},
		{ID: "asia-east1", Place: "Changhua County", Country: "Taiwan", Continent: planck.AsiaPacific, Lat: 24, Lon: 121, Access: planck.AccessOpen},
		{ID: "asia-east2", Place: "Hong Kong", Country: "Hong Kong", Continent: planck.AsiaPacific, Lat: 22, Lon: 114, Access: planck.AccessOpen},
		{ID: "asia-northeast1", Place: "Tokyo", Country: "Japan", Continent: planck.AsiaPacific, Lat: 36, Lon: 140, Access: planck.AccessOpen},
		{ID: "asia-northeast2", Place: "Osaka", Country: "Japan", Continent: planck.AsiaPacific, Lat: 35, Lon: 136, Access: planck.AccessOpen},
		{ID: "asia-northeast3", Place: "Seoul", Country: "South Korea", Continent: planck.AsiaPacific, Lat: 38, Lon: 127, Access: planck.AccessOpen},
		{ID: "asia-south1", Place: "Mumbai", Country: "India", Continent: planck.AsiaPacific, Lat: 19, Lon: 73, Access: planck.AccessOpen},
		{ID: "asia-south2", Place: "Delhi", Country: "India", Continent: planck.AsiaPacific, Lat: 29, Lon: 77, Access: planck.AccessOpen},
		{ID: "asia-southeast1", Place: "Jurong West", Country: "Singapore", Continent: planck.AsiaPacific, Lat: 1, Lon: 104, Access: planck.AccessOpen},
		{ID: "asia-southeast2", Place: "Jakarta", Country: "Indonesia", Continent: planck.AsiaPacific, Lat: -6, Lon: 107, Access: planck.AccessOpen},
		{ID: "asia-southeast3", Place: "Bangkok", Country: "Thailand", Continent: planck.AsiaPacific, Lat: 14, Lon: 101, Access: planck.AccessOpen},
		{ID: "australia-southeast1", Place: "Sydney", Country: "Australia", Continent: planck.AsiaPacific, Lat: -34, Lon: 151, Access: planck.AccessOpen},
		{ID: "australia-southeast2", Place: "Melbourne", Country: "Australia", Continent: planck.AsiaPacific, Lat: -38, Lon: 145, Access: planck.AccessOpen},
		{ID: "europe-central2", Place: "Warsaw", Country: "Poland", Continent: planck.Europe, Lat: 52, Lon: 21, Access: planck.AccessOpen},
		{ID: "europe-north1", Place: "Hamina", Country: "Finland", Continent: planck.Europe, Lat: 61, Lon: 27, Access: planck.AccessOpen},
		{ID: "europe-north2", Place: "Stockholm", Country: "Sweden", Continent: planck.Europe, Lat: 59, Lon: 18, Access: planck.AccessOpen},
		{ID: "europe-southwest1", Place: "Madrid", Country: "Spain", Continent: planck.Europe, Lat: 40, Lon: -4, Access: planck.AccessOpen},
		{ID: "europe-west1", Place: "St. Ghislain", Country: "Belgium", Continent: planck.Europe, Lat: 50, Lon: 4, Access: planck.AccessOpen},
		{ID: "europe-west10", Place: "Berlin", Country: "Germany", Continent: planck.Europe, Lat: 53, Lon: 13, Access: planck.AccessOpen},
		{ID: "europe-west12", Place: "Turin", Country: "Italy", Continent: planck.Europe, Lat: 45, Lon: 8, Access: planck.AccessOpen},
		{ID: "europe-west2", Place: "London", Country: "England", Continent: planck.Europe, Lat: 52, Lon: 0, Access: planck.AccessOpen},
		{ID: "europe-west3", Place: "Frankfurt", Country: "Germany", Continent: planck.Europe, Lat: 50, Lon: 9, Access: planck.AccessOpen},
		{ID: "europe-west4", Place: "Eemshaven", Country: "Netherlands", Continent: planck.Europe, Lat: 53, Lon: 7, Access: planck.AccessOpen},
		{ID: "europe-west6", Place: "Zurich", Country: "Switzerland", Continent: planck.Europe, Lat: 47, Lon: 9, Access: planck.AccessOpen},
		{ID: "europe-west8", Place: "Milan", Country: "Italy", Continent: planck.Europe, Lat: 45, Lon: 9, Access: planck.AccessOpen},
		{ID: "europe-west9", Place: "Paris", Country: "France", Continent: planck.Europe, Lat: 49, Lon: 2, Access: planck.AccessOpen},
		{ID: "me-central1", Place: "Doha", Country: "Qatar", Continent: planck.MiddleEast, Lat: 25, Lon: 52, Access: planck.AccessOpen},
		{ID: "me-central2", Place: "Dammam", Country: "Saudi Arabia", Continent: planck.MiddleEast, Lat: 26, Lon: 50, Access: planck.AccessInvoicedBillingOnly},
		{ID: "me-west1", Place: "Tel Aviv", Country: "Israel", Continent: planck.MiddleEast, Lat: 32, Lon: 35, Access: planck.AccessOpen},
		{ID: "northamerica-northeast1", Place: "Montréal, Québec", Country: "Canada", Continent: planck.NorthAmerica, Lat: 46, Lon: -74, Access: planck.AccessOpen},
		{ID: "northamerica-northeast2", Place: "Toronto, Ontario", Country: "Canada", Continent: planck.NorthAmerica, Lat: 44, Lon: -79, Access: planck.AccessOpen},
		{ID: "northamerica-south1", Place: "Queretaro", Country: "Mexico", Continent: planck.NorthAmerica, Lat: 21, Lon: -100, Access: planck.AccessOpen},
		{ID: "southamerica-east1", Place: "Osasco, São Paulo", Country: "Brazil", Continent: planck.SouthAmerica, Lat: -24, Lon: -47, Access: planck.AccessOpen},
		{ID: "southamerica-west1", Place: "Santiago", Country: "Chile", Continent: planck.SouthAmerica, Lat: -33, Lon: -71, Access: planck.AccessOpen},
		{ID: "us-central1", Place: "Council Bluffs, Iowa", Country: "United States", Continent: planck.NorthAmerica, Lat: 41, Lon: -96, Access: planck.AccessOpen},
		{ID: "us-east1", Place: "Moncks Corner, South Carolina", Country: "United States", Continent: planck.NorthAmerica, Lat: 33, Lon: -80, Access: planck.AccessOpen},
		{ID: "us-east4", Place: "Ashburn, Virginia", Country: "United States", Continent: planck.NorthAmerica, Lat: 39, Lon: -77, Access: planck.AccessOpen},
		{ID: "us-east5", Place: "Columbus, Ohio", Country: "United States", Continent: planck.NorthAmerica, Lat: 40, Lon: -83, Access: planck.AccessOpen},
		{ID: "us-south1", Place: "Dallas, Texas", Country: "United States", Continent: planck.NorthAmerica, Lat: 33, Lon: -97, Access: planck.AccessOpen},
		{ID: "us-west1", Place: "The Dalles, Oregon", Country: "United States", Continent: planck.NorthAmerica, Lat: 46, Lon: -121, Access: planck.AccessOpen},
		{ID: "us-west2", Place: "Los Angeles, California", Country: "United States", Continent: planck.NorthAmerica, Lat: 34, Lon: -118, Access: planck.AccessOpen},
		{ID: "us-west3", Place: "Salt Lake City, Utah", Country: "United States", Continent: planck.NorthAmerica, Lat: 41, Lon: -112, Access: planck.AccessOpen},
		{ID: "us-west4", Place: "Las Vegas, Nevada", Country: "United States", Continent: planck.NorthAmerica, Lat: 36, Lon: -115, Access: planck.AccessOpen},
	}
	for i := range regions {
		regions[i].TimeZones = regionTimeZones[regions[i].ID]
	}
	return regions
}
