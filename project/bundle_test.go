package project

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// newScript lays out a script project of files beside a small library that
// stands in for the built one, and returns both.
func newScript(t *testing.T, files map[string]string) (p *Project, library string) {
	t.Helper()
	p = &Project{Dir: t.TempDir(), Manifest: &wasm.Manifest{Slug: "duel", Version: "1.0.0", Language: wasm.Manifest_LANGUAGE_TYPESCRIPT}}
	writeFile(t, p.Dir, ManifestFile, `{"slug": "duel", "version": "1.0.0", "language": "LANGUAGE_TYPESCRIPT"}`)
	for name, content := range files {
		writeFile(t, p.Dir, name, content)
	}
	library = t.TempDir()
	writeFile(t, library, "index.js", "export function sheet(name) { globalThis.sheets = name }\n")
	return p, library
}

// TestBundleDev bundles a script with the library and turns a style sheet
// import into the call that adds the sheet.
func TestBundleDev(t *testing.T) {
	p, library := newScript(t, map[string]string{
		"main.ts":                "import './content/styles/hud.css'\n",
		"content/styles/hud.css": ".Hud { width: 1px; }",
	})
	files, err := p.bundleDev(library, os.Stderr, errors.New("no bundle"), api.BuildOptions{
		EntryPoints: []string{"main.ts"}, Outfile: filepath.Join(p.Output(), ScriptEntry), Plugins: []api.Plugin{p.sheetPlugin()},
	})
	if err != nil || len(files) != 1 {
		t.Fatalf("got %d files, %v; want the script", len(files), err)
	}
	if script := string(files[0].Contents); !strings.Contains(script, "globalThis.sheets") || !strings.Contains(script, `sheet("hud.css")`) {
		t.Errorf("the script does not add the sheet:\n%s", script)
	}
	if _, err := os.Stat(p.Output()); !os.IsNotExist(err) {
		t.Errorf("bundling wrote the build itself: %v", err)
	}
}

// TestBundleDevPaths applies the project's tsconfig paths to a source outside
// the project, as the type check and a release do.
func TestBundleDevPaths(t *testing.T) {
	p, library := newScript(t, map[string]string{
		"mod/main.ts":       "import '../shared/rules'\n",
		"mod/stand-in.ts":   "export const name = 'the stand-in'\n",
		"mod/tsconfig.json": `{"compilerOptions": {"paths": {"game:rules": ["./stand-in.ts"]}}}`,
		"shared/rules.ts":   "import { name } from 'game:rules'\nconsole.log(name)\n",
	})
	p.Dir = filepath.Join(p.Dir, "mod")
	files, err := p.bundleDev(library, os.Stderr, errors.New("no bundle"), api.BuildOptions{EntryPoints: []string{"main.ts"}})
	if err != nil || len(files) != 1 {
		t.Fatalf("got %d files, %v; want the script", len(files), err)
	}
	if script := string(files[0].Contents); !strings.Contains(script, "the stand-in") {
		t.Errorf("the script lacks the module the paths name:\n%s", script)
	}
}

