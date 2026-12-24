package session

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestReadContentTakesMapArchives reads the archive of each map a mod ships,
// played or shown in a scene panel, and its assets, and leaves out the files a
// played map is built from.
func TestReadContentTakesMapArchives(t *testing.T) {
	// Lay out a built mod.
	mod := t.TempDir()
	for name, data := range map[string]string{
		"maps/hl_arena.vpk":                    "map archive",
		"maps/hl_arena.bsp":                    "quake collision",
		"maps/scene-arena/board.vpk":           "scene map archive",
		"materials/arena-0123abcd/turf.vmat_c": "material",
	} {
		path := filepath.Join(mod, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Read its content.
	content, err := ReadContent([]string{mod})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"maps/hl_arena.vpk", "maps/scene-arena/board.vpk", "materials/arena-0123abcd/turf.vmat_c"}
	if got := slices.Sorted(maps.Keys(content)); !slices.Equal(got, want) {
		t.Errorf("content %q, want %q", got, want)
	}
	if got := string(content["maps/hl_arena.vpk"].Data); got != "map archive" {
		t.Errorf("the map's archive holds %q", got)
	}
}
