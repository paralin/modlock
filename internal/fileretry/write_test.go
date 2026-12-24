package fileretry

import (
	"os"
	"path/filepath"
	"testing"
)

// TestWriteFile checks that WriteFile creates a file, replaces one without
// writing over the bytes a reader of the old file has open, and leaves no
// temporary file behind, even when the write fails.
func TestWriteFile(t *testing.T) {
	// alone fails unless dir holds only names.
	alone := func(dir string, names int) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != names {
			t.Fatalf("directory holds %v", entries)
		}
	}

	// Create the file, then keep a second name for it.
	dir := t.TempDir()
	path, old := filepath.Join(dir, "state.json"), filepath.Join(dir, "old.json")
	if err := WriteFile(path, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	alone(dir, 1)
	if err := os.Link(path, old); err != nil {
		t.Skip("the disk has no hard links:", err)
	}

	// Replace it. The old file stays whole under its other name.
	if err := WriteFile(path, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{path: "second", old: "first"} {
		if data, err := os.ReadFile(name); err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v", filepath.Base(name), data, err)
		}
	}
	alone(dir, 2)

	// A path that cannot be replaced keeps what it holds.
	taken := filepath.Join(dir, "taken")
	if err := os.MkdirAll(filepath.Join(taken, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(taken, []byte("third"), 0o600); err == nil {
		t.Fatal("wrote over a directory")
	}
	alone(dir, 3)
}
