package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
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
	build := func(args ...string) error {
		app := &cli.App{Name: "modlock", Commands: []*cli.Command{Command(&output.Printer{})}}
		return app.RunContext(t.Context(), append([]string{"modlock", "build"}, args...))
	}

	// Build it, then break it.
	printed, _ := outputtest.Capture(t, func() (string, error) { return "", build() })
	if printed != "built "+filepath.Join(dir, project.BuildDir)+"\n" {
		t.Errorf("build printed %q", printed)
	}
	if manifest, err := project.ReadManifest(project.BuildDir); err != nil || manifest.GetSlug() != "arena" {
		t.Errorf("the built mod is %v, %v", manifest, err)
	}
	if err := os.WriteFile("main.luau", []byte("local = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := build(dir); err == nil {
		t.Error("a broken mod was built")
	}
	if err := build("missing"); err == nil || !strings.Contains(err.Error(), "read mod.json") {
		t.Errorf("a missing project returned %v", err)
	}
}

// TestMode builds quickly unless --release asks for the build players run.
func TestMode(t *testing.T) {
	for want, args := range map[project.Mode][]string{project.Dev: nil, project.Release: {"--release"}} {
		app := &cli.App{Name: "modlock", Flags: []cli.Flag{ReleaseFlag}, Action: func(c *cli.Context) error {
			if got := Mode(c); got != want {
				t.Errorf("%q builds in mode %v, want %v", args, got, want)
			}
			return nil
		}}
		if err := app.RunContext(t.Context(), append([]string{"modlock"}, args...)); err != nil {
			t.Fatal(err)
		}
	}
}