// TestBundleDevLibrary takes every part of the library from one place, the
// project's source or the built library, or fails at the import that would add
// a second copy.
func TestBundleDevLibrary(t *testing.T) {
	const paths = `"modlock": ["./library/index.ts"]`
	for name, test := range map[string]struct{ paths, want, never string }{
		"built library":     {``, "built", "source"},
		"only the types":    {`"modlock/*": ["./types/*"]`, "built", "source"},
		"source":            {paths + `, "modlock/*": ["./library/*"]`, "source", "built"},
		"one path left out": {paths + `, "modlock/quickjs": ["./library/quickjs.ts"]`, "modlock/console does not lead to source", ""},
	} {
		t.Run(name, func(t *testing.T) {
			p, library := newScript(t, map[string]string{
				"main.ts":                       "import 'greeter'\nimport 'modlock'\nimport 'modlock/console'\nimport 'modlock/jsx-runtime'\n",
				"tsconfig.json":                 `{"compilerOptions": {"paths": {` + test.paths + `}}}`,
				"types/quickjs.d.ts":            "export {}\n",
				"library/index.ts":              "import 'modlock/console'\n",
				"library/quickjs.ts":            "import './index'\nconsole.log('source entry')\n",
				"library/console.ts":            "console.log('source console')\n",
				"node_modules/greeter/index.js": "import 'modlock'\n",
			})
			for _, file := range []string{"index", "console", "jsx-runtime"} {
				writeFile(t, library, file+".js", "console.log('built "+file+"')\n")
			}
			var output bytes.Buffer
			files, err := p.bundleDev(library, &output, errors.New("no bundle"), api.BuildOptions{EntryPoints: []string{"main.ts"}})
			script := output.String()
			if err == nil {
				script = string(files[0].Contents)
			}
			if (err != nil) != (test.never == "") || !strings.Contains(script, test.want) || test.never != "" && strings.Contains(script, test.never) {
				t.Errorf("got %v, want %q and no %q in:\n%s", err, test.want, test.never, script)
			}
		})
	}
}

// TestBundleDevFails locates the problem of a script that does not bundle,
// and prints it.
func TestBundleDevFails(t *testing.T) {
	for name, test := range map[string]struct{ source, want string }{
		"missing import": {"\nimport './gone'\n", "./gone"},
		"missing sheet":  {"\nimport './gone.css'\n", "no style sheet at gone.css"},
	} {
		p, library := newScript(t, map[string]string{"main.ts": test.source})
		var output bytes.Buffer
		failure := errors.New("the mod does not bundle")
		_, err := p.bundleDev(library, &output, failure, api.BuildOptions{EntryPoints: []string{"main.ts"}, Plugins: []api.Plugin{p.sheetPlugin()}})
		var check *CheckError
		if !errors.As(err, &check) || !errors.Is(err, failure) || len(check.Diagnostics) != 1 {
			t.Errorf("%s: got %v, want one located problem", name, err)
			continue
		}
		if problem := check.Diagnostics[0]; problem.GetLine() != 2 || filepath.Base(problem.GetFile()) != "main.ts" || !strings.Contains(output.String(), test.want) {
			t.Errorf("%s: located %v and printed %q, want %q on line 2 of main.ts", name, problem, output.String(), test.want)
		}
	}
}

// TestSheetPath names a style sheet by its path under the project's styles,
// and refuses one that is missing, elsewhere or oddly named.
func TestSheetPath(t *testing.T) {
	p, _ := newScript(t, map[string]string{
		"content/styles/hud.css": "", "content/styles/kit/bar-2.css": "", "content/styles/two words.css": "", "src/other.css": "",
	})
	for name, test := range map[string]struct{ path, want string }{
		"content/styles/hud.css":       {"hud.css", ""},
		"content/styles/kit/bar-2.css": {"kit/bar-2.css", ""},
		"content/styles/gone.css":      {"", "no style sheet at gone.css"},
		"src/other.css":                {"", "goes in content/styles/"},
		"content/styles/two words.css": {"", "letters, digits"},
	} {
		got, err := p.sheetPath(filepath.Join(p.Dir, filepath.FromSlash(name)))
		if got != test.path || (err == nil) != (test.want == "") || err != nil && !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got %q, %v; want %q, %q", name, got, err, test.path, test.want)
		}
	}

	// A project with no styles directory has no place for a sheet.
	bare, _ := newScript(t, map[string]string{"hud.css": ""})
	if _, err := bare.sheetPath(filepath.Join(bare.Dir, "hud.css")); err == nil || !strings.Contains(err.Error(), "goes in content/styles/") {
		t.Errorf("without a styles directory: got %v", err)
	}
}

