package session

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/paralin/modlock/devmount"
	"github.com/paralin/modlock/source2/vpk"
)

const testMaterial = "materials/arena-0123abcd/turf.vmat_c"

func mapContent() fstest.MapFS {
	return fstest.MapFS{
		"maps/hl_arena.vpk":          {Data: []byte("map archive")},
		"maps/scene-arena/board.vpk": {Data: []byte("scene map archive")},
		testMaterial:                 {Data: []byte("material")},
	}
}

func newMountGame(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "game", "citadel", "gameinfo.gi")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	gi := "\"GameInfo\"\n{\n\tFileSystem\n\t{\n\t\tSearchPaths\n\t\t{\n\t\t\tGame\tcitadel\n\t\t}\n\t}\n}\n"
	if err := os.WriteFile(path, []byte(gi), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestMountCarriesMaps mounts a mod that ships its own maps: their archives
// land beside the package, where the game finds them, and its assets go into
// the package. The next session without the maps removes them.
func TestMountCarriesMaps(t *testing.T) {
	gameDir, content := newMountGame(t), mapContent()
	mounted, err := mountRenderer(gameDir, nil, "", content)
	if err != nil {
		t.Fatal(err)
	}
	found, _ := filepath.Glob(filepath.Join(devmount.Path(gameDir), "*", "maps", "hl_arena.vpk"))
	if len(found) != 1 {
		t.Fatalf("map archives beside the package: %v", found)
	}
	pkgDir := filepath.Dir(filepath.Dir(found[0]))

	pak, err := vpk.OpenArchive(filepath.Join(pkgDir, "pak01_dir.vpk"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pak.ReadFile(testMaterial); err != nil {
		t.Fatalf("material in the package: %v", err)
	}
	for _, name := range []string{"maps/hl_arena.vpk", "maps/scene-arena/board.vpk"} {
		if got, err := os.ReadFile(filepath.Join(pkgDir, filepath.FromSlash(name))); err != nil || !bytes.Equal(got, content[name].Data) {
			t.Fatalf("%s beside the package: %q, %v", name, got, err)
		}
		if _, err := pak.ReadFile(name); err == nil {
			t.Fatalf("%s is inside the package", name)
		}
	}
	if err := mounted.Close(); err != nil {
		t.Fatal(err)
	}

	mounted, err = mountRenderer(gameDir, nil, "", fstest.MapFS{testMaterial: content[testMaterial]})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(found[0]); !os.IsNotExist(err) {
		t.Fatalf("a previous session's map stayed: %v", err)
	}
	if err := mounted.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestMountAddsRebuiltFiles adds a rebuild's new files loose beside the
// package, and only those.
func TestMountAddsRebuiltFiles(t *testing.T) {
	content := mapContent()
	mounted, err := mountRenderer(newMountGame(t), nil, "", content)
	if err != nil {
		t.Fatal(err)
	}
	const sheet = "panorama/styles/arena-1234abcd/hud.vcss_c"
	rebuilt := maps.Clone(content)
	rebuilt[sheet] = &fstest.MapFile{Data: []byte("sheet")}
	if err := mounted.Add(rebuilt); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(mounted.dir, filepath.FromSlash(sheet))); err != nil || string(got) != "sheet" {
		t.Fatalf("rebuilt sheet beside the package: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(mounted.dir, "materials")); !os.IsNotExist(err) {
		t.Fatalf("an unchanged file was written loose: %v", err)
	}
	if err := mounted.Close(); err != nil {
		t.Fatal(err)
	}
}
