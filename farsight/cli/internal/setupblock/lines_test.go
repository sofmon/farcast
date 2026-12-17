package setupblock

// The three lines (lines.go, the M3b plan's M3b.6): what each parser takes
// and refuses, the words of a refusal, CheckSetupLine and CheckDeviceLine,
// the renderers, and the setup line the shell prints, read back by the Go
// parser.

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// lineSample is one instance's and one device's values, drawn as install
// draws them.
type lineSample struct {
	project, number, pool, readerProvider, writerProvider string
	readerAccount, writerAccount, nodeAccount, region     string
	cluster                                               string
}

// drawLineSample draws a lineSample, with the fake's number, a region and
// a cluster's name as install makes one.
func drawLineSample(t *testing.T) lineSample {
	t.Helper()
	inst := testInstance(t)
	return lineSample{
		project: inst.Project, number: testNumber, pool: inst.Pool,
		readerProvider: testDraw(t, devicekey.ProviderID), writerProvider: testDraw(t, devicekey.ProviderID),
		readerAccount: inst.ReaderAccount, writerAccount: inst.WriterAccount, nodeAccount: inst.NodeAccount,
		region: "europe-west10", cluster: "farcast-lines-sample",
	}
}

// setup is s's setup line of a writer-capable device.
func (s lineSample) setup() SetupLine {
	return SetupLine{Project: s.project, Number: s.number, Pool: s.pool, ReaderProvider: s.readerProvider,
		WriterProvider: s.writerProvider, ReaderAccount: s.readerAccount, WriterAccount: s.writerAccount, NodeAccount: s.nodeAccount}
}

// readerOnly is s's setup line of a reader-only device.
func (s lineSample) readerOnly() SetupLine {
	l := s.setup()
	l.WriterProvider = ""
	return l
}

// noPool is s's setup line on a route with no pool.
func (s lineSample) noPool() SetupLine {
	l := s.setup()
	l.Pool, l.ReaderProvider, l.WriterProvider = "", "", ""
	return l
}

// coordinates is s's device-coordinates line.
func (s lineSample) coordinates() DeviceCoordinates {
	return DeviceCoordinates{Project: s.project, Number: s.number, Pool: s.pool, ReaderAccount: s.readerAccount,
		WriterAccount: s.writerAccount, NodeAccount: s.nodeAccount, Region: s.region, Cluster: s.cluster}
}

// device is s's device line of a writer-capable device.
func (s lineSample) device() DeviceLine {
	return DeviceLine{Pool: s.pool, ReaderProvider: s.readerProvider, WriterProvider: s.writerProvider}
}

// orAbsent is v, or AbsentField for "".
func orAbsent(v string) string {
	if v == "" {
		return AbsentField
	}
	return v
}

// textOf is the line l, written out by hand: its tag, then its fields.
func (l SetupLine) textOf() string {
	return strings.Join([]string{SetupLineTag, orAbsent(l.Project), orAbsent(l.Number), orAbsent(l.Pool), orAbsent(l.ReaderProvider),
		orAbsent(l.WriterProvider), orAbsent(l.ReaderAccount), orAbsent(l.WriterAccount), orAbsent(l.NodeAccount)}, " ")
}

func (c DeviceCoordinates) textOf() string {
	return strings.Join([]string{DeviceCoordinatesTag, orAbsent(c.Project), orAbsent(c.Number), orAbsent(c.Pool),
		orAbsent(c.ReaderAccount), orAbsent(c.WriterAccount), orAbsent(c.NodeAccount), orAbsent(c.Region), orAbsent(c.Cluster)}, " ")
}

func (d DeviceLine) textOf() string {
	return strings.Join([]string{DeviceLineTag, orAbsent(d.Pool), orAbsent(d.ReaderProvider), orAbsent(d.WriterProvider)}, " ")
}

// withField is line with its i-th field (the tag is 0) replaced by v.
func withField(line string, i int, v string) string {
	f := strings.Split(line, " ")
	f[i] = v
	return strings.Join(f, " ")
}

// parse reads text as a line of kind, giving its values as any.
func parseAs(kind, text string) (any, error) {
	switch kind {
	case LineSetup:
		return ParseSetupLine(text)
	case LineDeviceCoordinates:
		return ParseDeviceCoordinates(text)
	case LineDevice:
		return ParseDeviceLine(text)
	}
	panic("no such kind of line")
}

// zeroOf is kind's zero value, as any.
func zeroOf(kind string) any {
	switch kind {
	case LineSetup:
		return SetupLine{}
	case LineDeviceCoordinates:
		return DeviceCoordinates{}
	}
	return DeviceLine{}
}

// The closed sets a LineError takes its Field and Reason from.
var (
	allLineFields = []string{FieldLine, FieldTag, FieldFields, FieldProject, FieldNumber, FieldPool, FieldReaderProvider,
		FieldWriterProvider, FieldReaderAccount, FieldWriterAccount, FieldNodeAccount, FieldRegion, FieldCluster}
	allLineReasons = []string{ReasonShape, ReasonCount, ReasonAbsent, ReasonPresent, ReasonDuplicate, ReasonMismatch, ReasonOtherLine}
	allLineKinds   = []string{LineSetup, LineDeviceCoordinates, LineDevice}
)

// quotesNothing fails t if msg holds any value of text: each piece of it
// between spaces, tabs, CRs and newlines but AbsentField, or the line. Its
// failure names the text's position among text, the piece's position in it
// and their lengths, never the text, the piece or msg: no test failure
// message quotes a value.
func quotesNothing(t *testing.T, what, msg string, text ...string) {
	t.Helper()
	for i, s := range text {
		if trimmed := strings.TrimSpace(s); trimmed != "" && trimmed != AbsentField && strings.Contains(msg, trimmed) {
			t.Errorf("%s: the error quotes text %d, whole (%d bytes)", what, i, len(trimmed))
		}
		for j, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' || r == '\n' }) {
			if p != AbsentField && strings.Contains(msg, p) {
				t.Errorf("%s: the error quotes piece %d of text %d (%d bytes)", what, j, i, len(p))
			}
		}
	}
}

