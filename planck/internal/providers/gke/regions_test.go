package gke

import (
	"bytes"
	"errors"
	"fmt"
	"go/format"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/planck"
)

// catalogue is the table as a caller of planck gets it.
func catalogue(t *testing.T) planck.Regions {
	t.Helper()
	c, ok := planck.RegionsOf(providerName)
	if !ok {
		t.Fatalf("no region catalogue is registered for %s", providerName)
	}
	return c
}

func TestRegionCatalogueInvariants(t *testing.T) {
	c := catalogue(t)

	if _, err := time.Parse(time.DateOnly, c.AsOf); err != nil {
		t.Errorf("AsOf = %q, want a day", c.AsOf)
	}
	if want := []string{"cluster", "registry", "storage"}; !slices.Equal(c.Services, want) {
		t.Errorf("Services = %v, want %v", c.Services, want)
	}
	// Counted, since a row lost in an edit fails no check below. A release
	// that adds a region moves this with AsOf.
	if len(c.Regions) != 43 {
		t.Errorf("the catalogue lists %d regions, want 43", len(c.Regions))
	}

	shape := regexp.MustCompile(`^[a-z]+-[a-z]+[0-9]{1,2}$`)
	var restricted []string
	for i, r := range c.Regions {
		if !shape.MatchString(r.ID) {
			t.Errorf("%q is not shaped as a region", r.ID)
		}
		if i > 0 && c.Regions[i-1].ID >= r.ID {
			t.Errorf("%s comes after %s: the table is sorted by ID, each once", r.ID, c.Regions[i-1].ID)
		}
		if r.Place == "" || r.Place != strings.TrimSpace(r.Place) {
			t.Errorf("%s: place %q", r.ID, r.Place)
		}
		if r.Country == "" || r.Country != strings.TrimSpace(r.Country) {
			t.Errorf("%s: country %q", r.ID, r.Country)
		}
		if !slices.Contains(planck.Continents(), r.Continent) {
			t.Errorf("%s: %q is none of the six continents", r.ID, r.Continent)
		}
		if r.Lat < -90 || r.Lat > 90 || r.Lon < -180 || r.Lon > 180 {
			t.Errorf("%s: %d, %d is nowhere", r.ID, r.Lat, r.Lon)
		}
		if r.Access != planck.AccessOpen {
			restricted = append(restricted, r.ID+" "+string(r.Access))
		}
	}
	if want := []string{"me-central2 invoiced_billing_only"}; !slices.Equal(restricted, want) {
		t.Errorf("the regions not open are %v, want %v", restricted, want)
	}
}

func TestRegionCatalogueDefault(t *testing.T) {
	c := catalogue(t)
	if c.Default != defaultLocation {
		t.Errorf("Default = %q, want %q, where the adapter makes a cluster given no region", c.Default, defaultLocation)
	}
	if r, ok := c.Region(c.Default); !ok || r.Access != planck.AccessOpen {
		t.Errorf("the default %q is listed %v, access %q; want it listed and open", c.Default, ok, r.Access)
	}
}

// updateVectorsEnv is the variable that rewrites every generated file a test
// of this repository holds, the CLI's vectors among them.
const updateVectorsEnv = "FARCAST_UPDATE_VECTORS"

