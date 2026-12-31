package cli

import (
	"crypto/rand"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/planck"
)

// install --check (2026-12-23): what an install can be given on this
// machine, and what farcast makes of the inputs beside it, before anything
// is made. The FarSight app's wizard is built from its JSON document, so the
// app offers what this farcast would take rather than a copy of its rules.
//
// It reads this machine's files alone. It sends nothing, opens no key, runs no
// other program, asks nothing and writes nothing, and a verdict is an answer,
// not a failure: it exits 0 whatever it finds. It says of a name, a project
// and a region what is known here, never what the provider would answer.
//
// This file imports neither devicekey nor setupblock. What it decides it
// shares with the install itself: whether this farcast can make FarCast's
// parts (wholeCommands.partsVerdict), a name's state (nameState.state), a
// region's warnings (regionWarnings), the floor's comparison (belowFloor).

const (
	// msgNoCatalogue is a provider whose adapter lists no regions.
	msgNoCatalogue = "this farcast has no list of regions for provider %q, so there is nothing to check an install against; " +
		"'farcast install' takes the region you name"

	// A region's warnings (regionWarnings), on stderr before a fresh
	// install makes anything. Each says what to do, and none what the
	// provider will answer.
	msgRegionNotInCatalogue = "Warning: region %s is not in this farcast's list of %s's regions, checked %s. " +
		"A region opened since is missing from it, so check the name; 'farcast install --check' shows the list."
	msgRegionNotShaped = "Warning: region %s does not have the shape of a region's name, as us-central1 has. " +
		"If it is a zone, give the zone's region."
	msgRegionRestricted = "Warning: region %s is open %s, by this farcast's list, checked %s. " +
		"Choose another, unless that is how this project is billed."
	msgRegionKept = "An install keeps the region it began with: 'farcast install --name %s --abandon' removes this one, to begin again with another."
)

// A region's warnings, in the order they are given.
const (
	regionNotInCatalogue = "not_in_catalogue"
	regionNotShaped      = "not_region_shaped"
	regionRestricted     = "restricted"
)

// The verdicts on an input.
const (
	verdictOK             = "ok"
	verdictNew            = "new" // a project's: the setup makes it
	verdictShape          = "shape"
	verdictReservedPrefix = "reserved_prefix"
	verdictNotPositive    = "not_positive"
	verdictNotFinite      = "not_finite"
)

// installCheck is install --check's document: whether this farcast can make
// FarCast's parts, the provider's regions, what a fully provisioned instance
// costs standing still, the cost limits and the name an operator may choose,
// and a verdict on each input given. It never holds a project, a number, or
// another instance's name.
type installCheck struct {
	installDocument
	OwnParts  checkOwnParts  `json:"own_parts"`
	Provider  string         `json:"provider"`
	Catalogue checkCatalogue `json:"catalogue"`
	Floor     checkFloor     `json:"floor"`
	// CostChoices are three limits to offer, in cents, none a default: the
	// limit is the operator's to set.
	CostChoices []int64 `json:"cost_choices"`
	// SuggestedName is a name free on this machine, or absent where none
	// was found.
	SuggestedName string         `json:"suggested_name,omitempty"`
	Check         *checkVerdicts `json:"check,omitempty"`
	// The name, the region and the limit as they were given, for the human
	// form's lines.
	name, region string
	limit        float64
}

// checkOwnParts is whether this farcast can make FarCast's own parts, which an
// install of the whole needs: Verdict is one of the parts* words. A setup is
// pasted at the provider before any plan is made, so the app asks here first.
type checkOwnParts struct {
	Verdict string `json:"verdict"`
	// The checkout, or the refusal, for the human form alone: the document
	// names no path on this machine.
	checkout string
	refusal  error
}

// checkCatalogue is planck's catalogue of the provider's regions.
type checkCatalogue struct {
	AsOf     string        `json:"as_of"`
	Default  string        `json:"default"`
	Services []string      `json:"services"`
	Regions  []checkRegion `json:"regions"`
}

