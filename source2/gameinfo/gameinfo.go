// Package gameinfo edits the search paths in a Source 2 game's gameinfo.gi,
// which several programs share: Steam, mod managers and tools that mount
// content for a while. Each tool's paths sit in a block between its own
// marker comments, and a tool removes exactly the lines it wrote, keeping
// every other byte of the file.
package gameinfo

import (
	"slices"
	"strings"

	"github.com/pkg/errors"
)

// markers returns the comment lines that open and close the block of the
// tool named name.
func markers(name string) (begin, end string) {
	return "// " + name + " BEGIN", "// " + name + " END"
}

// Mount returns source with the block of the tool named name holding paths as
// Game search paths, replacing the tool's earlier block. The block goes on its
// own line ahead of every other Game path and other tools' blocks, so its
// files win while it is mounted. The block also names the engine's Mod and
// Write paths, which the engine would otherwise take from its first path:
// the ones the file already names, or else the Game path that came first.
func Mount(source []byte, name string, paths ...string) ([]byte, error) {
	// Start from the file without the tool's earlier block.
	source, err := Unmount(source, name)
	if err != nil {
		return nil, err
	}
	text := string(source)
	place, err := readSearch(text)
	if err != nil {
		return nil, err
	}

	// List the block's lines.
	begin, end := markers(name)
	lines := []string{begin}
	for _, path := range paths {
		lines = append(lines, "Game\t\t\t"+path)
	}
	if place.mod != "" {
		lines = append(lines, "Mod\t\t\t\""+place.mod+"\"", "Write\t\t\t\""+place.write+"\"")
	}
	lines = append(lines, end)

	// Insert them in the file's own line endings.
	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	indent := newline + "\t\t\t"
	before, after := text[:place.insertion], text[place.insertion:]
	if after != "" && after[0] != '\r' && after[0] != '\n' {
		after = newline + after
	}
	return []byte(before + indent + strings.Join(lines, indent) + after), nil
}

// Unmount returns source without the block of the tool named name: its
// marker lines and the Game, Mod and Write lines between them. Any other line
// another program put inside the block stays.
func Unmount(source []byte, name string) ([]byte, error) {
	// Find the block, if the file has one.
	text := string(source)
	beginMarker, endMarker := markers(name)
	begins, ends := strings.Count(text, beginMarker), strings.Count(text, endMarker)
	if begins == 0 && ends == 0 {
		return source, nil
	}
	if begins != 1 || ends != 1 {
		return nil, errors.Errorf("gameinfo.gi has more or fewer than one %s block; it was left unchanged", name)
	}
	begin, end := strings.Index(text, beginMarker), strings.Index(text, endMarker)
	if end < begin {
		return nil, errors.Errorf("gameinfo.gi's %s markers are out of order; it was left unchanged", name)
	}

	// Collect the starts of the block's own lines: the markers and each search
	// path entry, several of which may share a line.
	found, err := tokens(text[begin:end])
	if err != nil {
		return nil, err
	}
	starts := []int{lineStart(text, begin), lineStart(text, end)}
	for entry := range slices.Chunk(found, 2) {
		kind := strings.ToLower(entry[0].value)
		if len(entry) == 2 && (kind == "game" || kind == "mod" || kind == "write") {
			starts = append(starts, lineStart(text, begin+entry[0].start))
		}
	}
	slices.Sort(starts)

	// Remove each line with the newline before it, the reverse of Mount.
	for _, start := range slices.Backward(slices.Compact(starts)) {
		rest := ""
		if newline := strings.IndexByte(text[start:], '\n'); newline >= 0 {
			rest = text[previousLineEnd(text, start+newline+1):]
		}
		text = text[:previousLineEnd(text, start)] + rest
	}
	return []byte(text), nil
}

// lineStart returns where the line holding the byte at starts.
func lineStart(text string, at int) int { return strings.LastIndexByte(text[:at], '\n') + 1 }

// previousLineEnd returns where the line before the one starting at start
// ends, ahead of its newline and any carriage return.
func previousLineEnd(text string, start int) int {
	return len(strings.TrimSuffix(strings.TrimSuffix(text[:start], "\n"), "\r"))
}
