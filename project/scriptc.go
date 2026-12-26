package project

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paralin/modlock/internal/toolchain"
	"github.com/paralin/modlock/internal/toolchain/scriptc"
	"github.com/paralin/modlock/js"
	"github.com/pkg/errors"
)

// scriptcEntryDir is the directory of the build's entry within the mirrored
// project.
const scriptcEntryDir = ".scriptc"

// scriptcEntry is the build's entry. It loads the library's scriptc module,
// which binds the host callbacks, before the mod's main module, so the main
// module's top level can call the host, and exports the library's event
// dispatch, since scriptc exports only functions the entry declares.
const scriptcEntry = `import { event as dispatch } from 'modlock/scriptc'
import '../%s'

export function event(size: number): Uint8Array {
  return dispatch(size)
}
`

// scriptcConfig is the TypeScript configuration of the scriptc build. It
// extends the project's, compiles only the entry and what it imports, and
// maps the library and the protobuf runtime to their TypeScript source, which
// scriptc compiles with the mod in place of their bundles and declarations.
type scriptcConfig struct {
	// Extends is the project's configuration, if it has one.
	Extends string `json:"extends,omitempty"`
	// Files is the entry alone.
	Files []string `json:"files"`
	// Include is empty, so the project's include adds no files.
	Include []string `json:"include"`
	// CompilerOptions are the options the build sets over the project's.
	CompilerOptions struct {
		// NoUncheckedIndexedAccess is off: the one program spans the
		// protobuf runtime, written without it.
		NoUncheckedIndexedAccess bool `json:"noUncheckedIndexedAccess"`
		// NoUnusedLocals is off: a trimmed entity module keeps imports that
		// only the declarations left out of it used.
		NoUnusedLocals bool `json:"noUnusedLocals"`
		// Paths map the library and the protobuf runtime to their source.
		Paths map[string][]string `json:"paths"`
	} `json:"compilerOptions"`
}

// writeScriptcConfig writes the scriptc build's TypeScript configuration into
// dir, mapping the library to its source in library and keeping the project's
// own path mappings, which name files of the mirrored project. A project that
// maps the library to its own source keeps its mappings for every library
// module, so the program holds one library rather than a second copy; its
// program must then include the library's scriptc.ts, which the entry imports.
func (p *Project) writeScriptcConfig(dir, library string, own map[string][]string) error {
	// Extend the project's configuration, if it has one.
	config := scriptcConfig{Files: []string{"entry.ts"}, Include: []string{}}
	project := filepath.Join(p.Dir, "tsconfig.json")
	if info, err := os.Stat(project); err == nil && !info.IsDir() {
		config.Extends = filepath.ToSlash(project)
	}

	// Map the library and the protobuf runtime to their source. The runtime
	// exports each well-known type as google/protobuf/<name>, from a source
	// file named <name>.pb.ts, so those take their own, longer pattern.
	paths := map[string][]string{}
	maps.Copy(paths, own)
	source := filepath.Join(library, js.Scriptc, "js", "src")
	entities := filepath.Join(source, entitiesFile)
	if trimmed := filepath.Join(dir, entitiesFile); isFile(trimmed) {
		entities = trimmed
	}
	protobuf := filepath.Join(library, js.Scriptc, js.ScriptcProtobuf)
	for name, target := range map[string]string{
		"modlock":                   filepath.Join(source, "index.ts"),
		"modlock/jsx-runtime":       filepath.Join(source, "index.ts"),
		"modlock/entities":          entities,
		"modlock/console":           filepath.Join(source, "console.ts"),
		"modlock/kit":               filepath.Join(source, "kit", "index.ts"),
		"modlock/scriptc":           filepath.Join(source, "scriptc.ts"),
		"@aptre/protobuf-es-lite":   filepath.Join(protobuf, "index.ts"),
		"@aptre/protobuf-es-lite/*": filepath.Join(protobuf, "*.ts"),
		"@aptre/protobuf-es-lite/google/protobuf/*": filepath.Join(protobuf, "google", "protobuf", "*.pb.ts"),
	} {
		if own["modlock"] == nil || !isLibrary(name) {
			paths[name] = []string{target}
		}
	}
	config.CompilerOptions.Paths = paths

	// Write it.
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "tsconfig.json"), data, 0o644)
}

