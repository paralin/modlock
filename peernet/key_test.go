package peernet

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestLoadKey creates a key only its owner can read, and reads the same key
// back on the next start.
func TestLoadKey(t *testing.T) {
	// Create the key.
	path := filepath.Join(t.TempDir(), "peer.pem")
	created, err := LoadKey(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}

	// Read it back.
	read, err := LoadKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if !read.Equals(created) {
		t.Error("the second start read another key")
	}
}