// checkRegion is one region of the catalogue.
type checkRegion struct {
	ID        string   `json:"id"`
	Place     string   `json:"place"`
	Country   string   `json:"country"`
	Continent string   `json:"continent"`
	Lat       int      `json:"lat"`
	Lon       int      `json:"lon"`
	Access    string   `json:"access"`
	TimeZones []string `json:"time_zones"`
}

// checkFloor is floorFull in cents, and the region and month its prices are
// for.
type checkFloor struct {
	Lines        []checkFloorLine `json:"lines"`
	TotalCents   int64            `json:"total_cents"`
	MeteredCents int64            `json:"metered_cents"`
	Currency     string           `json:"currency"`
	Pricing      pricingBasis     `json:"pricing"`
	floor        instanceFloor
}

// checkFloorLine is one of the floor's lines; Metered says whether
// TechnoCore counts it against the limit. The lines add up to the total, and
// the metered ones to the metered total (instanceFloor.lineCents).
type checkFloorLine struct {
	Name       string `json:"name"`
	MonthCents int64  `json:"month_cents"`
	Metered    bool   `json:"metered"`
}

// checkVerdicts holds the inputs given, and those alone.
type checkVerdicts struct {
	Name      *nameVerdict    `json:"name,omitempty"`
	Project   *projectVerdict `json:"project,omitempty"`
	Region    *regionVerdict  `json:"region,omitempty"`
	CostLimit *limitVerdict   `json:"cost_limit,omitempty"`
}

// nameVerdict is a name's: whether an instance can have it and, when it can,
// what it is on this machine. Pending is what a pending install of that name
// is at, and nothing else its entry holds.
type nameVerdict struct {
	Verdict string       `json:"verdict"`
	State   installState `json:"state,omitempty"`
	Pending *namePending `json:"pending,omitempty"`
	// unfinished is a recorded instance whose create did not finish, which
	// the human form alone tells apart: its state is recorded.
	unfinished bool
}

type namePending struct {
	State config.PendingState `json:"state"`
	Route config.Route        `json:"route"`
}

// projectVerdict is a project's: its ID's shape, and whether another
// instance or pending entry on this machine is in it, neither of them named;
// or verdictNew for --new-project, whose ID is not drawn yet and which
// nothing is in.
type projectVerdict struct {
	Verdict string `json:"verdict"`
	InUse   bool   `json:"in_use"`
}

// regionVerdict is a region's. It is never a refusal: the catalogue is
// compiled in, and the provider may have opened a region since.
type regionVerdict struct {
	Warnings        []string            `json:"warnings"`
	Access          planck.RegionAccess `json:"access,omitempty"`
	PricedElsewhere bool                `json:"priced_elsewhere"`
}

// limitVerdict is a cost limit's.
type limitVerdict struct {
	Verdict    string `json:"verdict"`
	BelowFloor bool   `json:"below_floor"`
}

// runCheck is install --check. Its errors are a provider this farcast does
// not have or has no regions of, and a machine whose own records cannot be
// read safely; everything it finds wrong with an input is in its document.
func (c *installCommand) runCheck(env *Env) error {
	provider := c.provider
	if provider == "" {
		provider = defaultProviderName()
	}
	if !slices.Contains(planck.Providers(), provider) {
		return usagef(msgUnknownProvider, provider)
	}
	cat, ok := planck.RegionsOf(provider)
	if !ok {
		return fmt.Errorf(msgNoCatalogue, provider)
	}
	floor := floorFull(&config.InstanceMetadata{})
	verdicts, err := c.verdicts(env.ConfigDir, cat, floor)
	if err != nil {
		return err
	}
	rnd := c.nameRand
	if rnd == nil {
		rnd = rand.Reader
	}
	var own checkOwnParts
	own.Verdict, own.checkout, own.refusal = c.preparedParts(env).partsVerdict()
	return env.Printer.Print(installCheck{
		installDocument: installDocumentOf(installCheckKind),
		OwnParts:        own,
		Provider:        provider,
		Catalogue:       catalogueOf(cat),
		Floor:           checkFloorOf(floor),
		CostChoices:     costChoices(cents(floor.Total)),
		SuggestedName:   suggestName(rnd, func(name string) bool { return nameFree(env.ConfigDir, name) }),
		Check:           verdicts,
		name:            c.name, region: c.region, limit: c.costLimit,
	})
}

