package gameinfo

import (
	"cmp"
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
	// mod is the path a block names as Mod, or "" when the section has no Game
	// path a block could displace. A block always names the role, even when
	// another tool's block does: that one may be removed while this one stays,
	// and the engine would then hand the role to this block's first path.
	mod string
	// write is the path a block names as Write, set along with mod.
	write string
}

// readSearch finds where a block goes in text. The engine reads only the
// first SearchPaths section, so later ones are ignored here too.
func readSearch(text string) (search, error) {
	// Find the first SearchPaths section.
	found, err := tokens(text)
	if err != nil {
		return search{}, err
	}
	open := slices.IndexFunc(found, func(t token) bool { return strings.EqualFold(t.value, "SearchPaths") }) + 1
	if open == 0 || open == len(found) || found[open].value != "{" {
		return search{}, errors.New("gameinfo.gi has no SearchPaths section")
	}

	// Walk its entries for the first path of each kind.
	floor, entries := found[open].end, found[open+1:]
	first := map[string]token{}
	for len(entries) != 0 && entries[0].value != "}" {
		// An entry is a kind and a path, then sometimes a [condition].
		if len(entries) == 1 || entries[0].value == "{" || entries[1].value == "}" || entries[1].value == "{" {
			entries = nil
			break
		}
		for kind := range strings.SplitSeq(strings.ToLower(entries[0].value), "+") {
			// An empty path keeps a Game entry's place but names no role.
			if known, ok := first[kind]; !ok || kind != "game" && known.value == "" {
				first[kind] = token{value: entries[1].value, start: entries[0].start}
			}
		}
		entries = entries[2:]
		if len(entries) != 0 && strings.HasPrefix(entries[0].value, "[") {
			entries = entries[1:]
		}
	}
	if len(entries) == 0 {
		return search{}, errors.New("gameinfo.gi's SearchPaths section is incomplete")
	}

	// Go before the first Game path, naming the roles a block would take.
	game, ok := first["game"]
	if !ok {
		return search{insertion: floor}, nil
	}
	return search{
		insertion: insertion(text, game.start, floor),
		mod:       cmp.Or(first["mod"].value, game.value),
		write:     cmp.Or(first["write"].value, game.value),
	}, nil
}

// insertion returns the end of the line before the entry at start, moved over
// the comment lines directly above it, such as another tool's opening marker.
// It returns floor, just inside the section, when the entry shares its line.
func insertion(text string, start, floor int) int {
	// Go to the line before the entry.
	line := lineStart(text, start)
	at := previousLineEnd(text, line)
	if at <= floor || strings.TrimSpace(text[line:start]) != "" {
		return floor
	}

	// Move up over each comment line.
	for {
		line = lineStart(text, at)
		above := previousLineEnd(text, line)
		if line == 0 || above < floor || !strings.HasPrefix(strings.TrimSpace(text[line:at]), "//") {
			return at
		}
		at = above
	}
}
