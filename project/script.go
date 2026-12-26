package project

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing/fstest"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/internal/rules"
	"github.com/paralin/modlock/internal/toolchain"
	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// ScriptEntry is the bundled JavaScript's file name in a built mod.
const ScriptEntry = "mod.js"

// SourceMapEntry is the file beside a built script that maps its lines and
// symbols back to the project's sources.
const SourceMapEntry = ScriptEntry + ".map"

// WasmSymbolsEntry is the file beside a compiled WebAssembly module that maps
// function indices back to their debug names.
const WasmSymbolsEntry = Entry + ".symbols.json"

// libraryDir is where a script project's copy of the modlock library's
// declarations lives, so the type checker and editors resolve imports of
// modlock. The compilers resolve modlock to the built library instead.
var libraryDir = filepath.Join("node_modules", "modlock")

// libraryPackage is the declarations' package.json.
const libraryPackage = `{
  "name": "modlock",
  "type": "module",
  "types": "index.d.ts",
  "sideEffects": false
}
`

// scriptMain returns the source entry of a TypeScript or JavaScript project.
func scriptMain(language wasm.Manifest_Language) string {
	if language == wasm.Manifest_LANGUAGE_JAVASCRIPT {
		return "main.js"
	}
	return "main.ts"
}

// scriptEntry returns the project's source entry: scriptMain, or its JSX
// form, such as main.tsx, when the project has that instead.
func (p *Project) scriptEntry() string {
	main := scriptMain(p.Manifest.GetLanguage())
	if _, err := os.Stat(filepath.Join(p.Dir, main+"x")); err == nil {
		return main + "x"
	}
	return main
}

// buildScript type checks a TypeScript or JavaScript project. A release build
// of a mod that asks for RUNTIME_WASM compiles it with scriptc and ships the
// module once checkTwin finds it behaves as the QuickJS bundle does; any other
// build, or a module scriptc cannot compile or that differs, bundles it with
// the library into one script for QuickJS: a release with Rolldown, minified,
// and a dev build with esbuild, which needs no download and keeps the script
// readable.
func (p *Project) buildScript(ctx context.Context, output io.Writer, mode Mode) error {
	// Install the library's declarations, then build the mod's script and each
	// script its workers run.
	library, err := js.Library(ctx)
	if err != nil {
		return err
	}
	if err := installLibrary(library, p.Dir); err != nil {
		return err
	}
	if err := p.writeMissingScriptConfig(output); err != nil {
		return err
	}
	if err := p.buildMain(ctx, library, output, mode); err != nil {
		return err
	}
	return p.buildWorkers(ctx, library, output, mode)
}

// writeMissingScriptConfig writes the tsconfig.json that modlock new writes
// into a script project that has none, such as a mod written by hand, and
// says so in output. The type check runs tsgo on the project directory, which
// fails without one, and editors read the same file. A project's own
// configuration is never replaced.
func (p *Project) writeMissingScriptConfig(output io.Writer) error {
	// Write the default beside the sources.
	file := filepath.Join(p.Dir, "tsconfig.json")
	if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.WriteFile(file, []byte(scriptConfigFor(p.Manifest.GetLanguage())), 0o644); err != nil {
		return errors.Wrap(err, "write the default tsconfig.json")
	}
	_, _ = fmt.Fprintln(output, "wrote tsconfig.json, the default TypeScript configuration, since the mod had none")
	return nil
}

