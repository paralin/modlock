package publish

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"strings"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/paralin/modlock/src/wasm"
)

// TestAddPath adds a file to an archive under another name, and fails for one
// that is missing.
func TestAddPath(t *testing.T) {
	// Archive one file.
	source := filepath.Join(t.TempDir(), "mod.js")
	if err := os.WriteFile(source, []byte("code"), 0o644); err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	if err := addPath(archive, "demo-1.0.0/mod/mod.js", source); err != nil {
		t.Fatal(err)
	}
	if err := addPath(archive, "gone", source+".gone"); !says(err, "write the archive") {
		t.Errorf("a missing file: got %v", err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	// Read it back.
	reader, err := zip.NewReader(bytes.NewReader(data.Bytes()), int64(data.Len()))
	if err != nil {
		t.Fatal(err)
	}
	file, err := reader.Open("demo-1.0.0/mod/mod.js")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if content, err := io.ReadAll(file); err != nil || string(content) != "code" {
		t.Errorf("the archive holds %q, %v", content, err)
	}
}

// TestArchiveNeedsRelease refuses to pack a build that has no release, whose
// command line there is nowhere to download from, and writes nothing.
func TestArchiveNeedsRelease(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("packs this executable on Windows")
	}
	dir := t.TempDir()
	mod := &Mod{Dir: dir, Manifest: &wasm.Manifest{Slug: "demo", Version: "1.0.0", Entry: "mod.js"}}
	if path, err := Archive(t.Context(), mod, "", dir); path != "" || !says(err, "has no release") {
		t.Errorf("got %q, %v; want a refusal", path, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("wrote %v, %v", entries, err)
	}
}

// TestPackMissingEntry fails for a built mod whose entry is gone, rather than
// uploading the rest.
func TestPackMissingEntry(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mod.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	mod := &Mod{Dir: dir, Manifest: &wasm.Manifest{Slug: "demo", Entry: "mod.js"}}
	if body, err := packUpload(mod); body != nil || !says(err, "pack the built mod") {
		t.Errorf("packed %d bytes, %v; want a failure", len(body), err)
	}
}

func says(err error, text string) bool {
	if text == "" {
		return err == nil
	}
	return err != nil && strings.Contains(err.Error(), text)
}