// TestScriptEntry takes a JSX entry over a plain one, in either language.
func TestScriptEntry(t *testing.T) {
	p, _ := newScript(t, map[string]string{"main.ts": ""})
	if got := p.scriptEntry(); got != "main.ts" {
		t.Errorf("the entry is %q, want main.ts", got)
	}
	writeFile(t, p.Dir, "main.tsx", "")
	if got := p.scriptEntry(); got != "main.tsx" {
		t.Errorf("the entry is %q, want main.tsx", got)
	}
	p.Manifest.Language = wasm.Manifest_LANGUAGE_JAVASCRIPT
	if got := p.scriptEntry(); got != "main.js" {
		t.Errorf("the entry is %q, want main.js", got)
	}
}

// TestBuildWorkers bundles each worker in the project's root and src into the
// data directory the host reads, and names one that does not bundle.
func TestBuildWorkers(t *testing.T) {
	// Build two workers, leaving out a source that is none and one too deep.
	p, library := newScript(t, map[string]string{
		"table.worker.ts": "postMessage('table')\n", "src/path.worker.ts": "postMessage('path')\n",
		"src/worker.ts": "", "src/deep/x.worker.ts": "",
	})
	if err := p.buildWorkers(t.Context(), library, os.Stderr, Dev); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(p.Output(), check.DataDir)
	entries, err := os.ReadDir(data)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if want := []string{"path.worker.js", "table.worker.js"}; !slices.Equal(names, want) {
		t.Errorf("built %v, want %v", names, want)
	}
	if script, err := os.ReadFile(filepath.Join(data, "table.worker.js")); err != nil || !strings.Contains(string(script), `postMessage("table")`) {
		t.Errorf("the worker's script is %q, %v", script, err)
	}

	// A worker that does not bundle fails the build by name.
	broken, library := newScript(t, map[string]string{"bad.worker.ts": "import './gone'\n"})
	if err := broken.buildWorkers(t.Context(), library, new(bytes.Buffer), Dev); err == nil || !strings.Contains(err.Error(), "the worker bad.worker.ts does not bundle") {
		t.Errorf("got %v, want the worker's name", err)
	}

	// A mod without workers gets no data directory.
	plain, library := newScript(t, nil)
	if err := plain.buildWorkers(t.Context(), library, os.Stderr, Dev); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plain.Output()); !os.IsNotExist(err) {
		t.Errorf("a mod without workers built %v", err)
	}
}

// TestWriteBuild leaves only the files of the runtime a build chose: its
// entry, the map or symbols that belong to it, and the manifest that names it.
func TestWriteBuild(t *testing.T) {
	// List what each build leaves.
	p, _ := newScript(t, nil)
	left := func(want ...string) {
		t.Helper()
		entries, err := os.ReadDir(p.Output())
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		if !slices.Equal(names, want) {
			t.Errorf("the build holds %v, want %v", names, want)
		}
	}

	// Build for QuickJS, for WebAssembly, then a script with no map.
	if err := p.writeBuild([]byte("js"), []byte("map"), nil, wasm.Manifest_RUNTIME_QUICKJS, ScriptEntry, Entry); err != nil {
		t.Fatal(err)
	}
	left(ScriptEntry, SourceMapEntry, ManifestFile)
	if err := p.writeBuild([]byte("wasm"), nil, []byte("{}"), wasm.Manifest_RUNTIME_WASM, Entry, ScriptEntry); err != nil {
		t.Fatal(err)
	}
	left(ManifestFile, Entry, WasmSymbolsEntry)
	if err := p.writeBuild([]byte("js"), nil, nil, wasm.Manifest_RUNTIME_QUICKJS, ScriptEntry, Entry); err != nil {
		t.Fatal(err)
	}
	left(ScriptEntry, ManifestFile)
	if built, err := ReadManifest(p.Output()); err != nil || built.GetEntry() != ScriptEntry || built.GetRuntime() != wasm.Manifest_RUNTIME_QUICKJS {
		t.Errorf("the manifest is %v, %v; want the script", built, err)
	}
}