// buildMain checks the types of the mod's sources and builds its script. A
// mod that asked for WebAssembly but cannot have it still builds, so it stays
// playable, and the build ends on a warning that names why, below the
// diagnostics where it is seen.
func (p *Project) buildMain(ctx context.Context, library string, output io.Writer, mode Mode) error {
	// Check the types, locating each error.
	tsgo, err := toolchain.Tsgo(ctx)
	if err != nil {
		return err
	}
	printed, err := p.runTool(exec.CommandContext(ctx, tsgo, "--project", p.Dir, "--pretty", "false"), output)
	if err != nil {
		return typeErrors(tsgoDiagnostics(p.Dir, printed))
	}

	// Bundle the script. A release build checks the minified bundle against
	// the plain dev bundle, then compiles with scriptc when the mod asks for
	// WebAssembly, shipping the module only when it behaves as the bundle does.
	script, sourceMap, err := p.bundle(ctx, library, p.scriptEntry(), output, mode)
	if err != nil {
		return err
	}
	if mode == Release {
		written, _, err := p.bundle(ctx, library, p.scriptEntry(), output, Dev)
		if err != nil {
			return err
		}
		if err := p.checkBundle(ctx, output, written, script); err != nil {
			return err
		}
	}
	var fallback error
	if mode == Release && p.Manifest.GetRuntime() == wasm.Manifest_RUNTIME_WASM {
		module, symbols, err := p.compileScriptc(ctx, library, tsgo, output)
		if err == nil {
			err = p.checkTwin(ctx, output, module, script)
		}
		// A canceled build keeps the previous one: scriptc was stopped, which
		// does not mean that it cannot compile the mod.
		if err := ctx.Err(); err != nil {
			return err
		}
		if err == nil {
			return p.writeBuild(module, nil, symbols, wasm.Manifest_RUNTIME_WASM, Entry, ScriptEntry)
		}
		fallback = err
	}

	// Ship the bundle.
	if err := p.writeBuild(script, sourceMap, nil, wasm.Manifest_RUNTIME_QUICKJS, ScriptEntry, Entry); err != nil {
		return err
	}
	if fallback != nil {
		_, _ = fmt.Fprintf(output, "warning: the mod asks for RUNTIME_WASM, but %v, so this build runs on QuickJS\n", fallback)
	}
	return nil
}

// bundle bundles the project's source entry and the library into one script
// for QuickJS, and returns it with a map of its lines: a release with
// Rolldown and a dev build with esbuild.
func (p *Project) bundle(ctx context.Context, library, entry string, output io.Writer, mode Mode) ([]byte, []byte, error) {
	// Bundle a dev build in this process, its map named from the build
	// directory.
	if mode == Release {
		return p.bundleRolldown(ctx, library, entry, output)
	}
	options := api.BuildOptions{
		EntryPoints:     []string{entry},
		AbsWorkingDir:   p.Dir,
		Outfile:         filepath.Join(p.Output(), ScriptEntry),
		Sourcemap:       api.SourceMapExternal,
		SourcesContent:  api.SourcesContentExclude,
		Bundle:          true,
		Format:          api.FormatIIFE,
		Platform:        api.PlatformNeutral,
		MainFields:      []string{"module", "main"},
		Target:          api.ES2023,
		JSX:             api.JSXAutomatic,
		JSXImportSource: "modlock",
		Plugins:         []api.Plugin{p.sheetPlugin(), p.libraryPlugin(library)},
		LogLevel:        api.LogLevelSilent,
	}
	config := filepath.Join(p.Dir, "tsconfig.json")
	if _, err := os.Stat(config); err == nil {
		options.Tsconfig = config
	}
	result := api.Build(options)

	// Print and locate each bundling error.
	if len(result.Errors) != 0 {
		messages := api.FormatMessages(result.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage})
		_, _ = io.WriteString(output, strings.Join(messages, ""))
		return nil, nil, unbundled(esbuildDiagnostics(p.Dir, result.Errors))
	}

	// Tell the script from its map.
	var script, sourceMap []byte
	for _, file := range result.OutputFiles {
		if strings.HasSuffix(file.Path, ".map") {
			sourceMap = file.Contents
		} else {
			script = file.Contents
		}
	}
	return script, sourceMap, nil
}

// workerSuffix ends the name of a source a mod's worker runs, such as
// table.worker.ts, which builds to table.worker.js in the built mod's data
// directory: the host reads a worker's script from the mod's files, and a
// release ships that directory.
const workerSuffix = ".worker.ts"

