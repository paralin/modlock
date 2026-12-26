package dist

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

// TestDownloadStall fails when a server goes silent before or during a body,
// while letting a slow but active server finish.
func TestDownloadStall(t *testing.T) {
	stall := 60 * time.Millisecond
	t.Run("silent header", func(t *testing.T) {
		done := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-done
		}))
		defer func() { close(done); srv.Close() }()
		err := download(t.Context(), srv.URL, filepath.Join(t.TempDir(), "f"), stall)
		if err == nil || !strings.Contains(err.Error(), "sent nothing") {
			t.Fatalf("got %v, want stall error", err)
		}
	})
	t.Run("silent body", func(t *testing.T) {
		done := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "part")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-done
		}))
		defer func() { close(done); srv.Close() }()
		err := download(t.Context(), srv.URL, filepath.Join(t.TempDir(), "f"), stall)
		if err == nil || !strings.Contains(err.Error(), "sent nothing") {
			t.Fatalf("got %v, want stall error", err)
		}
	})
	t.Run("slow active", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for range 4 {
				_, _ = io.WriteString(w, "ok")
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				time.Sleep(20 * time.Millisecond)
			}
		}))
		defer srv.Close()
		out := filepath.Join(t.TempDir(), "f")
		if err := download(t.Context(), srv.URL, out, stall); err != nil {
			t.Fatalf("slow active download failed: %v", err)
		}
		got, err := os.ReadFile(out)
		if err != nil || string(got) != "okokokok" {
			t.Fatalf("got %q, %v", got, err)
		}
	})
}
