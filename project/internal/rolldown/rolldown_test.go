package rolldown

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/js"
	"github.com/pkg/errors"
)

// TestBundleError checks that a mod Rolldown cannot bundle fails with
// a located diagnostic.
func TestBundleError(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads Node and Rolldown")
	}
	ctx := context.Background()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.ts"), []byte("import { x } from './missing.js'\nconsole.log(x)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	library, err := js.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = Bundle(ctx, Source{Dir: dir, Entry: "main.ts", Library: library}, io.Discard)
	var problems Problems
	if !errors.As(err, &problems) {
		t.Fatalf("got %v, want Problems", err)
	}
	if len(problems) == 0 || !strings.Contains(problems[0].Message, "missing") {
		t.Fatalf("problems %v do not name the missing import", problems)
	}
	if got := problems[0].File; got != filepath.Join(dir, "main.ts") {
		t.Errorf("problem in %q, want main.ts", got)
	}
}

// TestBundleOneLibrary checks that a release bundle holds one copy of the
// library, whichever part of it a project maps to source and whichever file
// imports it first, or fails at the import that would add a second copy. The
// library keeps the mod's handlers, so with two copies the host would call only
// the handlers in one of them.
func TestBundleOneLibrary(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads Node and Rolldown")
	}
	ctx := context.Background()
	library, err := js.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	source, err := filepath.Abs("../../../js/src")
	if err != nil {
		t.Fatal(err)
	}
	source = filepath.ToSlash(source)

	// Each mod shows an interface and handles chat, and imports a package and a
	// style sheet that each import modlock before the mod does.
	const mod = "import 'greeter'\nimport './styles/board.css'\nimport { onChat } from 'modlock'\n" +
		"import { arena } from 'modlock/console'\nonChat(() => console.log(arena, <panel />))\n"
	for name, c := range map[string]struct {
		// paths is what tsconfig.json maps.
		paths string
		// refused is the import the build fails at, or empty when it bundles.
		refused string
	}{
		"built library":         {``, ""},
		"no JSX runtime":        {`"modlock": ["` + source + `/index.ts"], "modlock/*": ["` + source + `/*"]`, ""},
		"nothing under modlock": {`"modlock": ["` + source + `/index.ts"]`, ""},
		"one path left out": {
			`"modlock": ["` + source + `/index.ts"], "modlock/quickjs": ["` + source + `/quickjs.ts"]`,
			"modlock/console",
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Write the mod, with a built modlock among its packages.
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for file, text := range map[string]string{
				"main.tsx":         mod,
				"styles/board.css": "",
				"tsconfig.json": `{"compilerOptions": {"module": "esnext", "moduleResolution": "bundler",` +
					` "paths": {` + c.paths + `}}}`,
				"node_modules/greeter/package.json": `{"name": "greeter", "main": "index.js"}`,
				"node_modules/greeter/index.js":     "import { onStart } from 'modlock'\nonStart(() => console.log('hello'))\n",
				"node_modules/modlock/package.json": `{"name": "modlock"}`,
				"node_modules/modlock/index.js":     "export const onStart = () => {}\n",
				"node_modules/modlock/console.js":   "export const arena = {}\n",
			} {
				path := filepath.Join(dir, filepath.FromSlash(file))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			// A path that leads out of the source fails the build by name.
			bundled := Source{Dir: dir, Entry: "main.tsx", Library: library, Styles: filepath.Join(dir, "styles")}
			script, _, err := Bundle(ctx, bundled, io.Discard)
			if c.refused != "" {
				var problems Problems
				if !errors.As(err, &problems) || !strings.Contains(problems[0].Message, c.refused) {
					t.Fatalf("got %v, want a problem that names %s", err, c.refused)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}

			// Each copy of the library calls the host's bridge in one place.
			if copies := strings.Count(string(script), ".hostCall("); copies != 1 {
				t.Fatalf("the bundle holds %d copies of the library, want 1", copies)
			}
			if !strings.Contains(string(script), "hello") {
				t.Fatal("the bundle lost the package's handler")
			}
		})
	}
}