// compileScriptc compiles the project with scriptc into a module fitted to
// the mod boundary. tsgo is the type checker, which lists the program's
// files. The compiler's diagnostics go to output; they list what keeps a mod
// from compiling.
//
// scriptc compiles a mirror of the program's sources outside any
// node_modules, with each TSX file's JSX lowered to calls and each JSON
// import given its type attribute: scriptc compiles no JSX, it runs a JSON
// import without the attribute as Node does, by throwing when the mod
// starts, and it judges a bare import as an npm package whenever a
// node_modules beside the source holds its declarations, even when the
// configuration maps it to source.
func (p *Project) compileScriptc(ctx context.Context, library, tsgo string, output io.Writer) ([]byte, []byte, error) {
	// Install the compiler.
	compiler, runtimePack, err := scriptc.Compiler(ctx)
	if err != nil {
		return nil, nil, err
	}

	// Make the mirror's directory, named as scriptc resolves it.
	mirror, err := os.MkdirTemp("", "modlock-scriptc-")
	if err != nil {
		return nil, nil, errors.Wrap(err, "mirror the mod's sources")
	}
	defer os.RemoveAll(mirror)
	if mirror, err = filepath.EvalSymlinks(mirror); err != nil {
		return nil, nil, errors.Wrap(err, "mirror the mod's sources")
	}

	// Mirror the program's sources, and write the entry beside the mirrored
	// project.
	files, packages, err := p.programFiles(ctx, tsgo)
	if err != nil {
		return nil, nil, errors.Wrap(err, "list the mod's sources")
	}
	project, sources, err := p.mirrorSources(files, packages, library, mirror, output)
	if err != nil {
		return nil, nil, errors.Wrap(err, "mirror the mod's sources")
	}
	own, err := p.projectPaths(ctx, tsgo, project)
	if err != nil {
		return nil, nil, errors.Wrap(err, "read the project's configuration")
	}
	dir := filepath.Join(project, scriptcEntryDir)
	if err := p.writeScriptcEntry(dir, library, own); err != nil {
		return nil, nil, errors.Wrap(err, "write the scriptc entry")
	}

	// Compile a WASI reactor in the entry's directory and fit it to the mod boundary.
	built, err := runScriptcBuild(ctx, compiler, runtimePack, dir, sources, output)
	if err != nil {
		return nil, nil, err
	}
	fitted, err := scriptc.Fit(built)
	if err != nil {
		return nil, nil, err
	}
	compiled, symbols := finishScriptc(ctx, fitted, output)
	return compiled, symbols, nil
}

// scriptcAttempts is how many times a crashing compiler run is tried before giving up.
const scriptcAttempts = 3

// runScriptcBuild compiles the mirrored entry with scriptc, retrying runs that
// end in a signal, and returns the built module bytes.
func runScriptcBuild(ctx context.Context, compiler, runtimePack, dir string, sources *strings.Replacer, output io.Writer) ([]byte, error) {
	// Retry up to scriptcAttempts when a signal ends the compiler.
	var diagnostics bytes.Buffer
	var err error
	for attempt := 1; ; attempt++ {
		diagnostics.Reset()
		build := scriptc.Command(ctx, compiler, "build", "--lib", "--profile", "profile.json", "-o", Entry)
		build.Dir = dir
		build.Env = append(os.Environ(), "SCRIPTC_TARGET=wasm32-wasi", "SCRIPTC_RUNTIME_PACK="+runtimePack)
		build.Stderr = &diagnostics
		err = build.Run()
		if attempt == scriptcAttempts || !crashed(ctx, err) {
			break
		}
		_, _ = fmt.Fprintf(output, "scriptc crashed (%v); compiling again\n", err)
	}

	// Print what keeps the mod from compiling, naming the sources, and name
	// the first error in the returned one.
	named := sources.Replace(diagnostics.String())
	_, _ = io.WriteString(output, named)
	if err != nil {
		if first := firstScriptcError(named); first != "" {
			return nil, errors.Errorf("scriptc cannot compile the mod: %s", first)
		}
		return nil, errors.Wrap(err, "scriptc cannot compile the mod")
	}
	built, err := os.ReadFile(filepath.Join(dir, Entry))
	if err != nil {
		return nil, errors.Wrap(err, "read the scriptc build")
	}
	return built, nil
}

// finishScriptc optimizes fitted with wasm-opt when possible, extracts its
// debug names into a symbol sidecar, and strips the name section.
func finishScriptc(ctx context.Context, fitted []byte, output io.Writer) ([]byte, []byte) {
	// Optimize the module, keeping the fitted one if wasm-opt cannot run.
	final, err := toolchain.Optimize(ctx, fitted)
	if err != nil {
		_, _ = fmt.Fprintf(output, "%v; the module is not optimized\n", err)
		final = fitted
	}

	// Extract function debug names into a private sidecar and strip the name
	// section from the shipped module.
	names, stripped, err := scriptc.ExtractNames(final)
	if err != nil {
		return final, nil
	}
	var symbols []byte
	if len(names) > 0 {
		symbols, _ = json.Marshal(names)
	}
	return stripped, symbols
}