// verdicts judges the inputs given, or is nil where none was.
func (c *installCommand) verdicts(dir config.Dir, cat planck.Regions, floor instanceFloor) (*checkVerdicts, error) {
	var v checkVerdicts
	if c.hasName() {
		n, err := judgeName(dir, c.name)
		if err != nil {
			return nil, err
		}
		v.Name = &n
	}
	if c.newProject {
		v.Project = &projectVerdict{Verdict: verdictNew}
	}
	if c.hasProject() {
		p, err := judgeProject(dir, c.project, c.name)
		if err != nil {
			return nil, err
		}
		v.Project = &p
	}
	if c.hasRegion() {
		v.Region = ptr(judgeRegion(cat, c.region))
	}
	if c.hasCostLimit() {
		v.CostLimit = ptr(judgeLimit(c.costLimit, floor))
	}
	if v == (checkVerdicts{}) {
		return nil, nil
	}
	return &v, nil
}

// judgeName is name's verdict, and its state on this machine as an install
// would find it (readNameState, whose refusal is the check's too: a name
// farcast cannot look up safely has no state to give).
func judgeName(dir config.Dir, name string) (nameVerdict, error) {
	switch {
	case instanceNameShape(name) != nil:
		return nameVerdict{Verdict: verdictShape}, nil
	case reservedName(name):
		return nameVerdict{Verdict: verdictReservedPrefix}, nil
	}
	st, err := readNameState(dir, name)
	if err != nil {
		return nameVerdict{}, err
	}
	v := nameVerdict{Verdict: verdictOK, State: st.state()}
	switch v.State {
	case statePending:
		v.Pending = &namePending{State: st.p.State, Route: st.p.Route}
	case stateCreateUnfinished:
		v.State, v.unfinished = stateRecorded, true
	}
	return v, nil
}

// judgeProject is project's verdict; name is the instance it is meant for,
// whose own record or entry does not count as another's.
func judgeProject(dir config.Dir, project, name string) (projectVerdict, error) {
	if config.CheckProjectID(project) != nil {
		return projectVerdict{Verdict: verdictShape}, nil
	}
	used, err := projectInUse(dir, project, name)
	if err != nil {
		return projectVerdict{}, err
	}
	return projectVerdict{Verdict: verdictOK, InUse: used}, nil
}

// projectInUse reports whether a record or a pending entry on this machine,
// other than but's, names project. One that cannot be read is passed over:
// 'farcast instances' says why, and one that is not a plain file is not
// opened, a linked entry included: it stops no install under another name.
// An instances/ or a pending/ that cannot be listed at all is an error, and
// not a "no"; its words name no instance.
func projectInUse(dir config.Dir, project, but string) (bool, error) {
	recorded, err := dir.ListInstances()
	if err != nil {
		return false, withKind(kindRecordUnreadable, fmt.Errorf("list the instances on this machine: %w", err))
	}
	for _, name := range recorded {
		if name == but || dir.CheckInstanceRecordFile(name) != nil {
			continue
		}
		if m, err := dir.LoadInstanceMetadata(name); err == nil && m.Project == project {
			return true, nil
		}
	}
	pending, err := dir.ListPendingPastLinks()
	if err != nil {
		return false, withKind(kindRecordUnreadable, fmt.Errorf("list the pending installs on this machine: %w", err))
	}
	for _, name := range pending {
		if name == but {
			continue
		}
		if p, err := dir.LoadPending(name); err == nil && p.Project == project {
			return true, nil
		}
	}
	return false, nil
}

// judgeRegion is region's verdict against cat.
func judgeRegion(cat planck.Regions, region string) regionVerdict {
	v := regionVerdict{Warnings: regionWarnings(cat, region), PricedElsewhere: pricedElsewhere(region)}
	if slices.Contains(v.Warnings, regionRestricted) {
		r, _ := cat.Region(region)
		v.Access = r.Access
	}
	return v
}

