package gcloudtest

import (
	"regexp"
	"strconv"
)

// computeAPI is what the addresses need.
const computeAPI = "compute.googleapis.com"

// The states of an address [doc: Compute Engine's REST page].
const (
	Reserving = "RESERVING"
	Reserved  = "RESERVED"
	InUse     = "IN_USE"
)

var (
	addressShape = regexp.MustCompile(`^[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`)
	regionShape  = regexp.MustCompile(`^[a-z]+-[a-z]+[0-9]{1,2}$`)
)

// address answers the compute addresses verbs. gcloud's compute commands print
// their errors without a status, on lines of their own [inf].
func (st *State) address(c command) (string, error) {
	w := &st.World
	on := false
	for _, a := range w.APIs {
		on = on || a == computeAPI
	}
	if !on {
		return "", &apiError{text: "Some requests did not succeed:", detail: []string{" - Compute Engine API has not been used in project " + w.Number + " before or it is disabled."}}
	}
	name, region := c.pos[0], c.flags["--region"]
	if !addressShape.MatchString(name) || !regionShape.MatchString(region) {
		return "", errInvalid("Invalid value for field.")
	}
	key := region + "/" + name
	a, there := w.Addresses[key]
	if c.verb == "compute addresses create" {
		if there {
			return "", &apiError{text: "Could not fetch resource:", detail: []string{" - The resource 'projects/" + w.Project + "/regions/" + region + "/addresses/" + name + "' already exists"}}
		}
		if w.Addresses == nil {
			w.Addresses = map[string]Address{}
		}
		w.NextAddress++
		w.Addresses[key] = Address{Address: "203.0.113." + strconv.Itoa(w.NextAddress), Tier: c.flags["--network-tier"], Type: "EXTERNAL", Status: Reserved}
		return "", nil
	}
	switch {
	case !there:
		return "", &apiError{text: "Could not fetch resource:", detail: []string{" - The resource 'projects/" + w.Project + "/regions/" + region + "/addresses/" + name + "' was not found"}}
	case c.verb == "compute addresses describe":
		return a.Tier + "\t" + a.Type + "\t" + a.Status + "\t" + a.Address + "\n", nil
	case a.Status != Reserved:
		return "", &apiError{text: "Could not fetch resource:", detail: []string{" - The address resource '" + name + "' is already being used by another resource"}}
	}
	delete(w.Addresses, key)
	return "", nil
}
