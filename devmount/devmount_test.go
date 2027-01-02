package devmount

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stock is a clean installation's gameinfo.gi.
const stock = "\"GameInfo\"\n{\n\tFileSystem\n\t{\n\t\tSearchPaths\n\t\t{\n\t\t\tGame\t\t\t\tcitadel\n\t\t}\n\t}\n}\n"

// installation writes a clean installation and returns its directory and its
// gameinfo.gi.
func installation(t *testing.T) (gameDir, info string) {
	t.Helper()
	gameDir = t.TempDir()
	info = filepath.Join(gameDir, "game", "citadel", "gameinfo.gi")
	if err := os.MkdirAll(filepath.Dir(info), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(info, []byte(stock), 0o644); err != nil {
		t.Fatal(err)
	}
	return gameDir, info
}

// TestMountReplacesWholeFile checks that a mount never writes over the bytes
// of the installation's gameinfo.gi, which a second name for the old file
// still reads whole, and that it leaves no other file behind.
func TestMountReplacesWholeFile(t *testing.T) {
	gameDir, info := installation(t)
	old := filepath.Join(gameDir, "old.gi")
	if err := os.Link(info, old); err != nil {
		t.Skip("the disk has no hard links:", err)
	}
	if err := Mount(gameDir, "package"); err != nil {
		t.Fatal(err)
	}

	// The old file is whole, and the mounted one took its place alone.
	kept, err := os.ReadFile(old)
	if err != nil {
		t.Fatal(err)
	}
	if string(kept) != stock {
		t.Fatalf("the mount wrote over the old file:\n%s", kept)
	}
	mounted, err := os.ReadFile(info)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mounted), Name) {
		t.Fatalf("no session block:\n%s", mounted)
	}
	entries, err := os.ReadDir(filepath.Dir(info))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("%s left behind", entry.Name())
		}
	}
}

// TestForeign reads the installation's gameinfo.gi and leaves a missing one
// without entries.
func TestForeign(t *testing.T) {
	gameDir, info := installation(t)
	if got := Foreign(gameDir); len(got) != 0 {
		t.Fatalf("stock installation named %q", got)
	}
	const foreign = "// Deadlock Mod Manager - Start\n\"GameInfo\" { FileSystem { SearchPaths { Game citadel/addons\n// HYPERLINE PANORAMA BEGIN\nGame citadel/hyperline/ab\n// HYPERLINE PANORAMA END\nGame citadel } } }\n"
	if err := os.WriteFile(info, []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}
	want := []string{"Deadlock Mod Manager", "citadel/addons", "HYPERLINE PANORAMA"}
	if got := Foreign(gameDir); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("Foreign() = %q, want %q", got, want)
	}
	if err := os.Remove(info); err != nil {
		t.Fatal(err)
	}
	if got := Foreign(gameDir); len(got) != 0 {
		t.Fatalf("missing file named %q", got)
	}
}

// TestClearStale walks a mount through its owners: a live session keeps it,
// a session that ended without unmounting leaves it for ClearStale, and a
// clean installation is left untouched.
func TestClearStale(t *testing.T) {
	gameDir, info := installation(t)
	read := func() string {
		data, err := os.ReadFile(info)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	// A clean installation has nothing to clear.
	if err := ClearStale(gameDir); err != nil {
		t.Fatal(err)
	}

	// A live session keeps its mount.
	held, err := Hold(gameDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Mount(gameDir, "package"); err != nil {
		t.Fatal(err)
	}
	if err := ClearStale(gameDir); err != ErrRunning {
		t.Fatalf("clear beside a live session: %v", err)
	}
	if read() == stock {
		t.Fatal("a live session lost its mount")
	}

	// A session that ended without unmounting leaves a stale block.
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ClearStale(gameDir); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != stock {
		t.Fatalf("stale block kept:\n%s", got)
	}

	// A block from before the lock file counts as stale too.
	if err := os.Remove(filepath.Join(Path(gameDir), lockName)); err != nil {
		t.Fatal(err)
	}
	if err := Mount(gameDir, "package"); err != nil {
		t.Fatal(err)
	}
	if err := ClearStale(gameDir); err != nil || read() != stock {
		t.Fatalf("unlocked block kept: %v", err)
	}
}
