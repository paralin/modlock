package sandbox

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/paralin/modlock/source2/vpk"
)

// TestMapSources reads the map's entities as keyvalues from a fixture and from
// a small compiled archive that has no world resource.
func TestMapSources(t *testing.T) {
	// The fixture gives each entity its own fields beside its keyvalues.
	found, err := readEntityFixture(filepath.Join("testdata", entityFixtureFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 3 {
		t.Fatalf("the fixture holds %d entities, want 3", len(found))
	}
	if want := (map[string]any{
		"targetname":   "go",
		"classname":    "point_clientui_world_panel",
		"origin":       []any{625.0, -700.0, 0.1},
		"angles":       []any{0.0, 0.0, 0.0},
		"width":        "200",
		"height":       "200",
		"panel_dpi":    "2.5",
		"ignore_input": "0",
	}); !reflect.DeepEqual(found[0], want) {
		t.Fatalf("the fixture's first entity = %v, want %v", found[0], want)
	}

	// An archive without a world gives the entities of its default_ents lump
	// as the lump stores them.
	archive := filepath.Join(t.TempDir(), "maps", "hl_test.vpk")
	if err := writeTestMap(archive, false); err != nil {
		t.Fatal(err)
	}
	if found, err = readMapArchive(archive, "hl_test"); err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0]["targetname"] != "[PR#]start" || found[0]["origin"] != "10 20 30" {
		t.Fatalf("the archive holds %v, want [PR#]start", found)
	}
}

// TestMapSkipsAPartialSource checks that a map archive whose world lists
// a lump it lacks contributes nothing, and the fixture beside it serves the
// session instead of a mix of both.
func TestMapSkipsAPartialSource(t *testing.T) {
	// Put a broken archive and the fixture in one mod.
	mod := t.TempDir()
	if err := writeTestMap(filepath.Join(mod, "maps", "hl_test.vpk"), true); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", entityFixtureFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(mod, DataDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mod, DataDir, entityFixtureFile), fixture, 0o644); err != nil {
		t.Fatal(err)
	}

	// Read the map's entities.
	var logs []string
	found := mapEntities(Config{Map: "hl_test", Mods: []string{mod}}, func(text string) { logs = append(logs, text) })
	if len(found) != 3 || found[0]["targetname"] != "go" {
		t.Fatalf("read %v, want the fixture's three entities alone", found)
	}
	if len(logs) != 2 || !strings.Contains(logs[0], "missing.vents_c") {
		t.Fatalf("logs = %q, want the archive's failure and the fixture's load", logs)
	}
}

// writeTestMap writes a map archive at vpkPath holding default_ents with one
// entity, the prefab entity [PR#]start. With broken set, it also holds a world
// listing that lump and one the archive lacks.
func writeTestMap(vpkPath string, broken bool) error {
	// Compile the lump.
	if err := os.MkdirAll(filepath.Dir(vpkPath), 0o755); err != nil {
		return err
	}
	lump := map[string]any{
		"m_childLumps": []any{},
		"m_entityKeyValues": []any{
			map[string]any{
				"keyValues3Data": map[string]any{
					"values": map[string]any{
						"targetname": "[PR#]start",
						"classname":  "point_clientui_world_panel",
						"origin":     "10 20 30",
						"angles":     "0 90 0",
						"width":      64,
						"height":     32,
					},
				},
			},
		},
	}
	tree := fstest.MapFS{}
	if err := writeCompiled(tree, "maps/hl_test/entities/default_ents.vents_c", lump); err != nil {
		return err
	}
	if broken {
		world := map[string]any{"m_entityLumps": []any{
			"maps/hl_test/entities/default_ents.vents",
			"maps/hl_test/entities/missing.vents",
		}}
		if err := writeCompiled(tree, "maps/hl_test/world.vwrld_c", world); err != nil {
			return err
		}
	}

	// Pack the archive.
	f, err := os.Create(vpkPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return vpk.Write(f, tree)
}

// writeCompiled stores value in tree as a compiled resource named name.
func writeCompiled(tree fstest.MapFS, name string, value map[string]any) error {
	encoded, err := kv3.Encode(value)
	if err != nil {
		return err
	}
	compiled, err := resource.Write(1, []resource.Block{{Tag: "DATA", Data: encoded}})
	if err != nil {
		return err
	}
	tree[name] = &fstest.MapFile{Data: compiled}
	return nil
}
