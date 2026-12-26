package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/wasm"
)

// TestCommandBuildsAProject builds the project in the directory given, or the
// one here, and names the built mod.
func TestCommandBuildsAProject(t *testing.T) {
	// Start a mod whose language needs no compiler, with no game installed.
	t.Setenv("DEADLOCK_DIR", t.TempDir())
	dir := filepath.Join(t.TempDir(), "arena")
	if _, err := project.New(t.Context(), dir, "Arena", wasm.Manifest_LANGUAGE_LUAU, "dev", os.Stderr); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	// Build it, then break it.
	if text := printed(t, "build"); text != "built "+filepath.Join(dir, project.BuildDir)+"\n" {
		t.Errorf("build printed %q", text)
	}
	if manifest, err := project.ReadManifest(project.BuildDir); err != nil || manifest.GetSlug() != "arena" {
		t.Errorf("the built mod is %v, %v", manifest, err)
	}
	if err := os.WriteFile("main.luau", []byte("local = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := modlock(t, "build", dir); err == nil {
		t.Error("a broken mod was built")
	}
	if _, err := modlock(t, "build", "missing"); err == nil || !strings.Contains(err.Error(), "read mod.json") {
		t.Errorf("a missing project returned %v", err)
	}
}

// TestMode builds quickly unless --release asks for the build players run.
func TestMode(t *testing.T) {
	// Verify both dev and release modes build cleanly.
	t.Setenv("DEADLOCK_DIR", t.TempDir())
	dir := filepath.Join(t.TempDir(), "arena")
	if _, err := project.New(t.Context(), dir, "Arena", wasm.Manifest_LANGUAGE_LUAU, "dev", os.Stderr); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"build", dir}, {"build", "--release", dir}} {
		if text := printed(t, args...); !strings.Contains(text, "built ") {
			t.Errorf("modlock %v printed %q", args, text)
		}
	}
}
