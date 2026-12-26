package settings

import (
	"os"
	"path/filepath"
	"testing"
)

// TestFile keeps values across opens.
func TestFile(t *testing.T) {
	// Store two values in turn, in a directory the first one makes.
	path := filepath.Join(t.TempDir(), "kept", "settings.json")
	file, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"corner", "center"} {
		if err := file.Store("hud", 7, "layout", value); err != nil {
			t.Fatal(err)
		}
	}

	// A new open reads the last value, for that mod, player and key only.
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if value, ok := reopened.Value("hud", 7, "layout"); value != "center" || !ok {
		t.Fatalf("got %q, %v; want center", value, ok)
	}
	for _, other := range []struct {
		mod    string
		player uint64
		key    string
	}{{"hud", 8, "layout"}, {"duel", 7, "layout"}, {"hud", 7, "size"}} {
		if value, ok := reopened.Value(other.mod, other.player, other.key); ok {
			t.Errorf("%v read %q", other, value)
		}
	}
}

// TestFileInMemory keeps values without a path, and writes none.
func TestFileInMemory(t *testing.T) {
	t.Chdir(t.TempDir())
	file, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Store("hud", 7, "layout", "corner"); err != nil {
		t.Fatal(err)
	}
	if value, ok := file.Value("hud", 7, "layout"); value != "corner" || !ok {
		t.Fatalf("got %q, %v; want corner", value, ok)
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
		t.Errorf("wrote %v, %v; want nothing", entries, err)
	}
}

// TestFileCorrupt checks that a file that does not decode reports why and
// still opens, empty and able to store.
func TestFileCorrupt(t *testing.T) {
	// Open a file that is cut short.
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"values":[{"mod":"hud"`), 0o644); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path)
	if err == nil || file == nil {
		t.Fatalf("got %v, %v; want an empty file and the reason", file, err)
	}
	if value, ok := file.Value("hud", 0, ""); ok {
		t.Errorf("read %q from a corrupt file", value)
	}

	// The next store replaces it.
	if err := file.Store("hud", 7, "layout", "corner"); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if value, ok := reopened.Value("hud", 7, "layout"); value != "corner" || !ok {
		t.Errorf("got %q, %v; want corner", value, ok)
	}
}

// TestFileStoreFails keeps a value in memory when the file cannot be written.
func TestFileStoreFails(t *testing.T) {
	// Put a file where the directory belongs once the settings are open.
	parent := filepath.Join(t.TempDir(), "kept")
	file, err := Open(filepath.Join(parent, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(parent, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	// The failed store still answers this session.
	if err := file.Store("hud", 7, "layout", "corner"); err == nil {
		t.Fatal("a store without a directory succeeded")
	}
	if value, ok := file.Value("hud", 7, "layout"); value != "corner" || !ok {
		t.Errorf("got %q, %v; want corner", value, ok)
	}
}