// The compiled time zones are those computed again from the pinned files.
func TestRegionTimeZones(t *testing.T) {
	want, err := nearestRegions(catalogue(t).Regions, readTZ(t, "zone.tab"), readTZ(t, "tzdata.zi"))
	if err != nil {
		t.Fatal(err)
	}
	source, err := timeZonesSource(want)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv(updateVectorsEnv) != "" {
		if err := os.WriteFile("timezones.go", source, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}

	compiled := map[string]string{}
	for _, r := range catalogue(t).Regions {
		if !slices.IsSorted(r.TimeZones) {
			t.Errorf("%s: its time zones are not sorted", r.ID)
		}
		for _, zone := range r.TimeZones {
			if other, twice := compiled[zone]; twice {
				t.Errorf("%s is the default of both %s and %s", zone, other, r.ID)
			}
			compiled[zone] = r.ID
		}
	}
	for _, zone := range slices.Sorted(maps.Keys(want)) {
		if compiled[zone] != want[zone] {
			t.Errorf("%s: compiled %q, computed %q", zone, compiled[zone], want[zone])
		}
	}
	for _, zone := range slices.Sorted(maps.Keys(compiled)) {
		if _, ok := want[zone]; !ok {
			t.Errorf("%s: compiled %q, and no place in the tz files", zone, compiled[zone])
		}
	}
	// A key that is no region of the table would otherwise go unseen.
	for id := range regionTimeZones {
		if _, ok := catalogue(t).Region(id); !ok {
			t.Errorf("timezones.go names %q, which the table does not list", id)
		}
	}
	if have, err := os.ReadFile("timezones.go"); err != nil || !bytes.Equal(have, source) {
		t.Errorf("timezones.go is not what this test writes (%v); rerun with %s=1 and review the diff", err, updateVectorsEnv)
	}
}

// Zones whose answer a person can check on a map, among them the old names
// macOS still gives a Mac in those places, which zone.tab does not list.
func TestRegionTimeZonesByName(t *testing.T) {
	regionOf := map[string]string{}
	for _, r := range catalogue(t).Regions {
		for _, zone := range r.TimeZones {
			regionOf[zone] = r.ID
		}
	}
	for zone, want := range map[string]string{
		"Asia/Calcutta":    "asia-south2",
		"Europe/Kiev":      "europe-central2",
		"America/Montreal": "northamerica-northeast2",
		"Asia/Katmandu":    "asia-south2",
		"Asia/Kolkata":     "asia-south2",
		"Europe/Kyiv":      "europe-central2",
		"Asia/Kathmandu":   "asia-south2",
		"Europe/Paris":     "europe-west9",
		"America/New_York": "us-east4",
		"Asia/Tokyo":       "asia-northeast1",
		"Australia/Sydney": "australia-southeast1",
		// Dammam's own zone goes to the nearest open region, Doha.
		"Asia/Riyadh": "me-central1",
		// Names that are no place have no region, and take the default.
		"GMT": "", "UTC": "", "Etc/UTC": "", "Factory": "",
		"EST": "", "MST": "", "HST": "",
		"EST5EDT": "", "CST6CDT": "", "MST7MDT": "", "PST8PDT": "",
		"CET": "", "MET": "", "EET": "", "WET": "",
	} {
		if got := regionOf[zone]; got != want {
			t.Errorf("%s: region %q, want %q", zone, got, want)
		}
	}
}

func readTZ(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "tz", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// noPlace are the tz database's names for an offset or a rule, not a place,
// though it links some of them to one (EST to America/Panama). A name that
// links to Etc/* is left out with no entry here, since zone.tab lists no
// Etc/* zone.
var noPlace = []string{
	"EST", "MST", "HST", "EST5EDT", "CST6CDT", "MST7MDT", "PST8PDT",
	"CET", "MET", "EET", "WET",
}

// nearestRegions gives each time zone the region it is suggested: a zone
// zoneTab lists, the open region nearest its place, and an old name only
// tzdata's links know, the region of the zone it links to.
func nearestRegions(regions []planck.Region, zoneTab, tzdata string) (map[string]string, error) {
	out := map[string]string{}
	for line := range strings.Lines(zoneTab) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) < 3 {
			return nil, fmt.Errorf("zone.tab: %q has no time zone", line)
		}
		lat, lon, err := parseISO6709(fields[1])
		if err != nil {
			return nil, fmt.Errorf("zone.tab: %s: %w", fields[2], err)
		}
		id, err := nearestOpen(regions, lat, lon)
		if err != nil {
			return nil, err
		}
		out[fields[2]] = id
	}

	links := map[string]string{}
	for line := range strings.Lines(tzdata) {
		if fields := strings.Fields(line); len(fields) == 3 && fields[0] == "L" {
			links[fields[2]] = fields[1]
		}
	}
	listed := maps.Clone(out)
	for name := range links {
		if _, ok := listed[name]; ok || slices.Contains(noPlace, name) {
			continue
		}
		// Bounded by the number of links, so a loop among them ends.
		target := name
		for range links {
			target = links[target]
			if id, ok := listed[target]; ok {
				out[name] = id
				break
			}
		}
	}
	return out, nil
}

// nearestOpen is the open region nearest a point, the first by ID of two as
// near.
func nearestOpen(regions []planck.Region, lat, lon float64) (string, error) {
	best, id := math.Inf(1), ""
	for _, r := range regions {
		if r.Access != planck.AccessOpen {
			continue
		}
		d := centralAngle(lat, lon, float64(r.Lat), float64(r.Lon))
		if d < best || d == best && r.ID < id {
			best, id = d, r.ID
		}
	}
	if id == "" {
		return "", errors.New("the catalogue has no open region")
	}
	return id, nil
}

// centralAngle is the great-circle distance between two points given in
// degrees, in radians, by the haversine formula.
func centralAngle(lat1, lon1, lat2, lon2 float64) float64 {
	rad := func(deg float64) float64 { return deg * math.Pi / 180 }
	sinLat := math.Sin(rad(lat2-lat1) / 2)
	sinLon := math.Sin(rad(lon2-lon1) / 2)
	h := sinLat*sinLat + math.Cos(rad(lat1))*math.Cos(rad(lat2))*sinLon*sinLon
	return 2 * math.Asin(math.Min(1, math.Sqrt(h)))
}

var iso6709 = regexp.MustCompile(`^([+-])([0-9]{2})([0-9]{2})([0-9]{2})?([+-])([0-9]{3})([0-9]{2})([0-9]{2})?$`)

// parseISO6709 reads zone.tab's coordinates, ±DDMM±DDDMM or
// ±DDMMSS±DDDMMSS, as degrees.
func parseISO6709(s string) (lat, lon float64, err error) {
	m := iso6709.FindStringSubmatch(s)
	if m == nil || (m[4] == "") != (m[8] == "") {
		return 0, 0, fmt.Errorf("%q are no coordinates", s)
	}
	degrees := func(sign, deg, minutes, seconds string) float64 {
		var v float64
		for i, part := range []string{deg, minutes, seconds} {
			n, _ := strconv.Atoi(part) // digits by the expression, or no seconds
			v += float64(n) / math.Pow(60, float64(i))
		}
		if sign == "-" {
			return -v
		}
		return v
	}
	return degrees(m[1], m[2], m[3], m[4]), degrees(m[5], m[6], m[7], m[8]), nil
}

