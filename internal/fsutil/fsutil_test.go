package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/pkg/errors"
)

// TestLock shares a lock between shared holders, refuses an exclusive one
// beside them, and grants it once they close.
func TestLock(t *testing.T) {
	// Two shared holders keep an exclusive one out.
	path := filepath.Join(t.TempDir(), "lock")
	var shared [2]*os.File
	for i := range shared {
		f, err := Lock(path, false, false)
		if err != nil {
			t.Fatalf("shared lock %d: %v", i, err)
		}
		shared[i] = f
	}
	if _, err := Lock(path, true, false); err != ErrLocked {
		t.Fatalf("exclusive lock beside shared ones: %v, want ErrLocked", err)
	}

	// Closing both grants the exclusive lock, which keeps a shared one out.
	for _, f := range shared {
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	held, err := Lock(path, true, true)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if _, err := Lock(path, false, false); err != ErrLocked {
		t.Fatalf("shared lock beside an exclusive one: %v, want ErrLocked", err)
	}
}

// TestRetry returns an error that no wait can clear after one attempt, and
// renames a file.
func TestRetry(t *testing.T) {
	// An ordinary failure is returned at once.
	failure := errors.New("not busy")
	runs := 0
	if err := Retry(func() error { runs++; return failure }); err != failure || runs != 1 {
		t.Fatalf("Retry = %v after %d runs, want the failure after one", err, runs)
	}

	// Rename replaces the target.
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	for _, path := range []string{from, to} {
		if err := os.WriteFile(path, []byte(filepath.Base(path)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(to); err != nil || string(data) != "from" {
		t.Fatalf("renamed file = %q, %v", data, err)
	}
}

// TestWriteFile replaces a file with the given permissions, whatever the
// earlier file had, and leaves nothing behind when it fails.
func TestWriteFile(t *testing.T) {
	// Replace a file others could read.
	dir := t.TempDir()
	path := filepath.Join(dir, "key")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(path, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new" {
		t.Fatalf("file = %q, %v; want new", data, err)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}

	// A directory with a file in it cannot be replaced, and stays.
	held := filepath.Join(dir, "held")
	if err := os.MkdirAll(filepath.Join(held, "kept"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(held, []byte("new"), 0o600); err == nil {
		t.Fatal("replaced a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("left %v, want only the file and the directory", entries)
	}
}
