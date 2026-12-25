package gameinfo

import (
	"bytes"
	"slices"
	"strings"

	"github.com/pkg/errors"
)

// search is where a block goes in the first SearchPaths section.
type search struct {
	// insertion is the offset a block goes at: the end of the line before the
	// first Game path and the comments right above it, or just inside
	// SearchPaths when that path does not start its own line.
	insertion int
	// roles are the Mod and Write entries a block names because its paths
	// become the first Game path, which would otherwise take them.
	roles [][2]string
}

// readSearch finds where a block goes in source. The engine reads only the
// first SearchPaths section, so later ones are ignored here too.
func readSearch(source []byte) (search, error) {
	// Find the first SearchPaths section.
	found, err := tokens(string(source))
	if err != nil {
		return search{}, err
	}
	open := slices.IndexFunc(found, func(t token) bool { return strings.EqualFold(t.value, "SearchPaths") })
	if open < 0 || open+1 >= len(found) || found[open+1].value != "{" {
		return search{}, errors.New("gameinfo.gi has no SearchPaths section")
	}
	open++

	// Walk its entries for the Game paths and the paths the first Mod and Write
	// entries name.
	first := -1
	var games []string
	var mod, write string
	for index := open + 1; index < len(found); {
		key := found[index].value
		if key == "}" {
			out := placement(source, found, open, first)
			out.roles = roles(games, mod, write)
			return out, nil
		}
		if index+1 >= len(found) || key == "{" || found[index+1].value == "}" || found[index+1].value == "{" {
			break
		}
		kinds, path := strings.Split(strings.ToLower(key), "+"), found[index+1].value
		if slices.Contains(kinds, "game") {
			games = append(games, path)
			if first < 0 {
				first = index
			}
		}
		if slices.Contains(kinds, "mod") && mod == "" {
			mod = path
		}
		if slices.Contains(kinds, "write") && write == "" {
			write = path
		}

		index = entryAfter(found, index)
	}
	return search{}, errors.New("gameinfo.gi's SearchPaths section is incomplete")
}

// entryAfter returns the index of the key after the entry whose key is at
// index: past its value and any [condition] that ends it.
func entryAfter(found []token, index int) int {
	index += 2
	if index < len(found) && strings.HasPrefix(found[index].value, "[") {
		for index < len(found) && !strings.HasSuffix(found[index].value, "]") {
			index++
		}
		if index < len(found) {
			index++
		}
	}
	return index
}

// placement puts the block on its own line ahead of the first Game path and
// any other tool's marker comment above it.
func placement(source []byte, found []token, open, first int) search {
	out := search{insertion: found[open].end}
	if first < 0 {
		return out
	}
	if at, ok := lineEndBefore(source, found[first].start); ok && at > found[open].end {
		out.insertion = commentsAbove(source, at, found[open].end)
	}
	return out
}

// roles returns the Mod and Write entries of a block in a file with these Game
// paths, whose first Mod and Write entries name mod and write, or none when the
// file has no Game path. The block always names both roles, as the file names
// them or else as the first Game path held them: another tool's block that names
// them may be removed while this one stays, and a block without them would hand
// them to its own paths.
//
// The game's own directory is a Mod path too when the first one is a folder
// inside it, as in a file that puts citadel/addons ahead of citadel and names
// no Mod path. The engine reads its default key bindings from the Mod paths, so
// a dedicated server without that directory among them stops as it starts.
func roles(games []string, mod, write string) [][2]string {
	// Take the roles the file names, or the first Game path's.
	if len(games) == 0 {
		return nil
	}
	if mod == "" {
		mod = games[0]
	}
	if write == "" {
		write = games[0]
	}
	out := [][2]string{{"Mod", mod}}

	// Add the Game path that holds the Mod path.
	if own := slices.IndexFunc(games, func(game string) bool { return inside(mod, game) }); own >= 0 {
		out = append(out, [2]string{"Mod", games[own]})
	}
	return append(out, [2]string{"Write", write})
}

// inside reports whether path is a folder somewhere below parent.
func inside(path, parent string) bool {
	return strings.HasPrefix(cleanPath(path), cleanPath(parent)+"/")
}

// cleanPath returns a search path as the engine compares it: in lower case,
// with forward slashes and none at its end.
func cleanPath(path string) string {
	return strings.TrimSuffix(strings.ToLower(strings.ReplaceAll(path, `\`, "/")), "/")
}

// commentsAbove moves the line end at back over the comment lines directly
// above it, such as another tool's opening marker, stopping at floor.
func commentsAbove(source []byte, at, floor int) int {
	for {
		start := bytes.LastIndexByte(source[:at], '\n') + 1
		line := bytes.TrimSpace(source[start:at])
		previous, ok := lineEndBefore(source, start)
		if !bytes.HasPrefix(line, []byte("//")) || !ok || previous < floor {
			return at
		}
		at = previous
	}
}

// lineEndBefore returns the end of the line before offset, before any
// carriage return, when only whitespace precedes offset on its line.
func lineEndBefore(source []byte, offset int) (int, bool) {
	newline := bytes.LastIndexByte(source[:offset], '\n')
	if newline < 0 || len(bytes.TrimSpace(source[newline+1:offset])) != 0 {
		return 0, false
	}
	if newline > 0 && source[newline-1] == '\r' {
		newline--
	}
	return newline, true
}
