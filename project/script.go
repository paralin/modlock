package project

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/internal/fileretry"
	"github.com/paralin/modlock/internal/npm"
	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/project/internal/bloodjsbuild"
	"github.com/paralin/modlock/project/internal/diagnostic"
	"github.com/paralin/modlock/project/internal/rolldown"
	"github.com/paralin/modlock/project/internal/scriptcbuild"
	"github.com/paralin/modlock/project/internal/starter"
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

// scriptEntry returns the project's source entry, main.ts or main.js, or its JSX
// form, such as main.tsx, when the project has that instead.
func (p *Project) scriptEntry() string {
	main := starter.ScriptMain(p.Manifest.GetLanguage())
	if _, err := os.Stat(filepath.Join(p.Dir, main+"x")); err == nil {
		return main + "x"
	}
	return main
}

// buildScript type checks a TypeScript or JavaScript project. A release build
// of a mod that asks for RUNTIME_WASM compiles it with BloodJS direct AOT
// WebAssembly (or scriptc when MODLOCK_WASM_COMPILER=scriptc) and ships the
// module once checkTwin finds it behaves as the QuickJS bundle does; any other
// build, or a module the compiler cannot compile or that differs, bundles it
// with the library into one script for QuickJS: a release with Rolldown,
// minified, and a dev build with esbuild, which needs no download and keeps
// the script readable.
func (p *Project) buildScript(ctx context.Context, output io.Writer, mode Mode) error {
	// Install the library's declarations, then build the mod's script and each
	// script its workers run.
	library, err := js.Library(ctx)
	if err != nil {
		return err
	}
	if err := installDeclarations(library, p.Dir); err != nil {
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
	// Keep the project's own.
	file := filepath.Join(p.Dir, "tsconfig.json")
	if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	// Write the default, and say so.
	if err := os.WriteFile(file, []byte(starter.ScriptConfig(p.Manifest.GetLanguage())), 0o644); err != nil {
		return errors.Wrap(err, "write the default tsconfig.json")
	}
	_, _ = fmt.Fprintln(output, "wrote tsconfig.json, the default TypeScript configuration, since the mod had none")
	return nil
}

// buildMain checks the types of the mod's sources and builds its script.
func (p *Project) buildMain(ctx context.Context, library string, output io.Writer, mode Mode) error {
	// Check the types, locating each error.
	tsgo, err := npm.Tsgo(ctx)
	if err != nil {
		return err
	}
	check := exec.CommandContext(ctx, tsgo, "--project", p.Dir, "--pretty", "false")
	if problems, err := p.run(check, output, diagnostic.Tsgo); err != nil {
		return &CheckError{Err: errTypes, Diagnostics: problems}
	}

	// Bundle a release minified, and a dev build with a map of its lines, named
	// from the build directory.
	if mode == Release {
		return p.buildRelease(ctx, library, tsgo, output)
	}
	script, sourceMap, err := p.bundleMainDev(library, output)
	if err != nil {
		return err
	}
	return p.writeBuild(script, sourceMap, nil, wasm.Manifest_RUNTIME_QUICKJS, ScriptEntry, Entry)
}

// bundleMainDev bundles the mod's script and the library into one readable
// script for QuickJS, and returns it with its source map.
func (p *Project) bundleMainDev(library string, output io.Writer) (script, sourceMap []byte, err error) {
	files, err := p.bundleDev(library, output, errors.New("the mod does not bundle"), api.BuildOptions{
		EntryPoints:     []string{p.scriptEntry()},
		Outfile:         filepath.Join(p.Output(), ScriptEntry),
		Sourcemap:       api.SourceMapExternal,
		JSX:             api.JSXAutomatic,
		JSXImportSource: "modlock",
		Plugins:         []api.Plugin{p.sheetPlugin()},
	})
	if err != nil {
		return nil, nil, err
	}
	for _, file := range files {
		if strings.HasSuffix(file.Path, ".map") {
			sourceMap = file.Contents
		} else {
			script = file.Contents
		}
	}
	return script, sourceMap, nil
}

// buildRelease bundles and minifies the mod's script with Rolldown and refuses
// a bundle that does less than the dev build's. It then compiles the mod with
// BloodJS direct AOT WebAssembly (or scriptc when MODLOCK_WASM_COMPILER=scriptc)
// when the mod asks and the compiler can, shipping the module only when it
// behaves as the bundle does. A mod that asked for WebAssembly still builds, so
// it stays playable, and the build ends on a warning that names why, below the
// diagnostics where it is seen.
func (p *Project) buildRelease(ctx context.Context, library, tsgo string, output io.Writer) error {
	// Bundle it and check the bundle, which ships unless the mod asks for
	// WebAssembly and is the reference when it does.
	bundled, sourceMap, err := p.bundleRelease(ctx, library, p.scriptEntry(), output)
	if err != nil {
		return err
	}
	written, _, err := p.bundleMainDev(library, output)
	if err != nil {
		return err
	}
	if err := p.checkBundle(ctx, output, written, bundled); err != nil {
		return err
	}
	shipBundle := func() error {
		return p.writeBuild(bundled, sourceMap, nil, wasm.Manifest_RUNTIME_QUICKJS, ScriptEntry, Entry)
	}
	if p.Manifest.GetRuntime() != wasm.Manifest_RUNTIME_WASM {
		return shipBundle()
	}

	// Compile it and check it against the bundle. BloodJS direct AOT is the
	// default RUNTIME_WASM compiler; set MODLOCK_WASM_COMPILER=scriptc to opt
	// back into scriptc.
	var module, symbols []byte
	var fallback error
	if useScriptcCompiler() {
		source := scriptcbuild.Source{Dir: p.Dir, Entry: p.scriptEntry(), Library: library, Tsgo: tsgo}
		module, symbols, fallback = scriptcbuild.Compile(ctx, source, output)
	} else {
		module, fallback = bloodjsbuild.Compile(ctx, bundled, bloodjsbuild.Options{}, output)
	}
	if fallback == nil {
		fallback = p.checkTwin(ctx, output, module, bundled)
	}

	// A canceled build keeps the previous one: scriptc was stopped, which does
	// not mean that it cannot compile the mod.
	if err := ctx.Err(); err != nil {
		return err
	}

	// Ship the module, or the bundle when the module failed.
	if fallback == nil {
		return p.writeBuild(module, nil, symbols, wasm.Manifest_RUNTIME_WASM, Entry, ScriptEntry)
	}
	if err := shipBundle(); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(output, "warning: the mod asks for RUNTIME_WASM, but %v, so this build runs on QuickJS\n", fallback)
	return nil
}

// useScriptcCompiler reports whether MODLOCK_WASM_COMPILER explicitly selects
// the legacy scriptc backend instead of the default BloodJS AOT compiler.
func useScriptcCompiler() bool {
	return os.Getenv("MODLOCK_WASM_COMPILER") == "scriptc"
}

// bundleRelease bundles the script at entry and the library into one minified
// script for QuickJS with Rolldown, and returns it with its source map. It
// prints the problems of a script that does not bundle to output.
func (p *Project) bundleRelease(ctx context.Context, library, entry string, output io.Writer) (script, sourceMap []byte, err error) {
	script, sourceMap, err = rolldown.Bundle(ctx, rolldown.Source{
		Dir:     p.Dir,
		Entry:   entry,
		Library: library,
		Styles:  filepath.Join(p.Dir, ContentDir, "styles"),
	}, output)
	var problems rolldown.Problems
	if errors.As(err, &problems) {
		return nil, nil, &CheckError{Err: err, Diagnostics: problems}
	}
	return script, sourceMap, err
}

// bundleDev bundles a script and the library into one readable script for
// QuickJS with esbuild, and returns the files it makes. options name the entry
// and the output and add to what every bundle sets. A script that does not
// bundle fails with failure and the problems, which it prints to output.
func (p *Project) bundleDev(library string, output io.Writer, failure error, options api.BuildOptions) ([]api.OutputFile, error) {
	// Bundle the script and the library into one script QuickJS runs.
	options.Bundle = true
	options.Format = api.FormatIIFE
	options.Platform = api.PlatformNeutral
	options.MainFields = []string{"module", "main"}
	options.Target = api.ES2023
	options.Plugins = append(options.Plugins, p.libraryPlugin(library))

	// Resolve every file through the project's tsconfig.json, as the type check
	// and a release do. esbuild would use the one nearest each file, so a source
	// outside the project would miss the project's paths.
	config := filepath.Join(p.Dir, "tsconfig.json")
	if _, err := os.Stat(config); err == nil {
		options.Tsconfig = config
	}

	// Name sources from the project, leaving out their text and esbuild's own
	// printing.
	options.AbsWorkingDir = p.Dir
	options.SourcesContent = api.SourcesContentExclude
	options.LogLevel = api.LogLevelSilent
	result := api.Build(options)

	// Print and locate each error.
	messages := api.FormatMessages(result.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage})
	if len(messages) != 0 {
		_, _ = io.WriteString(output, strings.Join(messages, ""))
		return nil, &CheckError{Err: failure, Diagnostics: diagnostic.Esbuild(p.Dir, result.Errors)}
	}
	return result.OutputFiles, nil
}

