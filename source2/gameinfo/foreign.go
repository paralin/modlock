package gameinfo

import (
	"bytes"
	"cmp"
	"slices"
	"strings"
)

// otherManagerPaths are Game search paths that other mod managers add to
// gameinfo.gi. They name another manager's setup even when its marker
// comments are missing.
var otherManagerPaths = []string{
	"citadel/addons",
	"citadel/dmm_localization_default",
}

// entry is a foreign entry found at an offset in gameinfo.gi.
type entry struct {
	at    int
	label string
}

// Foreign returns the entries in source that other mod tools added, in the
// order they appear: the names of other tools' BEGIN blocks, the Deadlock Mod
// Manager wrapper, and the Game paths other mod managers add. It leaves out
// Modlock's own block. Source that does not parse still yields the comments
// found before the parse error.
func Foreign(source []byte) []string {
	var found []entry

	// Read comments line by line for blocks and the Deadlock Mod Manager wrapper.
	for at := 0; at < len(source); {
		end := len(source)
		if next := bytes.IndexByte(source[at:], '\n'); next >= 0 {
			end = at + next
		}
		if label, ok := foreignComment(bytes.TrimSpace(source[at:end])); ok {
			found = append(found, entry{at: at, label: label})
		}
		if end == len(source) {
			break
		}
		at = end + 1
	}

	// Read the first SearchPaths section for mod manager paths.
	if tokens, err := tokens(string(source)); err == nil {
		found = append(found, foreignPaths(tokens)...)
	}

	// Report each entry once, in the order the file names them.
	slices.SortStableFunc(found, func(a, b entry) int { return cmp.Compare(a.at, b.at) })
	out := make([]string, 0, len(found))
	for _, item := range found {
		if !slices.Contains(out, item.label) {
			out = append(out, item.label)
		}
	}
	return out
}

// foreignComment returns the label of a comment that marks another tool's
// entries, or false when the line marks none.
func foreignComment(line []byte) (string, bool) {
	if !bytes.HasPrefix(line, []byte("//")) {
		return "", false
	}
	// Deadlock Mod Manager wraps its SearchPaths edits in Start and End comments.
	if bytes.HasPrefix(bytes.TrimSpace(line[2:]), []byte("Deadlock Mod Manager")) {
		return "Deadlock Mod Manager", true
	}
	text := string(bytes.TrimSpace(line[2:]))
	if !strings.HasSuffix(text, " BEGIN") {
		return "", false
	}
	name := strings.TrimSpace(strings.TrimSuffix(text, " BEGIN"))
	if name == "" || name == "MODLOCK DEV" {
		return "", false
	}
	return name, true
}

// foreignPaths returns the Game paths in the first SearchPaths section that
// another mod manager adds, at the offsets of their keys.
func foreignPaths(found []token) []entry {
	open := slices.IndexFunc(found, func(t token) bool { return strings.EqualFold(t.value, "SearchPaths") })
	if open < 0 || open+1 >= len(found) || found[open+1].value != "{" {
		return nil
	}
	var out []entry
	for index := open + 2; index < len(found); {
		key := found[index].value
		if key == "}" {
			break
		}
		if index+1 >= len(found) || key == "{" || found[index+1].value == "}" || found[index+1].value == "{" {
			break
		}
		kinds, path := strings.Split(strings.ToLower(key), "+"), found[index+1].value
		if slices.Contains(kinds, "game") {
			clean := cleanPath(path)
			if slices.Contains(otherManagerPaths, clean) {
				out = append(out, entry{at: found[index].start, label: clean})
			}
		}
		index = entryAfter(found, index)
	}
	return out
}