// workerEntries returns the project's worker sources, from its root and its
// src directory, by their paths from the project.
func (p *Project) workerEntries() ([]string, error) {
	var entries []string
	for _, dir := range []string{".", "src"} {
		found, err := filepath.Glob(filepath.Join(p.Dir, dir, "*"+workerSuffix))
		if err != nil {
			return nil, err
		}
		for _, file := range found {
			entries = append(entries, filepath.Join(dir, filepath.Base(file)))
		}
	}
	return entries, nil
}

// buildWorkers bundles each worker source with the library's worker entry
// into one script, with the bundler the mod's own script uses. The types were
// checked with the mod's.
func (p *Project) buildWorkers(ctx context.Context, library string, output io.Writer, mode Mode) error {
	entries, err := p.workerEntries()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		script, _, err := p.bundle(ctx, library, entry, output, mode)
		if err != nil {
			return errors.Wrapf(err, "the worker %s does not bundle", entry)
		}
		name := strings.TrimSuffix(filepath.Base(entry), ".ts") + ".js"
		if err := writeFile(filepath.Join(p.Output(), check.DataDir, name), script); err != nil {
			return err
		}
	}
	return nil
}

// sheetNamespace is the esbuild namespace of a style sheet import.
const sheetNamespace = "modlock-sheet"

// sheetPath returns the path, under the project's content/styles/ directory,
// of the style sheet at file, as the library's sheet call names it, or why a
// script cannot import file as a sheet.
func (p *Project) sheetPath(file string) (string, error) {
	// Compare the real paths, since the bundler may name either through a
	// symbolic link.
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return "", errors.Errorf("no style sheet at %s", filepath.Base(file))
	}
	outside := errors.Errorf("a style sheet goes in %s/styles/, which the build compiles into the mod's content", ContentDir)
	styles, err := filepath.EvalSymlinks(filepath.Join(p.Dir, ContentDir, "styles"))
	if err != nil {
		return "", outside
	}

	// Name the sheet by its path under the styles directory.
	rest, err := filepath.Rel(styles, real)
	if err != nil || !filepath.IsLocal(rest) {
		return "", outside
	}
	rest = filepath.ToSlash(rest)
	if !rules.IsSheetPath(rest) {
		return "", errors.Errorf("a style sheet's path is letters, digits, '_', '-' and '.': %s", rest)
	}
	return rest, nil
}

// sheetModule is the script an import of the style sheet at path becomes: a
// call that adds the sheet to every interface the mod shows.
func sheetModule(path string) string {
	name, _ := json.Marshal(path)
	return "import { sheet } from 'modlock'\nsheet(" + string(name) + ")\n"
}

// sheetPlugin turns each import of a .css file into sheetModule, so
// import './content/styles/hud.css' adds the compiled sheet to the mod's
// interfaces. Rolldown's release build does the same in rolldown.ts.
func (p *Project) sheetPlugin() api.Plugin {
	return api.Plugin{Name: "modlock-sheet", Setup: func(build api.PluginBuild) {
		build.OnResolve(api.OnResolveOptions{Filter: `\.css$`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			file := args.Path
			if !filepath.IsAbs(file) {
				file = filepath.Join(args.ResolveDir, file)
			}
			path, err := p.sheetPath(file)
			return api.OnResolveResult{Path: path, Namespace: sheetNamespace}, err
		})
		build.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: sheetNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			contents := sheetModule(args.Path)
			return api.OnLoadResult{Contents: &contents, ResolveDir: p.Dir, Loader: api.LoaderJS}, nil
		})
	}}
}

// writeBuild replaces the built mod's entry with content, its JS source map
// with sourceMap, and its WASM symbol map with wasmSymbols (removing any nil
// sidecar), then updates the manifest and removes the other runtime's stale
// entry.
func (p *Project) writeBuild(content, sourceMap, wasmSymbols []byte, runtime wasm.Manifest_Runtime, entry, stale string) error {
	// Replace the entry, then write or drop each symbol sidecar so stale maps
	// never outlive their build.
	if err := os.MkdirAll(p.Output(), 0o755); err != nil {
		return errors.Wrap(err, "write the build")
	}
	if err := replaceFile(filepath.Join(p.Output(), entry), content); err != nil {
		return errors.Wrap(err, "write the build")
	}
	if err := writeOrRemove(filepath.Join(p.Output(), SourceMapEntry), sourceMap, "source map"); err != nil {
		return err
	}
	if err := writeOrRemove(filepath.Join(p.Output(), WasmSymbolsEntry), wasmSymbols, "wasm symbol map"); err != nil {
		return err
	}

	// Name it in the manifest, then drop the entry the manifest stopped naming.
	if err := p.writeBuiltManifest(runtime, entry); err != nil {
		return err
	}
	return writeOrRemove(filepath.Join(p.Output(), stale), nil, "build")
}

