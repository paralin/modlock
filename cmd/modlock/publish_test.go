package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/wasm"
)

// TestPublishRefusesBeforeItBuilds checks invalid publish flag combinations
// and missing inputs fail before building the project.
func TestPublishRefusesBeforeItBuilds(t *testing.T) {
	keepConfig(t)
	dir := filepath.Join(t.TempDir(), "demo")
	if _, err := project.New(t.Context(), dir, "Demo", wasm.Manifest_LANGUAGE_LUAU, "dev", os.Stderr); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	refused(t, "leave out --session-file", "publish", "--playtest", "--session-file", "session.json")
	refused(t, "--playtest publishes to hyperline only", "publish", "--playtest", "--to", "github")
	refused(t, "demo is not linked", "publish", "--playtest")
	refused(t, "read the sign-in", "publish", "--session-file", "missing.json")
	refused(t, "read mod.json", "publish", "missing")
	if _, err := os.Stat("build"); !os.IsNotExist(err) {
		t.Errorf("a refused publish built the project: %v", err)
	}
}
