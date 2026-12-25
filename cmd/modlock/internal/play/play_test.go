package play

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
)

// TestFindMods runs a built mod where it is, watches a source project, and
// with --watch=false plays the build a project already has.
func TestFindMods(t *testing.T) {
	// Make a built mod, two projects with builds and an empty directory.
	t.Chdir(t.TempDir())
	const project = `{"slug":"drills","version":"0.1.0","language":"LANGUAGE_LUAU"}`
	for name, data := range map[string]string{
		"built/mod.json": `{"slug":"arena"}`,
		"one/mod.json":   project, "one/build/mod.json": project,
		"two/mod.json": project, "two/build/mod.json": project,
		"empty/README": "",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Find the mods each command line names.
	for _, test := range []struct {
		args    string
		mods    string
		watch   bool
		refused string
	}{
		{args: "built", mods: "built"},
		{args: "one", watch: true},
		{args: "--watch=false one two built", mods: "one/build two/build built"},
		{args: "one two", refused: "watching takes one mod project"},
		{args: "built one", refused: "watching takes one mod project"},
		{args: "empty", refused: "empty is neither a mod project nor a built mod"},
		{args: "missing", refused: "missing is neither a mod project nor a built mod"},
	} {
		out := &output.Printer{Brief: true}
		command := Command(out, nil)
		var mods []string
		var watch bool
		command.Action = func(c *cli.Context) error {
			var err error
			mods, watch, err = findMods(c, out, c.Args().Slice())
			return err
		}
		app := &cli.App{Name: "modlock", Commands: []*cli.Command{command}}
		err := app.RunContext(t.Context(), append([]string{"modlock", "play"}, strings.Fields(test.args)...))
		if test.refused == "" && err != nil || test.refused != "" && (err == nil || !strings.Contains(err.Error(), test.refused)) {
			t.Errorf("%s returned %v, want %q", test.args, err, test.refused)
		}
		var want []string
		for _, name := range strings.Fields(test.mods) {
			dir, err := filepath.Abs(name)
			if err != nil {
				t.Fatal(err)
			}
			want = append(want, dir)
		}
		if watch != test.watch || !slices.Equal(mods, want) {
			t.Errorf("%s plays %q and watches %v, want %q and %v", test.args, mods, watch, want, test.watch)
		}
	}
}