// installLibrary installs the declarations of the built library in library
// into the script project in dir, removing any other file there.
func installLibrary(library, dir string) error {
	// Gather the declarations, every .d.ts file outside the source scriptc
	// compiles, and the package that names them.
	files := fstest.MapFS{"package.json": {Data: []byte(libraryPackage)}}
	built := os.DirFS(library)
	err := fs.WalkDir(built, ".", func(name string, entry fs.DirEntry, err error) error {
		// Skip that source and every file but the declarations.
		if err != nil {
			return err
		}
		if name == js.Scriptc {
			return fs.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(name, ".d.ts") {
			return nil
		}

		// Read the declaration.
		content, err := fs.ReadFile(built, name)
		files[name] = &fstest.MapFile{Data: content}
		return err
	})
	if err != nil {
		return errors.Wrap(err, "install the modlock library")
	}

	// Install them, then remove the rest, keeping the directories they fill.
	installed := filepath.Join(dir, libraryDir)
	if err := installTree(installed, files); err != nil {
		return err
	}
	err = fs.WalkDir(os.DirFS(installed), ".", func(name string, entry fs.DirEntry, err error) error {
		// Keep what the library installed.
		if err != nil {
			return err
		}
		if _, err := fs.Stat(files, name); err == nil {
			return nil
		}
		if err := os.RemoveAll(filepath.Join(installed, filepath.FromSlash(name))); err != nil || !entry.IsDir() {
			return err
		}
		return fs.SkipDir
	})
	return errors.Wrap(err, "install the modlock library")
}

// libraryPlugin resolves modlock and each path under it as a release does: to
// the project's own TypeScript source of the library when its tsconfig.json
// paths lead the QuickJS entry there, and otherwise to the built library.
func (p *Project) libraryPlugin(library string) api.Plugin {
	type own struct{}
	const entry = "modlock/quickjs"
	return api.Plugin{Name: "modlock-library", Setup: func(build api.PluginBuild) {
		source := func(name string) (api.ResolveResult, bool) {
			found := build.Resolve(name, api.ResolveOptions{ResolveDir: p.Dir, Kind: api.ResolveJSImportStatement, PluginData: own{}})
			return found, len(found.Errors) == 0 && strings.HasSuffix(found.Path, ".ts") && !strings.HasSuffix(found.Path, ".d.ts")
		}
		usesSource := sync.OnceValue(func() bool {
			_, ok := source(entry)
			return ok
		})

		build.OnResolve(api.OnResolveOptions{Filter: `^modlock(/|$)`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			if _, ok := args.PluginData.(own); ok {
				return api.OnResolveResult{}, nil
			}
			var found api.ResolveResult
			if usesSource() {
				name := args.Path
				if name == "modlock" || name == "modlock/jsx-runtime" {
					name = entry
				}
				var ok bool
				if found, ok = source(name); !ok {
					return api.OnResolveResult{}, errors.Errorf("tsconfig.json maps modlock to source, but %s does not lead to source", args.Path)
				}
			} else {
				target := filepath.ToSlash(library) + strings.TrimPrefix(args.Path, "modlock")
				found = build.Resolve(target, api.ResolveOptions{ResolveDir: p.Dir, Importer: args.Importer, Kind: args.Kind})
			}
			result := api.OnResolveResult{Path: found.Path, Errors: found.Errors}
			if !found.SideEffects {
				result.SideEffects = api.SideEffectsFalse
			}
			return result, nil
		})
	}}
}