// lineDiff names the fields in which got and want, two values of one of the
// line structs, differ, never their values: "the kind of line" when they
// are not of one struct type, and "none" when they are equal.
func lineDiff(got, want any) string {
	gv, wv := reflect.ValueOf(got), reflect.ValueOf(want)
	if !gv.IsValid() || !wv.IsValid() || gv.Type() != wv.Type() || gv.Kind() != reflect.Struct {
		return "the kind of line"
	}
	var names []string
	for i := range gv.NumField() {
		if !gv.Field(i).Equal(wv.Field(i)) {
			names = append(names, gv.Type().Field(i).Name)
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// textDiff says how the line got differs from want by their lengths, their
// field counts and the positions of the fields that differ (the tag is 0),
// never by a value.
func textDiff(got, want string) string {
	g, w := strings.Split(got, " "), strings.Split(want, " ")
	var at []string
	for i := range max(len(g), len(w)) {
		if i >= len(g) || i >= len(w) || g[i] != w[i] {
			at = append(at, strconv.Itoa(i))
		}
	}
	if len(at) == 0 {
		at = []string{"none"}
	}
	return fmt.Sprintf("%d bytes and %d fields against %d and %d, differing at %s", len(got), len(g), len(want), len(w), strings.Join(at, ", "))
}

// Each kind takes its own line, each absent pattern it allows, with or
// without one trailing newline; the line its values render is the line read,
// and reads back to them. The bounds are taken: a number of 20 digits, of
// one, and with a leading 0 (config's shape, ^[0-9]{1,20}$); a project of 30
// characters; a region of 40; a cluster's name of 40, and of one.
func TestLinesAccepted(t *testing.T) {
	s := drawLineSample(t)
	long := s
	long.number = "12345678901234567890"
	long.project = "a" + strings.Repeat("b", 28) + "c"                           // 30 characters, the longest
	long.region = strings.Repeat("a", 20) + "-" + strings.Repeat("b", 17) + "12" // 40 bytes, the longest
	long.cluster = "a" + strings.Repeat("b-", 19) + "c"                          // 40 characters, the longest
	short := s
	short.number = "7"
	short.cluster = "a"
	zero := s
	zero.number = "0123456789"
	type accepted struct {
		name, kind string
		want       any
		text       string
	}
	cases := []accepted{
		{"setup", LineSetup, s.setup(), s.setup().textOf()},
		{"setup-reader-only", LineSetup, s.readerOnly(), s.readerOnly().textOf()},
		{"setup-no-pool", LineSetup, s.noPool(), s.noPool().textOf()},
		{"setup-longest-number-and-project", LineSetup, long.setup(), long.setup().textOf()},
		{"setup-one-digit", LineSetup, short.setup(), short.setup().textOf()},
		{"setup-leading-zero", LineSetup, zero.setup(), zero.setup().textOf()},
		{"coordinates", LineDeviceCoordinates, s.coordinates(), s.coordinates().textOf()},
		{"coordinates-longest", LineDeviceCoordinates, long.coordinates(), long.coordinates().textOf()},
		{"coordinates-one-character-cluster", LineDeviceCoordinates, short.coordinates(), short.coordinates().textOf()},
		{"coordinates-leading-zero", LineDeviceCoordinates, zero.coordinates(), zero.coordinates().textOf()},
		{"device", LineDevice, s.device(), s.device().textOf()},
		{"device-reader-only", LineDevice, DeviceLine{Pool: s.pool, ReaderProvider: s.readerProvider}, DeviceLine{Pool: s.pool, ReaderProvider: s.readerProvider}.textOf()},
	}
	for _, region := range []string{"us-central1", "europe-west10", "northamerica-northeast1", "me-central2", "africa-south1"} {
		r := s
		r.region = region
		cases = append(cases, accepted{"coordinates-" + region, LineDeviceCoordinates, r.coordinates(), r.coordinates().textOf()})
	}
	if len(long.project) != 30 || len(long.region) != maxRegion || len(long.cluster) != 40 {
		t.Fatalf("the longest project, region and cluster are %d, %d and %d bytes, want 30, %d and 40",
			len(long.project), len(long.region), len(long.cluster), maxRegion)
	}
	for _, c := range cases {
		for _, nl := range []string{"", "\n"} {
			got, err := parseAs(c.kind, c.text+nl)
			if err != nil || got != c.want {
				t.Errorf("%s (newline %v): refused as %s; the fields that differ: %s", c.name, nl != "", refusalOf(err), lineDiff(got, c.want))
			}
		}
		var line string
		var err error
		switch w := c.want.(type) {
		case SetupLine:
			line, err = w.Line()
		case DeviceCoordinates:
			line, err = w.Line()
		case DeviceLine:
			line, err = w.Line()
		}
		if err != nil || line != c.text {
			t.Errorf("%s: rendered %s, refused as %s; want the line read", c.name, textDiff(line, c.text), refusalOf(err))
		}
	}
}

// lineRefusal is a line refused: by the parser of kind, by CheckSetupLine
// against check when it is set, or by CheckDeviceLine against pool when it
// is set; the field and the reason.
type lineRefusal struct {
	name, kind, text string
	check            *SetupLine
	pool             string
	field, reason    string
}

// lineRefusals are a refusal of every field and every reason of the closed
// sets: control bytes, separators, tags, counts, each field out of its shape
// or absent, the absent patterns a setup line does not have, IDs named
// twice, and CheckSetupLine's and CheckDeviceLine's mismatches.
func lineRefusals(t *testing.T) []lineRefusal {
	t.Helper()
	s := drawLineSample(t)
	setup, reader, part := s.setup().textOf(), s.readerOnly().textOf(), s.noPool().textOf()
	coords, device := s.coordinates().textOf(), s.device().textOf()
	extra := testDraw(t, devicekey.ProviderID)
	out := []lineRefusal{
		{name: "empty", kind: LineSetup, text: "", field: FieldLine, reason: ReasonAbsent},
		{name: "a newline alone", kind: LineSetup, text: "\n", field: FieldLine, reason: ReasonAbsent},
		{name: "two newlines", kind: LineSetup, text: setup + "\n\n", field: FieldLine, reason: ReasonShape},
		{name: "CR LF", kind: LineSetup, text: setup + "\r\n", field: FieldLine, reason: ReasonShape},
		{name: "CR", kind: LineSetup, text: setup + "\r", field: FieldLine, reason: ReasonShape},
		{name: "a tab", kind: LineSetup, text: strings.Replace(setup, " ", "\t", 1), field: FieldLine, reason: ReasonShape},
		{name: "a NUL", kind: LineSetup, text: setup + "\x00", field: FieldLine, reason: ReasonShape},
		{name: "a DEL", kind: LineSetup, text: withField(setup, 1, s.project+"\x7f"), field: FieldLine, reason: ReasonShape},
		{name: "outside ASCII", kind: LineSetup, text: withField(setup, 1, s.project+"é"), field: FieldLine, reason: ReasonShape},
		{name: "a second line", kind: LineSetup, text: setup + "\n" + setup, field: FieldLine, reason: ReasonShape},
		{name: "a second line after a newline", kind: LineSetup, text: setup + "\n" + setup + "\n", field: FieldLine, reason: ReasonShape},
		{name: "a space before", kind: LineSetup, text: " " + setup, field: FieldFields, reason: ReasonShape},
		{name: "a space after", kind: LineSetup, text: setup + " ", field: FieldFields, reason: ReasonShape},
		{name: "two spaces", kind: LineSetup, text: strings.Replace(setup, " ", "  ", 1), field: FieldFields, reason: ReasonShape},
		{name: "a field emptied", kind: LineSetup, text: withField(setup, 4, ""), field: FieldFields, reason: ReasonShape},
		{name: "another tag", kind: LineSetup, text: withField(setup, 0, "s2"), field: FieldTag, reason: ReasonShape},
		{name: "the tag in capitals", kind: LineSetup, text: withField(setup, 0, "S1"), field: FieldTag, reason: ReasonShape},
		{name: "the tag absent", kind: LineSetup, text: withField(setup, 0, AbsentField), field: FieldTag, reason: ReasonShape},
		{name: "a device line for a setup line", kind: LineSetup, text: device, field: FieldTag, reason: ReasonOtherLine},
		{name: "a coordinates line for a setup line", kind: LineSetup, text: coords, field: FieldTag, reason: ReasonOtherLine},
		{name: "a setup line for a coordinates line", kind: LineDeviceCoordinates, text: setup, field: FieldTag, reason: ReasonOtherLine},
		{name: "a device line for a coordinates line", kind: LineDeviceCoordinates, text: device, field: FieldTag, reason: ReasonOtherLine},
		{name: "a setup line for a device line", kind: LineDevice, text: part, field: FieldTag, reason: ReasonOtherLine},
		{name: "a coordinates line for a device line", kind: LineDevice, text: coords, field: FieldTag, reason: ReasonOtherLine},
		{name: "setup: a field too few", kind: LineSetup, text: setup[:strings.LastIndex(setup, " ")], field: FieldFields, reason: ReasonCount},
		{name: "setup: a field too many", kind: LineSetup, text: setup + " " + extra, field: FieldFields, reason: ReasonCount},
		{name: "setup: the tag alone", kind: LineSetup, text: SetupLineTag, field: FieldFields, reason: ReasonCount},
		{name: "coordinates: a field too few", kind: LineDeviceCoordinates, text: coords[:strings.LastIndex(coords, " ")], field: FieldFields, reason: ReasonCount},
		{name: "coordinates: a field too many", kind: LineDeviceCoordinates, text: coords + " " + extra, field: FieldFields, reason: ReasonCount},
		{name: "device: a field too few", kind: LineDevice, text: device[:strings.LastIndex(device, " ")], field: FieldFields, reason: ReasonCount},
		{name: "device: a field too many", kind: LineDevice, text: device + " " + extra, field: FieldFields, reason: ReasonCount},

		// The setup line's fields, out of shape.
		{name: "setup: project in capitals", kind: LineSetup, text: withField(setup, 1, strings.ToUpper(s.project)), field: FieldProject, reason: ReasonShape},
		{name: "setup: project too short", kind: LineSetup, text: withField(setup, 1, "short"), field: FieldProject, reason: ReasonShape},
		{name: "setup: project ends with -", kind: LineSetup, text: withField(setup, 1, s.project+"-"), field: FieldProject, reason: ReasonShape},
		{name: "setup: number not digits", kind: LineSetup, text: withField(setup, 2, s.number[:11]+"a"), field: FieldNumber, reason: ReasonShape},
		{name: "setup: number 21 digits", kind: LineSetup, text: withField(setup, 2, "123456789012345678901"), field: FieldNumber, reason: ReasonShape},
		{name: "setup: number signed", kind: LineSetup, text: withField(setup, 2, "+"+s.number), field: FieldNumber, reason: ReasonShape},
		{name: "setup: pool a character short", kind: LineSetup, text: withField(setup, 3, s.pool[:31]), field: FieldPool, reason: ReasonShape},
		{name: "setup: pool a digit first", kind: LineSetup, text: withField(setup, 3, "7"+s.pool[1:]), field: FieldPool, reason: ReasonShape},
		{name: "setup: reader provider in capitals", kind: LineSetup, text: withField(setup, 4, strings.ToUpper(s.readerProvider)), field: FieldReaderProvider, reason: ReasonShape},
		{name: "setup: writer provider with a -", kind: LineSetup, text: withField(setup, 5, s.writerProvider[:31]+"-"), field: FieldWriterProvider, reason: ReasonShape},
		{name: "setup: reader account a character long", kind: LineSetup, text: withField(setup, 6, s.readerAccount+"a"), field: FieldReaderAccount, reason: ReasonShape},
		{name: "setup: writer account with a -", kind: LineSetup, text: withField(setup, 7, s.writerAccount[:29]+"-"), field: FieldWriterAccount, reason: ReasonShape},
		{name: "setup: node account a provider's ID", kind: LineSetup, text: withField(setup, 8, extra), field: FieldNodeAccount, reason: ReasonShape},
		{name: "setup: project 31 characters", kind: LineSetup, text: withField(setup, 1, "a"+strings.Repeat("b", 29)+"c"), field: FieldProject, reason: ReasonShape},
		// 0x1f is a control byte; '~' (0x7e) passes the byte check, and the
		// field's shape refuses it.
		{name: "setup: 0x1f in a field", kind: LineSetup, text: withField(setup, 1, s.project+"\x1f"), field: FieldLine, reason: ReasonShape},
		{name: "setup: a ~ in the project", kind: LineSetup, text: withField(setup, 1, s.project+"~"), field: FieldProject, reason: ReasonShape},

		// A lone AbsentField where the line has a value.
		{name: "setup: project absent", kind: LineSetup, text: withField(setup, 1, AbsentField), field: FieldProject, reason: ReasonAbsent},
		{name: "setup: number absent", kind: LineSetup, text: withField(setup, 2, AbsentField), field: FieldNumber, reason: ReasonAbsent},
		{name: "setup: reader account absent", kind: LineSetup, text: withField(setup, 6, AbsentField), field: FieldReaderAccount, reason: ReasonAbsent},
		{name: "setup: writer account absent", kind: LineSetup, text: withField(setup, 7, AbsentField), field: FieldWriterAccount, reason: ReasonAbsent},
		{name: "setup: node account absent", kind: LineSetup, text: withField(setup, 8, AbsentField), field: FieldNodeAccount, reason: ReasonAbsent},

		// The absent patterns a setup line does not have: (-,R,W), (-,R,-),
		// (-,-,W), (P,-,W) and (P,-,-).
		{name: "setup: no pool, both providers", kind: LineSetup, text: withField(setup, 3, AbsentField), field: FieldReaderProvider, reason: ReasonPresent},
		{name: "setup: no pool, the reader's provider", kind: LineSetup, text: withField(reader, 3, AbsentField), field: FieldReaderProvider, reason: ReasonPresent},
		{name: "setup: no pool, the writer's provider", kind: LineSetup, text: withField(part, 5, s.writerProvider), field: FieldWriterProvider, reason: ReasonPresent},
		{name: "setup: a pool, the writer's provider alone", kind: LineSetup, text: withField(setup, 4, AbsentField), field: FieldReaderProvider, reason: ReasonAbsent},
		{name: "setup: a pool, no provider", kind: LineSetup, text: withField(reader, 4, AbsentField), field: FieldReaderProvider, reason: ReasonAbsent},

		// IDs named twice.
		{name: "setup: one provider for both roles", kind: LineSetup, text: withField(setup, 5, s.readerProvider), field: FieldWriterProvider, reason: ReasonDuplicate},
		{name: "setup: the writer's account the reader's", kind: LineSetup, text: withField(setup, 7, s.readerAccount), field: FieldWriterAccount, reason: ReasonDuplicate},
		{name: "setup: the node account the reader's", kind: LineSetup, text: withField(setup, 8, s.readerAccount), field: FieldNodeAccount, reason: ReasonDuplicate},
		{name: "setup: the node account the writer's", kind: LineSetup, text: withField(setup, 8, s.writerAccount), field: FieldNodeAccount, reason: ReasonDuplicate},
		{name: "setup, no pool: the node account the writer's", kind: LineSetup, text: withField(part, 8, s.writerAccount), field: FieldNodeAccount, reason: ReasonDuplicate},

		// The device-coordinates line: each field out of its shape.
		{name: "coordinates: project out of shape", kind: LineDeviceCoordinates, text: withField(coords, 1, strings.ToUpper(s.project)), field: FieldProject, reason: ReasonShape},
		{name: "coordinates: number out of shape", kind: LineDeviceCoordinates, text: withField(coords, 2, "123456789012345678901"), field: FieldNumber, reason: ReasonShape},
		{name: "coordinates: pool out of shape", kind: LineDeviceCoordinates, text: withField(coords, 3, s.pool[:31]), field: FieldPool, reason: ReasonShape},
		{name: "coordinates: reader account out of shape", kind: LineDeviceCoordinates, text: withField(coords, 4, s.pool), field: FieldReaderAccount, reason: ReasonShape},
		{name: "coordinates: writer account out of shape", kind: LineDeviceCoordinates, text: withField(coords, 5, "9"+s.writerAccount[1:]), field: FieldWriterAccount, reason: ReasonShape},
		{name: "coordinates: node account out of shape", kind: LineDeviceCoordinates, text: withField(coords, 6, s.nodeAccount[:29]), field: FieldNodeAccount, reason: ReasonShape},
		{name: "coordinates: a zone for the region", kind: LineDeviceCoordinates, text: withField(coords, 7, "us-central1-a"), field: FieldRegion, reason: ReasonShape},
		{name: "coordinates: a region too long", kind: LineDeviceCoordinates, text: withField(coords, 7, strings.Repeat("a", 20)+"-"+strings.Repeat("b", 18)+"12"), field: FieldRegion, reason: ReasonShape},
		{name: "coordinates: a region in capitals", kind: LineDeviceCoordinates, text: withField(coords, 7, "US-CENTRAL1"), field: FieldRegion, reason: ReasonShape},
		{name: "coordinates: a region with no -", kind: LineDeviceCoordinates, text: withField(coords, 7, "uscentral1"), field: FieldRegion, reason: ReasonShape},
		{name: "coordinates: a region with no digit", kind: LineDeviceCoordinates, text: withField(coords, 7, "us-central"), field: FieldRegion, reason: ReasonShape},
		{name: "coordinates: a region with three digits", kind: LineDeviceCoordinates, text: withField(coords, 7, "us-central123"), field: FieldRegion, reason: ReasonShape},
		{name: "coordinates: a digit before a region", kind: LineDeviceCoordinates, text: withField(coords, 7, "9us-central1"), field: FieldRegion, reason: ReasonShape},
		{name: "coordinates: a _ before a region", kind: LineDeviceCoordinates, text: withField(coords, 7, "_us-central1"), field: FieldRegion, reason: ReasonShape},
		{name: "coordinates: a cluster's name of 41 characters", kind: LineDeviceCoordinates, text: withField(coords, 8, "a"+strings.Repeat("b-", 19)+"bc"), field: FieldCluster, reason: ReasonShape},
		{name: "coordinates: a cluster's name ending with -", kind: LineDeviceCoordinates, text: withField(coords, 8, s.cluster+"-"), field: FieldCluster, reason: ReasonShape},
		{name: "coordinates: a cluster's name starting with a digit", kind: LineDeviceCoordinates, text: withField(coords, 8, "9"+s.cluster), field: FieldCluster, reason: ReasonShape},
		{name: "coordinates: a cluster's name in capitals", kind: LineDeviceCoordinates, text: withField(coords, 8, strings.ToUpper(s.cluster)), field: FieldCluster, reason: ReasonShape},
		{name: "coordinates: a cluster's name with a _", kind: LineDeviceCoordinates, text: withField(coords, 8, strings.ReplaceAll(s.cluster, "-", "_")), field: FieldCluster, reason: ReasonShape},
		{name: "coordinates: a cluster's name with a .", kind: LineDeviceCoordinates, text: withField(coords, 8, strings.ReplaceAll(s.cluster, "-", ".")), field: FieldCluster, reason: ReasonShape},
		{name: "coordinates: project 31 characters", kind: LineDeviceCoordinates, text: withField(coords, 1, "a"+strings.Repeat("b", 29)+"c"), field: FieldProject, reason: ReasonShape},

		// The device-coordinates line: each field absent, and IDs named twice.
		{name: "coordinates: project absent", kind: LineDeviceCoordinates, text: withField(coords, 1, AbsentField), field: FieldProject, reason: ReasonAbsent},
		{name: "coordinates: number absent", kind: LineDeviceCoordinates, text: withField(coords, 2, AbsentField), field: FieldNumber, reason: ReasonAbsent},
		{name: "coordinates: pool absent", kind: LineDeviceCoordinates, text: withField(coords, 3, AbsentField), field: FieldPool, reason: ReasonAbsent},
		{name: "coordinates: reader account absent", kind: LineDeviceCoordinates, text: withField(coords, 4, AbsentField), field: FieldReaderAccount, reason: ReasonAbsent},
		{name: "coordinates: writer account absent", kind: LineDeviceCoordinates, text: withField(coords, 5, AbsentField), field: FieldWriterAccount, reason: ReasonAbsent},
		{name: "coordinates: node account absent", kind: LineDeviceCoordinates, text: withField(coords, 6, AbsentField), field: FieldNodeAccount, reason: ReasonAbsent},
		{name: "coordinates: region absent", kind: LineDeviceCoordinates, text: withField(coords, 7, AbsentField), field: FieldRegion, reason: ReasonAbsent},
		{name: "coordinates: cluster absent", kind: LineDeviceCoordinates, text: withField(coords, 8, AbsentField), field: FieldCluster, reason: ReasonAbsent},
		{name: "coordinates: the writer's account the reader's", kind: LineDeviceCoordinates, text: withField(coords, 5, s.readerAccount), field: FieldWriterAccount, reason: ReasonDuplicate},
		{name: "coordinates: the node account the writer's", kind: LineDeviceCoordinates, text: withField(coords, 6, s.writerAccount), field: FieldNodeAccount, reason: ReasonDuplicate},

		// The device line.
		{name: "device: pool absent", kind: LineDevice, text: withField(device, 1, AbsentField), field: FieldPool, reason: ReasonAbsent},
		{name: "device: reader provider absent", kind: LineDevice, text: withField(device, 2, AbsentField), field: FieldReaderProvider, reason: ReasonAbsent},
		{name: "device: pool out of shape", kind: LineDevice, text: withField(device, 1, s.pool+"a"), field: FieldPool, reason: ReasonShape},
		{name: "device: reader provider out of shape", kind: LineDevice, text: withField(device, 2, s.readerAccount), field: FieldReaderProvider, reason: ReasonShape},
		{name: "device: writer provider out of shape", kind: LineDevice, text: withField(device, 3, strings.ToUpper(s.writerProvider)), field: FieldWriterProvider, reason: ReasonShape},
		{name: "device: one provider for both roles", kind: LineDevice, text: withField(device, 3, s.readerProvider), field: FieldWriterProvider, reason: ReasonDuplicate},
	}

	// The device-coordinates line and the device line, each refused as the
	// setup line is for a byte outside 0x20 to 0x7e, a second line, its tag
	// and its separators: split is shared, and these hold each kind to it.
	for _, k := range []struct{ kind, line, unknown, capitals string }{
		{LineDeviceCoordinates, coords, "c2", "C1"},
		{LineDevice, device, "d2", "D1"},
	} {
		for _, r := range []struct{ name, text, field, reason string }{
			{"CR LF", k.line + "\r\n", FieldLine, ReasonShape},
			{"a lone CR", withField(k.line, 2, "\r"+strings.Split(k.line, " ")[2]), FieldLine, ReasonShape},
			{"a tab", strings.Replace(k.line, " ", "\t", 1), FieldLine, ReasonShape},
			{"a NUL", k.line + "\x00", FieldLine, ReasonShape},
			{"a DEL", withField(k.line, 1, strings.Split(k.line, " ")[1]+"\x7f"), FieldLine, ReasonShape},
			{"0x1f", withField(k.line, 1, strings.Split(k.line, " ")[1]+"\x1f"), FieldLine, ReasonShape},
			{"a second line", k.line + "\n" + k.line, FieldLine, ReasonShape},
			{"an unknown tag", withField(k.line, 0, k.unknown), FieldTag, ReasonShape},
			{"the tag in capitals", withField(k.line, 0, k.capitals), FieldTag, ReasonShape},
			{"a space before", " " + k.line, FieldFields, ReasonShape},
			{"a space after", k.line + " ", FieldFields, ReasonShape},
			{"two spaces", strings.Replace(k.line, " ", "  ", 1), FieldFields, ReasonShape},
		} {
			out = append(out, lineRefusal{name: k.kind + ": " + r.name, kind: k.kind, text: r.text, field: r.field, reason: r.reason})
		}
	}

	// CheckSetupLine: each field but the number not the one expected, and a
	// field absent where one is expected, or the reverse.
	other := drawLineSample(t)
	for _, m := range []struct {
		field string
		edit  func(*SetupLine)
	}{
		{FieldProject, func(l *SetupLine) { l.Project = "other-project-2" }},
		{FieldPool, func(l *SetupLine) { l.Pool = other.pool }},
		{FieldReaderProvider, func(l *SetupLine) { l.ReaderProvider = other.readerProvider }},
		{FieldWriterProvider, func(l *SetupLine) { l.WriterProvider = other.writerProvider }},
		{FieldReaderAccount, func(l *SetupLine) { l.ReaderAccount = other.readerAccount }},
		{FieldWriterAccount, func(l *SetupLine) { l.WriterAccount = other.writerAccount }},
		{FieldNodeAccount, func(l *SetupLine) { l.NodeAccount = other.nodeAccount }},
	} {
		want := s.setup()
		want.Number = ""
		m.edit(&want)
		out = append(out, lineRefusal{name: "check: another " + m.field, kind: LineSetup, text: setup, check: &want, field: m.field, reason: ReasonMismatch})
	}
	wantSetup, wantReader, wantPart := s.setup(), s.readerOnly(), s.noPool()
	wantSetup.Number, wantReader.Number, wantPart.Number = "", "", ""
	out = append(out,
		lineRefusal{name: "check: a writer's provider for a reader-only setup", kind: LineSetup, text: setup, check: &wantReader, field: FieldWriterProvider, reason: ReasonMismatch},
		lineRefusal{name: "check: no writer's provider for a writer-capable setup", kind: LineSetup, text: reader, check: &wantSetup, field: FieldWriterProvider, reason: ReasonMismatch},
		lineRefusal{name: "check: a pool for a setup with none", kind: LineSetup, text: setup, check: &wantPart, field: FieldPool, reason: ReasonMismatch},
		lineRefusal{name: "check: no pool for a setup with one", kind: LineSetup, text: part, check: &wantSetup, field: FieldPool, reason: ReasonMismatch},
		lineRefusal{name: "check: the line refused before it is compared", kind: LineSetup, text: setup + "\r\n", check: &wantSetup, field: FieldLine, reason: ReasonShape},
		lineRefusal{name: "check: a device line", kind: LineSetup, text: device, check: &wantSetup, field: FieldTag, reason: ReasonOtherLine},
	)

	// CheckDeviceLine: another instance's pool, and the line refused before
	// its pool is compared.
	readerDevice := s.device()
	readerDevice.WriterProvider = ""
	out = append(out,
		lineRefusal{name: "device check: another pool", kind: LineDevice, text: device, pool: other.pool, field: FieldPool, reason: ReasonMismatch},
		lineRefusal{name: "device check: another pool, a reader-only line", kind: LineDevice, text: readerDevice.textOf() + "\n", pool: other.pool, field: FieldPool, reason: ReasonMismatch},
		lineRefusal{name: "device check: the line refused before it is compared", kind: LineDevice, text: device + "\r\n", pool: s.pool, field: FieldLine, reason: ReasonShape},
		lineRefusal{name: "device check: a setup line", kind: LineDevice, text: setup, pool: s.pool, field: FieldTag, reason: ReasonOtherLine},
		lineRefusal{name: "device check: the pool out of shape in the line", kind: LineDevice, text: withField(device, 1, s.pool[:31]), pool: s.pool, field: FieldPool, reason: ReasonShape},
	)
	return out
}

// Every refusal is a *LineError of the kind asked for, naming the field and
// the reason, wrapping ErrLine and not ErrInput, giving the zero value, and
// quoting nothing of the line; together they cover every Field and Reason
// of the closed sets.
func TestLinesRefused(t *testing.T) {
	fields, reasons := map[string]bool{}, map[string]bool{}
	for _, c := range lineRefusals(t) {
		var got any
		var err error
		switch {
		case c.check != nil:
			got, err = CheckSetupLine(c.text, *c.check)
		case c.pool != "":
			got, err = CheckDeviceLine(c.text, c.pool)
		default:
			got, err = parseAs(c.kind, c.text)
		}
		var le *LineError
		switch {
		case err == nil:
			t.Errorf("%s: accepted", c.name)
			continue
		case !errors.As(err, &le) || !errors.Is(err, ErrLine) || errors.Is(err, ErrInput):
			t.Errorf("%s: %s is not a LineError wrapping ErrLine alone", c.name, refusalOf(err))
			continue
		}
		if le.Line != c.kind || le.Field != c.field || le.Reason != c.reason {
			t.Errorf("%s: refused as %s/%s/%s, want %s/%s/%s", c.name, le.Line, le.Field, le.Reason, c.kind, c.field, c.reason)
		}
		if got != zeroOf(c.kind) {
			t.Errorf("%s: gave a value with its refusal, set in %s", c.name, lineDiff(got, zeroOf(c.kind)))
		}
		quotesNothing(t, c.name, err.Error(), c.text, c.pool)
		if c.check != nil {
			w := *c.check
			quotesNothing(t, c.name, err.Error(), w.Project, w.Pool, w.ReaderProvider, w.WriterProvider, w.ReaderAccount, w.WriterAccount, w.NodeAccount)
		}
		fields[le.Field], reasons[le.Reason] = true, true
	}
	for _, f := range allLineFields {
		if !fields[f] {
			t.Errorf("no refusal names the field %s", f)
		}
	}
	for _, r := range allLineReasons {
		if !reasons[r] {
			t.Errorf("no refusal gives the reason %s", r)
		}
	}
}

// A refusal's words are built from Line, Field and Reason alone: each kind,
// field and reason gives one fixed message, which begins with the package's
// name and names the kind of line, and a value field's names the field;
// two combinations a parser or a check gives never share words. A
// mismatch's words fit the kind: a setup line's field is not this setup's,
// a device line's not this instance's, and a device-coordinates line, which
// no check holds to a value, is refused in general words. An unknown field or
// reason is refused in general words. An unknown kind is named "the line":
// its count refusal in general words, since it has no count to give, and its
// other refusals in their own words.
func TestLineErrorWords(t *testing.T) {
	seen := map[string]string{}
	given := map[string]bool{}
	for _, c := range lineRefusals(t) {
		given[c.kind+"/"+c.field+"/"+c.reason] = true
	}
	words := map[string]string{LineSetup: "setup line", LineDeviceCoordinates: "device coordinates line", LineDevice: "device line"}
	for _, k := range allLineKinds {
		for _, f := range allLineFields {
			for _, r := range allLineReasons {
				key := k + "/" + f + "/" + r
				msg := (&LineError{Line: k, Field: f, Reason: r}).Error()
				if msg != (&LineError{Line: k, Field: f, Reason: r}).Error() || !strings.HasPrefix(msg, "setupblock: the ") || !strings.Contains(msg, words[k]) {
					t.Errorf("%s: %q", key, msg)
				}
				if fw, ok := fieldWords[f]; ok && !strings.Contains(msg, fw.words) && !strings.HasSuffix(msg, " is refused") {
					t.Errorf("%s: %q does not name the field", key, msg)
				}
				if !given[key] {
					continue
				}
				if strings.HasSuffix(msg, " is refused") {
					t.Errorf("%s: a refusal a parser gives has general words: %q", key, msg)
				}
				if prev, ok := seen[msg]; ok {
					t.Errorf("%s and %s share the words %q", key, prev, msg)
				}
				seen[msg] = key
			}
		}
	}
	for _, c := range []struct {
		e    LineError
		want string
	}{
		{LineError{}, "setupblock: the line is refused"},
		{LineError{Line: "other", Field: FieldProject, Reason: ReasonShape}, "setupblock: the line's project ID is not " + shapeProject},
		{LineError{Line: LineSetup, Field: "other", Reason: ReasonShape}, "setupblock: the setup line is refused"},
		{LineError{Line: LineSetup, Field: FieldProject, Reason: "other"}, "setupblock: the setup line is refused"},
		{LineError{Line: LineDevice, Field: FieldProject, Reason: ReasonCount}, "setupblock: the device line is refused"},
		{LineError{Line: "other", Field: FieldPool, Reason: ReasonMismatch}, "setupblock: the line is refused"},
		{LineError{Line: LineDevice, Field: "other", Reason: ReasonMismatch}, "setupblock: the device line is refused"},
		{LineError{Line: "other", Field: FieldFields, Reason: ReasonCount}, "setupblock: the line is refused"},
	} {
		if got := c.e.Error(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.e, got, c.want)
		}
	}
	for want, e := range map[string]*LineError{
		"setupblock: the setup line holds a control character, a tab, a byte outside ASCII or a second line; copy the one line again":                               {Line: LineSetup, Field: FieldLine, Reason: ReasonShape},
		"setupblock: the device line does not hold exactly 4 fields, its tag first":                                                                                 {Line: LineDevice, Field: FieldFields, Reason: ReasonCount},
		"setupblock: the device coordinates line does not hold exactly 9 fields, its tag first":                                                                     {Line: LineDeviceCoordinates, Field: FieldFields, Reason: ReasonCount},
		"setupblock: the device coordinates line's cluster's name is not a cluster's name: 1 to 40 of a-z, 0-9 and -, starting with a letter and not ending with -": {Line: LineDeviceCoordinates, Field: FieldCluster, Reason: ReasonShape},
		"setupblock: the line given is another kind of line than the device coordinates line asked for":                                                             {Line: LineDeviceCoordinates, Field: FieldTag, Reason: ReasonOtherLine},
		"setupblock: the setup line's pool ID is not 32 of a-z and 0-9, starting with a letter":                                                                     {Line: LineSetup, Field: FieldPool, Reason: ReasonShape},
		"setupblock: the setup line's writer's provider ID is not this setup's; paste the line this setup's block printed":                                          {Line: LineSetup, Field: FieldWriterProvider, Reason: ReasonMismatch},
		"setupblock: the device line's pool ID is not this instance's; paste the line device add printed for this instance":                                         {Line: LineDevice, Field: FieldPool, Reason: ReasonMismatch},
		"setupblock: the device coordinates line is refused":                                                                                                        {Line: LineDeviceCoordinates, Field: FieldPool, Reason: ReasonMismatch},
	} {
		if got := e.Error(); got != want {
			t.Errorf("%+v: %q, want %q", *e, got, want)
		}
	}
	// A mismatch of every value field, in each kind's words.
	for _, f := range allLineFields {
		fw, ok := fieldWords[f]
		if !ok {
			continue
		}
		for k, want := range map[string]string{
			LineSetup:             "setupblock: the setup line's " + fw.words + " is not this setup's; paste the line this setup's block printed",
			LineDevice:            "setupblock: the device line's " + fw.words + " is not this instance's; paste the line device add printed for this instance",
			LineDeviceCoordinates: "setupblock: the device coordinates line is refused",
		} {
			if got := (&LineError{Line: k, Field: f, Reason: ReasonMismatch}).Error(); got != want {
				t.Errorf("%s/%s/%s: %q, want %q", k, f, ReasonMismatch, got, want)
			}
		}
	}
	if !errors.Is(&LineError{}, ErrLine) {
		t.Error("a LineError does not unwrap to ErrLine")
	}
}

// The fixed words of a caller's input refused, after the Go field's name:
// one per reason (input.go's refuse puts ErrInput's words first).
const (
	whyAbsent    = "is empty, and the line needs it"
	whyPresent   = "is set, and must be empty: a setup with no pool has no provider"
	whyDuplicate = "names an ID another of its fields names; each is its own"
)

// whyShape is the fixed words of a caller's input out of its shape.
func whyShape(shape string) string { return "is not " + shape }

// inputWords is the whole text of an ErrInput refusal naming the Go field
// field, for the reason why.
func inputWords(field, why string) string { return ErrInput.Error() + ": " + field + " " + why }

// CheckSetupLine accepts the line of what was drawn and gives its number;
// it refuses a want that sets the number, or that is not a setup line's,
// as ErrInput, without reading the line, naming the field in the fixed
// words of its reason and quoting nothing.
func TestCheckSetupLine(t *testing.T) {
	s := drawLineSample(t)
	for i, l := range []SetupLine{s.setup(), s.readerOnly(), s.noPool()} {
		want := l
		want.Number = ""
		got, err := CheckSetupLine(l.textOf()+"\n", want)
		if err != nil || got != l || got.Number != testNumber {
			t.Errorf("setup line %d: refused as %s; the fields that differ: %s", i, refusalOf(err), lineDiff(got, l))
		}
	}
	base := s.setup()
	base.Number = ""
	for _, c := range []struct {
		name, field, why string
		edit             func(*SetupLine)
	}{
		{"the number set", "SetupLine.Number", "is set in the values a line is checked against; the number is what the line gives", func(l *SetupLine) { l.Number = testNumber }},
		{"no project", "SetupLine.Project", whyAbsent, func(l *SetupLine) { l.Project = "" }},
		{"the project out of shape", "SetupLine.Project", whyShape(shapeProject), func(l *SetupLine) { l.Project = "Probe-Project-1" }},
		{"the pool out of shape", "SetupLine.Pool", whyShape(shapeLongID), func(l *SetupLine) { l.Pool = l.Pool[:31] }},
		{"the pool as AbsentField", "SetupLine.Pool", whyShape(shapeLongID), func(l *SetupLine) { l.Pool = AbsentField }},
		{"a reader's provider out of shape", "SetupLine.ReaderProvider", whyShape(shapeLongID), func(l *SetupLine) { l.ReaderProvider = strings.ToUpper(l.ReaderProvider) }},
		{"a writer's provider out of shape", "SetupLine.WriterProvider", whyShape(shapeLongID), func(l *SetupLine) { l.WriterProvider = l.WriterProvider + "a" }},
		{"no reader's provider with a pool", "SetupLine.ReaderProvider", whyAbsent, func(l *SetupLine) { l.ReaderProvider = "" }},
		{"providers with no pool", "SetupLine.ReaderProvider", whyPresent, func(l *SetupLine) { l.Pool = "" }},
		{"one provider for both roles", "SetupLine.WriterProvider", whyDuplicate, func(l *SetupLine) { l.WriterProvider = l.ReaderProvider }},
		{"no reader's account", "SetupLine.ReaderAccount", whyAbsent, func(l *SetupLine) { l.ReaderAccount = "" }},
		{"the writer's account out of shape", "SetupLine.WriterAccount", whyShape(shapeShortID), func(l *SetupLine) { l.WriterAccount = s.pool }},
		{"the node account the reader's", "SetupLine.NodeAccount", whyDuplicate, func(l *SetupLine) { l.NodeAccount = l.ReaderAccount }},
	} {
		want := base
		c.edit(&want)
		for _, line := range []string{s.setup().textOf(), ""} {
			got, err := CheckSetupLine(line, want)
			if !errors.Is(err, ErrInput) || errors.Is(err, ErrLine) || got != (SetupLine{}) {
				t.Errorf("%s: a value set in %s, refused as %s; want an ErrInput refusal alone", c.name, lineDiff(got, SetupLine{}), refusalOf(err))
				continue
			}
			if words := inputWords(c.field, c.why); err.Error() != words {
				t.Errorf("%s: the refusal (%d bytes) is not the fixed words %q", c.name, len(err.Error()), words)
			}
			quotesNothing(t, c.name, err.Error(), s.setup().textOf(), want.Project, want.Number, want.Pool, want.ReaderProvider,
				want.WriterProvider, want.ReaderAccount, want.WriterAccount, want.NodeAccount)
		}
	}
}

// refusalOf names err by its kind, never by its words, which a broken check
// could make quote a value: "nothing", a LineError's line, field and
// reason, "ErrInput", or its type.
func refusalOf(err error) string {
	var le *LineError
	switch {
	case err == nil:
		return "nothing"
	case errors.As(err, &le):
		return "a LineError " + le.Line + "/" + le.Field + "/" + le.Reason
	case errors.Is(err, ErrInput):
		return "ErrInput"
	}
	return fmt.Sprintf("a %T", err)
}

// CheckDeviceLine accepts a device line of the instance's pool, writer-capable
// or reader-only, and gives its values; it refuses another instance's line
// as a mismatch of the pool, quoting neither pool nor the line; and it
// refuses a pool that is not a pool's ID as ErrInput, naming the pool and
// quoting nothing, before the line is read, so an empty or malformed line
// gets that refusal too.
func TestCheckDeviceLine(t *testing.T) {
	s, other := drawLineSample(t), drawLineSample(t)
	reader := s.device()
	reader.WriterProvider = ""
	mismatch := LineError{Line: LineDevice, Field: FieldPool, Reason: ReasonMismatch}
	for i, d := range []DeviceLine{s.device(), reader} {
		for _, nl := range []string{"", "\n"} {
			got, err := CheckDeviceLine(d.textOf()+nl, s.pool)
			if err != nil || got != d {
				t.Errorf("device line %d (newline %v): refused as %s; the fields that differ: %s", i, nl != "", refusalOf(err), lineDiff(got, d))
			}
			got, err = CheckDeviceLine(d.textOf()+nl, other.pool)
			var le *LineError
			switch {
			case err == nil:
				t.Errorf("device line %d (newline %v): another instance's pool accepted", i, nl != "")
				continue
			case !errors.As(err, &le) || !errors.Is(err, ErrLine) || errors.Is(err, ErrInput):
				t.Errorf("device line %d (newline %v): %T is not a LineError wrapping ErrLine alone", i, nl != "", err)
			case *le != mismatch:
				t.Errorf("device line %d (newline %v): refused as %s/%s/%s, want %s/%s/%s", i, nl != "", le.Line, le.Field, le.Reason,
					mismatch.Line, mismatch.Field, mismatch.Reason)
			}
			if got != (DeviceLine{}) {
				t.Errorf("device line %d (newline %v): gave a value with its refusal, set in %s", i, nl != "", lineDiff(got, DeviceLine{}))
			}
			quotesNothing(t, fmt.Sprintf("device line %d, another pool", i), err.Error(), d.textOf(), s.pool, other.pool)
		}
	}

	device := s.device().textOf()
	lines := []string{device, device + "\n", "", "\n", device + "\r\n", strings.Replace(device, " ", "  ", 1), DeviceLineTag, s.setup().textOf()}
	for _, c := range []struct{ name, pool string }{
		{"no pool", ""},
		{"the pool as AbsentField", AbsentField},
		{"a pool a character short", s.pool[:31]},
		{"a pool a character long", s.pool + "a"},
		{"a pool in capitals", strings.ToUpper(s.pool)},
		{"a pool a digit first", "7" + s.pool[1:]},
		{"a pool with a newline", s.pool + "\n"},
		{"a pool with a space before", " " + s.pool},
		{"an account's ID for the pool", s.readerAccount},
	} {
		for j, line := range lines {
			got, err := CheckDeviceLine(line, c.pool)
			if !errors.Is(err, ErrInput) || errors.Is(err, ErrLine) || got != (DeviceLine{}) {
				t.Errorf("%s, line %d: a value set in %s, refused as %s; want an ErrInput refusal alone", c.name, j, lineDiff(got, DeviceLine{}), refusalOf(err))
				continue
			}
			if !strings.Contains(err.Error(), "the pool ") {
				t.Errorf("%s, line %d: the refusal does not name the pool", c.name, j)
			}
			quotesNothing(t, fmt.Sprintf("%s, line %d", c.name, j), err.Error(), line, c.pool, s.pool)
		}
	}
}

// Each renderer refuses what its parser would, as ErrInput naming the Go
// field in the fixed words of its reason (absent, set where it must be
// empty, an ID named twice, out of its shape) and quoting nothing,
// AbsentField as a value included; what it renders has no newline, and its
// parser reads it back to the same values.
func TestLineRenderers(t *testing.T) {
	s := drawLineSample(t)
	type rendered struct {
		name, field, why string
		line             func() (string, error)
		values           []string
	}
	var cases []rendered
	setupCase := func(name, field, why string, edit func(*SetupLine)) {
		l := s.setup()
		edit(&l)
		cases = append(cases, rendered{name, field, why, l.Line, []string{l.Project, l.Number, l.Pool, l.ReaderProvider, l.WriterProvider, l.ReaderAccount, l.WriterAccount, l.NodeAccount}})
	}
	coordsCase := func(name, field, why string, edit func(*DeviceCoordinates)) {
		c := s.coordinates()
		edit(&c)
		cases = append(cases, rendered{name, field, why, c.Line, []string{c.Project, c.Number, c.Pool, c.ReaderAccount, c.WriterAccount, c.NodeAccount, c.Region, c.Cluster}})
	}
	deviceCase := func(name, field, why string, edit func(*DeviceLine)) {
		d := s.device()
		edit(&d)
		cases = append(cases, rendered{name, field, why, d.Line, []string{d.Pool, d.ReaderProvider, d.WriterProvider}})
	}
	setupCase("no number", "SetupLine.Number", whyAbsent, func(l *SetupLine) { l.Number = "" })
	setupCase("a number out of shape", "SetupLine.Number", whyShape(shapeNumber), func(l *SetupLine) { l.Number = "12a34" })
	setupCase("a project out of shape", "SetupLine.Project", whyShape(shapeProject), func(l *SetupLine) { l.Project = "probe_project" })
	setupCase("the pool as AbsentField", "SetupLine.Pool", whyShape(shapeLongID), func(l *SetupLine) { l.Pool = AbsentField })
	setupCase("the writer's provider as AbsentField", "SetupLine.WriterProvider", whyShape(shapeLongID), func(l *SetupLine) { l.WriterProvider = AbsentField })
	setupCase("providers with no pool", "SetupLine.ReaderProvider", whyPresent, func(l *SetupLine) { l.Pool = "" })
	setupCase("the writer's provider with no pool", "SetupLine.WriterProvider", whyPresent, func(l *SetupLine) { l.Pool, l.ReaderProvider = "", "" })
	setupCase("no reader's provider with a pool", "SetupLine.ReaderProvider", whyAbsent, func(l *SetupLine) { l.ReaderProvider = "" })
	setupCase("one provider for both roles", "SetupLine.WriterProvider", whyDuplicate, func(l *SetupLine) { l.WriterProvider = l.ReaderProvider })
	setupCase("a newline in an account", "SetupLine.NodeAccount", whyShape(shapeShortID), func(l *SetupLine) { l.NodeAccount += "\n" })
	setupCase("two accounts one", "SetupLine.WriterAccount", whyDuplicate, func(l *SetupLine) { l.WriterAccount = l.ReaderAccount })
	setupCase("no reader's account", "SetupLine.ReaderAccount", whyAbsent, func(l *SetupLine) { l.ReaderAccount = "" })
	coordsCase("no project", "DeviceCoordinates.Project", whyAbsent, func(c *DeviceCoordinates) { c.Project = "" })
	coordsCase("no number", "DeviceCoordinates.Number", whyAbsent, func(c *DeviceCoordinates) { c.Number = "" })
	coordsCase("no pool", "DeviceCoordinates.Pool", whyAbsent, func(c *DeviceCoordinates) { c.Pool = "" })
	coordsCase("no reader's account", "DeviceCoordinates.ReaderAccount", whyAbsent, func(c *DeviceCoordinates) { c.ReaderAccount = "" })
	coordsCase("no writer's account", "DeviceCoordinates.WriterAccount", whyAbsent, func(c *DeviceCoordinates) { c.WriterAccount = "" })
	coordsCase("no node account", "DeviceCoordinates.NodeAccount", whyAbsent, func(c *DeviceCoordinates) { c.NodeAccount = "" })
	coordsCase("no region", "DeviceCoordinates.Region", whyAbsent, func(c *DeviceCoordinates) { c.Region = "" })
	coordsCase("no cluster", "DeviceCoordinates.Cluster", whyAbsent, func(c *DeviceCoordinates) { c.Cluster = "" })
	coordsCase("a zone", "DeviceCoordinates.Region", whyShape(shapeRegion), func(c *DeviceCoordinates) { c.Region = "us-central1-a" })
	coordsCase("a space in the project", "DeviceCoordinates.Project", whyShape(shapeProject), func(c *DeviceCoordinates) { c.Project = "probe project" })
	coordsCase("a cluster's name ending with -", "DeviceCoordinates.Cluster", whyShape(shapeCluster), func(c *DeviceCoordinates) { c.Cluster += "-" })
	coordsCase("the cluster as AbsentField", "DeviceCoordinates.Cluster", whyShape(shapeCluster), func(c *DeviceCoordinates) { c.Cluster = AbsentField })
	coordsCase("two accounts one", "DeviceCoordinates.NodeAccount", whyDuplicate, func(c *DeviceCoordinates) { c.NodeAccount = c.WriterAccount })
	deviceCase("no reader's provider", "DeviceLine.ReaderProvider", whyAbsent, func(d *DeviceLine) { d.ReaderProvider = "" })
	deviceCase("the pool out of shape", "DeviceLine.Pool", whyShape(shapeLongID), func(d *DeviceLine) { d.Pool = strings.ToUpper(d.Pool) })
	deviceCase("the writer's provider as AbsentField", "DeviceLine.WriterProvider", whyShape(shapeLongID), func(d *DeviceLine) { d.WriterProvider = AbsentField })
	deviceCase("one provider for both roles", "DeviceLine.WriterProvider", whyDuplicate, func(d *DeviceLine) { d.WriterProvider = d.ReaderProvider })
	for _, c := range cases {
		line, err := c.line()
		if !errors.Is(err, ErrInput) || errors.Is(err, ErrLine) || line != "" {
			t.Errorf("%s: rendered %d bytes, refused as %s; want an ErrInput refusal alone", c.name, len(line), refusalOf(err))
			continue
		}
		if words := inputWords(c.field, c.why); err.Error() != words {
			t.Errorf("%s: the refusal (%d bytes) is not the fixed words %q", c.name, len(err.Error()), words)
		}
		quotesNothing(t, c.name, err.Error(), c.values...)
	}

	reader := s.device()
	reader.WriterProvider = ""
	for i, l := range []SetupLine{s.setup(), s.readerOnly(), s.noPool()} {
		line, err := l.Line()
		back, perr := ParseSetupLine(line)
		if err != nil || strings.Contains(line, "\n") || perr != nil || back != l {
			t.Errorf("setup line %d: rendered %d bytes (a newline: %v), %v; read back, %v, the fields that differ: %s",
				i, len(line), strings.Contains(line, "\n"), err, perr, lineDiff(back, l))
		}
	}
	if line, err := s.coordinates().Line(); err != nil {
		t.Error(err)
	} else if back, err := ParseDeviceCoordinates(line); err != nil || back != s.coordinates() || strings.Contains(line, "\n") {
		t.Errorf("coordinates: rendered %d bytes (a newline: %v); read back, %v, the fields that differ: %s",
			len(line), strings.Contains(line, "\n"), err, lineDiff(back, s.coordinates()))
	}
	for i, d := range []DeviceLine{s.device(), reader} {
		line, err := d.Line()
		back, perr := ParseDeviceLine(line)
		if err != nil || strings.Contains(line, "\n") || perr != nil || back != d {
			t.Errorf("device line %d: rendered %d bytes (a newline: %v), %v; read back, %v, the fields that differ: %s",
				i, len(line), strings.Contains(line, "\n"), err, perr, lineDiff(back, d))
		}
	}
	if !slices.Equal([]string{SetupLineTag, DeviceCoordinatesTag, DeviceLineTag}, []string{"s1", "c1", "d1"}) || AbsentField != "-" {
		t.Error("a tag or AbsentField changed: the Swift parser (FarSightCore's Setup/SetupLines.swift) reads them as they are")
	}
}

// lineCount is how many lines s holds, a last one with no newline included.
func lineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(s, "\n"), "\n") + 1
}

