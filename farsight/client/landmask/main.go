// Command landmask writes the land the region map draws, FarSightCore's
// LandMaskData.swift, from Natural Earth's public-domain 1:110m land. Run it
// from the repository's root as
//
//	go run ./farsight/client/landmask [ne_110m_land.geojson]
//
// The mask is 360 columns by 180 rows of one-degree cells, from 90° north
// and 180° west. A cell is land where the land covers any part of it: a
// coast through a cell counts, and so does an island smaller than one. A
// cell the land meets only along a side or at a corner is not covered, and
// neither is one that lies wholly in a hole.
//
// It is never part of farcast or of the app: the app holds only its output,
// which this package's test makes again and compares.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
)

// From the repository's root.
const (
	landPath = "farsight/client/landmask/testdata/ne_110m_land.geojson"
	maskPath = "farsight/client/apple/FarSightKit/Sources/FarSightCore/Install/LandMaskData.swift"
)

func main() {
	in := landPath
	switch len(os.Args) {
	case 1:
	case 2:
		in = os.Args[1]
	default:
		fmt.Fprintln(os.Stderr, "usage: landmask [ne_110m_land.geojson]")
		os.Exit(2)
	}
	if err := run(in, maskPath); err != nil {
		fmt.Fprintln(os.Stderr, "landmask:", err)
		os.Exit(1)
	}
}

// run writes the mask of the land in the file in to the file out, which it
// leaves alone unless all of in was understood.
func run(in, out string) error {
	geojson, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	source, err := generate(geojson)
	if err != nil {
		return fmt.Errorf("%s: %w", in, err)
	}
	return os.WriteFile(out, source, 0o644)
}

// generate is LandMaskData.swift for the land in geojson.
func generate(geojson []byte) ([]byte, error) {
	land, err := parse(geojson)
	if err != nil {
		return nil, err
	}
	var m mask
	for _, p := range land {
		m.add(p)
	}
	return m.swift(sha256.Sum256(geojson)), nil
}

const (
	columns = 360
	rows    = 180
	// cell is a cell's side in the units of a point: a millionth of a
	// degree, about 11 cm. Whole numbers keep every test below exact, so the
	// mask is the same on every machine, and they put back on the lattice
	// the coordinates a data set gives as 180.00000000000014.
	cell = 1_000_000
)

// point is a place in millionths of a degree, x east of 180° west and y
// south of 90° north, as the cells are counted.
type point struct{ x, y int64 }

// ring is closed: its last point is its first.
type ring []point

// polygon is an outer ring, then its holes.
type polygon []ring