// regionWarnings is what there is to say against region by cat: that it is
// not listed, that it has not the shape of a region's name, and that the
// provider does not open it to everyone. It is never nil.
func regionWarnings(cat planck.Regions, region string) []string {
	out := []string{}
	r, listed := cat.Region(region)
	if !listed {
		out = append(out, regionNotInCatalogue)
	}
	if !regionShaped(region) {
		out = append(out, regionNotShaped)
	}
	if listed && r.Access != planck.AccessOpen {
		out = append(out, regionRestricted)
	}
	return out
}

// warnRegion prints region's warnings, for a fresh install of name, on
// stderr: beside the floor's, and before a key or an entry is made, because
// an install keeps its region from then on. A provider with no catalogue
// has none to give. Under --events it says their codes instead of the text.
func warnRegion(w io.Writer, name, provider, region string) {
	texts := regionTexts(provider, region)
	if len(texts) == 0 {
		return
	}
	if l := eventsOf(w); l != nil {
		// Each warning is its own code.
		cat, _ := planck.RegionsOf(provider)
		for _, warning := range regionWarnings(cat, region) {
			l.warn(warning, warningOf{})
		}
		return
	}
	fprintln(w)
	for _, text := range texts {
		fprintln(w, text)
	}
	fprintf(w, msgRegionKept+"\n", name)
}

// regionTexts is region's warnings in words, one line each, as a fresh
// install prints them and a plan carries them; none for a provider with no
// catalogue.
func regionTexts(provider, region string) []string {
	cat, ok := planck.RegionsOf(provider)
	if !ok {
		return nil
	}
	shown := typedText(region)
	var texts []string
	for _, warning := range regionWarnings(cat, region) {
		switch warning {
		case regionNotInCatalogue:
			texts = append(texts, fmt.Sprintf(msgRegionNotInCatalogue, shown, provider, cat.AsOf))
		case regionNotShaped:
			texts = append(texts, fmt.Sprintf(msgRegionNotShaped, shown))
		case regionRestricted:
			r, _ := cat.Region(region)
			texts = append(texts, fmt.Sprintf(msgRegionRestricted, shown, accessWords(r.Access), cat.AsOf))
		}
	}
	return texts
}

// typedText is what an operator typed as the check and the warnings show it:
// terminalText, and an empty value as "", so a sentence has its subject.
func typedText(s string) string {
	if s == "" {
		return `""`
	}
	return terminalText(s)
}

// accessWords says whom a region that is not open to everyone is open to.
func accessWords(a planck.RegionAccess) string {
	if a == planck.AccessInvoicedBillingOnly {
		return "only to customers on invoiced billing, or who buy through the provider's reseller there"
	}
	return "only to some of the provider's customers"
}

// judgeLimit is a cost limit's verdict against the floor. A limit that is
// refused is not also below it.
func judgeLimit(amount float64, floor instanceFloor) limitVerdict {
	switch {
	case !finite(amount):
		return limitVerdict{Verdict: verdictNotFinite}
	case amount <= 0:
		return limitVerdict{Verdict: verdictNotPositive}
	}
	return limitVerdict{Verdict: verdictOK, BelowFloor: belowFloor(amount, floor)}
}

// catalogueOf is cat as the document carries it, no list of it null.
func catalogueOf(cat planck.Regions) checkCatalogue {
	out := checkCatalogue{AsOf: cat.AsOf, Default: cat.Default,
		Services: append([]string{}, cat.Services...), Regions: make([]checkRegion, 0, len(cat.Regions))}
	for _, r := range cat.Regions {
		out.Regions = append(out.Regions, checkRegion{ID: r.ID, Place: r.Place, Country: r.Country, Continent: string(r.Continent),
			Lat: r.Lat, Lon: r.Lon, Access: string(r.Access), TimeZones: append([]string{}, r.TimeZones...)})
	}
	return out
}

