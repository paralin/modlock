package sourcemap

// Position is a place in a source file, line and column from 1.
type Position struct {
	// Source is the file as the map names it, relative to the map's
	// directory unless the map named it absolute.
	Source string
	// Name is the original symbol name when the map carries one.
	Name string
	// Line is the line in the source, from 1.
	Line int
	// Column is the column in the line, from 1.
	Column int
}