func TestParseISO6709(t *testing.T) {
	for s, want := range map[string][2]float64{
		"+4230+00131":     {42.5, 1 + 31.0/60},
		"-7750+16636":     {-(77 + 50.0/60), 166.6},
		"+404251-0740023": {40 + 42.0/60 + 51.0/3600, -(74 + 23.0/3600)},
		"-0030-00015":     {-0.5, -0.25},
	} {
		lat, lon, err := parseISO6709(s)
		if err != nil || math.Abs(lat-want[0]) > 1e-9 || math.Abs(lon-want[1]) > 1e-9 {
			t.Errorf("parseISO6709(%q) = %v, %v, %v, want %v", s, lat, lon, err, want)
		}
	}
	for _, s := range []string{"", "+4230", "4230+00131", "+4230+0131", "+423000+00131", "+4230+00131 "} {
		if _, _, err := parseISO6709(s); err == nil {
			t.Errorf("parseISO6709(%q) succeeded", s)
		}
	}
}

// The rule, on a small table: the nearest open region, never a nearer one
// that is not open, the first ID of two as near, and a distance across the
// date line.
func TestNearestRegions(t *testing.T) {
	regions := []planck.Region{
		{ID: "aa-east2", Lat: 0, Lon: 1, Access: planck.AccessInvoicedBillingOnly},
		{ID: "bb-west1", Lat: 0, Lon: -10, Access: planck.AccessOpen},
		{ID: "aa-east1", Lat: 0, Lon: 10, Access: planck.AccessOpen},
		{ID: "cc-south1", Lat: 0, Lon: 175, Access: planck.AccessOpen},
	}
	zones := "# a comment\n" +
		"AA\t+0000+00000\tA/Between\n" +
		"AA\t+0000-00001\tA/Westward\ta comment\n" +
		"AA\t+0000-17900\tA/Across\n"
	links := "# version 0\nZ A/Between 0 - UTC\n" +
		"L A/Westward A/Old\nL A/Old A/Older\n" + // a link to a link
		"L A/Westward A/Across\n" + // listed: its own place decides
		"L A/Westward EST\nL Etc/UTC UTC\n" + // no places
		"L A/Loop B/Loop\nL B/Loop A/Loop\n"
	got, err := nearestRegions(regions, zones, links)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"A/Between":  "aa-east1",
		"A/Westward": "bb-west1",
		"A/Across":   "cc-south1",
		"A/Old":      "bb-west1",
		"A/Older":    "bb-west1",
	}
	if !maps.Equal(got, want) {
		t.Errorf("nearestRegions = %v, want %v", got, want)
	}

	if _, err := nearestRegions(regions, "AA\t+0000+00000\n", ""); err == nil {
		t.Error("a line with no time zone was accepted")
	}
	if _, err := nearestRegions(regions, "AA\tnowhere\tA/Nowhere\n", ""); err == nil {
		t.Error("a zone with no coordinates was accepted")
	}
	if _, err := nearestRegions(regions[:1], zones, ""); err == nil {
		t.Error("a table with no open region was accepted")
	}
}

const timeZonesHeader = `// Code generated by TestRegionTimeZones from testdata/tz; DO NOT EDIT.
//
// After a change to regions.go or to testdata/tz, write it again with
//
//	FARCAST_UPDATE_VECTORS=1 go test ./planck/internal/providers/gke/ -run '^TestRegionTimeZones$'
//
// and review the diff.

package gke

// regionTimeZones gives each open region the time zones it is the default
// of: those whose principal place in the tz database's zone.tab is nearest to
// it, and the old names the database links to them, which macOS still uses. A
// name that is no place, as EST and GMT are, is in none, and neither is a
// region no zone is nearest to.
`

// timeZonesSource is timezones.go for a mapping of time zones to regions.
func timeZonesSource(regionOf map[string]string) ([]byte, error) {
	zones := map[string][]string{}
	for zone, id := range regionOf {
		zones[id] = append(zones[id], zone)
	}
	var b strings.Builder
	b.WriteString(timeZonesHeader)
	b.WriteString("var regionTimeZones = map[string][]string{\n")
	for _, id := range slices.Sorted(maps.Keys(zones)) {
		slices.Sort(zones[id])
		fmt.Fprintf(&b, "%q: {\n", id)
		line := ""
		for _, zone := range zones[id] {
			word := strconv.Quote(zone) + ","
			if line != "" && len(line)+1+len(word) > 76 {
				b.WriteString(line + "\n")
				line = ""
			}
			line = strings.TrimSpace(line + " " + word)
		}
		b.WriteString(line + "\n},\n")
	}
	b.WriteString("}\n")
	return format.Source([]byte(b.String()))
}
