package mount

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

// TestMountCarriesMaps mounts a mod that ships its own map: the map's
// archive lands beside the package where the game finds it, its assets go
// into the package, a rebuild adds only its changed files loose beside it, and
// the next session without the map removes it.
func TestMountCarriesMaps(t *testing.T) {
	// A game with a stock gameinfo.gi, and a mod's content with its maps.
	gameDir := t.TempDir()
	info := filepath.Join(gameDir, "game", "citadel", "gameinfo.gi")
	stock := "\"GameInfo\"\n{\n\tFileSystem\n\t{\n\t\tSearchPaths\n\t\t{\n\t\t\tGame\t\t\t\tcitadel\n\t\t}\n\t}\n}\n"
	if err := os.MkdirAll(filepath.Dir(info), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(info, []byte(stock), 0o644); err != nil {
		t.Fatal(err)
	}
	arena := []byte("map archive")
	scene := []byte("scene map archive")
	content := fstest.MapFS{
		"maps/hl_arena.vpk":                    {Data: arena},
		"maps/scene-arena/board.vpk":           {Data: scene},
		"materials/arena-0123abcd/turf.vmat_c": {Data: []byte("material")},
	}

	// The session mounts the maps beside the package and the assets in it.
	mounted, err := New(gameDir, nil, "", content)
	if err != nil {
		t.Fatal(err)
	}

	// Verify the played and scene map archives sit loose beside pak01_dir.vpk.
	found, _ := filepath.Glob(filepath.Join(devmount.Path(gameDir), "*", "maps", "hl_arena.vpk"))
	if len(found) != 1 {
		t.Fatalf("map archives beside the package: %v", found)
	}
	mapped := found[0]
	if got, err := os.ReadFile(mapped); err != nil || !bytes.Equal(got, arena) {
		t.Fatalf("map archive beside the package: %q, %v", got, err)
	}
	pkgDir := filepath.Dir(filepath.Dir(mapped))
	if got, err := os.ReadFile(filepath.Join(pkgDir, "maps", "scene-arena", "board.vpk")); err != nil || !bytes.Equal(got, scene) {
		t.Fatalf("scene map archive beside the package: %q, %v", got, err)
	}

	// Verify pak01_dir.vpk holds only non-map assets.
	pak, err := vpk.OpenArchive(filepath.Join(pkgDir, "pak01_dir.vpk"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pak.ReadFile("materials/arena-0123abcd/turf.vmat_c"); err != nil {
		t.Fatalf("material in the package: %v", err)
	}
	for _, name := range []string{"maps/hl_arena.vpk", "maps/scene-arena/board.vpk"} {
		if _, err := pak.ReadFile(name); err == nil {
			t.Fatalf("%s is inside the package", name)
		}
	}

	// A rebuild adds its new files loose beside the archive, and only those.
	rebuilt := maps.Clone(content)
	rebuilt["panorama/styles/arena-1234abcd/hud.vcss_c"] = &fstest.MapFile{Data: []byte("sheet")}
	if err := mounted.Add(rebuilt); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(mounted.dir, "panorama", "styles", "arena-1234abcd", "hud.vcss_c")); err != nil || string(got) != "sheet" {
		t.Fatalf("rebuilt sheet beside the package: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(mounted.dir, "materials")); !os.IsNotExist(err) {
		t.Fatalf("an unchanged file was written loose: %v", err)
	}
	if err := mounted.Close(); err != nil {
		t.Fatal(err)
	}

	// A session whose mods ship no map removes the one left behind.
	delete(content, "maps/hl_arena.vpk")
	delete(content, "maps/scene-arena/board.vpk")
	if mounted, err = New(gameDir, nil, "", content); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mapped); !os.IsNotExist(err) {
		t.Fatalf("a previous session's map stayed: %v", err)
	}
	if err := mounted.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestWritePackageStaysInside writes a package whose file name climbs out of
// it, as a name that skipped check.ContentName would, and checks that the
// write fails and nothing lands beside the package.
func TestWritePackageStaysInside(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "package")
	err := writePackage(dir, fstest.MapFS{"maps/../../pak01_dir.vpk": {Data: []byte("stock")}})
	if err == nil {
		t.Fatal("a climbing name was written")
	}
	if _, err := os.Stat(filepath.Join(parent, "pak01_dir.vpk")); !os.IsNotExist(err) {
		t.Fatalf("the write left the package: %v", err)
	}
}
