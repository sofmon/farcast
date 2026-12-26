package setupblock

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// The three lines (the M3b plan's M3b.6) are the non-secret values a human
// carries by hand, one line each, between Cloud Shell or one machine and the
// installer on another: the setup line, which Setup's, InstancePart's and
// GoogleMadeKey's blocks print (SetupLineTag); the device-coordinates line,
// which an enrolled machine shows for a new one (M3b.15's device
// coordinates); and the device line, which device add prints once a device
// is verified, for device known on the other machines (M3b.16). Each is a
// neutral, versioned tag, then its fields, each separated from the next by
// one space; AbsentField stands for a value the line does not have, where
// the line may lack it. Each line kind has a parser and a renderer, and
// ParseX(x.Line()) gives x back. CheckSetupLine holds a setup line to the
// values drawn, and CheckDeviceLine a device line to its instance's pool.
// This file imports no devicekey (only input.go does); it parses, renders
// and checks lines, nothing else.

const (
	// DeviceCoordinatesTag opens the device-coordinates line: the tag, then
	// the project's ID, its number, the pool's ID, the reader's, writer's and
	// node's account IDs, the region and the cluster's name, nine fields,
	// none absent. The cluster's name is there so a new machine finds its
	// cluster from the line alone, whatever it names the instance; the line
	// is a local paste between the operator's machines and reaches no Google
	// object.
	DeviceCoordinatesTag = "c1"
	// DeviceLineTag opens the device line: the tag, then the pool's ID, the
	// reader's provider ID and the writer's provider ID (AbsentField on a
	// reader-only device), four fields. The roles are positional, the
	// reader's first; the pool ties the line to its instance, and
	// CheckDeviceLine refuses another instance's.
	DeviceLineTag = "d1"
)

// SetupLine is the setup line's values (SetupLineTag), "" for a field the
// line gives as AbsentField. Exactly three patterns of the pool and the
// providers are a setup line's: all three present; the pool and the reader's
// provider present and the writer's absent (a reader-only setup); and all
// three absent (InstancePart and GoogleMadeKey, the routes with no pool).
type SetupLine struct {
	Project        string
	Number         string
	Pool           string
	ReaderProvider string
	WriterProvider string
	ReaderAccount  string
	WriterAccount  string
	NodeAccount    string
}

// DeviceCoordinates is the device-coordinates line's values
// (DeviceCoordinatesTag): every field present. Cluster is the instance's
// GKE cluster's name, as install made it (cli's clusterPrefix and the
// instance's name), so the line names its cluster whatever the new machine
// calls the instance.
type DeviceCoordinates struct {
	Project       string
	Number        string
	Pool          string
	ReaderAccount string
	WriterAccount string
	NodeAccount   string
	Region        string
	Cluster       string
}

// DeviceLine is the device line's values (DeviceLineTag): WriterProvider ""
// on a reader-only device, every other field present.
type DeviceLine struct {
	Pool           string
	ReaderProvider string
	WriterProvider string
}

// ErrLine is every refusal of a pasted line: each one is a *LineError, which
// unwraps to it. A refusal of a renderer's, CheckSetupLine's or
// CheckDeviceLine's own input is an ErrInput refusal instead, a caller's
// bug.
var ErrLine = errors.New("setupblock: a pasted line is refused")

// The kinds of line, as LineError.Line names them.
const (
	LineSetup             = "setup"
	LineDeviceCoordinates = "device-coordinates"
	LineDevice            = "device"
)

// The fields a LineError names: the line as a whole (FieldLine), its tag
// (FieldTag), its fields as a whole (FieldFields), and each value by its
// own key, which the Go vectors use too.
const (
	FieldLine           = "line"
	FieldTag            = "tag"
	FieldFields         = "fields"
	FieldProject        = "project"
	FieldNumber         = "number"
	FieldPool           = "pool"
	FieldReaderProvider = "reader_provider"
	FieldWriterProvider = "writer_provider"
	FieldReaderAccount  = "reader_account"
	FieldWriterAccount  = "writer_account"
	FieldNodeAccount    = "node_account"
	FieldRegion         = "region"
	FieldCluster        = "cluster"
)

