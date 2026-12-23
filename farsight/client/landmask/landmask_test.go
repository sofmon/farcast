package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// feature is a feature of one Polygon, its rings given as JSON.
func feature(rings ...string) string {
	return `{"type":"Feature","properties":{},"geometry":{"type":"Polygon","coordinates":[` + strings.Join(rings, ",") + `]}}`
}

func collection(features ...string) []byte {
	return []byte(`{"type":"FeatureCollection","features":[` + strings.Join(features, ",") + `]}`)
}

// box is the ring around a rectangle of longitudes and latitudes.
func box(west, south, east, north float64) string {
	return fmt.Sprintf("[[%v,%v],[%v,%v],[%v,%v],[%v,%v],[%v,%v]]",
		west, south, east, south, east, north, west, north, west, south)
}

// at names a cell by the whole degrees of its south-west corner.
type at struct{ longitude, latitude int }

// landIn is the cells of the mask that generate writes for geojson, read
// back from the Swift source.
func landIn(t *testing.T, geojson []byte) map[at]bool {
	t.Helper()
	source, err := generate(geojson)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(source), "\"\"\"\n")
	text, _, _ := strings.Cut(rest, "\"\"\"")
	lines := strings.Fields(text)
	if len(lines) != rows {
		t.Fatalf("the mask has %d lines, not %d", len(lines), rows)
	}
	land := map[at]bool{}
	for row, line := range lines {
		bits, err := base64.StdEncoding.DecodeString(line)
		if err != nil || len(bits) != columns/8 {
			t.Fatalf("line %d holds %d bytes (%v), not %d", row, len(bits), err, columns/8)
		}
		for column := range columns {
			if bits[column/8]&(0x80>>(column%8)) != 0 {
				land[at{column - 180, 89 - row}] = true
			}
		}
	}
	if want := fmt.Sprintf(" %d of the 64800 cells are land.", len(land)); !strings.Contains(string(source), want) {
		t.Errorf("the source does not say%s", want)
	}
	return land
}

// block is every cell of a rectangle of whole degrees.
func block(west, south, east, north int) []at {
	var cells []at
	for longitude := west; longitude < east; longitude++ {
		for latitude := south; latitude < north; latitude++ {
			cells = append(cells, at{longitude, latitude})
		}
	}
	return cells
}

func TestCells(t *testing.T) {
	cases := []struct {
		name    string
		geojson []byte
		want    []at
	}{
		{"a square on the lattice covers its cells and none beside them",
			collection(feature(box(10, 20, 13, 22))), block(10, 20, 13, 22)},
		{"a square a hair wider covers the cells around it too",
			collection(feature(box(9.9999, 19.9999, 13.0001, 22.0001))), block(9, 19, 14, 23)},
		{"noise under a millionth of a degree covers nothing",
			collection(feature(box(9.99999999999994, 20, 13.00000000000014, 22))), block(10, 20, 13, 22)},
		{"a hole leaves out the cells wholly in it, not those its edge runs through",
			collection(feature(box(0, 0, 6, 6), box(1.5, 1.5, 4.5, 4.5))),
			without(block(0, 0, 6, 6), block(2, 2, 4, 4))},
		{"a hole on the lattice leaves out just its cells",
			collection(feature(box(0, 0, 6, 6), box(2, 2, 4, 4))),
			without(block(0, 0, 6, 6), block(2, 2, 4, 4))},
		{"an island in a hole is land",
			collection(feature(box(0, 0, 6, 6), box(1, 1, 5, 5)), feature(box(2.4, 2.4, 2.6, 2.6))),
			append(without(block(0, 0, 6, 6), block(1, 1, 5, 5)), at{2, 2})},
		{"an island far smaller than a cell is its cell",
			collection(feature(box(-30.501, -40.501, -30.5, -40.5))), []at{{-31, -41}}},
		{"an island on a corner of the lattice is the four cells it lies in",
			collection(feature(box(4.99, 6.99, 5.01, 7.01))), block(4, 6, 6, 8)},
		// Its long sides run from (0.2, 0.1) to (3.2, 1.1), a hair apart:
		// through the first row until 2.9° east, then the second.
		{"a sliver covers every cell it runs through, though it holds no centre",
			collection(feature("[[0.2,0.1],[3.2,1.1],[3.2,1.1001],[0.2,0.1001],[0.2,0.1]]")),
			[]at{{0, 0}, {1, 0}, {2, 0}, {2, 1}, {3, 1}}},
		{"a triangle's edge through a cell's corners covers one side of it",
			collection(feature("[[0,0],[3,0],[3,3],[0,0]]")),
			[]at{{0, 0}, {1, 0}, {2, 0}, {1, 1}, {2, 1}, {2, 2}}},
		{"land up to the antimeridian ends there, on either side of it",
			collection(feature(box(178.5, 10, 180.00000000000014, 11)), feature(box(-180, 10, -179.5, 11))),
			[]at{{178, 10}, {179, 10}, {-180, 10}}},
		{"land to the poles, its ring run along them",
			collection(
				feature("[[-180,-90],[180,-90],[180,-88.5],[60,-88.5],[-60,-88.5],[-180,-88.5],[-180,-90]]"),
				feature("[[-180,90],[180,90],[180,89],[60,89],[-60,89],[-180,89],[-180,90]]")),
			append(block(-180, -90, 180, -88), block(-180, 89, 180, 90)...)},
		{"every polygon of a MultiPolygon is land, and overlaps stay so",
			collection(`{"type":"Feature","geometry":{"type":"MultiPolygon","coordinates":[[` +
				box(0, 0, 2, 2) + `],[` + box(1, 1, 3, 3) + `],[` + box(50, 50, 51, 51) + `]]}}`),
			append(block(0, 0, 2, 2), at{1, 2}, at{2, 1}, at{2, 2}, at{50, 50})},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := landIn(t, c.geojson)
			want := map[at]bool{}
			for _, cell := range c.want {
				want[cell] = true
				if !got[cell] {
					t.Errorf("%v is not land", cell)
				}
			}
			for cell := range got {
				if !want[cell] {
					t.Errorf("%v is land", cell)
				}
			}
		})
	}
}

