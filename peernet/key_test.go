package peernet

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

// TestLoadKeyRefuses keeps a file it cannot read rather than giving the PC a
// new peer, and ends the peer's run with the reason.
func TestLoadKeyRefuses(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "peer.pem")
	for _, text := range []string{"", "not a key", "-----BEGIN KEY-----\nYQ==\n-----END KEY-----\n"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		err := NewService("https://service.test", path, fixedSignIn{}).Run(t.Context(), nil)
		if err == nil || !strings.Contains(err.Error(), "read peer.pem") {
			t.Errorf("%q: the peer ended with %v", text, err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != text {
			t.Errorf("%q: the file is now %q, %v", text, data, err)
		}
	}
	if key, err := LoadKey(dir); key != nil || err == nil {
		t.Errorf("loaded %v from a directory, %v", key, err)
	}
}
