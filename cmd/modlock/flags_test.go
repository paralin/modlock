package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/server"
)

// TestFlagsFirst moves flags with their values ahead of a command's arguments,
// and leaves what follows "--" alone.
func TestFlagsFirst(t *testing.T) {
	all := commands(&output.Printer{})
	for line, want := range map[string]string{
		"":                                    "",
		"--json":                              "--json",
		"nosuch a --flag":                     "nosuch a --flag",
		"new my-mod --language go":            "new --language go my-mod",
		"new my-mod --language=go more":       "new --language=go my-mod more",
		"--json new my-mod --name Mine":       "--json new --name Mine my-mod",
		"dev one --no-game two --port 5":      "dev --no-game --port 5 one two",
		"dev one --port":                      "dev --port one",
		"dev one -- --port 5":                 "dev one -- --port 5",
		"publish - --session-file -":          "publish --session-file - -",
		"panorama compile content -o out.vpk": "panorama compile -o out.vpk content",
		"vpk unpack a.vpk out --decompile":    "vpk unpack --decompile a.vpk out",
		"new my-mod --nosuch value":           "new --nosuch my-mod value",
	} {
		args := append([]string{"modlock"}, strings.Fields(line)...)
		before := slices.Clone(args)
		if got := strings.Join(flagsFirst(all, args)[1:], " "); got != want {
			t.Errorf("%q became %q, want %q", line, got, want)
		}
		if !slices.Equal(args, before) {
			t.Errorf("%q was changed in place to %q", line, args)
		}
	}
}

// TestCutStartArgs hands the words after "--" to the mods of a command that
// runs them, and leaves them to any other command.
func TestCutStartArgs(t *testing.T) {
	all := commands(&output.Printer{})
	for _, test := range []struct {
		line string
		kept string
		args []string
	}{
		{"dev -- probe 4", "dev", []string{"probe", "4"}},
		{"play a --port 5 -- x -- y", "play a --port 5", []string{"x", "--", "y"}},
		{"dev a", "dev a", nil},
		{"new a -- b", "new a -- b", nil},
		{"nosuch -- b", "nosuch -- b", nil},
	} {
		// Cut the words.
		ctx, kept := cutStartArgs(t.Context(), all, append([]string{"modlock"}, strings.Fields(test.line)...))
		if got := strings.Join(kept[1:], " "); got != test.kept {
			t.Errorf("%q kept %q, want %q", test.line, got, test.kept)
		}

		// Read them as the server does.
		app := &cli.App{Name: "modlock", Flags: slices.Clone(server.Flags), Action: func(c *cli.Context) error {
			options, err := server.ReadOptions(c)
			if err != nil {
				return err
			}
			if !slices.Equal(options.Args, test.args) {
				t.Errorf("%q gave the mods %q, want %q", test.line, options.Args, test.args)
			}
			return nil
		}}
		if err := app.RunContext(ctx, []string{"modlock"}); err != nil {
			t.Fatal(err)
		}
	}
}
