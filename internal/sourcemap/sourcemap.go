// Package sourcemap reads version 3 source maps, as bundlers write them beside
// a script, to find where a place in the bundle came from.
package sourcemap

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/pkg/errors"
)

// Map is a decoded source map.
type Map struct {
	// sources names each source file, with the map's source root applied.
	sources []string
	// names holds the original symbol names referenced by segments.
	names []string
	// lines holds the mapped segments of each generated line, by column.
	lines [][]segment
}

// segment maps a generated column to a place in a source, all from zero.
// name is -1 when the segment carries no symbol name.
type segment struct {
	// column is the column in the generated line.
	column int
	// source is the source's place in the map's list.
	source int
	// line is the line in the source.
	line int
	// sourceColumn is the column in that line.
	sourceColumn int
	// name is the symbol name's place in the map's list.
	name int
}

// Parse decodes a source map. It skips a segment that names no source, and
// rejects a map whose mappings are not well formed.
func Parse(data []byte) (*Map, error) {
	// Decode the map's JSON, of the one version there is a format for.
	var raw struct {
		Version    int      `json:"version"`
		SourceRoot string   `json:"sourceRoot"`
		Sources    []string `json:"sources"`
		Names      []string `json:"names"`
		Mappings   string   `json:"mappings"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.Wrap(err, "read the source map")
	}
	if raw.Version != 3 {
		return nil, errors.Errorf("source map version %d, want 3", raw.Version)
	}

	// Place the sources under the map's root.
	m := &Map{sources: raw.Sources, names: raw.Names}
	if raw.SourceRoot != "" {
		root := strings.TrimSuffix(raw.SourceRoot, "/") + "/"
		for i, source := range m.sources {
			m.sources[i] = root + source
		}
	}

	// Read the segments of each line, which semicolons separate.
	d := &decoder{m: m}
	for _, text := range strings.Split(raw.Mappings, ";") {
		segments, err := d.line(text)
		if err != nil {
			return nil, err
		}
		m.lines = append(m.lines, segments)
	}
	return m, nil
}

// decoder reads a map's segments in order. A segment's fields add to the
// previous segment's, across lines for all but the generated column.
type decoder struct {
	// m is the map the segments belong to.
	m *Map
	// last is the previous segment that named a source.
	last segment
	// name is the last symbol name a segment carried.
	name int
}

// line returns the segments of one generated line, by column.
func (d *decoder) line(text string) ([]segment, error) {
	// Read each segment, which commas separate. The generated column starts
	// again at zero on each line, and a segment that names no source still
	// moves it.
	var segments []segment
	d.last.column = 0
	for _, field := range strings.Split(text, ",") {
		if field == "" {
			continue
		}
		values, err := decodeVLQ(field)
		if err != nil {
			return nil, err
		}
		d.last.column += values[0]
		if len(values) < 4 {
			continue
		}
		if err := d.place(values[1:]); err != nil {
			return nil, err
		}
		segments = append(segments, d.last)
	}

	// A map may list a line's segments in any order.
	sort.SliceStable(segments, func(i, j int) bool { return segments[i].column < segments[j].column })
	return segments, nil
}

// place moves last by a segment's fields after its column: the source, the
// line and column in it, and the symbol name when the segment carries one.
func (d *decoder) place(values []int) error {
	// Move to the segment's source and place.
	d.last.source += values[0]
	d.last.line += values[1]
	d.last.sourceColumn += values[2]
	if d.last.source < 0 || d.last.source >= len(d.m.sources) {
		return errors.Errorf("a mapping names source %d of %d", d.last.source, len(d.m.sources))
	}

	// Take its symbol name.
	d.last.name = -1
	if len(values) < 4 {
		return nil
	}
	d.name += values[3]
	if d.name < 0 || d.name >= len(d.m.names) {
		return errors.Errorf("a mapping names symbol %d of %d", d.name, len(d.m.names))
	}
	d.last.name = d.name
	return nil
}

// Locate returns where the generated line and column, from 1, came from: the
// last segment at or before the column. A column of 0 takes the line's first
// segment. It returns false for a line with no segment there.
func (m *Map) Locate(line, column int) (Position, bool) {
	// Find the segment that covers the column.
	if line < 1 || line > len(m.lines) || len(m.lines[line-1]) == 0 {
		return Position{}, false
	}
	segments := m.lines[line-1]
	found := segments[0]
	if column > 0 {
		at := sort.Search(len(segments), func(i int) bool { return segments[i].column > column-1 })
		if at == 0 {
			return Position{}, false
		}
		found = segments[at-1]
	}

	// Name its place, counting from 1.
	var sym string
	if found.name >= 0 {
		sym = m.names[found.name]
	}
	return Position{Source: m.sources[found.source], Name: sym, Line: found.line + 1, Column: found.sourceColumn + 1}, true
}

// base64Digits are the digits of a VLQ field, in value order.
const base64Digits = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// decodeVLQ decodes a segment's fields. Each base64 digit holds five bits,
// lowest first, and a sixth that continues the value; a value's lowest bit
// is its sign.
func decodeVLQ(field string) ([]int, error) {
	// Gather each value's digits until one ends it.
	var values []int
	value, shift := 0, 0
	for i := 0; i < len(field); i++ {
		digit := strings.IndexByte(base64Digits, field[i])
		if digit < 0 {
			return nil, errors.Errorf("source map mapping %q has a character outside base64", field)
		}
		value |= (digit & 31) << shift
		if digit&32 != 0 {
			shift += 5
			if shift > 30 {
				return nil, errors.Errorf("source map mapping %q holds a value too large", field)
			}
			continue
		}
		if value&1 != 0 {
			value = -(value >> 1)
		} else {
			value >>= 1
		}
		values = append(values, value)
		value, shift = 0, 0
	}

	// A digit that continues a value needs another after it.
	if shift != 0 {
		return nil, errors.Errorf("source map mapping %q ends inside a value", field)
	}
	return values, nil
}
