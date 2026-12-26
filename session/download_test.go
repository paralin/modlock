package session

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeArchive writes a zip archive of the entries named, each holding its own
// name, and returns its path.
func writeArchive(t *testing.T, entries ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "host.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	archive := zip.NewWriter(file)
	for _, name := range entries {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(name)); err != nil && !strings.HasSuffix(name, "/") {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestExtract unpacks an archive with its directories.
func TestExtract(t *testing.T) {
	dir := t.TempDir()
	if err := extract(writeArchive(t, "modlock-host.exe", "bin/", "bin/quickjs.wasm"), dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"modlock-host.exe", "bin/quickjs.wasm"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != name {
			t.Errorf("%s holds %q, %v", name, data, err)
		}
	}
}

// TestExtractRefuses writes nothing outside the directory, and fails on a file
// that is no archive.
func TestExtractRefuses(t *testing.T) {
	// Refuse an entry that climbs out.
	parent := t.TempDir()
	dir := filepath.Join(parent, "host")
	err := extract(writeArchive(t, "../escaped"), dir)
	if err == nil || !strings.Contains(err.Error(), `unsafe entry "../escaped"`) {
		t.Fatalf("a climbing entry gave %v", err)
	}
	if _, err := os.Stat(filepath.Join(parent, "escaped")); !os.IsNotExist(err) {
		t.Fatalf("a climbing entry was written: %v", err)
	}

	// Refuse a file that is no archive.
	page := filepath.Join(parent, "page.html")
	if err := os.WriteFile(page, []byte("not found"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := extract(page, dir); err == nil {
		t.Fatal("a page was unpacked as an archive")
	}
}

// TestDownloadNeedsARelease names MODLOCK_HOST to a build that has no release
// to download a host from.
func TestDownloadNeedsARelease(t *testing.T) {
	if _, err := DownloadHost(t.Context(), "dev"); err == nil || !strings.Contains(err.Error(), "set MODLOCK_HOST") {
		t.Fatalf("a development build got %v", err)
	}
}
