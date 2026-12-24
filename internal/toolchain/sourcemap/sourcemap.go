// Package sourcemap reads version 3 source maps, as bundlers write them beside
// a script, to find where a place in the bundle came from.
package sourcemap

import (
	"cmp"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"github.com/pkg/errors"
)

// Map is a decoded source map.
type Map struct {
	// sources names each source file, with the map's source root applied.
	sources []string
	// names holds the original symbol names the segments refer to.
	names []string
	// lines holds the mapped segments of each generated line, by column.
	lines [][]segment
}

// segment maps a generated column to a place in a source, all from zero.
type segment struct {
	// column is the generated column.
	column int
	// source indexes the map's sources.
	source int
	// line is the line in the source.
	line int
	// sourceColumn is the column in the source.
	sourceColumn int
	// name indexes the map's names, or is -1 for a segment without a symbol.
	name int
}

// Parse decodes a source map. It skips a segment that names no source, and
// rejects a map whose mappings are not well formed.
func Parse(data []byte) (*Map, error) {
	// Decode the envelope and apply its source root.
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
	m := &Map{sources: raw.Sources, names: raw.Names}
	if raw.SourceRoot != "" {
		root := strings.TrimSuffix(raw.SourceRoot, "/") + "/"
		for i, source := range m.sources {
			m.sources[i] = root + source
		}
	}

	// Semicolons separate the generated lines. A segment's fields add to the
	// previous segment's, across lines too, but the generated column starts
	// again at zero on each line.
	var at segment
	for text := range strings.SplitSeq(raw.Mappings, ";") {
		at.column = 0
		segments, err := m.parseLine(text, &at)
		if err != nil {
			return nil, err
		}
		m.lines = append(m.lines, segments)
	}
	return m, nil
}

// parseLine decodes one generated line's segments, which commas separate, and
// orders them by column. at holds the running fields each segment adds to.
func (m *Map) parseLine(text string, at *segment) ([]segment, error) {
	// Decode the segments in order, since each adds to the last.
	var segments []segment
	for field := range strings.SplitSeq(text, ",") {
		// Decode the segment, and skip one that names no source.
		if field == "" {
			continue
		}
		values, err := decodeVLQ(field)
		if err != nil {
			return nil, err
		}
		at.column += values[0]
		if len(values) < 4 {
			continue
		}

		// Move to its place in the source.
		at.source += values[1]
		at.line += values[2]
		at.sourceColumn += values[3]
		if at.source < 0 || at.source >= len(m.sources) {
			return nil, errors.Errorf("a mapping names source %d of %d", at.source, len(m.sources))
		}

		// Keep its symbol, if it carries one.
		found := *at
		found.name = -1
		if len(values) >= 5 {
			at.name += values[4]
			if at.name < 0 || at.name >= len(m.names) {
				return nil, errors.Errorf("a mapping names symbol %d of %d", at.name, len(m.names))
			}
			found.name = at.name
		}
		segments = append(segments, found)
	}
	slices.SortStableFunc(segments, func(a, b segment) int { return cmp.Compare(a.column, b.column) })
	return segments, nil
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
		at := sort.Search(len(segments), func(i int) bool { return segments[i].column >= column })
		if at == 0 {
			return Position{}, false
		}
		found = segments[at-1]
	}

	// Name its place in the source, from 1.
	position := Position{Source: m.sources[found.source], Line: found.line + 1, Column: found.sourceColumn + 1}
	if found.name >= 0 {
		position.Name = m.names[found.name]
	}
	return position, true
}