func without(cells, holes []at) []at {
	out := map[at]bool{}
	for _, cell := range holes {
		out[cell] = true
	}
	var kept []at
	for _, cell := range cells {
		if !out[cell] {
			kept = append(kept, cell)
		}
	}
	return kept
}

// FarSightKit's LandMaskTests decodes these same two lines: the first cell
// of the mask is the high bit of its first byte, and the last the low bit of
// its last.
func TestSource(t *testing.T) {
	geojson := collection(feature(box(-180, 89, -179, 90)), feature(box(179, -90, 180, -89)))
	source, err := generate(geojson)
	if err != nil {
		t.Fatal(err)
	}
	empty := strings.Repeat("A", 60)
	lines := strings.Split(string(source), "\n")
	first := 0
	for lines[first] != `    static let encoded = """` {
		first++
	}
	body := lines[first+1:]
	if want := "        g" + empty[1:]; body[0] != want {
		t.Errorf("the first row is %q, not %q", body[0], want)
	}
	if want := "        " + empty; body[1] != want {
		t.Errorf("the second row is %q, not %q", body[1], want)
	}
	if want := "        " + empty[1:] + "B"; body[rows-1] != want {
		t.Errorf("the last row is %q, not %q", body[rows-1], want)
	}
	if got := strings.Join(body[rows:], "\n"); got != "        \"\"\"\n}\n" {
		t.Errorf("the source ends %q", got)
	}
	again, err := generate(geojson)
	if err != nil || !bytes.Equal(source, again) {
		t.Errorf("a second run differs (%v)", err)
	}
}

func TestRefused(t *testing.T) {
	geometry := func(kind, coordinates string) []byte {
		return collection(`{"type":"Feature","geometry":{"type":"` + kind + `","coordinates":` + coordinates + `}}`)
	}
	cases := []struct {
		name    string
		geojson []byte
		want    string
	}{
		{"cut short", collection(feature(box(0, 0, 1, 1)))[:120], "not GeoJSON"},
		{"text after it", append(collection(feature(box(0, 0, 1, 1))), "{}"...), "not GeoJSON"},
		{"another kind of document", []byte(feature(box(0, 0, 1, 1))), `"Feature", not FeatureCollection`},
		{"no features", collection(), "no features"},
		{"a feature of another type", collection(`{"type":"Topology"}`), `"Topology", not Feature`},
		{"no geometry", collection(`{"type":"Feature","geometry":null}`), "feature 0: its geometry"},
		{"a line", geometry("LineString", "[[0,0],[1,1]]"), `"LineString", not Polygon or MultiPolygon`},
		{"no coordinates", collection(`{"type":"Feature","geometry":{"type":"Polygon"}}`), "feature 0"},
		{"no rings", geometry("Polygon", "[]"), "no rings"},
		{"no polygons", geometry("MultiPolygon", "[]"), "no polygons"},
		{"an open ring", geometry("Polygon", "[[[0,0],[1,0],[1,1],[0,1]]]"), "not closed"},
		{"a short ring", geometry("Polygon", "[[[0,0],[1,0],[0,0]]]"), "3 positions"},
		{"one number", geometry("Polygon", "[[[0,0],[1],[1,1],[0,0]]]"), "position 1 is not"},
		{"null", geometry("Polygon", "[[[0,0],[1,null],[1,1],[0,0]]]"), "position 1 is not"},
		{"text for a number", geometry("Polygon", `[[[0,0],["1",0],[1,1],[0,0]]]`), "feature 0"},
		{"past the antimeridian", collection(feature(box(179, 0, 181, 1))), "not on the Earth"},
		{"metres", collection(feature(box(0, 0, 1e300, 1))), "not on the Earth"},
		{"past a pole", collection(feature(box(0, 89, 1, 90.1))), "not on the Earth"},
		{"across the antimeridian uncut", geometry("Polygon", "[[[179,0],[-179,0],[-179,1],[179,1],[179,0]]]"), "cut at the antimeridian"},
		{"a bad hole after good land", collection(feature(box(0, 0, 9, 9)), feature(box(0, 0, 9, 9), "[[1,1]]")), "feature 1, polygon 0, ring 1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			in, out := filepath.Join(dir, "land.geojson"), filepath.Join(dir, "LandMaskData.swift")
			for path, data := range map[string][]byte{in: c.geojson, out: []byte("before")} {
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			err := run(in, out)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the error is %v, which does not say %q", err, c.want)
			}
			if after, err := os.ReadFile(out); err != nil || string(after) != "before" {
				t.Errorf("the mask was written: %q, %v", after, err)
			}
		})
	}
}

// The app's mask is what the generator makes of the data beside this test, to
// the byte.
func TestMaskIsTheData(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	have, err := os.ReadFile(filepath.Join(root, maskPath))
	if err != nil {
		t.Fatal(err)
	}
	geojson, err := os.ReadFile(filepath.Join(root, landPath))
	if err != nil {
		t.Fatal(err)
	}
	want, err := generate(geojson)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(have, want) {
		t.Errorf("%s is not what %s gives; write it again with: go run ./farsight/client/landmask", maskPath, landPath)
	}
}