// setupLineFor is the setup line SetupLine gives for inst and dev with the
// number: dev's providers by role, no pool and no provider when inst has no
// pool.
func setupLineFor(inst Instance, dev Device, number string) SetupLine {
	l := SetupLine{Project: inst.Project, Number: number, Pool: inst.Pool, ReaderAccount: inst.ReaderAccount,
		WriterAccount: inst.WriterAccount, NodeAccount: inst.NodeAccount}
	for _, a := range dev.Roles {
		if a.Role == devicekey.Writer {
			l.WriterProvider = a.Provider
		} else {
			l.ReaderProvider = a.Provider
		}
	}
	return l
}

// The shell and Go agree: the setup line Setup (writer-capable and
// reader-only), InstancePart and GoogleMadeKey print when run under sh
// against the fake gcloud is the line SetupLine renders from the same
// values and the fake's number, and ParseSetupLine and CheckSetupLine read
// it back to them.
func TestSetupLinesAgreeWithTheShell(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	part := noPool(tb)
	for _, c := range []struct {
		block string
		inst  Instance
		dev   Device
		last  bool // the line is the block's last
	}{
		{"setup", tb.inst, tb.dev, true},
		{"setup-reader", tb.inst, tb.reader, true},
		{"part", part, Device{}, true},
		{"google-made-key", part, Device{}, false},
	} {
		t.Run(c.block, func(t *testing.T) {
			t.Parallel()
			f := gcloudtest.New(t, deletedModes[0].state(baseWorld(t, tb.inst.Project)))
			res := f.Run(tb.blocks[c.block].Text, "y")
			printed := setupLines(res.Stdout)
			if res.Code != 0 || len(printed) != 1 || (c.last && lastLine(res.Stdout) != printed[0]) {
				t.Fatalf("exit %d, %d setup lines (the last line one: %v), %d lines out and %d on stderr",
					res.Code, len(printed), len(printed) > 0 && lastLine(res.Stdout) == printed[0], lineCount(res.Stdout), lineCount(res.Stderr))
			}
			want := setupLineFor(c.inst, c.dev, testNumber)
			line, err := want.Line()
			if err != nil || printed[0] != line {
				t.Errorf("the shell printed a line other than Go renders: %s, %v", textDiff(printed[0], line), err)
			}
			if got, err := ParseSetupLine(printed[0] + "\n"); err != nil || got != want {
				t.Errorf("the printed line reads with %v; the fields that differ: %s", err, lineDiff(got, want))
			}
			drawn := want
			drawn.Number = ""
			if got, err := CheckSetupLine(printed[0]+"\n", drawn); err != nil || got.Number != testNumber {
				t.Errorf("checked against what was drawn: %v; the number read is the fake's: %v", err, got.Number == testNumber)
			}
		})
	}
}