// checkFloorOf is f in cents, in its own order.
func checkFloorOf(f instanceFloor) checkFloor {
	out := checkFloor{Lines: make([]checkFloorLine, 0, len(f.Items)), TotalCents: cents(f.Total), MeteredCents: cents(f.Metered),
		Currency: costCurrency, Pricing: currentPricing(), floor: f}
	for i, month := range f.lineCents() {
		out.Lines = append(out.Lines, checkFloorLine{Name: f.Items[i].Name, MonthCents: month, Metered: !f.Items[i].Unmetered})
	}
	return out
}

// The cost limits offered begin at the first multiple of costChoiceStep
// that leaves costChoiceRoom above the floor for applications.
const (
	costChoiceStep = 5000
	costChoiceRoom = 2000
)

// costChoices is three limits to offer above a floor of total cents: the
// least, twice it and four times it. It is integer arithmetic, so a sum
// exactly on a step is that step.
func costChoices(total int64) []int64 {
	least := (total + costChoiceRoom + costChoiceStep - 1) / costChoiceStep * costChoiceStep
	return []int64{least, 2 * least, 4 * least}
}

// nameFree reports whether name is free on this machine; one whose state
// cannot be read is not.
func nameFree(dir config.Dir, name string) bool {
	st, err := readNameState(dir, name)
	return err == nil && st.state() == stateFree
}

// nameDraws is how many names suggestName draws before it gives up.
const nameDraws = 64

// suggestName draws a name from rnd that an instance can have and free
// holds, or "" where nameDraws draws gave none, or rnd failed: a name to
// offer is worth no failure, since the operator may type one.
func suggestName(rnd io.Reader, free func(string) bool) string {
	for range nameDraws {
		first, err := drawWord(rnd, nameFirst)
		if err != nil {
			return ""
		}
		second, err := drawWord(rnd, nameSecond)
		if err != nil {
			return ""
		}
		if name := first + "-" + second; validateInstanceName(name) == nil && free(name) {
			return name
		}
	}
	return ""
}

// drawWord draws one of words, 1 to 256 of them, each as likely as another:
// a byte past the last whole multiple of their count is drawn again, not
// wrapped round to the first words.
func drawWord(rnd io.Reader, words []string) (string, error) {
	whole := 256 - 256%len(words)
	var b [1]byte
	for {
		if _, err := io.ReadFull(rnd, b[:]); err != nil {
			return "", err
		}
		if n := int(b[0]); n < whole {
			return words[n%len(words)], nil
		}
	}
}

// A suggested name's two words: plain, pleasant, easy to say to someone, and
// of nobody: no person, place, brand or cloud provider, and nothing of
// FarCast's own naming. Every pair must read well, so neither list holds a
// word that turns another.
var (
	nameFirst = []string{
		"airy", "alert", "ample", "balmy", "bold", "breezy", "bright", "brisk",
		"calm", "candid", "careful", "cheerful", "chirpy", "clever", "cozy", "crisp",
		"curious", "daring", "eager", "early", "earnest", "faithful", "festive", "fond",
		"friendly", "gentle", "glad", "glossy", "graceful", "handy", "happy", "hearty",
		"helpful", "honest", "humble", "jolly", "joyful", "keen", "kind", "lively",
		"loyal", "lucky", "mellow", "mild", "modest", "neat", "nimble", "patient",
		"peaceful", "playful", "polite", "proud", "quick", "quiet", "ready", "shiny",
		"silent", "smooth", "steady", "sunny", "tidy", "warm", "wise", "witty",
	}
	nameSecond = []string{
		"almond", "anchor", "apricot", "bamboo", "barley", "berry", "birch", "blossom",
		"boat", "bridge", "button", "candle", "canoe", "canvas", "cedar", "clover",
		"compass", "copper", "drum", "feather", "fiddle", "field", "flute", "forest",
		"fountain", "harbor", "harp", "jigsaw", "kettle", "kite", "ladder", "ladle",
		"lantern", "leaf", "lemon", "maple", "marble", "meadow", "mitten", "oak",
		"orchard", "otter", "owl", "paddle", "pebble", "pine", "plum", "pond",
		"quilt", "ribbon", "saddle", "sail", "sparrow", "spoon", "spruce", "teapot",
		"thistle", "thread", "tulip", "turtle", "violin", "walnut", "whistle", "window",
	}
)