// The reasons a LineError gives:
//   - ReasonShape: the field is not its shape; for FieldLine, the line holds
//     a byte outside 0x20 to 0x7e (a control character, a tab, a CR, a
//     second line, a byte outside ASCII); for FieldFields, a field is empty
//     (a space before the first, after the last, or two together); for
//     FieldTag, the tag is no line's.
//   - ReasonCount: FieldFields only, the line does not hold its kind's
//     number of fields.
//   - ReasonAbsent: the field is AbsentField where the line needs a value;
//     for FieldLine, the line is empty.
//   - ReasonPresent: the field holds a value where the line needs
//     AbsentField: a setup line's provider with no pool.
//   - ReasonDuplicate: the field names the same ID as an earlier field of
//     the line: the writer's provider the reader's, or two accounts one.
//   - ReasonMismatch: CheckSetupLine's and CheckDeviceLine's only, the
//     field is not the value expected, or is absent where a value is
//     expected, or the reverse. Its words fit the kind: a setup line's is not
//     this setup's, a device line's not this instance's; a kind no check
//     holds to a value (the device-coordinates line) is refused in general
//     words.
//   - ReasonOtherLine: FieldTag only, the tag is another kind of line's.
const (
	ReasonShape     = "shape"
	ReasonCount     = "count"
	ReasonAbsent    = "absent"
	ReasonPresent   = "present"
	ReasonDuplicate = "duplicate"
	ReasonMismatch  = "mismatch"
	ReasonOtherLine = "other_line"
)

// LineError is a pasted line's refusal: the kind of line asked for (one of
// LineSetup, LineDeviceCoordinates and LineDevice), the field refused, and
// why, each from the closed sets above. Its message is fixed words built
// from those three alone: it names the field and never quotes the line or a
// value.
type LineError struct {
	Line   string
	Field  string
	Reason string
}

// Unwrap is ErrLine.
func (e *LineError) Unwrap() error { return ErrLine }

// Error is the refusal in words, built from Line, Field and Reason alone.
func (e *LineError) Error() string {
	line, fields := "line", 0
	for _, k := range lineKinds {
		if k.name == e.Line {
			line, fields = k.words, k.fields
		}
	}
	the := "setupblock: the " + line
	f, named := fieldWords[e.Field]
	switch {
	case e.Field == FieldLine && e.Reason == ReasonAbsent:
		return the + " is empty"
	case e.Field == FieldLine && e.Reason == ReasonShape:
		return the + " holds a control character, a tab, a byte outside ASCII or a second line; copy the one line again"
	case e.Field == FieldFields && e.Reason == ReasonShape:
		return the + " has an empty field: its fields are separated by single spaces, with none before the first or after the last"
	case e.Field == FieldFields && e.Reason == ReasonCount && fields > 0:
		return fmt.Sprintf("%s does not hold exactly %d fields, its tag first", the, fields)
	case e.Field == FieldTag && e.Reason == ReasonOtherLine:
		return "setupblock: the line given is another kind of line than the " + line + " asked for"
	case e.Field == FieldTag && e.Reason == ReasonShape:
		return the + " does not begin with its tag"
	case !named:
	case e.Reason == ReasonShape:
		return the + "'s " + f.words + " is not " + f.shape
	case e.Reason == ReasonAbsent:
		return the + "'s " + f.words + " is absent, and this line needs it"
	case e.Reason == ReasonPresent:
		return the + "'s " + f.words + " is given, and the line names no pool: a setup with no pool has no provider"
	case e.Reason == ReasonDuplicate:
		return the + "'s " + f.words + " names an ID another of its fields names; each is its own"
	case e.Reason == ReasonMismatch && e.Line == LineSetup:
		return the + "'s " + f.words + " is not this setup's; paste the line this setup's block printed"
	case e.Reason == ReasonMismatch && e.Line == LineDevice:
		return the + "'s " + f.words + " is not this instance's; paste the line device add printed for this instance"
	case e.Reason == ReasonMismatch && e.Line == LineAddress:
		return the + "'s " + f.words + " is not the one farcast asked for; paste the line that this block printed"
	}
	return the + " is refused"
}

