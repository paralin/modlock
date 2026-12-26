package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/internal/studio"
)

// TestRenderOptions reads the defaults of studio render's flags and refuses
// flags that would do nothing.
func TestRenderOptions(t *testing.T) {
	// read parses studio render flags into a render job.
	read := func(args ...string) (got job, err error) {
		command := studioRenderCommand(&printer{stdout: io.Discard, stderr: io.Discard})
		command.Action = func(c *cli.Context) error {
			got, err = renderJob(c)
			return err
		}
		app := &cli.App{Name: "modlock", Commands: []*cli.Command{command}}
		err = app.RunContext(t.Context(), append([]string{"modlock", "render"}, args...))
		return got, err
	}

	// Check the default model and map flag values.
	got, err := read()
	if err != nil {
		t.Fatal(err)
	}
	models, ok := got.(*studio.Models)
	if !ok {
		t.Fatalf("got %T, want *studio.Models", got)
	}
	if models.TurntablePitch != 15 || models.Fov != 30 || models.Margin != 0.04 || models.Size != 1024 || models.Tint != "ffffff" {
		t.Errorf("the model flags default to %+v", models)
	}
	gotMap, err := read("--map", "dl_a")
	if err != nil {
		t.Fatal(err)
	}
	mp, ok := gotMap.(*studio.Map)
	if !ok || mp.Width != 1920 || mp.Height != 1080 {
		t.Errorf("the map flags default to %+v", gotMap)
	}

	// Refuse a model's flags for a map, and a map's without one.
	for _, args := range [][]string{{"--width", "64"}, {"--map", "dl_a", "--size", "64"}} {
		if _, err := read(args...); err == nil {
			t.Errorf("took %q", args)
		}
	}
	gotSized, err := read("--map", "dl_a", "--width", "64")
	if err != nil {
		t.Fatalf("a map's flags returned %v", err)
	}
	if mp, ok := gotSized.(*studio.Map); !ok || mp.Width != 64 || mp.Name != "dl_a" {
		t.Errorf("a map's flags read as %+v", gotSized)
	}
}

// TestRunRefusesAJobItCannotDraw reads what to draw before it opens the game or
// a browser.
func TestRunRefusesAJobItCannotDraw(t *testing.T) {
	for _, test := range []struct {
		want string
		args []string
	}{
		{"tint must be six hexadecimal RGB digits", []string{"--tint", "red", "a"}},
		{"is not NAME:YAW:PITCH", []string{"--view", "b", "a"}},
		{"missing.txt", []string{"--list", "missing.txt"}},
		{"name at least one model, or a map", nil},
		{"name either models or a --map, not both", []string{"--map", "dl_a", "a"}},
		{"give at least one camera", []string{"--map", "dl_a"}},
		{"a picture's sides must be from 1 to 8192", []string{"--map", "dl_a", "--pose", "a:0:0:0:0:0:0", "--width", "9000"}},
		{"a picture's sides must be from 1 to 8192", []string{"--map", "dl_a", "--pose", "a:0:0:0:0:0:0", "--height", "0"}},
	} {
		dir := filepath.Join(t.TempDir(), "pictures")
		args := append([]string{"studio", "render", "--out", dir}, test.args...)
		if _, err := modlock(t, args...); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%q returned %v, want %q", args, err, test.want)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("a refused job made its directory: %v", err)
		}
	}
}