// writeScriptcEntry writes the build's entry, its profile and its
// configuration into dir, mapping the library to its source in library.
func (p *Project) writeScriptcEntry(dir, library string, own map[string][]string) error {
	// Load the project's main module, and build the entry with its profile.
	if err := writeFile(filepath.Join(dir, "entry.ts"), fmt.Appendf(nil, scriptcEntry, p.scriptEntry())); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, "profile.json"), scriptc.Profile("entry.ts")); err != nil {
		return err
	}
	return p.writeScriptcConfig(dir, library, own)
}

// projectPaths returns the project's own path mappings, such as one that
// stands a file in for a package, with their targets in the mirrored project
// at mirror. The protobuf runtime's mappings are the build's, and so are the
// library's unless the project maps the library to TypeScript source, as the
// library's own tests do; a mod maps it to the installed declarations.
func (p *Project) projectPaths(ctx context.Context, tsgo, mirror string) (map[string][]string, error) {
	// Read the project's configuration as tsgo resolves it.
	shown, err := p.askTsgo(ctx, tsgo, "--showConfig")
	if err != nil {
		return nil, err
	}
	var config struct {
		CompilerOptions struct {
			Paths map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if err := json.Unmarshal(shown, &config); err != nil {
		return nil, err
	}

	// Keep the mappings the build does not make, aimed at the mirror.
	library := config.CompilerOptions.Paths["modlock"]
	fromSource := len(library) != 0 && !slices.ContainsFunc(library, func(target string) bool {
		return !strings.HasSuffix(target, ".ts") || strings.HasSuffix(target, ".d.ts")
	})
	own := map[string][]string{}
	for name, targets := range config.CompilerOptions.Paths {
		if (isLibrary(name) && !fromSource) || strings.HasPrefix(name, "@aptre/protobuf-es-lite") {
			continue
		}
		for _, target := range targets {
			own[name] = append(own[name], filepath.Join(mirror, filepath.FromSlash(target)))
		}
	}
	return own, nil
}

// askTsgo returns what tsgo prints of the project for option.
func (p *Project) askTsgo(ctx context.Context, tsgo, option string) ([]byte, error) {
	ask := exec.CommandContext(ctx, tsgo, "--project", p.Dir, option)
	ask.Dir = p.Dir
	return ask.Output()
}

// programFiles returns the program's own sources and those of the packages it
// imports in node_modules, leaving out tsgo's own and modlock's library.
func (p *Project) programFiles(ctx context.Context, tsgo string) (files, packages []string, err error) {
	listed, err := p.askTsgo(ctx, tsgo, "--listFilesOnly")
	if err != nil {
		return nil, nil, err
	}
	tsgoDir := filepath.Dir(tsgo)
	for line := range strings.Lines(string(listed)) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		file := filepath.Clean(filepath.FromSlash(line))
		if inDir(file, tsgoDir) {
			continue
		}
		names := strings.Split(file, string(filepath.Separator))
		at := slices.Index(names, "node_modules")
		switch {
		case at < 0:
			files = append(files, file)
		case at+1 < len(names) && names[at+1] != "modlock":
			packages = append(packages, file)
		}
	}
	return files, packages, nil
}

// entitiesFile is the name of the library's entity module and its trimmed copy.
const entitiesFile = "entities.ts"

// trimEntities writes the library's entity module to target with only what
// files use of it.
func trimEntities(files []string, library, target string, output io.Writer) error {
	var uses scriptc.EntityUses
	var untraced string
	for _, file := range files {
		if filepath.Ext(file) == ".json" {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if err := uses.Add(data, strings.HasSuffix(file, ".tsx")); err != nil {
			return errors.Wrapf(err, "prepare %s for scriptc", file)
		}
		if untraced == "" && uses.Untraced() {
			untraced = file
		}
	}
	if !uses.Any() {
		return nil
	}
	if untraced != "" {
		_, _ = fmt.Fprintf(output, "%s uses modlock/entities without naming each class or designer name, so the build compiles every entity class it could mean, which takes far longer\n", untraced)
	}
	entitiesPath := filepath.Join(library, js.Scriptc, "js", "src", entitiesFile)
	module, err := os.ReadFile(entitiesPath)
	if err != nil {
		return errors.Wrap(err, "read the library's entity classes")
	}
	if module, err = scriptc.TrimEntities(module, &uses); err != nil {
		return errors.Wrap(err, "trim the library's entity classes")
	}
	return writeFile(target, module)
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// mirrorSources copies the program's files into mirror at their paths below
// the directory that holds them all and the project, lowering each TSX file
// into a TypeScript file. It returns the project's directory in the mirror
// and a replacer that names mirrored files by their sources.
func (p *Project) mirrorSources(files, packages []string, library, mirror string, output io.Writer) (string, *strings.Replacer, error) {
	// Find the directory that holds them and the project.
	project, err := filepath.Abs(p.Dir)
	if err != nil {
		return "", nil, err
	}
	root := project
	for _, file := range files {
		for !inDir(file, root) {
			root = filepath.Dir(root)
		}
	}

	// Copy each file, with each WebAssembly module in place of the module it
	// stands in for. A replacer pair maps each lowered or standing-in file back
	// to its source ahead of the pair for the whole mirror.
	standIns := wasmStandIns(files)
	var names []string
	for _, file := range files {
		if standIns[file] {
			continue
		}
		source, err := filepath.Rel(root, file)
		if err != nil {
			return "", nil, err
		}
		rel, err := mirrorFile(mirror, source, file)
		if err != nil {
			return "", nil, err
		}
		if rel != source {
			names = append(names, filepath.Join(mirror, rel), file)
		}
	}
	// Locate the project in the mirror and trim entities if used.
	rel, err := filepath.Rel(root, project)
	if err != nil {
		return "", nil, err
	}
	mirrored := filepath.Join(mirror, rel)
	trimmed := filepath.Join(mirrored, scriptcEntryDir, entitiesFile)
	if err := trimEntities(slices.Concat(files, packages), library, trimmed, output); err != nil {
		return "", nil, err
	}
	entitiesPath := filepath.Join(library, js.Scriptc, "js", "src", entitiesFile)
	names = append(names, trimmed, entitiesPath, mirror, root)
	return mirrored, strings.NewReplacer(names...), nil
}

// mirrorFile copies file, whose path in the program is rel, into mirror,
// lowering TypeScript, and returns its path there.
func mirrorFile(mirror, rel, file string) (string, error) {
	// Read the file, which may stand in for its namesake.
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	if replaced, ok := wasmReplaced(rel); ok {
		rel = replaced
	}

	// Lower the code scriptc cannot read.
	if lowered(rel) {
		tsx := strings.HasSuffix(rel, ".tsx")
		if data, err = scriptc.Lower(data, tsx); err != nil {
			return "", errors.Wrapf(err, "prepare %s for scriptc", file)
		}
		if tsx {
			rel = strings.TrimSuffix(rel, "x")
		}
	}
	return rel, writeFile(filepath.Join(mirror, rel), data)
}

// lowered reports whether the mirror lowers the source file rel: TypeScript
// code, which may import JSON or hold JSX, and not a declaration file.
func lowered(rel string) bool {
	stem, extension := strings.TrimSuffix(rel, filepath.Ext(rel)), filepath.Ext(rel)
	return slices.Contains([]string{".ts", ".tsx", ".mts"}, extension) && !strings.HasSuffix(stem, ".d")
}

// wasmModule marks a module that stands in for its namesake in the scriptc
// build: a.wasm.ts replaces a.ts, and a.wasm.tsx replaces a.tsx. A mod uses
// one to leave code that scriptc cannot compile, such as a test harness, out
// of its WebAssembly build. The QuickJS bundle reaches only what the mod
// imports, so it never holds the stand-in. The stand-in must be in the
// program the project's configuration lists.
const wasmModule = ".wasm"

// wasmReplaced returns the file a WebAssembly module stands in for, and
// whether file is one.
func wasmReplaced(file string) (string, bool) {
	// Require a TypeScript file.
	ext := filepath.Ext(file)
	if ext != ".ts" && ext != ".tsx" {
		return "", false
	}

	// Take the module's suffix off its name.
	stem := strings.TrimSuffix(file, ext)
	if !strings.HasSuffix(stem, wasmModule) || strings.HasSuffix(stem, ".d"+wasmModule) {
		return "", false
	}
	return strings.TrimSuffix(stem, wasmModule) + ext, true
}

// wasmStandIns returns the files among files that a WebAssembly module
// among them stands in for.
func wasmStandIns(files []string) map[string]bool {
	replaced := map[string]bool{}
	for _, file := range files {
		if original, ok := wasmReplaced(file); ok {
			replaced[original] = true
		}
	}
	return replaced
}

// isLibrary reports whether the module name names the library or one of its
// modules.
func isLibrary(name string) bool {
	return name == "modlock" || strings.HasPrefix(name, "modlock/")
}

// inDir reports whether path is dir or lies below it.
func inDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// firstScriptcError returns the first error line of scriptc's diagnostics,
// such as "main.ts:3:54 - error SC2020: ...", or "" when they hold none.
func firstScriptcError(diagnostics string) string {
	for line := range strings.Lines(diagnostics) {
		if strings.Contains(line, " - error ") {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

// crashed reports whether err is a run of a program that a signal ended while
// ctx was live; canceling ctx kills the program with a signal too.
func crashed(ctx context.Context, err error) bool {
	var exit *exec.ExitError
	return ctx.Err() == nil && errors.As(err, &exit) && exit.ExitCode() == -1
}
