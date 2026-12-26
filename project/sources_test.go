package project

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/paralin/modlock/src/wasm"
)

// TestSourceFiles finds a project's sources by extension, outside the build
// and hidden directories.
func TestSourceFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{
		"main.luau", "lib/util.lua", "lib/build/part.luau", "notes.txt",
		"build/old.luau", ".modlock/modlock/init.luau", "lib/.hidden/x.luau",
	} {
		putFile(t, dir, name, "")
	}
	got, err := sourceFiles(dir, ".luau", ".lua")
	if want := []string{"lib/build/part.luau", "lib/util.lua", "main.luau"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v, %v; want %v", got, err, want)
	}
	if got, err := sourceFiles(filepath.Join(dir, "missing"), ".luau"); err == nil {
		t.Errorf("a missing project has sources %v", got)
	}
}

// TestInstallTree installs the library's files, replacing one that differs
// and leaving one that matches untouched.
func TestInstallTree(t *testing.T) {
	// Install over an old file and a current one that cannot be written.
	dir := t.TempDir()
	putFile(t, dir, LibraryDir+"/kit/old.luau", "old")
	putFile(t, dir, LibraryDir+"/kit/same.luau", "same")
	same := filepath.Join(dir, LibraryDir, "kit", "same.luau")
	before, err := os.Stat(same)
	if err != nil {
		t.Fatal(err)
	}
	library := fstest.MapFS{
		"kit/old.luau":  {Data: []byte("new")},
		"kit/same.luau": {Data: []byte("same")},
		"kit/a/b.luau":  {Data: []byte("deep")},
	}
	if err := installTree(filepath.Join(dir, LibraryDir), library); err != nil {
		t.Fatal(err)
	}

	// Every file holds the library's content.
	for name, file := range library {
		if data, err := os.ReadFile(filepath.Join(dir, LibraryDir, filepath.FromSlash(name))); err != nil || string(data) != string(file.Data) {
			t.Errorf("%s holds %q, %v; want %q", name, data, err, file.Data)
		}
	}
	if after, err := os.Stat(same); err != nil || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("a file that matches was written again: %v", err)
	}

	// A file in the library's place fails the install.
	blocked := t.TempDir()
	putFile(t, blocked, LibraryDir, "a file")
	if err := installTree(filepath.Join(blocked, LibraryDir), library); err == nil || !strings.Contains(err.Error(), "install the modlock library") {
		t.Errorf("installed over a file: %v", err)
	}
}

// TestWriteSources zips the sources uncompressed, with the library's files
// under their new names, and names the zip in the manifest.
func TestWriteSources(t *testing.T) {
	// Zip one source and one of two library files.
	p := &Project{Dir: t.TempDir(), Manifest: &wasm.Manifest{Slug: "duel", Version: "1.0.0", Language: wasm.Manifest_LANGUAGE_LUAU}}
	putFile(t, p.Dir, ManifestFile, `{"slug": "duel", "version": "1.0.0", "language": "LANGUAGE_LUAU"}`)
	putFile(t, p.Dir, "lib/util.luau", "return {}")
	library := fstest.MapFS{"kit/init.luau": {Data: []byte("kit")}, "kit/unused.luau": {Data: []byte("unused")}}
	rename := func(name string) string {
		if strings.Contains(name, "unused") {
			return ""
		}
		return "@" + name
	}
	if err := p.writeSources(wasm.Manifest_RUNTIME_LUAU, []string{"lib/util.luau"}, library, rename); err != nil {
		t.Fatal(err)
	}

	// Read the zip back.
	archive, err := zip.OpenReader(filepath.Join(p.Output(), SourcesEntry))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	want := map[string]string{"lib/util.luau": "return {}", "@kit/init.luau": "kit"}
	if len(archive.File) != len(want) {
		t.Errorf("the zip holds %d files, want %d", len(archive.File), len(want))
	}
	for _, file := range archive.File {
		reader, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		if err != nil || string(data) != want[file.Name] || file.Method != zip.Store {
			t.Errorf("%s holds %q, %v, method %d; want %q stored", file.Name, data, err, file.Method, want[file.Name])
		}
	}

	// The built manifest names it.
	built, err := ReadManifest(p.Output())
	if err != nil || built.GetEntry() != SourcesEntry || built.GetRuntime() != wasm.Manifest_RUNTIME_LUAU {
		t.Errorf("built %v, %v; want entry %s", built, err, SourcesEntry)
	}

	// A source that went away fails the build.
	if err := p.writeSources(wasm.Manifest_RUNTIME_LUAU, []string{"gone.luau"}, library, rename); err == nil || !strings.Contains(err.Error(), "read the sources") {
		t.Errorf("zipped a missing source: %v", err)
	}
}