// continentNames are the continents as the human form heads them.
var continentNames = map[planck.Continent]string{
	planck.Africa: "Africa", planck.AsiaPacific: "Asia Pacific", planck.Europe: "Europe",
	planck.MiddleEast: "Middle East", planck.NorthAmerica: "North America", planck.SouthAmerica: "South America",
}

// Human writes the check for a terminal: what this farcast lacks for the
// whole FarCast, the regions by continent, the floor, the amounts, the name,
// then a line for each input given.
func (r installCheck) Human(w io.Writer) error {
	if said := r.OwnParts.words(); said != "" {
		fprintf(w, "%s\n\n", said)
	}
	r.humanCatalogue(w)
	fprintf(w, "\nWhat a fully provisioned instance costs standing still, with no application, at %s prices as of %s:\n",
		r.Floor.Pricing.Region, r.Floor.Pricing.AsOf)
	r.Floor.floor.print(w, r.Floor.Currency)
	fprintln(w, "\nMonthly cost limits that leave room for applications; the choice is yours, and none is a default:")
	for _, c := range r.CostChoices {
		fprintf(w, "  %s %d\n", r.Floor.Currency, c/100)
	}
	if r.SuggestedName != "" {
		fprintf(w, "\nA name free on this machine: %s\n", r.SuggestedName)
	}
	r.humanVerdicts(w)
	return nil
}

// words is what p lacks, or "" for a farcast that carries the parts, of which
// there is nothing to say.
func (p checkOwnParts) words() string {
	switch {
	case p.refusal != nil:
		return "This farcast cannot make a whole FarCast: " + terminalText(strings.Replace(p.refusal.Error(), msgMadeNothing, "", 1)) + "."
	case p.Verdict == partsFromCheckout:
		return "This farcast was built from source: an install compiles FarCast's parts from " + terminalText(p.checkout) +
			", and needs Go for that. This check did not look for one."
	}
	return ""
}

// humanCatalogue lists the regions under their continents, each with its
// place, a restricted one marked and explained below the list.
func (r installCheck) humanCatalogue(w io.Writer) {
	fprintf(w, "Regions of provider %s, from the list this farcast carries, checked %s. A region opened since is not in it,\n"+
		"and still works from a terminal: give its name with --region.\n", r.Provider, r.Catalogue.AsOf)
	width := 0
	for _, e := range r.Catalogue.Regions {
		width = max(width, len(e.ID))
	}
	var restricted []string
	for _, continent := range planck.Continents() {
		headed := false
		for _, e := range r.Catalogue.Regions {
			if e.Continent != string(continent) {
				continue
			}
			if !headed {
				fprintf(w, "\n%s\n", continentNames[continent])
				headed = true
			}
			mark := " "
			if e.Access != string(planck.AccessOpen) {
				mark = "*"
				if words := accessWords(planck.RegionAccess(e.Access)); !slices.Contains(restricted, words) {
					restricted = append(restricted, words)
				}
			}
			fprintf(w, "%s %-*s  %s, %s\n", mark, width, e.ID, e.Place, e.Country)
		}
	}
	fprintln(w)
	for _, words := range restricted {
		fprintf(w, "* open %s\n", words)
	}
	fprintf(w, "An install given no region takes %s.\n", r.Catalogue.Default)
}

// humanVerdicts is a line for each input given. The project is judged and
// not repeated, and neither is who else is in it: 'farcast instances' names
// no project either.
func (r installCheck) humanVerdicts(w io.Writer) {
	if r.Check == nil {
		return
	}
	fprintln(w, "\nWhat you gave:")
	if v := r.Check.Name; v != nil {
		fprintf(w, "  name:        %s\n", v.words(r.name))
	}
	if v := r.Check.Project; v != nil {
		fprintf(w, "  project:     %s\n", v.words())
	}
	if v := r.Check.Region; v != nil {
		for i, line := range r.regionLines(*v) {
			label := "region:"
			if i > 0 {
				label = ""
			}
			fprintf(w, "  %-12s %s\n", label, line)
		}
	}
	if v := r.Check.CostLimit; v != nil {
		fprintf(w, "  cost limit:  %s\n", v.words(r.limit, r.Floor))
	}
}