// libraryPlugin resolves modlock and each path under it as a release does: to
// the project's own TypeScript source of the library when its tsconfig.json
// paths lead the QuickJS entry there, and otherwise to the built library. That
// entry decides for every import, whichever file makes it. The library keeps
// the mod's handlers in its modules, so a bundle with parts of both would hold
// two sets, and the host would call only one of them.
func (p *Project) libraryPlugin(library string) api.Plugin {
	// own marks the plugin's own lookups, which the project's paths answer.
	type own struct{}
	const entry = "modlock/quickjs"
	return api.Plugin{Name: "modlock-library", Setup: func(build api.PluginBuild) {
		// source resolves name as the project does, and reports whether its
		// paths lead to TypeScript source, not declarations or built code.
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

			// Take the same path under the built library, unless the project has
			// its own source. The library's entry is its JSX runtime too, which
			// has no source file of its own.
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
		for _, name := range found {
			rel, err := filepath.Rel(p.Dir, name)
			if err != nil {
				return nil, err
			}
			entries = append(entries, rel)
		}
	}
	return entries, nil
}

// buildWorkers bundles each worker source with the library's worker entry
// into one script, with the bundler the mod's own script uses: Rolldown for a
// release and esbuild for a dev build. The types were checked with the mod's.
func (p *Project) buildWorkers(ctx context.Context, library string, output io.Writer, mode Mode) error {
	// A mod without workers has nothing to build.
	entries, err := p.workerEntries()
	if err != nil || len(entries) == 0 {
		return err
	}

	// Bundle each into the data directory the host reads workers from.
	data := filepath.Join(p.Output(), check.DataDir)
	if err := os.MkdirAll(data, 0o755); err != nil {
		return err
	}
	for _, entry := range entries {
		name := strings.TrimSuffix(filepath.Base(entry), ".ts") + ".js"
		var script []byte
		if mode == Release {
			if script, _, err = p.bundleRelease(ctx, library, entry, output); err != nil {
				return errors.Wrap(err, entry)
			}
		} else {
			files, err := p.bundleDev(library, output, errors.Errorf("the worker %s does not bundle", entry), api.BuildOptions{
				EntryPoints: []string{entry},
				Outfile:     filepath.Join(data, name),
			})
			if err != nil {
				return err
			}
			script = files[0].Contents
		}
		if err := os.WriteFile(filepath.Join(data, name), script, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// sheetNamespace is the esbuild namespace of a style sheet import.
const sheetNamespace = "modlock-sheet"

// sheetPart matches one segment of a style sheet's path, as the library's
// sheet call accepts it.
var sheetPart = regexp.MustCompile(`^[\w.-]+$`)

// sheetPath returns the path, under the project's content/styles/ directory,
// of the style sheet at file, as the library's sheet call names it, or why a
// script cannot import file as a sheet.
func (p *Project) sheetPath(file string) (string, error) {
	// Compare the real paths, since the bundler may name either through a
	// symbolic link.
	styles := filepath.Join(p.Dir, ContentDir, "styles")
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return "", errors.Errorf("no style sheet at %s", filepath.Base(file))
	}
	if styles, err = filepath.EvalSymlinks(styles); err != nil {
		return "", errors.Errorf("a style sheet goes in %s/styles/, which the build compiles into the mod's content", ContentDir)
	}

	// Name the sheet by its path under the styles directory.
	rest, err := filepath.Rel(styles, real)
	if err != nil || !filepath.IsLocal(rest) {
		return "", errors.Errorf("a style sheet goes in %s/styles/, which the build compiles into the mod's content", ContentDir)
	}
	rest = filepath.ToSlash(rest)
	for _, part := range strings.Split(rest, "/") {
		if !sheetPart.MatchString(part) {
			return "", errors.Errorf("a style sheet's path is letters, digits, '_', '-' and '.': %s", rest)
		}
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
	// Replace the entry. A failed write leaves the previous build in place.
	if err := os.MkdirAll(p.Output(), 0o755); err != nil {
		return errors.Wrap(err, "create the build directory")
	}
	if err := fileretry.WriteFile(filepath.Join(p.Output(), entry), content, 0o644); err != nil {
		return errors.Wrap(err, "write the build")
	}

	// Write or drop each symbol sidecar so stale maps never outlive their build.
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
	if err := os.Remove(filepath.Join(p.Output(), stale)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.Wrap(err, "remove the previous build")
	}
	return nil
}

// writeOrRemove writes data to path, or removes path when data is nil.
func writeOrRemove(path string, data []byte, label string) error {
	if data == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return errors.Wrapf(err, "remove the previous %s", label)
		}
		return nil
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return errors.Wrapf(err, "write the %s", label)
	}
	return nil
}

// installDeclarations installs the declarations of the built library in library
// into the script project in dir, removing any other file there.
func installDeclarations(library, dir string) error {
	// Gather the declarations and the package that names them, by slash path.
	files, err := js.Declarations(library)
	if err != nil {
		return errors.Wrap(err, "install the modlock library")
	}
	files["package.json"] = []byte(libraryPackage)

	// Write each file that differs, noting the directories that hold them.
	installed := filepath.Join(dir, libraryDir)
	dirs := map[string]bool{".": true}
	for name, content := range files {
		for parent := path.Dir(name); !dirs[parent]; parent = path.Dir(parent) {
			dirs[parent] = true
		}
		file := filepath.Join(installed, filepath.FromSlash(name))
		if existing, err := os.ReadFile(file); err == nil && bytes.Equal(existing, content) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return errors.Wrap(err, "install the modlock library")
		}
		if err := os.WriteFile(file, content, 0o644); err != nil {
			return errors.Wrap(err, "install the modlock library")
		}
	}

	// Remove the rest: every other file, and each directory that holds none of
	// them. The walk starts at the directory a linked package leads to.
	err = fs.WalkDir(os.DirFS(installed), ".", func(name string, entry fs.DirEntry, err error) error {
		// Keep what this install holds.
		if err != nil {
			return err
		}
		if _, ok := files[name]; ok || (entry.IsDir() && dirs[name]) {
			return nil
		}

		// Remove anything else, a directory with all it holds.
		if err := os.RemoveAll(filepath.Join(installed, filepath.FromSlash(name))); err != nil {
			return err
		}
		if entry.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	return errors.Wrap(err, "install the modlock library")
}
