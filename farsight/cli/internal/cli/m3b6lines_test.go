package cli

// ADR 0024 M3b.6, from package cli: the Go vectors of the three lines
// (setupblock/lines.go). check.sh copies them, byte for byte, to the Swift
// client's Tests/FarSightCoreTests/Vectors/coordinates/, where
// SetupLinesTests holds FarSightCore's line parser (Setup/SetupLines.swift)
// to every entry (since ADR 0024 M3b.12). Since M3b.13 release.go is the
// one product file of this package that calls setupblock, for its teardown
// block; the files that import it are those setupblock/imports_test.go
// lists.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/setupblock"
)

// m3b6LineVector is one line of a vector file: its name, the kind of line it is
// read as, its text, the values a check holds it to (Want, a check's only:
// CheckSetupLine's drawn values, or CheckDeviceLine's pool alone), and
// either the values read or the refusal's line, field and reason, never its
// words.
type m3b6LineVector struct {
	Name    string            `json:"name"`
	Kind    string            `json:"kind"`
	Text    string            `json:"text"`
	Want    map[string]string `json:"want,omitempty"`
	Values  map[string]string `json:"values,omitempty"`
	Refused *m3b6Refusal      `json:"refused,omitempty"`
}

// m3b6Refusal is a LineError's three fields.
type m3b6Refusal struct {
	Line   string `json:"line"`
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

// m3b6Fixed is a fixed ID: p, then zeros to n characters.
func m3b6Fixed(p string, n int) string { return p + strings.Repeat("0", n-len(p)) }

// The vectors' values: fixed, never drawn, so the file is the same on every
// run.
var (
	m3b6Setup = setupblock.SetupLine{
		Project: "vector-project-1", Number: "123456789012", Pool: m3b6Fixed("pool", 32),
		ReaderProvider: m3b6Fixed("readerprovider", 32), WriterProvider: m3b6Fixed("writerprovider", 32),
		ReaderAccount: m3b6Fixed("readeraccount", 30), WriterAccount: m3b6Fixed("writeraccount", 30), NodeAccount: m3b6Fixed("nodeaccount", 30),
	}
	m3b6Region  = "europe-west4"
	m3b6Cluster = "farcast-vector"
)

// m3b6SetupValues are l's values by their LineError field names, "" for absent.
func m3b6SetupValues(l setupblock.SetupLine) map[string]string {
	return map[string]string{
		setupblock.FieldProject: l.Project, setupblock.FieldNumber: l.Number, setupblock.FieldPool: l.Pool,
		setupblock.FieldReaderProvider: l.ReaderProvider, setupblock.FieldWriterProvider: l.WriterProvider,
		setupblock.FieldReaderAccount: l.ReaderAccount, setupblock.FieldWriterAccount: l.WriterAccount, setupblock.FieldNodeAccount: l.NodeAccount,
	}
}

// m3b6CoordinatesValues are c's values by their field names.
func m3b6CoordinatesValues(c setupblock.DeviceCoordinates) map[string]string {
	return map[string]string{
		setupblock.FieldProject: c.Project, setupblock.FieldNumber: c.Number, setupblock.FieldPool: c.Pool,
		setupblock.FieldReaderAccount: c.ReaderAccount, setupblock.FieldWriterAccount: c.WriterAccount, setupblock.FieldNodeAccount: c.NodeAccount,
		setupblock.FieldRegion: c.Region, setupblock.FieldCluster: c.Cluster,
	}
}

// m3b6DeviceValues are d's values by their field names.
func m3b6DeviceValues(d setupblock.DeviceLine) map[string]string {
	return map[string]string{setupblock.FieldPool: d.Pool, setupblock.FieldReaderProvider: d.ReaderProvider, setupblock.FieldWriterProvider: d.WriterProvider}
}

// m3b6EveryRefusalIsAVector holds the refused vectors to every refusal
// the parsers and checks of setupblock/lines.go give, by line, field and
// reason, and to nothing else.
func m3b6EveryRefusalIsAVector(t *testing.T, parse, check []m3b6LineVector) {
	t.Helper()
	const (
		su, co, de                     = setupblock.LineSetup, setupblock.LineDeviceCoordinates, setupblock.LineDevice
		shape, count, absent, present  = setupblock.ReasonShape, setupblock.ReasonCount, setupblock.ReasonAbsent, setupblock.ReasonPresent
		duplicate, mismatch, otherLine = setupblock.ReasonDuplicate, setupblock.ReasonMismatch, setupblock.ReasonOtherLine
	)
	key := func(line, field, reason string) string { return line + "/" + field + "/" + reason }
	wantParse := map[string]bool{}
	for _, k := range []string{su, co, de} {
		for _, r := range [][2]string{
			{setupblock.FieldLine, absent}, {setupblock.FieldLine, shape}, {setupblock.FieldFields, shape},
			{setupblock.FieldFields, count}, {setupblock.FieldTag, shape}, {setupblock.FieldTag, otherLine},
		} {
			wantParse[key(k, r[0], r[1])] = true
		}
	}
	for _, f := range []string{setupblock.FieldProject, setupblock.FieldNumber, setupblock.FieldPool, setupblock.FieldReaderProvider,
		setupblock.FieldWriterProvider, setupblock.FieldReaderAccount, setupblock.FieldWriterAccount, setupblock.FieldNodeAccount} {
		wantParse[key(su, f, shape)] = true
	}
	for _, f := range []string{setupblock.FieldProject, setupblock.FieldNumber, setupblock.FieldReaderProvider,
		setupblock.FieldReaderAccount, setupblock.FieldWriterAccount, setupblock.FieldNodeAccount} {
		wantParse[key(su, f, absent)] = true
	}
	wantParse[key(su, setupblock.FieldReaderProvider, present)] = true
	wantParse[key(su, setupblock.FieldWriterProvider, present)] = true
	for _, f := range []string{setupblock.FieldWriterProvider, setupblock.FieldWriterAccount, setupblock.FieldNodeAccount} {
		wantParse[key(su, f, duplicate)] = true
	}
	for _, f := range []string{setupblock.FieldProject, setupblock.FieldNumber, setupblock.FieldPool, setupblock.FieldReaderAccount,
		setupblock.FieldWriterAccount, setupblock.FieldNodeAccount, setupblock.FieldRegion, setupblock.FieldCluster} {
		wantParse[key(co, f, shape)] = true
		wantParse[key(co, f, absent)] = true
	}
	wantParse[key(co, setupblock.FieldWriterAccount, duplicate)] = true
	wantParse[key(co, setupblock.FieldNodeAccount, duplicate)] = true
	for _, f := range []string{setupblock.FieldPool, setupblock.FieldReaderProvider, setupblock.FieldWriterProvider} {
		wantParse[key(de, f, shape)] = true
	}
	wantParse[key(de, setupblock.FieldPool, absent)] = true
	wantParse[key(de, setupblock.FieldReaderProvider, absent)] = true
	wantParse[key(de, setupblock.FieldWriterProvider, duplicate)] = true

	wantCheck := map[string]bool{key(de, setupblock.FieldPool, mismatch): true}
	for _, f := range []string{setupblock.FieldProject, setupblock.FieldPool, setupblock.FieldReaderProvider,
		setupblock.FieldWriterProvider, setupblock.FieldReaderAccount, setupblock.FieldWriterAccount, setupblock.FieldNodeAccount} {
		wantCheck[key(su, f, mismatch)] = true
	}

	for _, c := range []struct {
		what    string
		vectors []m3b6LineVector
		want    map[string]bool
	}{{"parse", parse, wantParse}, {"check", check, wantCheck}} {
		got := map[string]bool{}
		for _, v := range c.vectors {
			if v.Refused != nil {
				got[key(v.Refused.Line, v.Refused.Field, v.Refused.Reason)] = true
			}
		}
		for k := range c.want {
			if !got[k] {
				t.Errorf("no %s vector is refused as %s", c.what, k)
			}
		}
		if c.what == "parse" {
			for k := range got {
				if !c.want[k] {
					t.Errorf("a %s vector is refused as %s, which this list does not name", c.what, k)
				}
			}
		}
	}
}

// m3b6FieldsDiffer names, by position from 0 (the tag), the space-separated
// fields in which two lines differ, and never their values: "none" when
// they hold the same fields.
func m3b6FieldsDiffer(a, b string) string {
	fa, fb := strings.Split(a, " "), strings.Split(b, " ")
	var at []string
	for i := range max(len(fa), len(fb)) {
		if i >= len(fa) || i >= len(fb) || fa[i] != fb[i] {
			at = append(at, fmt.Sprint(i))
		}
	}
	if len(at) == 0 {
		return "none"
	}
	return strings.Join(at, ", ")
}

// m3b6VectorDiff names where got differs from want, two vectors of one
// name, never by a value, since no test failure message quotes one: the
// kind and the text by name, each key of Want and Values whose value
// differs, and the refusal by its line, field and reason, which are a
// closed set's codes.
func m3b6VectorDiff(got, want m3b6LineVector) string {
	var d []string
	if got.Kind != want.Kind {
		d = append(d, "kind")
	}
	if got.Text != want.Text {
		d = append(d, "text")
	}
	for _, m := range []struct {
		name      string
		got, want map[string]string
	}{{"want", got.Want, want.Want}, {"values", got.Values, want.Values}} {
		if (m.got == nil) != (m.want == nil) {
			d = append(d, fmt.Sprintf("%s (present: %v against %v)", m.name, m.got != nil, m.want != nil))
			continue
		}
		keys := slices.Collect(maps.Keys(m.got))
		for k := range m.want {
			if _, ok := m.got[k]; !ok {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			g, gok := m.got[k]
			w, wok := m.want[k]
			if g != w || gok != wok {
				d = append(d, m.name+"."+k)
			}
		}
	}
	switch {
	case (got.Refused == nil) != (want.Refused == nil):
		d = append(d, fmt.Sprintf("refused (%v against %v)", got.Refused != nil, want.Refused != nil))
	case got.Refused != nil && *got.Refused != *want.Refused:
		d = append(d, fmt.Sprintf("refused as %s/%s/%s against %s/%s/%s", got.Refused.Line, got.Refused.Field, got.Refused.Reason,
			want.Refused.Line, want.Refused.Field, want.Refused.Reason))
	}
	if len(d) == 0 {
		return "nothing named"
	}
	return strings.Join(d, ", ")
}

// m3b6Line is the text of fields joined by single spaces.
func m3b6Line(fields ...string) string { return strings.Join(fields, " ") }

// m3b6With is line with its i-th field (the tag is 0) replaced by v.
func m3b6With(line string, i int, v string) string {
	f := strings.Split(line, " ")
	f[i] = v
	return strings.Join(f, " ")
}

// TestM3b6LineVectors writes testdata/coordinates/lines.json: each kind of
// line read, accepted and refused, the setup line checked against what was
// drawn, and the device line against the instance's pool, each with what
// setupblock gives for it, which this test also holds to what each vector
// says it is: the values for an accepted line, the line, field and reason of
// a refusal.
func TestM3b6LineVectors(t *testing.T) {
	s := m3b6Setup
	r := s
	r.WriterProvider = ""
	p := s
	p.Pool, p.ReaderProvider, p.WriterProvider = "", "", ""
	const a = setupblock.AbsentField
	setup := m3b6Line(setupblock.SetupLineTag, s.Project, s.Number, s.Pool, s.ReaderProvider, s.WriterProvider, s.ReaderAccount, s.WriterAccount, s.NodeAccount)
	reader := m3b6Line(setupblock.SetupLineTag, s.Project, s.Number, s.Pool, s.ReaderProvider, a, s.ReaderAccount, s.WriterAccount, s.NodeAccount)
	part := m3b6Line(setupblock.SetupLineTag, s.Project, s.Number, a, a, a, s.ReaderAccount, s.WriterAccount, s.NodeAccount)
	c := setupblock.DeviceCoordinates{Project: s.Project, Number: s.Number, Pool: s.Pool, ReaderAccount: s.ReaderAccount,
		WriterAccount: s.WriterAccount, NodeAccount: s.NodeAccount, Region: m3b6Region, Cluster: m3b6Cluster}
	coords := m3b6Line(setupblock.DeviceCoordinatesTag, c.Project, c.Number, c.Pool, c.ReaderAccount, c.WriterAccount, c.NodeAccount, c.Region, c.Cluster)
	longest := c
	longest.Region = strings.Repeat("a", 20) + "-" + strings.Repeat("b", 17) + "12" // 40 characters, the longest
	longestCluster := c
	longestCluster.Cluster = "a" + strings.Repeat("b-", 19) + "c" // 40 characters, the longest
	shortestCluster := c
	shortestCluster.Cluster = "a" // 1 character, the shortest
	// The setup line's bounds: a number with a leading 0 (config's shape,
	// ^[0-9]{1,20}$), and a project of 30 characters.
	zero, project30 := s, s
	zero.Number = "0123456789"
	project30.Project = "a" + strings.Repeat("b", 28) + "c"
	d := setupblock.DeviceLine{Pool: s.Pool, ReaderProvider: s.ReaderProvider, WriterProvider: s.WriterProvider}
	dr := d
	dr.WriterProvider = ""
	device := m3b6Line(setupblock.DeviceLineTag, d.Pool, d.ReaderProvider, d.WriterProvider)
	deviceReader := m3b6Line(setupblock.DeviceLineTag, d.Pool, d.ReaderProvider, a)
	other := m3b6Fixed("otherid", 32)

	const (
		su, co, de = setupblock.LineSetup, setupblock.LineDeviceCoordinates, setupblock.LineDevice
	)
	refused := func(line, field, reason string) *m3b6Refusal {
		return &m3b6Refusal{Line: line, Field: field, Reason: reason}
	}
	parse := []m3b6LineVector{
		{Name: "setup", Kind: su, Text: setup, Values: m3b6SetupValues(s)},
		{Name: "setup_newline", Kind: su, Text: setup + "\n", Values: m3b6SetupValues(s)},
		{Name: "setup_reader_only", Kind: su, Text: reader, Values: m3b6SetupValues(r)},
		{Name: "setup_no_pool", Kind: su, Text: part, Values: m3b6SetupValues(p)},
		{Name: "setup_leading_zero_number", Kind: su, Text: m3b6With(setup, 2, zero.Number), Values: m3b6SetupValues(zero)},
		{Name: "setup_project_30", Kind: su, Text: m3b6With(setup, 1, project30.Project), Values: m3b6SetupValues(project30)},
		{Name: "coordinates", Kind: co, Text: coords, Values: m3b6CoordinatesValues(c)},
		{Name: "coordinates_longest_region", Kind: co, Text: m3b6With(coords, 7, longest.Region), Values: m3b6CoordinatesValues(longest)},
		{Name: "coordinates_longest_cluster", Kind: co, Text: m3b6With(coords, 8, longestCluster.Cluster), Values: m3b6CoordinatesValues(longestCluster)},
		{Name: "coordinates_one_character_cluster", Kind: co, Text: m3b6With(coords, 8, shortestCluster.Cluster), Values: m3b6CoordinatesValues(shortestCluster)},
		{Name: "device", Kind: de, Text: device, Values: m3b6DeviceValues(d)},
		{Name: "device_reader_only", Kind: de, Text: deviceReader + "\n", Values: m3b6DeviceValues(dr)},

		{Name: "setup_empty", Kind: su, Text: "", Refused: refused(su, setupblock.FieldLine, setupblock.ReasonAbsent)},
		{Name: "setup_newline_alone", Kind: su, Text: "\n", Refused: refused(su, setupblock.FieldLine, setupblock.ReasonAbsent)},
		{Name: "setup_two_newlines", Kind: su, Text: setup + "\n\n", Refused: refused(su, setupblock.FieldLine, setupblock.ReasonShape)},
		{Name: "setup_cr_lf", Kind: su, Text: setup + "\r\n", Refused: refused(su, setupblock.FieldLine, setupblock.ReasonShape)},
		{Name: "setup_tab", Kind: su, Text: strings.Replace(setup, " ", "\t", 1), Refused: refused(su, setupblock.FieldLine, setupblock.ReasonShape)},
		{Name: "setup_second_line", Kind: su, Text: setup + "\n" + setup, Refused: refused(su, setupblock.FieldLine, setupblock.ReasonShape)},
		{Name: "setup_outside_ascii", Kind: su, Text: m3b6With(setup, 1, s.Project+"é"), Refused: refused(su, setupblock.FieldLine, setupblock.ReasonShape)},
		{Name: "setup_nul", Kind: su, Text: setup + "\x00", Refused: refused(su, setupblock.FieldLine, setupblock.ReasonShape)},
		{Name: "setup_del", Kind: su, Text: m3b6With(setup, 1, s.Project+"\x7f"), Refused: refused(su, setupblock.FieldLine, setupblock.ReasonShape)},
		{Name: "setup_leading_space", Kind: su, Text: " " + setup, Refused: refused(su, setupblock.FieldFields, setupblock.ReasonShape)},
		{Name: "setup_trailing_space", Kind: su, Text: setup + " ", Refused: refused(su, setupblock.FieldFields, setupblock.ReasonShape)},
		{Name: "setup_doubled_space", Kind: su, Text: strings.Replace(setup, " ", "  ", 2), Refused: refused(su, setupblock.FieldFields, setupblock.ReasonShape)},
		{Name: "setup_unknown_tag", Kind: su, Text: m3b6With(setup, 0, "s2"), Refused: refused(su, setupblock.FieldTag, setupblock.ReasonShape)},
		{Name: "setup_given_a_device_line", Kind: su, Text: device, Refused: refused(su, setupblock.FieldTag, setupblock.ReasonOtherLine)},
		{Name: "setup_given_coordinates", Kind: su, Text: coords, Refused: refused(su, setupblock.FieldTag, setupblock.ReasonOtherLine)},
		{Name: "setup_too_few_fields", Kind: su, Text: setup[:strings.LastIndex(setup, " ")], Refused: refused(su, setupblock.FieldFields, setupblock.ReasonCount)},
		{Name: "setup_too_many_fields", Kind: su, Text: setup + " " + other, Refused: refused(su, setupblock.FieldFields, setupblock.ReasonCount)},
		{Name: "setup_project_shape", Kind: su, Text: m3b6With(setup, 1, "Vector-Project-1"), Refused: refused(su, setupblock.FieldProject, setupblock.ReasonShape)},
		{Name: "setup_project_31", Kind: su, Text: m3b6With(setup, 1, project30.Project+"d"), Refused: refused(su, setupblock.FieldProject, setupblock.ReasonShape)},
		{Name: "setup_unit_separator_in_a_field", Kind: su, Text: m3b6With(setup, 1, s.Project+"\x1f"), Refused: refused(su, setupblock.FieldLine, setupblock.ReasonShape)},
		{Name: "setup_tilde_in_the_project", Kind: su, Text: m3b6With(setup, 1, s.Project+"~"), Refused: refused(su, setupblock.FieldProject, setupblock.ReasonShape)},
		{Name: "setup_project_absent", Kind: su, Text: m3b6With(setup, 1, a), Refused: refused(su, setupblock.FieldProject, setupblock.ReasonAbsent)},
		{Name: "setup_number_shape", Kind: su, Text: m3b6With(setup, 2, "123456789012345678901"), Refused: refused(su, setupblock.FieldNumber, setupblock.ReasonShape)},
		{Name: "setup_number_absent", Kind: su, Text: m3b6With(setup, 2, a), Refused: refused(su, setupblock.FieldNumber, setupblock.ReasonAbsent)},
		{Name: "setup_pool_shape", Kind: su, Text: m3b6With(setup, 3, s.Pool[:31]), Refused: refused(su, setupblock.FieldPool, setupblock.ReasonShape)},
		{Name: "setup_reader_provider_shape", Kind: su, Text: m3b6With(setup, 4, strings.ToUpper(s.ReaderProvider)), Refused: refused(su, setupblock.FieldReaderProvider, setupblock.ReasonShape)},
		{Name: "setup_writer_provider_shape", Kind: su, Text: m3b6With(setup, 5, s.WriterProvider[:31]+"-"), Refused: refused(su, setupblock.FieldWriterProvider, setupblock.ReasonShape)},
		{Name: "setup_reader_account_shape", Kind: su, Text: m3b6With(setup, 6, s.ReaderAccount+"0"), Refused: refused(su, setupblock.FieldReaderAccount, setupblock.ReasonShape)},
		{Name: "setup_writer_account_shape", Kind: su, Text: m3b6With(setup, 7, "9"+s.WriterAccount[1:]), Refused: refused(su, setupblock.FieldWriterAccount, setupblock.ReasonShape)},
		{Name: "setup_node_account_shape", Kind: su, Text: m3b6With(setup, 8, strings.ToUpper(s.NodeAccount)), Refused: refused(su, setupblock.FieldNodeAccount, setupblock.ReasonShape)},
		{Name: "setup_reader_account_absent", Kind: su, Text: m3b6With(setup, 6, a), Refused: refused(su, setupblock.FieldReaderAccount, setupblock.ReasonAbsent)},
		{Name: "setup_writer_account_absent", Kind: su, Text: m3b6With(setup, 7, a), Refused: refused(su, setupblock.FieldWriterAccount, setupblock.ReasonAbsent)},
		{Name: "setup_node_account_absent", Kind: su, Text: m3b6With(setup, 8, a), Refused: refused(su, setupblock.FieldNodeAccount, setupblock.ReasonAbsent)},
		{Name: "setup_no_pool_two_providers", Kind: su, Text: m3b6With(setup, 3, a), Refused: refused(su, setupblock.FieldReaderProvider, setupblock.ReasonPresent)},
		{Name: "setup_no_pool_reader_provider", Kind: su, Text: m3b6With(reader, 3, a), Refused: refused(su, setupblock.FieldReaderProvider, setupblock.ReasonPresent)},
		{Name: "setup_no_pool_writer_provider", Kind: su, Text: m3b6With(part, 5, s.WriterProvider), Refused: refused(su, setupblock.FieldWriterProvider, setupblock.ReasonPresent)},
		{Name: "setup_pool_writer_provider_alone", Kind: su, Text: m3b6With(setup, 4, a), Refused: refused(su, setupblock.FieldReaderProvider, setupblock.ReasonAbsent)},
		{Name: "setup_pool_no_provider", Kind: su, Text: m3b6With(reader, 4, a), Refused: refused(su, setupblock.FieldReaderProvider, setupblock.ReasonAbsent)},
		{Name: "setup_one_provider_two_roles", Kind: su, Text: m3b6With(setup, 5, s.ReaderProvider), Refused: refused(su, setupblock.FieldWriterProvider, setupblock.ReasonDuplicate)},
		{Name: "setup_writer_account_the_readers", Kind: su, Text: m3b6With(setup, 7, s.ReaderAccount), Refused: refused(su, setupblock.FieldWriterAccount, setupblock.ReasonDuplicate)},
		{Name: "setup_node_account_the_writers", Kind: su, Text: m3b6With(setup, 8, s.WriterAccount), Refused: refused(su, setupblock.FieldNodeAccount, setupblock.ReasonDuplicate)},
		{Name: "setup_node_account_the_readers", Kind: su, Text: m3b6With(setup, 8, s.ReaderAccount), Refused: refused(su, setupblock.FieldNodeAccount, setupblock.ReasonDuplicate)},

		{Name: "coordinates_given_a_setup_line", Kind: co, Text: setup, Refused: refused(co, setupblock.FieldTag, setupblock.ReasonOtherLine)},
		{Name: "coordinates_too_many_fields", Kind: co, Text: coords + " " + other, Refused: refused(co, setupblock.FieldFields, setupblock.ReasonCount)},
		{Name: "coordinates_too_few_fields", Kind: co, Text: coords[:strings.LastIndex(coords, " ")], Refused: refused(co, setupblock.FieldFields, setupblock.ReasonCount)},
		{Name: "coordinates_project_31", Kind: co, Text: m3b6With(coords, 1, project30.Project+"d"), Refused: refused(co, setupblock.FieldProject, setupblock.ReasonShape)},
		{Name: "coordinates_project_shape", Kind: co, Text: m3b6With(coords, 1, "Vector-Project-1"), Refused: refused(co, setupblock.FieldProject, setupblock.ReasonShape)},
		{Name: "coordinates_number_shape", Kind: co, Text: m3b6With(coords, 2, "123456789012345678901"), Refused: refused(co, setupblock.FieldNumber, setupblock.ReasonShape)},
		{Name: "coordinates_pool_shape", Kind: co, Text: m3b6With(coords, 3, s.Pool[:31]), Refused: refused(co, setupblock.FieldPool, setupblock.ReasonShape)},
		{Name: "coordinates_reader_account_shape", Kind: co, Text: m3b6With(coords, 4, s.ReaderAccount+"0"), Refused: refused(co, setupblock.FieldReaderAccount, setupblock.ReasonShape)},
		{Name: "coordinates_writer_account_shape", Kind: co, Text: m3b6With(coords, 5, "9"+s.WriterAccount[1:]), Refused: refused(co, setupblock.FieldWriterAccount, setupblock.ReasonShape)},
		{Name: "coordinates_node_account_shape", Kind: co, Text: m3b6With(coords, 6, strings.ToUpper(s.NodeAccount)), Refused: refused(co, setupblock.FieldNodeAccount, setupblock.ReasonShape)},
		{Name: "coordinates_zone", Kind: co, Text: m3b6With(coords, 7, "us-central1-a"), Refused: refused(co, setupblock.FieldRegion, setupblock.ReasonShape)},
		{Name: "coordinates_region_too_long", Kind: co, Text: m3b6With(coords, 7, longest.Region[:20]+"b"+longest.Region[20:]), Refused: refused(co, setupblock.FieldRegion, setupblock.ReasonShape)},
		{Name: "coordinates_digit_before_a_region", Kind: co, Text: m3b6With(coords, 7, "9us-central1"), Refused: refused(co, setupblock.FieldRegion, setupblock.ReasonShape)},
		{Name: "coordinates_underscore_before_a_region", Kind: co, Text: m3b6With(coords, 7, "_us-central1"), Refused: refused(co, setupblock.FieldRegion, setupblock.ReasonShape)},
		{Name: "coordinates_cluster_41", Kind: co, Text: m3b6With(coords, 8, longestCluster.Cluster+"d"), Refused: refused(co, setupblock.FieldCluster, setupblock.ReasonShape)},
		{Name: "coordinates_cluster_ending_with_dash", Kind: co, Text: m3b6With(coords, 8, m3b6Cluster+"-"), Refused: refused(co, setupblock.FieldCluster, setupblock.ReasonShape)},
		{Name: "coordinates_cluster_starting_with_a_digit", Kind: co, Text: m3b6With(coords, 8, "9"+m3b6Cluster), Refused: refused(co, setupblock.FieldCluster, setupblock.ReasonShape)},
		{Name: "coordinates_cluster_in_capitals", Kind: co, Text: m3b6With(coords, 8, strings.ToUpper(m3b6Cluster)), Refused: refused(co, setupblock.FieldCluster, setupblock.ReasonShape)},
		{Name: "coordinates_cluster_with_an_underscore", Kind: co, Text: m3b6With(coords, 8, strings.ReplaceAll(m3b6Cluster, "-", "_")), Refused: refused(co, setupblock.FieldCluster, setupblock.ReasonShape)},
		{Name: "coordinates_cluster_with_a_dot", Kind: co, Text: m3b6With(coords, 8, strings.ReplaceAll(m3b6Cluster, "-", ".")), Refused: refused(co, setupblock.FieldCluster, setupblock.ReasonShape)},
		{Name: "coordinates_project_absent", Kind: co, Text: m3b6With(coords, 1, a), Refused: refused(co, setupblock.FieldProject, setupblock.ReasonAbsent)},
		{Name: "coordinates_number_absent", Kind: co, Text: m3b6With(coords, 2, a), Refused: refused(co, setupblock.FieldNumber, setupblock.ReasonAbsent)},
		{Name: "coordinates_pool_absent", Kind: co, Text: m3b6With(coords, 3, a), Refused: refused(co, setupblock.FieldPool, setupblock.ReasonAbsent)},
		{Name: "coordinates_reader_account_absent", Kind: co, Text: m3b6With(coords, 4, a), Refused: refused(co, setupblock.FieldReaderAccount, setupblock.ReasonAbsent)},
		{Name: "coordinates_writer_account_absent", Kind: co, Text: m3b6With(coords, 5, a), Refused: refused(co, setupblock.FieldWriterAccount, setupblock.ReasonAbsent)},
		{Name: "coordinates_node_account_absent", Kind: co, Text: m3b6With(coords, 6, a), Refused: refused(co, setupblock.FieldNodeAccount, setupblock.ReasonAbsent)},
		{Name: "coordinates_region_absent", Kind: co, Text: m3b6With(coords, 7, a), Refused: refused(co, setupblock.FieldRegion, setupblock.ReasonAbsent)},
		{Name: "coordinates_cluster_absent", Kind: co, Text: m3b6With(coords, 8, a), Refused: refused(co, setupblock.FieldCluster, setupblock.ReasonAbsent)},
		{Name: "coordinates_writer_account_the_readers", Kind: co, Text: m3b6With(coords, 5, s.ReaderAccount), Refused: refused(co, setupblock.FieldWriterAccount, setupblock.ReasonDuplicate)},
		{Name: "coordinates_node_account_the_readers", Kind: co, Text: m3b6With(coords, 6, s.ReaderAccount), Refused: refused(co, setupblock.FieldNodeAccount, setupblock.ReasonDuplicate)},
		{Name: "coordinates_node_account_the_writers", Kind: co, Text: m3b6With(coords, 6, s.WriterAccount), Refused: refused(co, setupblock.FieldNodeAccount, setupblock.ReasonDuplicate)},

		{Name: "device_given_coordinates", Kind: de, Text: coords, Refused: refused(de, setupblock.FieldTag, setupblock.ReasonOtherLine)},
		{Name: "device_too_few_fields", Kind: de, Text: device[:strings.LastIndex(device, " ")], Refused: refused(de, setupblock.FieldFields, setupblock.ReasonCount)},
		{Name: "device_too_many_fields", Kind: de, Text: device + " " + other, Refused: refused(de, setupblock.FieldFields, setupblock.ReasonCount)},
		{Name: "device_pool_shape", Kind: de, Text: m3b6With(device, 1, s.Pool+"0"), Refused: refused(de, setupblock.FieldPool, setupblock.ReasonShape)},
		{Name: "device_reader_provider_shape", Kind: de, Text: m3b6With(device, 2, strings.ToUpper(d.ReaderProvider)), Refused: refused(de, setupblock.FieldReaderProvider, setupblock.ReasonShape)},
		{Name: "device_writer_provider_shape", Kind: de, Text: m3b6With(device, 3, d.WriterProvider[:31]+"-"), Refused: refused(de, setupblock.FieldWriterProvider, setupblock.ReasonShape)},
		{Name: "device_pool_absent", Kind: de, Text: m3b6With(device, 1, a), Refused: refused(de, setupblock.FieldPool, setupblock.ReasonAbsent)},
		{Name: "device_reader_provider_absent", Kind: de, Text: m3b6With(device, 2, a), Refused: refused(de, setupblock.FieldReaderProvider, setupblock.ReasonAbsent)},
		{Name: "device_one_provider_two_roles", Kind: de, Text: m3b6With(device, 3, d.ReaderProvider), Refused: refused(de, setupblock.FieldWriterProvider, setupblock.ReasonDuplicate)},
	}
	// The device-coordinates line and the device line, each refused as the
	// setup line is when empty, for a byte outside 0x20 to 0x7e, a second
	// line, its tag and its separators, one vector each, so a copy that reads
	// the setup line alone this way fails them.
	for _, k := range []struct{ prefix, kind, line, unknown, capitals string }{
		{"coordinates", co, coords, "c2", "C1"},
		{"device", de, device, "d2", "D1"},
	} {
		second := strings.Split(k.line, " ")[2]
		first := strings.Split(k.line, " ")[1]
		for _, r := range []struct{ name, text, field, reason string }{
			{"empty", "", setupblock.FieldLine, setupblock.ReasonAbsent},
			{"cr_lf", k.line + "\r\n", setupblock.FieldLine, setupblock.ReasonShape},
			{"lone_cr", m3b6With(k.line, 2, "\r"+second), setupblock.FieldLine, setupblock.ReasonShape},
			{"tab", strings.Replace(k.line, " ", "\t", 1), setupblock.FieldLine, setupblock.ReasonShape},
			{"nul", k.line + "\x00", setupblock.FieldLine, setupblock.ReasonShape},
			{"del", m3b6With(k.line, 1, first+"\x7f"), setupblock.FieldLine, setupblock.ReasonShape},
			{"unit_separator", m3b6With(k.line, 1, first+"\x1f"), setupblock.FieldLine, setupblock.ReasonShape},
			{"second_line", k.line + "\n" + k.line, setupblock.FieldLine, setupblock.ReasonShape},
			{"unknown_tag", m3b6With(k.line, 0, k.unknown), setupblock.FieldTag, setupblock.ReasonShape},
			{"tag_in_capitals", m3b6With(k.line, 0, k.capitals), setupblock.FieldTag, setupblock.ReasonShape},
			{"leading_space", " " + k.line, setupblock.FieldFields, setupblock.ReasonShape},
			{"trailing_space", k.line + " ", setupblock.FieldFields, setupblock.ReasonShape},
			{"doubled_space", strings.Replace(k.line, " ", "  ", 1), setupblock.FieldFields, setupblock.ReasonShape},
		} {
			parse = append(parse, m3b6LineVector{Name: k.prefix + "_" + r.name, Kind: k.kind, Text: r.text, Refused: refused(k.kind, r.field, r.reason)})
		}
	}

	drawn := func(l setupblock.SetupLine) setupblock.SetupLine { l.Number = ""; return l }
	edit := func(l setupblock.SetupLine, f func(*setupblock.SetupLine)) setupblock.SetupLine {
		f(&l)
		return l
	}
	checks := []struct {
		vector m3b6LineVector
		want   setupblock.SetupLine
	}{
		{m3b6LineVector{Name: "check_setup", Kind: su, Text: setup + "\n", Values: m3b6SetupValues(s)}, drawn(s)},
		{m3b6LineVector{Name: "check_reader_only", Kind: su, Text: reader, Values: m3b6SetupValues(r)}, drawn(r)},
		{m3b6LineVector{Name: "check_no_pool", Kind: su, Text: part, Values: m3b6SetupValues(p)}, drawn(p)},
		{m3b6LineVector{Name: "check_another_project", Kind: su, Text: setup, Refused: refused(su, setupblock.FieldProject, setupblock.ReasonMismatch)},
			edit(drawn(s), func(l *setupblock.SetupLine) { l.Project = "other-project-2" })},
		{m3b6LineVector{Name: "check_another_pool", Kind: su, Text: setup, Refused: refused(su, setupblock.FieldPool, setupblock.ReasonMismatch)},
			edit(drawn(s), func(l *setupblock.SetupLine) { l.Pool = other })},
		{m3b6LineVector{Name: "check_another_reader_provider", Kind: su, Text: setup, Refused: refused(su, setupblock.FieldReaderProvider, setupblock.ReasonMismatch)},
			edit(drawn(s), func(l *setupblock.SetupLine) { l.ReaderProvider = other })},
		{m3b6LineVector{Name: "check_a_writer_provider_for_a_reader_only_setup", Kind: su, Text: setup, Refused: refused(su, setupblock.FieldWriterProvider, setupblock.ReasonMismatch)},
			drawn(r)},
		{m3b6LineVector{Name: "check_no_writer_provider_for_a_writer_capable_setup", Kind: su, Text: reader, Refused: refused(su, setupblock.FieldWriterProvider, setupblock.ReasonMismatch)},
			drawn(s)},
		{m3b6LineVector{Name: "check_a_pool_for_a_setup_with_none", Kind: su, Text: setup, Refused: refused(su, setupblock.FieldPool, setupblock.ReasonMismatch)},
			drawn(p)},
		{m3b6LineVector{Name: "check_another_reader_account", Kind: su, Text: setup, Refused: refused(su, setupblock.FieldReaderAccount, setupblock.ReasonMismatch)},
			edit(drawn(s), func(l *setupblock.SetupLine) { l.ReaderAccount = m3b6Fixed("otheraccount", 30) })},
		{m3b6LineVector{Name: "check_another_writer_account", Kind: su, Text: setup, Refused: refused(su, setupblock.FieldWriterAccount, setupblock.ReasonMismatch)},
			edit(drawn(s), func(l *setupblock.SetupLine) { l.WriterAccount = m3b6Fixed("otheraccount", 30) })},
		{m3b6LineVector{Name: "check_another_node_account", Kind: su, Text: setup, Refused: refused(su, setupblock.FieldNodeAccount, setupblock.ReasonMismatch)},
			edit(drawn(s), func(l *setupblock.SetupLine) { l.NodeAccount = m3b6Fixed("otheraccount", 30) })},
		{m3b6LineVector{Name: "check_the_line_refused_first", Kind: su, Text: setup + "\r\n", Refused: refused(su, setupblock.FieldLine, setupblock.ReasonShape)},
			drawn(s)},
	}
	// deviceChecks are device lines checked against a pool, the instance's
	// or another's: Want holds the pool alone.
	deviceChecks := []struct {
		vector m3b6LineVector
		pool   string
	}{
		{m3b6LineVector{Name: "check_device", Kind: de, Text: device, Values: m3b6DeviceValues(d)}, d.Pool},
		{m3b6LineVector{Name: "check_device_reader_only", Kind: de, Text: deviceReader + "\n", Values: m3b6DeviceValues(dr)}, d.Pool},
		{m3b6LineVector{Name: "check_device_another_pool", Kind: de, Text: device, Refused: refused(de, setupblock.FieldPool, setupblock.ReasonMismatch)}, other},
	}

	// got is what setupblock gives for a text: its values, or its refusal.
	got := func(name string, values map[string]string, err error) (map[string]string, *m3b6Refusal) {
		if err == nil {
			return values, nil
		}
		var le *setupblock.LineError
		if !errors.As(err, &le) || !errors.Is(err, setupblock.ErrLine) {
			t.Fatalf("%s: %T is not a LineError", name, err)
		}
		return nil, &m3b6Refusal{Line: le.Line, Field: le.Field, Reason: le.Reason}
	}
	var doc struct {
		Tags   map[string]string `json:"tags"`
		Absent string            `json:"absent"`
		Parse  []m3b6LineVector  `json:"parse"`
		Check  []m3b6LineVector  `json:"check"`
	}
	doc.Tags = map[string]string{su: setupblock.SetupLineTag, co: setupblock.DeviceCoordinatesTag, de: setupblock.DeviceLineTag}
	doc.Absent = a
	names := map[string]bool{}
	hold := func(v, out m3b6LineVector) {
		if names[v.Name] {
			t.Errorf("two vectors are named %s", v.Name)
		}
		names[v.Name] = true
		wantJSON, _ := json.Marshal(v)
		gotJSON, _ := json.Marshal(out)
		if !bytes.Equal(wantJSON, gotJSON) {
			t.Errorf("%s: setupblock gives other than the vector says, in %s", v.Name, m3b6VectorDiff(out, v))
		}
	}
	for _, v := range parse {
		out := v
		// rendered is the line the values read render as, which is the
		// line read with no newline.
		var rendered string
		var rerr error
		switch v.Kind {
		case su:
			l, err := setupblock.ParseSetupLine(v.Text)
			out.Values, out.Refused = got(v.Name, m3b6SetupValues(l), err)
			rendered, rerr = l.Line()
		case co:
			l, err := setupblock.ParseDeviceCoordinates(v.Text)
			out.Values, out.Refused = got(v.Name, m3b6CoordinatesValues(l), err)
			rendered, rerr = l.Line()
		case de:
			l, err := setupblock.ParseDeviceLine(v.Text)
			out.Values, out.Refused = got(v.Name, m3b6DeviceValues(l), err)
			rendered, rerr = l.Line()
		}
		if read := strings.TrimSuffix(v.Text, "\n"); out.Refused == nil && (rerr != nil || rendered != read) {
			t.Errorf("%s: the values read render as %d bytes, %v, not as the line read, %d bytes; the fields differ at %s", v.Name, len(rendered), rerr, len(read), m3b6FieldsDiffer(rendered, read))
		}
		hold(v, out)
		doc.Parse = append(doc.Parse, out)
	}
	for _, c := range checks {
		out := c.vector
		out.Want = m3b6SetupValues(c.want)
		l, err := setupblock.CheckSetupLine(c.vector.Text, c.want)
		out.Values, out.Refused = got(c.vector.Name, m3b6SetupValues(l), err)
		want := c.vector
		want.Want = out.Want
		hold(want, out)
		doc.Check = append(doc.Check, out)
	}
	for _, c := range deviceChecks {
		out := c.vector
		out.Want = map[string]string{setupblock.FieldPool: c.pool}
		l, err := setupblock.CheckDeviceLine(c.vector.Text, c.pool)
		out.Values, out.Refused = got(c.vector.Name, m3b6DeviceValues(l), err)
		want := c.vector
		want.Want = out.Want
		hold(want, out)
		doc.Check = append(doc.Check, out)
	}

	// Every refusal a parser gives is a vector: each kind's line-level
	// refusals, each value field's shape and, where the line needs it, its
	// absence, and each duplicate and presence it refuses; and every
	// mismatch a check gives. A check added to setupblock joins this list
	// with its vector, so the Swift parser, which reads the copy, is held
	// to each.
	m3b6EveryRefusalIsAVector(t, doc.Parse, doc.Check)

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc); err != nil {
		t.Fatal(err)
	}
	checkVector(t, "coordinates", "lines", buf.Bytes())
}
