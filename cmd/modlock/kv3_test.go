package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestKV3PrintsAResource prints a compiled layout's data as JSON and lists its
// blocks.
func TestKV3PrintsAResource(t *testing.T) {
	// Print the data of a layout.
	useProject(t, menu)
	printed(t, "panorama", "compile", "-o", "tree", "content")
	const layout = "tree/panorama/layout/menu.vxml_c"
	var data struct {
		// AST is the layout's tree.
		AST map[string]any `json:"m_AST"`
	}
	if err := json.Unmarshal([]byte(printed(t, "kv3", layout)), &data); err != nil || data.AST == nil {
		t.Errorf("the layout holds %v, %v", data, err)
	}

	// List the blocks, print the compiler's record and refuse another.
	blocks := printed(t, "kv3", "--blocks", layout)
	for _, want := range []string{"RED2 ", "LaCo "} {
		if !strings.Contains(blocks, want) {
			t.Errorf("the blocks lack %q:\n%s", want, blocks)
		}
	}
	if red := printed(t, "kv3", "--block", "RED2", layout); !json.Valid([]byte(red)) {
		t.Errorf("RED2 printed %q", red)
	}
	refused(t, "list the blocks with --blocks", "kv3", "--block", "NOPE", layout)
	refused(t, "truncated", "kv3", "--blocks", "content/panorama/scripts/menu.js")
}

// TestReadInput takes one name, of a loose file or of one inside the archive
// --archive names.
func TestReadInput(t *testing.T) {
	useProject(t, map[string]string{"game/scripts/a.txt": "not a resource"})
	printed(t, "vpk", "pack", "game", "a.vpk")
	refused(t, "name one file", "kv3")
	refused(t, "name one file", "kv3", "a", "b")
	refused(t, "missing", "kv3", "missing")
	refused(t, "missing.vpk", "kv3", "--archive", "missing.vpk", "scripts/a.txt")
	refused(t, "scripts/b.txt", "kv3", "--archive", "a.vpk", "scripts/b.txt")
	refused(t, "truncated", "kv3", "--archive", "a.vpk", "scripts/a.txt")
}