// parse reads a FeatureCollection of Polygons and MultiPolygons, and refuses
// anything else: a feature left out would be land missing from the map.
func parse(geojson []byte) ([]polygon, error) {
	var collection struct {
		Type     string `json:"type"`
		Features []struct {
			Type     string `json:"type"`
			Geometry struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal(geojson, &collection); err != nil {
		return nil, fmt.Errorf("not GeoJSON: %w", err)
	}
	if collection.Type != "FeatureCollection" {
		return nil, fmt.Errorf("its type is %q, not FeatureCollection", collection.Type)
	}
	if len(collection.Features) == 0 {
		return nil, errors.New("it has no features")
	}
	var land []polygon
	for i, f := range collection.Features {
		if f.Type != "Feature" {
			return nil, fmt.Errorf("feature %d: its type is %q, not Feature", i, f.Type)
		}
		// Pointers, because JSON's null would otherwise read as 0.
		var polygons [][][][]*float64
		var err error
		switch f.Geometry.Type {
		case "Polygon":
			polygons = make([][][][]*float64, 1)
			err = json.Unmarshal(f.Geometry.Coordinates, &polygons[0])
		case "MultiPolygon":
			err = json.Unmarshal(f.Geometry.Coordinates, &polygons)
		default:
			err = fmt.Errorf("its geometry is %q, not Polygon or MultiPolygon", f.Geometry.Type)
		}
		if err != nil {
			return nil, fmt.Errorf("feature %d: %w", i, err)
		}
		if len(polygons) == 0 {
			return nil, fmt.Errorf("feature %d: it has no polygons", i)
		}
		for j, rings := range polygons {
			if len(rings) == 0 {
				return nil, fmt.Errorf("feature %d, polygon %d: it has no rings", i, j)
			}
			p := make(polygon, len(rings))
			for k, positions := range rings {
				if p[k], err = parseRing(positions); err != nil {
					return nil, fmt.Errorf("feature %d, polygon %d, ring %d: %w", i, j, k, err)
				}
			}
			land = append(land, p)
		}
	}
	return land, nil
}

func parseRing(positions [][]*float64) (ring, error) {
	if len(positions) < 4 {
		return nil, fmt.Errorf("it has %d positions, and a closed ring at least 4", len(positions))
	}
	r := make(ring, len(positions))
	for i, position := range positions {
		if len(position) != 2 || position[0] == nil || position[1] == nil {
			return nil, fmt.Errorf("position %d is not a longitude and a latitude", i)
		}
		p := point{millionths(*position[0]) + columns/2*cell, rows/2*cell - millionths(*position[1])}
		if p.x < 0 || p.x > columns*cell || p.y < 0 || p.y > rows*cell {
			return nil, fmt.Errorf("position %d, longitude %v and latitude %v, is not on the Earth", i, *position[0], *position[1])
		}
		r[i] = p
	}
	if r[0] != r[len(r)-1] {
		return nil, errors.New("it is not closed")
	}
	for i, b := range r[1:] {
		// Land over the antimeridian comes cut in two there. A ring that
		// crosses it uncut would read as a band around the world. Along a
		// pole, as Antarctica's ring runs, that band has no height.
		a := r[i]
		pole := a.y == b.y && (a.y == 0 || a.y == rows*cell)
		if max(a.x, b.x)-min(a.x, b.x) > columns/2*cell && !pole {
			return nil, fmt.Errorf("positions %d and %d are more than 180° apart: land must be cut at the antimeridian", i, i+1)
		}
	}
	return r, nil
}

// millionths of a degree nearest to degrees, held to a range that fits.
func millionths(degrees float64) int64 {
	return int64(math.Round(min(max(degrees, -1000), 1000) * cell))
}

// mask holds which cells are land.
type mask [rows][columns]bool

// add marks the cells p covers any part of. Those are the cells an edge of p
// runs through, a hole's edge included, and the cells wholly inside: with no
// edge running through it, a cell is as its centre is.
func (m *mask) add(p polygon) {
	for _, r := range p {
		for i, b := range r[1:] {
			m.addEdge(r[i], b)
		}
	}
	firstColumn, lastColumn, firstRow, lastRow := cellsAround(p[0]...)
	for row := firstRow; row <= lastRow; row++ {
		for column := firstColumn; column <= lastColumn; column++ {
			if !m[row][column] {
				m[row][column] = p.contains(point{int64(column)*cell + cell/2, int64(row)*cell + cell/2})
			}
		}
	}
}

// addEdge marks the cells that the edge from a to b runs through the inside
// of. A square and a segment are apart only where a side of the square or
// the segment's own line parts them.
func (m *mask) addEdge(a, b point) {
	firstColumn, lastColumn, firstRow, lastRow := cellsAround(a, b)
	for row := firstRow; row <= lastRow; row++ {
		for column := firstColumn; column <= lastColumn; column++ {
			west, north := int64(column)*cell, int64(row)*cell
			east, south := west+cell, north+cell
			if max(a.x, b.x) <= west || min(a.x, b.x) >= east || max(a.y, b.y) <= north || min(a.y, b.y) >= south {
				continue
			}
			nw, ne := side(a, b, point{west, north}), side(a, b, point{east, north})
			sw, se := side(a, b, point{west, south}), side(a, b, point{east, south})
			if a == b || min(nw, ne, sw, se) < 0 && max(nw, ne, sw, se) > 0 {
				m[row][column] = true
			}
		}
	}
}

// side is positive for p on one side of the line from a to b, negative on
// the other and 0 on it. No product passes 2^57.
func side(a, b, p point) int64 {
	return (b.x-a.x)*(p.y-a.y) - (b.y-a.y)*(p.x-a.x)
}

// contains reports whether c, which lies on no edge, is inside p's outer
// ring and in none of its holes.
func (p polygon) contains(c point) bool {
	if !p[0].contains(c) {
		return false
	}
	for _, hole := range p[1:] {
		if hole.contains(c) {
			return false
		}
	}
	return true
}

// contains counts the edges due east of c: an odd number means inside.
func (r ring) contains(c point) bool {
	inside := false
	for i, b := range r[1:] {
		a := r[i]
		if (a.y > c.y) != (b.y > c.y) && (side(a, b, c) > 0) == (b.y > a.y) {
			inside = !inside
		}
	}
	return inside
}

// cellsAround gives the first and last column and row that points reach.
func cellsAround(points ...point) (firstColumn, lastColumn, firstRow, lastRow int) {
	low, high := points[0], points[0]
	for _, p := range points {
		low = point{min(low.x, p.x), min(low.y, p.y)}
		high = point{max(high.x, p.x), max(high.y, p.y)}
	}
	return int(low.x / cell), int(min(high.x/cell, columns-1)), int(low.y / cell), int(min(high.y/cell, rows-1))
}

// swift is the mask as Swift source: a bit a cell, row by row, the first
// cell the high bit. A row's 45 bytes are a line of 60 characters of base64.
func (m *mask) swift(input [sha256.Size]byte) []byte {
	var text bytes.Buffer
	land := 0
	for row := range m {
		var bits [columns / 8]byte
		for column, isLand := range m[row] {
			if isLand {
				bits[column/8] |= 0x80 >> (column % 8)
				land++
			}
		}
		fmt.Fprintf(&text, "        %s\n", base64.StdEncoding.EncodeToString(bits[:]))
	}
	return fmt.Appendf(nil, `// Code generated by farsight/client/landmask. DO NOT EDIT.
//
// From Natural Earth's 1:110m land, version 5.1.2, ne_110m_land.geojson,
// which is in the public domain. The file's SHA-256:
// %x
//
// To write it again, from the repository's root:
//     go run ./farsight/client/landmask

/// The Earth's land, for `+"`LandMask`"+`: one-degree cells, 360 by 180 from 90°
/// north and 180° west, each land where the land covers any part of it, a bit
/// a cell in base64, a row a line. %d of the 64800 cells are land.
enum LandMaskData {
    static let encoded = """
%s        """
}
`, input, land, text.Bytes())
}
