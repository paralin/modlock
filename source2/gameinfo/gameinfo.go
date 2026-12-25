// Package gameinfo edits the search paths in a Source 2 game's gameinfo.gi,
// which several programs share: Steam, mod managers and tools that mount
// content for a while. Each tool's paths sit in a block between its own
// marker comments, and a tool removes exactly the lines it wrote, keeping
// every other byte of the file.
package gameinfo

import (
	"bytes"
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
// the ones the file already names, or else the Game path that came first. When
// that path is a folder inside the game's own directory, such as
// citadel/addons, the block names the directory as a second Mod path.
func Mount(source []byte, name string, paths ...string) ([]byte, error) {
	// Start from the file without the tool's earlier block.
	source, err := Unmount(source, name)
	if err != nil {
		return nil, err
	}
	search, err := readSearch(source)
	if err != nil {
		return nil, err
	}

	// Write the block in the file's own line endings.
	newline := "\n"
	if bytes.Contains(source, []byte("\r\n")) {
		newline = "\r\n"
	}

	// Name the paths between the block's markers, then the roles they take.
	begin, end := markers(name)
	line := newline + "\t\t\t"
	var block strings.Builder
	block.WriteString(line + begin)
	for _, path := range paths {
		block.WriteString(line + "Game\t\t\t" + path)
	}
	for _, role := range search.roles {
		block.WriteString(line + role[0] + "\t\t\t\"" + role[1] + "\"")
	}
	block.WriteString(line + end)

	// Insert it, ending its last line when the file does not go on with one.
	at := search.insertion
	if at < len(source) && source[at] != '\r' && source[at] != '\n' {
		block.WriteString(newline)
	}
	return slices.Concat(source[:at], []byte(block.String()), source[at:]), nil
}

// Unmount returns source without the block of the tool named name: its
// marker lines and the Game, Mod and Write lines between them. Any other line
// another program put inside the block stays.
func Unmount(source []byte, name string) ([]byte, error) {
	// Find the block, if the file has one.
	text := string(source)
	beginMarker, endMarker := markers(name)
	if !strings.Contains(text, beginMarker) && !strings.Contains(text, endMarker) {
		return source, nil
	}
	if strings.Count(text, beginMarker) != 1 || strings.Count(text, endMarker) != 1 {
		return nil, errors.Errorf("gameinfo.gi has more or fewer than one %s block; it was left unchanged", name)
	}
	begin, end := strings.Index(text, beginMarker), strings.Index(text, endMarker)
	if end < begin {
		return nil, errors.Errorf("gameinfo.gi's %s markers are out of order; it was left unchanged", name)
	}

	// Collect where the block's own lines start: the markers' and each search
	// path entry's. A line may hold several of them and goes once.
	found, err := tokens(text[begin:end])
	if err != nil {
		return nil, err
	}
	lineStart := func(at int) int { return strings.LastIndexByte(text[:at], '\n') + 1 }
	starts := []int{lineStart(begin), lineStart(end)}
	for index := 0; index+1 < len(found); index = entryAfter(found, index) {
		switch strings.ToLower(found[index].value) {
		case "game", "mod", "write":
			starts = append(starts, lineStart(begin+found[index].start))
		}
	}
	slices.Sort(starts)
	starts = slices.Compact(starts)

	// Remove each line with the newline before it, the reverse of Mount.
	for _, from := range slices.Backward(starts) {
		to := len(text)
		if newline := strings.IndexByte(text[from:], '\n'); newline >= 0 {
			to = from + newline
			if text[to-1] == '\r' {
				to--
			}
		}
		if from > 0 {
			from--
			if from > 0 && text[from-1] == '\r' {
				from--
			}
		}
		text = text[:from] + text[to:]
	}
	return []byte(text), nil
}