// words is v for name, an operator's own text.
func (v nameVerdict) words(name string) string {
	shown := typedText(name)
	switch v.Verdict {
	case verdictShape:
		return fmt.Sprintf("%s is not a name an instance can have: up to %d lowercase letters, digits and hyphens, a letter first and no hyphen last",
			shown, maxInstanceName)
	case verdictReservedPrefix:
		return fmt.Sprintf("%s begins with %s, which FarCast puts on the instance's cluster and image registry names itself", shown, clusterPrefix)
	}
	switch v.State {
	case statePending:
		return fmt.Sprintf("%s has a pending install on this machine, which 'farcast install --name %s --coordinates <line>' goes on with", shown, shown)
	case stateRecorded:
		if v.unfinished {
			return fmt.Sprintf("%s is an instance on this machine whose create did not finish, which 'farcast install --name %s --coordinates <line>' finishes",
				shown, shown)
		}
		return shown + " is an instance on this machine already"
	case stateHandOffUnfinished:
		return fmt.Sprintf("%s is an install that stopped as its record was made, which 'farcast install --name %s --coordinates <line>' finishes", shown, shown)
	case stateNoPendingYaml:
		return fmt.Sprintf("%s has a pending entry with no pending.yaml, which 'farcast install --name %s --abandon' removes", shown, shown)
	case statePendingUnreadable:
		return shown + " has a pending entry on this machine that cannot be read; 'farcast instances' says why"
	case stateDeviceAdd:
		return shown + " has a pending device add on this machine"
	}
	return shown + " is free on this machine"
}

// words is v: what is known here, which is not whether the project exists.
func (v projectVerdict) words() string {
	switch {
	case v.Verdict == verdictNew:
		return "a new project, which the setup makes in Google with an ID farcast draws"
	case v.Verdict != verdictOK:
		return "does not have the shape of a project's ID: 6 to 30 lowercase letters, digits and hyphens, a letter first and no hyphen last"
	case v.InUse:
		return "has the shape of a project's ID, and another instance or pending install on this machine is in it; one project for each keeps them apart"
	}
	return "has the shape of a project's ID, and no other instance or pending install farcast could read on this machine is in it"
}

// regionLines is v for the region given: where it is, or what is against
// it, then whose prices its costs are.
func (r installCheck) regionLines(v regionVerdict) []string {
	shown := typedText(r.region)
	var lines []string
	if len(v.Warnings) == 0 {
		for _, e := range r.Catalogue.Regions {
			if e.ID == r.region {
				lines = append(lines, fmt.Sprintf("%s is in %s, %s", shown, e.Place, e.Country))
			}
		}
	}
	for _, warning := range v.Warnings {
		switch warning {
		case regionNotInCatalogue:
			lines = append(lines, shown+" is not in the list above; check its name")
		case regionNotShaped:
			lines = append(lines, shown+" does not have the shape of a region's name; if it is a zone, give the zone's region")
		case regionRestricted:
			lines = append(lines, shown+" is open "+accessWords(v.Access))
		}
	}
	if v.PricedElsewhere {
		lines = append(lines, fmt.Sprintf("the costs above are at %s prices, not its own", r.Floor.Pricing.Region))
	}
	return lines
}

// words is v for a limit of amount.
func (v limitVerdict) words(amount float64, floor checkFloor) string {
	switch {
	case v.Verdict != verdictOK:
		return "not an amount a limit can be: a finite amount in USD, above 0"
	case v.BelowFloor:
		return fmt.Sprintf("%s %.2f a month is below the total above: the instance alone would pass it", floor.Currency, amount)
	}
	return fmt.Sprintf("%s %.2f a month clears the total above", floor.Currency, amount)
}