// The shapes lines.go adds to input.go's: a project's number (config's,
// kube's and devicekey's shape), a region's name and a cluster's name.
var (
	numberShape = regexp.MustCompile(`^[0-9]{1,20}$`)
	// regionShape is a Google Cloud region's name, as us-central1,
	// europe-west10 and northamerica-northeast1 are [inf]; a zone's name,
	// which adds a - and a letter, is not one.
	regionShape = regexp.MustCompile(`^[a-z]+-[a-z]+[0-9]{1,2}$`)
	// clusterShape is a GKE cluster's name [inf]: 1 to 40 characters, a
	// lowercase letter first, then lowercase letters, digits and -, not
	// ending with -. Every name install makes is one: cli's clusterPrefix,
	// then an instance name of at most 32 characters that cli's
	// validateInstanceName holds to that alphabet, a letter first and no -
	// last.
	clusterShape = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`)
)

// maxRegion is the longest region name a line takes, in bytes [inf].
const maxRegion = 40

// IsRegionName reports whether s has the shape of a region's name, as the
// device-coordinates line takes one: a zone's name has not. It says nothing
// of whether the region is there. install --check warns by it.
func IsRegionName(s string) bool { return len(s) <= maxRegion && regionShape.MatchString(s) }

// The added shapes, as a refusal names them.
const (
	shapeNumber  = "1 to 20 digits"
	shapeRegion  = "a region's name: letters, a -, letters, then one or two digits, at most 40 characters in all"
	shapeCluster = "a cluster's name: 1 to 40 of a-z, 0-9 and -, starting with a letter and not ending with -"
)

// fieldWord is a value field's words: as a line's refusal names it, as a
// renderer's refusal names it (its Go field), and its shape.
type fieldWord struct {
	words, goName, shape string
}

// fieldWords are each value field's.
var fieldWords = map[string]fieldWord{
	FieldProject:        {"project ID", "Project", shapeProject},
	FieldNumber:         {"project number", "Number", shapeNumber},
	FieldPool:           {"pool ID", "Pool", shapeLongID},
	FieldReaderProvider: {"reader's provider ID", "ReaderProvider", shapeLongID},
	FieldWriterProvider: {"writer's provider ID", "WriterProvider", shapeLongID},
	FieldReaderAccount:  {"reader's account ID", "ReaderAccount", shapeShortID},
	FieldWriterAccount:  {"writer's account ID", "WriterAccount", shapeShortID},
	FieldNodeAccount:    {"node account ID", "NodeAccount", shapeShortID},
	FieldRegion:         {"region", "Region", shapeRegion},
	FieldCluster:        {"cluster's name", "Cluster", shapeCluster},
	FieldAddressName:    {"name of the address", "Name", shapeAddressName},
	FieldAddress:        {"address", "Address", shapeAddress},
}

// lineKind is a kind of line: its name in a LineError, its tag, its number
// of fields with the tag, and its words.
type lineKind struct {
	name, tag string
	fields    int
	words     string
}

var (
	setupKind       = lineKind{LineSetup, SetupLineTag, 9, "setup line"}
	coordinatesKind = lineKind{LineDeviceCoordinates, DeviceCoordinatesTag, 9, "device coordinates line"}
	deviceKind      = lineKind{LineDevice, DeviceLineTag, 4, "device line"}
	addressKind     = lineKind{LineAddress, AddressLineTag, 3, "address line"} // address.go
	// lineKinds are all of them, so a tag of another kind is told apart from
	// one that is no line's.
	lineKinds = []lineKind{setupKind, coordinatesKind, deviceKind, addressKind}
)

// refuse is a refusal of a line of kind k.
func (k lineKind) refuse(field, reason string) error {
	return &LineError{Line: k.name, Field: field, Reason: reason}
}

// split reads a line of kind k as M3a's walked parser did: at most one
// trailing "\n" removed; then any byte outside 0x20 to 0x7e refused; the
// fields split on single spaces, so an empty field is refused; the tag k's;
// the count exact. It returns the values after the tag, "" for AbsentField.
func (k lineKind) split(line string) ([]string, error) {
	s := strings.TrimSuffix(line, "\n")
	if s == "" {
		return nil, k.refuse(FieldLine, ReasonAbsent)
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c > 0x7e {
			return nil, k.refuse(FieldLine, ReasonShape)
		}
	}
	f := strings.Split(s, " ")
	if slices.Contains(f, "") {
		return nil, k.refuse(FieldFields, ReasonShape)
	}
	if f[0] != k.tag {
		for _, o := range lineKinds {
			if o.tag == f[0] {
				return nil, k.refuse(FieldTag, ReasonOtherLine)
			}
		}
		return nil, k.refuse(FieldTag, ReasonShape)
	}
	if len(f) != k.fields {
		return nil, k.refuse(FieldFields, ReasonCount)
	}
	v := f[1:]
	for i := range v {
		if v[i] == AbsentField {
			v[i] = ""
		}
	}
	return v, nil
}

// join renders values as a line of kind k: the tag, then each value,
// AbsentField for "", separated by single spaces, with no newline.
func (k lineKind) join(values ...string) string {
	out := []string{k.tag}
	for _, v := range values {
		if v == "" {
			v = AbsentField
		}
		out = append(out, v)
	}
	return strings.Join(out, " ")
}

// presence is whether a slot holds a value.
type presence int

const (
	needed   presence = iota + 1 // a value, never absent
	optional                     // a value, or absent
	never                        // absent
)

// slot is one field of a line's values, and what it may hold.
type slot struct {
	field    string
	value    string
	shape    *regexp.Regexp
	max      int // the longest value in bytes; 0: the shape bounds it
	presence presence
}

// fault is a field refused, and why.
type fault struct {
	field, reason string
}

// checkSlots is the first slot that is absent where it is needed, present
// where it is never, or out of its shape; nil when there is none.
func checkSlots(slots []slot) *fault {
	for _, s := range slots {
		switch {
		case s.value == "" && s.presence == needed:
			return &fault{s.field, ReasonAbsent}
		case s.value == "":
		case s.presence == never:
			return &fault{s.field, ReasonPresent}
		case !s.shape.MatchString(s.value) || (s.max > 0 && len(s.value) > s.max):
			return &fault{s.field, ReasonShape}
		}
	}
	return nil
}

// repeated is the first slot whose value an earlier one of slots holds too;
// nil when there is none. Absent values are not compared.
func repeated(slots ...slot) *fault {
	for j := range slots {
		for i := range j {
			if slots[j].value != "" && slots[j].value == slots[i].value {
				return &fault{slots[j].field, ReasonDuplicate}
			}
		}
	}
	return nil
}

// input is f as a refusal of a value of type typ: it wraps ErrInput, names
// the Go field, and never the value.
func (f *fault) input(typ string) error {
	name := typ + "." + fieldWords[f.field].goName
	switch f.reason {
	case ReasonAbsent:
		return refuse("%s is empty, and the line needs it", name)
	case ReasonPresent:
		return refuse("%s is set, and must be empty: a setup with no pool has no provider", name)
	case ReasonDuplicate:
		return refuse("%s names an ID another of its fields names; each is its own", name)
	}
	return refuse("%s is not %s", name, fieldWords[f.field].shape)
}

// slots are s's fields in the line's order; number is the number's
// presence (CheckSetupLine's want has none).
func (s SetupLine) slots(number presence) []slot {
	providers, writer := needed, optional
	if s.Pool == "" {
		providers, writer = never, never
	}
	return []slot{
		{field: FieldProject, value: s.Project, shape: projectShape, presence: needed},
		{field: FieldNumber, value: s.Number, shape: numberShape, presence: number},
		{field: FieldPool, value: s.Pool, shape: longIDShape, presence: optional},
		{field: FieldReaderProvider, value: s.ReaderProvider, shape: longIDShape, presence: providers},
		{field: FieldWriterProvider, value: s.WriterProvider, shape: longIDShape, presence: writer},
		{field: FieldReaderAccount, value: s.ReaderAccount, shape: shortIDShape, presence: needed},
		{field: FieldWriterAccount, value: s.WriterAccount, shape: shortIDShape, presence: needed},
		{field: FieldNodeAccount, value: s.NodeAccount, shape: shortIDShape, presence: needed},
	}
}

// check is the first fault of s: a field's, then the two providers one
// ID, then two accounts one ID.
func (s SetupLine) check(number presence) *fault {
	sl := s.slots(number)
	if f := checkSlots(sl); f != nil {
		return f
	}
	if f := repeated(sl[3], sl[4]); f != nil {
		return f
	}
	return repeated(sl[5], sl[6], sl[7])
}

// ParseSetupLine reads a setup line: the tag SetupLineTag and nine fields,
// each in its shape, the pool and the providers in one of SetupLine's three
// patterns, the providers two IDs and the accounts three. Every refusal is a
// *LineError.
func ParseSetupLine(line string) (SetupLine, error) {
	v, err := setupKind.split(line)
	if err != nil {
		return SetupLine{}, err
	}
	s := SetupLine{Project: v[0], Number: v[1], Pool: v[2], ReaderProvider: v[3], WriterProvider: v[4],
		ReaderAccount: v[5], WriterAccount: v[6], NodeAccount: v[7]}
	if f := s.check(needed); f != nil {
		return SetupLine{}, setupKind.refuse(f.field, f.reason)
	}
	return s, nil
}

// Line renders s as the setup line, with no newline, after the checks
// ParseSetupLine makes; a refusal wraps ErrInput and names the field.
func (s SetupLine) Line() (string, error) {
	if f := s.check(needed); f != nil {
		return "", f.input("SetupLine")
	}
	return setupKind.join(s.Project, s.Number, s.Pool, s.ReaderProvider, s.WriterProvider,
		s.ReaderAccount, s.WriterAccount, s.NodeAccount), nil
}

// CheckSetupLine reads line as ParseSetupLine does, then requires each of
// its fields but the number to equal want's, "" in want meaning that field
// must be absent; it returns the line's values, whose Number is the one new
// value. want's Number must be "", and its other fields as a setup line's;
// otherwise the refusal wraps ErrInput, a caller's bug, and the line is not
// read. A field that differs is a *LineError with ReasonMismatch, the first
// in the line's order.
func CheckSetupLine(line string, want SetupLine) (SetupLine, error) {
	if want.Number != "" {
		return SetupLine{}, refuse("SetupLine.Number is set in the values a line is checked against; the number is what the line gives")
	}
	if f := want.check(optional); f != nil {
		return SetupLine{}, f.input("SetupLine")
	}
	got, err := ParseSetupLine(line)
	if err != nil {
		return SetupLine{}, err
	}
	for _, p := range []struct{ field, got, want string }{
		{FieldProject, got.Project, want.Project},
		{FieldPool, got.Pool, want.Pool},
		{FieldReaderProvider, got.ReaderProvider, want.ReaderProvider},
		{FieldWriterProvider, got.WriterProvider, want.WriterProvider},
		{FieldReaderAccount, got.ReaderAccount, want.ReaderAccount},
		{FieldWriterAccount, got.WriterAccount, want.WriterAccount},
		{FieldNodeAccount, got.NodeAccount, want.NodeAccount},
	} {
		if p.got != p.want {
			return SetupLine{}, setupKind.refuse(p.field, ReasonMismatch)
		}
	}
	return got, nil
}

// slots are c's fields in the line's order.
func (c DeviceCoordinates) slots() []slot {
	return []slot{
		{field: FieldProject, value: c.Project, shape: projectShape, presence: needed},
		{field: FieldNumber, value: c.Number, shape: numberShape, presence: needed},
		{field: FieldPool, value: c.Pool, shape: longIDShape, presence: needed},
		{field: FieldReaderAccount, value: c.ReaderAccount, shape: shortIDShape, presence: needed},
		{field: FieldWriterAccount, value: c.WriterAccount, shape: shortIDShape, presence: needed},
		{field: FieldNodeAccount, value: c.NodeAccount, shape: shortIDShape, presence: needed},
		{field: FieldRegion, value: c.Region, shape: regionShape, max: maxRegion, presence: needed},
		{field: FieldCluster, value: c.Cluster, shape: clusterShape, presence: needed},
	}
}

// check is the first fault of c: a field's, then two accounts one ID.
func (c DeviceCoordinates) check() *fault {
	sl := c.slots()
	if f := checkSlots(sl); f != nil {
		return f
	}
	return repeated(sl[3], sl[4], sl[5])
}

// ParseDeviceCoordinates reads a device-coordinates line: the tag
// DeviceCoordinatesTag and nine fields, each in its shape and none absent,
// the accounts three IDs. Every refusal is a *LineError.
func ParseDeviceCoordinates(line string) (DeviceCoordinates, error) {
	v, err := coordinatesKind.split(line)
	if err != nil {
		return DeviceCoordinates{}, err
	}
	c := DeviceCoordinates{Project: v[0], Number: v[1], Pool: v[2], ReaderAccount: v[3], WriterAccount: v[4],
		NodeAccount: v[5], Region: v[6], Cluster: v[7]}
	if f := c.check(); f != nil {
		return DeviceCoordinates{}, coordinatesKind.refuse(f.field, f.reason)
	}
	return c, nil
}

// Line renders c as the device-coordinates line, with no newline, after the
// checks ParseDeviceCoordinates makes; a refusal wraps ErrInput and names
// the field.
func (c DeviceCoordinates) Line() (string, error) {
	if f := c.check(); f != nil {
		return "", f.input("DeviceCoordinates")
	}
	return coordinatesKind.join(c.Project, c.Number, c.Pool, c.ReaderAccount, c.WriterAccount, c.NodeAccount, c.Region, c.Cluster), nil
}

// slots are d's fields in the line's order.
func (d DeviceLine) slots() []slot {
	return []slot{
		{field: FieldPool, value: d.Pool, shape: longIDShape, presence: needed},
		{field: FieldReaderProvider, value: d.ReaderProvider, shape: longIDShape, presence: needed},
		{field: FieldWriterProvider, value: d.WriterProvider, shape: longIDShape, presence: optional},
	}
}

// check is the first fault of d: a field's, then the two providers one ID.
func (d DeviceLine) check() *fault {
	sl := d.slots()
	if f := checkSlots(sl); f != nil {
		return f
	}
	return repeated(sl[1], sl[2])
}

// ParseDeviceLine reads a device line: the tag DeviceLineTag and four
// fields, each in its shape, the writer's provider alone may be absent, and
// the providers two IDs. Every refusal is a *LineError.
func ParseDeviceLine(line string) (DeviceLine, error) {
	v, err := deviceKind.split(line)
	if err != nil {
		return DeviceLine{}, err
	}
	d := DeviceLine{Pool: v[0], ReaderProvider: v[1], WriterProvider: v[2]}
	if f := d.check(); f != nil {
		return DeviceLine{}, deviceKind.refuse(f.field, f.reason)
	}
	return d, nil
}

// CheckDeviceLine reads line as ParseDeviceLine does, then requires its pool
// to be pool, the instance's, so that another instance's device line is
// refused; it returns the line's values. pool must be a pool's ID; otherwise
// the refusal wraps ErrInput, a caller's bug, and the line is not read. A
// pool that differs is a *LineError with FieldPool and ReasonMismatch.
func CheckDeviceLine(line, pool string) (DeviceLine, error) {
	if !longIDShape.MatchString(pool) {
		return DeviceLine{}, refuse("the pool a device line is checked against is not %s", shapeLongID)
	}
	got, err := ParseDeviceLine(line)
	if err != nil {
		return DeviceLine{}, err
	}
	if got.Pool != pool {
		return DeviceLine{}, deviceKind.refuse(FieldPool, ReasonMismatch)
	}
	return got, nil
}

// Line renders d as the device line, with no newline, after the checks
// ParseDeviceLine makes; a refusal wraps ErrInput and names the field.
func (d DeviceLine) Line() (string, error) {
	if f := d.check(); f != nil {
		return "", f.input("DeviceLine")
	}
	return deviceKind.join(d.Pool, d.ReaderProvider, d.WriterProvider), nil
}
