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

// newGame writes a game with a stock gameinfo.gi and returns its directory.
func newGame(t *testing.T) string {
	t.Helper()
	gameDir := t.TempDir()
	info := filepath.Join(gameDir, "game", "citadel", "gameinfo.gi")
	stock := "\"GameInfo\"\n{\n\tFileSystem\n\t{\n\t\tSearchPaths\n\t\t{\n\t\t\tGame\t\t\t\tcitadel\n\t\t}\n\t}\n}\n"
	if err := os.MkdirAll(filepath.Dir(info), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(info, []byte(stock), 0o644); err != nil {
		t.Fatal(err)
	}
	return gameDir
}

// material is the one asset of these tests' content that is not a map.
const material = "materials/arena-0123abcd/turf.vmat_c"

// mapContent is the content of a mod that ships the map it plays on, a map its
// scene shows, and a material.
func mapContent() fstest.MapFS {
	return fstest.MapFS{
		"maps/hl_arena.vpk":          {Data: []byte("map archive")},
		"maps/scene-arena/board.vpk": {Data: []byte("scene map archive")},
		material:                     {Data: []byte("material")},
	}
}

// mustMount mounts content in the game for one session.
func mustMount(t *testing.T, gameDir string, content fstest.MapFS) *Mount {
	t.Helper()
	mounted, err := New(gameDir, nil, "", content)
	if err != nil {
		t.Fatal(err)
	}
	return mounted
}

// TestMountCarriesMaps mounts a mod that ships its own maps: their archives
// land beside the package, where the game finds them, and its assets go into
// the package. The next session without the maps removes them.
func TestMountCarriesMaps(t *testing.T) {
	// Find where the session put the played map.
	gameDir, content := newGame(t), mapContent()
	mounted := mustMount(t, gameDir, content)
	found, _ := filepath.Glob(filepath.Join(devmount.Path(gameDir), "*", "maps", "hl_arena.vpk"))
	if len(found) != 1 {
		t.Fatalf("map archives beside the package: %v", found)
	}
	pkgDir := filepath.Dir(filepath.Dir(found[0]))

	// Both maps sit loose beside pak01_dir.vpk, which holds only the material.
	pak, err := vpk.OpenArchive(filepath.Join(pkgDir, "pak01_dir.vpk"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pak.ReadFile(material); err != nil {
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

	// A session whose mods ship no map removes the ones left behind.
	mounted = mustMount(t, gameDir, fstest.MapFS{material: content[material]})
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
	// Rebuild with one more file.
	content := mapContent()
	mounted := mustMount(t, newGame(t), content)
	const sheet = "panorama/styles/arena-1234abcd/hud.vcss_c"
	rebuilt := maps.Clone(content)
	rebuilt[sheet] = &fstest.MapFile{Data: []byte("sheet")}
	if err := mounted.Add(rebuilt); err != nil {
		t.Fatal(err)
	}

	// The new file is loose, and the unchanged material is not.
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
