package project

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/internal/toolchain/sourcemap"
	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// TestBuildRelease checks that a release bundles a script mod minified with
// Rolldown and a dev build bundles it readable with esbuild, both keeping the
// mod's code and turning a style sheet import into the call that adds it. The
// dev build's source map leads its lines back to the source; a release holds
// no map.
func TestBuildRelease(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads Node and Rolldown")
	}
	ctx := context.Background()
	p, err := New(ctx, filepath.Join(t.TempDir(), "probe"), "", wasm.Manifest_LANGUAGE_TYPESCRIPT, "", io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	// Import a sheet from the content styles directory.
	styles := filepath.Join(p.Dir, ContentDir, "styles", "hud")
	if err := os.MkdirAll(styles, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(styles, "board.css"), []byte(".Board { color: red; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(p.Dir, p.scriptEntry())
	source, err := os.ReadFile(main)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, append([]byte("import './content/styles/hud/board.css'\n"), source...), 0o644); err != nil {
		t.Fatal(err)
	}

	built := map[Mode]string{}
	for _, mode := range []Mode{Dev, Release} {
		if err := p.Build(ctx, io.Discard, mode); err != nil {
			t.Fatalf("build mode %d: %v", mode, err)
		}
		script, err := os.ReadFile(filepath.Join(p.Output(), ScriptEntry))
		if err != nil {
			t.Fatal(err)
		}
		built[mode] = string(script)
		locateGreeting(t, p, main, string(script))
	}
	for mode, script := range built {
		if !strings.Contains(script, "Hello from Probe!") {
			t.Errorf("build mode %d lost the greeting", mode)
		}
		if !strings.Contains(script, "hud/board.css") {
			t.Errorf("build mode %d does not add the sheet", mode)
		}
	}
	layouts, _ := filepath.Glob(filepath.Join(p.Output(), "panorama", "layout", "*", "hud", "board.css.vxml_c"))
	if len(layouts) != 1 {
		t.Errorf("the build holds sheet layouts %v", layouts)
	}

	// A sheet outside the styles directory fails each build at its import.
	if err := os.WriteFile(filepath.Join(p.Dir, "board.css"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, append([]byte("import './board.css'\n"), source...), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []Mode{Dev, Release} {
		err := p.Build(ctx, io.Discard, mode)
		var check *CheckError
		if !errors.As(err, &check) || len(check.Diagnostics) == 0 ||
			!strings.Contains(check.Diagnostics[0].Message, "content/styles/") ||
			filepath.Base(check.Diagnostics[0].File) != p.scriptEntry() {
			t.Errorf("build mode %d of a sheet outside the styles directory: %v %v", mode, err, check.Diagnostics)
		}
	}
	if len(built[Release]) >= len(built[Dev])/2 {
		t.Errorf("release is %d bytes, dev %d: not minified", len(built[Release]), len(built[Dev]))
	}
	if strings.Count(built[Release], "\n") > 2 {
		t.Errorf("release has %d lines, want one", strings.Count(built[Release], "\n")+1)
	}
}

// TestBundleRolldownError checks that a mod Rolldown cannot bundle fails with
// a located diagnostic.
func TestBundleRolldownError(t *testing.T) {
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
	p := &Project{Dir: dir, Manifest: &wasm.Manifest{}}
	_, _, err = p.bundleRolldown(ctx, library, p.scriptEntry(), io.Discard)
	var check *CheckError
	if !errors.As(err, &check) {
		t.Fatalf("got %v, want a CheckError", err)
	}
	if len(check.Diagnostics) == 0 || !strings.Contains(check.Diagnostics[0].Message, "missing") {
		t.Fatalf("diagnostics %v do not name the missing import", check.Diagnostics)
	}
	if got := check.Diagnostics[0].File; got != filepath.Join(dir, "main.ts") {
		t.Errorf("diagnostic file %q, want main.ts", got)
	}
}

// TestBundleOneLibrary checks that a release bundle holds one copy of the
// library, whichever part of it a project maps to source and whichever file
// imports it first, or fails at the import that would add a second copy. The
// library keeps the mod's handlers, so with two copies the host would call only
// the handlers in one of them.
func TestBundleOneLibrary(t *testing.T) {
	// Resolve the library and its TypeScript source.
	if testing.Short() {
		t.Skip("downloads Node and Rolldown")
	}
	ctx := context.Background()
	library, err := js.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	source, err := filepath.Abs("../js/src")
	if err != nil {
		t.Fatal(err)
	}
	source = filepath.ToSlash(source)

	// Each mod shows an interface and handles chat, and imports a package and a
	// style sheet that each import modlock before the mod does.
	const mod = "import 'greeter'\nimport './content/styles/board.css'\nimport { onChat } from 'modlock'\n" +
		"import { arena } from 'modlock/console'\nonChat(() => console.log(arena, <panel />))\n"
	for name, c := range map[string]struct {
		paths   string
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
				"main.tsx":                         mod,
				"content/styles/board.css":         "",
				"tsconfig.json":                    `{"compilerOptions": {"module": "esnext", "moduleResolution": "bundler", "paths": {` + c.paths + `}}}`,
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
			p := &Project{Dir: dir, Manifest: &wasm.Manifest{}}
			script, _, err := p.bundleRolldown(ctx, library, "main.tsx", io.Discard)
			if c.refused != "" {
				var check *CheckError
				if !errors.As(err, &check) || len(check.Diagnostics) == 0 || !strings.Contains(check.Diagnostics[0].Message, c.refused) {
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

// locateGreeting checks that the dev build's source map leads the bundle's
// greeting back to its line in main.
func locateGreeting(t *testing.T, p *Project, main, script string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(p.Output(), SourceMapEntry))
	if err != nil {
		t.Fatal(err)
	}
	sources, err := sourcemap.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	const greeting = "Hello from Probe!"
	before, _, _ := strings.Cut(script, greeting)
	line := strings.Count(before, "\n") + 1
	column := len(before) - strings.LastIndex(before, "\n")
	at, ok := sources.Locate(line, column)
	source, _ := os.ReadFile(main)
	before, _, _ = strings.Cut(string(source), greeting)
	want := strings.Count(before, "\n") + 1

	// The bundler names the source by its real path, which differs from the
	// project's when a temporary directory sits behind a symbolic link.
	mapped, _ := filepath.EvalSymlinks(filepath.Join(p.Output(), filepath.FromSlash(at.Source)))
	real, _ := filepath.EvalSymlinks(main)
	if !ok || mapped != real || at.Line != want {
		t.Errorf("the greeting at bundle line %d maps to %+v %v, want %s:%d", line, at, ok, main, want)
	}
}
