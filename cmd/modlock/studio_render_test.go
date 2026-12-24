package main

import (
	"testing"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
)

// TestRenderOptions reads the defaults a tool's render shares with the
// command's, and refuses flags that would do nothing.
func TestRenderOptions(t *testing.T) {
	// read reads the options of a command line.
	read := func(args ...string) (options renderOptions, err error) {
		command := studioRenderCommand(&output.Printer{})
		command.Action = func(c *cli.Context) error {
			var err error
			options, err = readRenderOptions(c)
			return err
		}
		app := &cli.App{Name: "modlock", Commands: []*cli.Command{command}}
		err = app.RunContext(t.Context(), append([]string{"modlock", "render"}, args...))
		return options, err
	}

	// Compare what the flags default to.
	got, err := read()
	if err != nil {
		t.Fatal(err)
	}
	want := defaultRenderOptions()
	if got.turntablePitch != want.turntablePitch || got.fov != want.fov || got.margin != want.margin || got.size != want.size ||
		got.tint != want.tint || got.width != want.width || got.height != want.height || got.dir != want.dir {
		t.Errorf("the flags default to %+v, and a tool's render to %+v", got, want)
	}

	// Refuse a model's flags for a map, and a map's without one.
	for _, args := range [][]string{{"--width", "64"}, {"--map", "dl_a", "--size", "64"}} {
		if _, err := read(args...); err == nil {
			t.Errorf("took %q", args)
		}
	}
	if options, err := read("--map", "dl_a", "--width", "64"); err != nil || options.width != 64 || options.world != "dl_a" {
		t.Errorf("a map's flags read as %+v, %v", options, err)
	}
}
