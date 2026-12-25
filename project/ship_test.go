package project

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/src/wasm"
)

// TestShipMap ships the project's map, keeps the copy while the map is
// unchanged, and replaces it when the map changes.
func TestShipMap(t *testing.T) {
	// Ship the map and read the copy.
	p := &Project{Dir: t.TempDir(), Manifest: &wasm.Manifest{Slug: "parry", Map: "arena"}}
	target := filepath.Join(p.Output(), check.MapsDir, "arena.vpk")
	shipped := func(want string) os.FileInfo {
		t.Helper()
		if err := p.shipMap(); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(target); err != nil || string(got) != want {
			t.Errorf("map %q, %v; want %q", got, err, want)
		}
		info, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}

	// An unchanged map keeps the very file a running session reads.
	writeFile(t, p.Dir, "maps/arena.vpk", "first")
	first := shipped("first")
	if again := shipped("first"); !os.SameFile(first, again) {
		t.Error("an unchanged map was copied again")
	}

	// A change ships, even one of the same size.
	source := filepath.Join(p.Dir, check.MapsDir, "arena.vpk")
	writeFile(t, p.Dir, "maps/arena.vpk", "other")
	if err := os.Chtimes(source, time.Time{}, first.ModTime().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	shipped("other")
	writeFile(t, p.Dir, "maps/arena.vpk", "second map")
	shipped("second map")
	if entries, err := os.ReadDir(filepath.Dir(target)); err != nil || len(entries) != 1 {
		t.Errorf("shipped %v, %v; want the map alone", entries, err)
	}
}

// TestShipMapStock ships nothing for a mod that names no map, one of the
// game's own, or a path outside the maps directory.
func TestShipMapStock(t *testing.T) {
	for _, name := range []string{"", "dl_midtown", "../secret"} {
		p := &Project{Dir: t.TempDir(), Manifest: &wasm.Manifest{Slug: "parry", Map: name}}
		writeFile(t, p.Dir, "secret.vpk", "outside")
		if err := p.shipMap(); err != nil {
			t.Errorf("map %q: %v", name, err)
		}
		if _, err := os.Stat(p.Output()); !os.IsNotExist(err) {
			t.Errorf("map %q shipped a file: %v", name, err)
		}
	}
}

// TestShipDirReplaces replaces the shipped directory whole, removes it once
// the project has none, and leaves it in place when the copy fails.
func TestShipDirReplaces(t *testing.T) {
	// Ship a file, then another in its place.
	p := &Project{Dir: t.TempDir(), Manifest: &wasm.Manifest{}}
	data := filepath.Join(p.Dir, check.DataDir)
	shipped := func(want ...string) {
		t.Helper()
		entries, err := os.ReadDir(filepath.Join(p.Output(), check.DataDir))
		if err != nil && !os.IsNotExist(err) || len(entries) != len(want) {
			t.Fatalf("shipped %v, %v; want %v", entries, err, want)
		}
		for i, entry := range entries {
			if entry.Name() != want[i] {
				t.Fatalf("shipped %v, want %v", entries, want)
			}
		}
	}
	for _, name := range []string{"first.txt", "second.txt"} {
		writeFile(t, p.Dir, "data/"+name, name)
		if err := p.shipDir(check.DataDir); err != nil {
			t.Fatal(err)
		}
		shipped(name)
		if err := os.Remove(filepath.Join(data, name)); err != nil {
			t.Fatal(err)
		}
	}

	// A file in the directory's place cannot be copied.
	if err := os.Remove(data); err != nil {
		t.Fatal(err)
	}
	writeFile(t, p.Dir, "data", "a file")
	if err := p.shipDir(check.DataDir); err == nil {
		t.Error("a file shipped as a directory")
	}
	shipped("second.txt")

	// Without the directory, none ships.
	if err := os.Remove(data); err != nil {
		t.Fatal(err)
	}
	if err := p.shipDir(check.DataDir); err != nil {
		t.Fatal(err)
	}
	shipped()
}
