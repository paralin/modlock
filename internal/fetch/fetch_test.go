package fetch

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestDownloadStall downloads from a server that goes silent, before its answer
// or partway through the file, and checks that each download fails and says why.
// A server that keeps sending slowly is left to finish.
func TestDownloadStall(t *testing.T) {
	// Serve one file in three ways.
	const stall = 500 * time.Millisecond
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/silent" {
			<-r.Context().Done()
			return
		}
		for range 4 {
			_, _ = io.WriteString(w, "part")
			_ = http.NewResponseController(w).Flush()
			if r.URL.Path == "/partial" {
				<-r.Context().Done()
				return
			}
			time.Sleep(stall / 3)
		}
	}))
	defer server.Close()

	// The silent ones fail with the reason.
	for _, name := range []string{"/silent", "/partial"} {
		err := download(t.Context(), server.URL+name, filepath.Join(t.TempDir(), "file"), stall)
		if err == nil || !strings.Contains(err.Error(), "sent nothing") {
			t.Errorf("download of %s: %v, want the stall", name, err)
		}
	}

	// The slow one takes longer than the limit in all, and arrives whole.
	path := filepath.Join(t.TempDir(), "file")
	if err := download(t.Context(), server.URL+"/slow", path, stall); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != strings.Repeat("part", 4) {
		t.Fatalf("downloaded %q, %v", data, err)
	}
}

// TestInstallConcurrent installs one directory from several goroutines at
// once, each filling it slowly, and checks that every install succeeds and
// leaves one whole directory and no staging behind.
func TestInstallConcurrent(t *testing.T) {
	// Install into a fresh parent.
	parent := t.TempDir()
	dir := filepath.Join(parent, "tool")

	// Hold every fill until all have started, so they overlap.
	const installs = 4
	var started, wg sync.WaitGroup
	started.Add(installs)
	errs := make([]error, installs)
	for i := range installs {
		wg.Go(func() {
			errs[i] = Install(dir, func(staging string) error {
				started.Done()
				started.Wait()
				if err := os.MkdirAll(staging, 0o755); err != nil {
					return err
				}
				return os.WriteFile(filepath.Join(staging, "tool"), []byte("tool"), 0o644)
			})
		})
	}
	wg.Wait()

	// Every install succeeds, and one whole directory remains.
	for i, err := range errs {
		if err != nil {
			t.Errorf("install %d: %v", i, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "tool")); err != nil || string(data) != "tool" {
		t.Fatalf("installed tool = %q, %v", data, err)
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 1 {
		t.Fatalf("parent holds %v, %v; want the installed directory alone", entries, err)
	}
}

// TestInstallRepairsDamage deletes an installed file, as a cache cleaner may
// while it keeps the directories, and checks that Install fills the directory
// again instead of trusting it, and that a whole install is not filled again.
func TestInstallRepairsDamage(t *testing.T) {
	// Count the fills of one directory.
	dir := filepath.Join(t.TempDir(), "tool")
	fills := 0
	install := func() {
		t.Helper()
		err := Install(dir, func(staging string) error {
			fills++
			if err := os.MkdirAll(filepath.Join(staging, "bin"), 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(staging, "bin", "tool"), []byte("tool"), 0o755)
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// A whole install is filled once.
	install()
	install()
	if fills != 1 {
		t.Fatalf("a whole install filled %d times, want once", fills)
	}

	// Deleting a file leaves a damaged install, which fills again.
	if err := os.Remove(filepath.Join(dir, "bin", "tool")); err != nil {
		t.Fatal(err)
	}
	install()
	if fills != 2 {
		t.Fatalf("a damaged install filled %d times, want twice", fills)
	}

	// The repair restores the file and leaves no staging behind.
	if data, err := os.ReadFile(filepath.Join(dir, "bin", "tool")); err != nil || string(data) != "tool" {
		t.Fatalf("repaired tool = %q, %v", data, err)
	}
	entries, err := os.ReadDir(filepath.Dir(dir))
	if err != nil || len(entries) != 1 {
		t.Fatalf("parent holds %v, %v; want the installed directory alone", entries, err)
	}
}
