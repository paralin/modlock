package project

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/src/wasm"
)

// TestScriptcConfigResolvesProtobuf checks that the scriptc configuration
// resolves the protobuf runtime's modules to the shipped source, the
// well-known types under google/protobuf as well as message and enum.
func TestScriptcConfigResolvesProtobuf(t *testing.T) {
	// Ship the runtime's source files as the built library lays them out.
	library := t.TempDir()
	protobuf := filepath.Join(library, js.Scriptc, js.ScriptcProtobuf)
	shipped := []string{
		"index.ts",
		"message.ts",
		"enum.ts",
		"google/protobuf/timestamp.pb.ts",
		"google/protobuf/struct.pb.ts",
		"google/protobuf/wrappers.pb.ts",
	}
	for _, name := range shipped {
		path := filepath.Join(protobuf, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Write the configuration for a project with no tsconfig of its own.
	dir := t.TempDir()
	p := &Project{Dir: t.TempDir()}
	if err := p.writeScriptcConfig(dir, library, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "tsconfig.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config scriptcConfig
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}

	// Each import the generated messages make lands on a shipped file.
	for specifier, want := range map[string]string{
		"@aptre/protobuf-es-lite":                           "index.ts",
		"@aptre/protobuf-es-lite/message":                   "message.ts",
		"@aptre/protobuf-es-lite/enum":                      "enum.ts",
		"@aptre/protobuf-es-lite/google/protobuf/timestamp": "google/protobuf/timestamp.pb.ts",
		"@aptre/protobuf-es-lite/google/protobuf/struct":    "google/protobuf/struct.pb.ts",
		"@aptre/protobuf-es-lite/google/protobuf/wrappers":  "google/protobuf/wrappers.pb.ts",
	} {
		got := resolvePath(config.CompilerOptions.Paths, specifier)
		if got != filepath.Join(protobuf, filepath.FromSlash(want)) {
			t.Errorf("%s resolves to %q, want %s", specifier, got, want)
			continue
		}
		if _, err := os.Stat(got); err != nil {
			t.Errorf("%s resolves to a missing file: %v", specifier, err)
		}
	}
}

// resolvePath resolves specifier through paths as TypeScript does: an exact
// key first, then the wildcard key with the longest prefix, taking the first
// target with the wildcard's match substituted.
func resolvePath(paths map[string][]string, specifier string) string {
	// Take an exact key.
	if targets, ok := paths[specifier]; ok && len(targets) != 0 {
		return targets[0]
	}

	// Otherwise take the matching wildcard key with the longest prefix.
	best, bestPrefix, match := "", "", ""
	for key := range paths {
		prefix, suffix, ok := strings.Cut(key, "*")
		if !ok || !strings.HasPrefix(specifier, prefix) || !strings.HasSuffix(specifier, suffix) {
			continue
		}
		if len(specifier) < len(prefix)+len(suffix) || best != "" && len(prefix) <= len(bestPrefix) {
			continue
		}
		best, bestPrefix, match = key, prefix, specifier[len(prefix):len(specifier)-len(suffix)]
	}
	if best == "" || len(paths[best]) == 0 {
		return ""
	}
	return strings.Replace(paths[best][0], "*", match, 1)
}

// TestWasmStandIns checks which files a WebAssembly module stands in for: a
// module's namesake with the same extension, and never a declaration file.
func TestWasmStandIns(t *testing.T) {
	for in, want := range map[string]string{
		"src/bench/entry.wasm.ts": "src/bench/entry.ts",
		"src/hud.wasm.tsx":        "src/hud.tsx",
		"src/entry.ts":            "",
		"src/wasm.ts":             "",
		"src/a.wasm.js":           "",
		"src/types.d.wasm.ts":     "",
	} {
		got, ok := wasmReplaced(in)
		if ok != (want != "") || got != want {
			t.Errorf("wasmReplaced(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	standIns := wasmStandIns([]string{"/m/a.ts", "/m/a.wasm.ts", "/m/b.ts"})
	if !standIns["/m/a.ts"] || standIns["/m/b.ts"] || standIns["/m/a.wasm.ts"] || len(standIns) != 1 {
		t.Errorf("stand-ins %v, want only /m/a.ts", standIns)
	}
}

// fakeCompiler writes a shell script standing in for scriptc and returns its path.
func fakeCompiler(t *testing.T, body string) string {
	// Skip on Windows where /bin/sh scripts cannot run directly.
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake compiler is a shell script")
	}
	compiler := filepath.Join(t.TempDir(), "scriptc")
	if err := os.WriteFile(compiler, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return compiler
}

// fakeTsgo writes a shell script printing output and exiting with code.
func fakeTsgo(t *testing.T, output, code string) string {
	// Write the output to a sibling file so quoting cannot alter it.
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake tsgo is a shell script")
	}
	dir := t.TempDir()
	data := filepath.Join(dir, "out")
	if err := os.WriteFile(data, []byte(output), 0o644); err != nil {
		t.Fatal(err)
	}
	tsgo := filepath.Join(dir, "tsgo")
	if err := os.WriteFile(tsgo, []byte("#!/bin/sh\ncat "+data+"\nexit "+code+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return tsgo
}

// writeTree writes each slash-separated path under dir with its contents.
func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestBuild checks that a build returns the module the compiler writes, and
// that a compiler which crashes once is run again.
func TestBuild(t *testing.T) {
	// Crash on the first invocation, then print a diagnostic and write mod.wasm.
	compiler := fakeCompiler(t, `if [ ! -e ran ]; then touch ran; kill -SEGV $$; fi
echo "/mirror/main.ts: note" >&2
printf built > mod.wasm
`)
	var output bytes.Buffer
	built, err := runScriptcBuild(t.Context(), compiler, "pack", t.TempDir(), strings.NewReplacer("/mirror", "mod"), &output)
	if err != nil || string(built) != "built" {
		t.Fatalf("built %q, %v; want the compiler's module", built, err)
	}
	if text := output.String(); strings.Count(text, "compiling again") != 1 || !strings.HasSuffix(text, "mod/main.ts: note\n") {
		t.Errorf("printed %q, want one retry and the named diagnostic", text)
	}
}

// TestBuildFails checks what a failed build reports: the first error by its
// source, the exit of a compiler that names none, a missing module, and a
// compiler that keeps crashing.
func TestBuildFails(t *testing.T) {
	// Exercise each compiler failure mode and verify retry counts on crashes.
	names := strings.NewReplacer("/mirror", "mod")
	for name, test := range map[string]struct{ body, want string }{
		"error":     {"printf 'warn\\n/mirror/main.ts:3:5 - error SC1: no\\n/mirror/b.ts:1:1 - error SC2: no\\n' >&2; exit 1", "cannot compile the mod: mod/main.ts:3:5 - error SC1: no"},
		"no error":  {"exit 3", "exit status 3"},
		"no module": {"exit 0", "read the scriptc build"},
		"crashes":   {"echo x >> ran; kill -SEGV $$", "segmentation fault"},
	} {
		dir := t.TempDir()
		var output bytes.Buffer
		_, err := runScriptcBuild(t.Context(), fakeCompiler(t, test.body), "pack", dir, names, &output)
		if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "SC2") {
			t.Errorf("%s: got %v, want %q", name, err, test.want)
		}
		if ran, _ := os.ReadFile(filepath.Join(dir, "ran")); name == "crashes" && strings.Count(string(ran), "x") != scriptcAttempts {
			t.Errorf("the crashing compiler ran %d times, want %d", strings.Count(string(ran), "x"), scriptcAttempts)
		}
	}
}

// TestCrashed checks that only a program a signal ended counts as crashed,
// and not one that a canceled build killed.
func TestCrashed(t *testing.T) {
	// End one program by a signal and one by its exit code.
	killed := exec.Command(fakeCompiler(t, "kill -SEGV $$")).Run()
	exited := exec.Command(fakeCompiler(t, "exit 1")).Run()
	if !crashed(t.Context(), killed) || crashed(t.Context(), exited) || crashed(t.Context(), nil) {
		t.Errorf("crashed: killed %v, exited %v, ran %v", crashed(t.Context(), killed), crashed(t.Context(), exited), crashed(t.Context(), nil))
	}

	// A canceled build kills its program.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if crashed(canceled, killed) {
		t.Error("a canceled build counts as a crash")
	}
}

// TestFinishKeepsModule checks that a module that cannot be optimized is
// returned as it is, with the reason printed.
func TestFinishKeepsModule(t *testing.T) {
	// Pass invalid wasm bytes through finishScriptc and expect them unchanged.
	broken := []byte("not a module")
	var output bytes.Buffer
	compiled, symbols := finishScriptc(t.Context(), broken, &output)
	if !bytes.Equal(compiled, broken) || symbols != nil {
		t.Errorf("got %q with symbols %q, want the module unchanged", compiled, symbols)
	}
	if !strings.Contains(output.String(), "not optimized") {
		t.Errorf("printed %q, want why it is not optimized", output.String())
	}
}

// TestProjectPaths checks which path mappings projectPaths keeps and rewrites
// into the mirrored project.
func TestProjectPaths(t *testing.T) {
	// Test empty, custom, installed-library, and source-library path mappings.
	mirror := t.TempDir()
	for name, test := range map[string]struct {
		paths map[string][]string
		want  map[string][]string
	}{
		"none": {nil, map[string][]string{}},
		"own": {
			map[string][]string{"kit/*": {"./src/kit/*", "./more/*"}, "@aptre/protobuf-es-lite/message": {"./m.ts"}},
			map[string][]string{"kit/*": {"src/kit/*", "more/*"}},
		},
		"installed library": {
			map[string][]string{"modlock": {"./node_modules/modlock/index.d.ts"}, "modlock/console": {"./console.ts"}},
			map[string][]string{},
		},
		"library source": {
			map[string][]string{"modlock": {"./src/index.ts"}, "modlock/console": {"./src/console.ts"}},
			map[string][]string{"modlock": {"src/index.ts"}, "modlock/console": {"src/console.ts"}},
		},
	} {
		// Show the paths as the type checker does.
		shown, err := json.Marshal(map[string]any{"compilerOptions": map[string]any{"paths": test.paths}})
		if err != nil {
			t.Fatal(err)
		}
		p := &Project{Dir: t.TempDir()}
		own, err := p.projectPaths(t.Context(), fakeTsgo(t, string(shown), "0"), mirror)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		// Each kept mapping names files in the mirror.
		if len(own) != len(test.want) {
			t.Errorf("%s: kept %v, want %v", name, own, test.want)
		}
		for module, targets := range test.want {
			for i, target := range targets {
				targets[i] = filepath.Join(mirror, filepath.FromSlash(target))
			}
			if !slices.Equal(own[module], targets) {
				t.Errorf("%s: %s maps to %v, want %v", name, module, own[module], targets)
			}
		}
	}
}

// TestProjectPathsFails checks that a type checker that fails or shows no
// configuration ends the build.
func TestProjectPathsFails(t *testing.T) {
	for name, tsgo := range map[string]string{
		"failed":   fakeTsgo(t, "{}", "1"),
		"not JSON": fakeTsgo(t, "error TS5083", "0"),
	} {
		p := &Project{Dir: t.TempDir()}
		if own, err := p.projectPaths(t.Context(), tsgo, t.TempDir()); err == nil {
			t.Errorf("%s: got %v, nil; want a failure", name, own)
		}
	}
}

// TestWriteEntry checks the files the compiler reads: an entry that loads the
// mod's main module, a profile, and a configuration that extends the
// project's and maps the library once.
func TestWriteEntry(t *testing.T) {
	// The project maps the library to its own source, and has a tsconfig.json.
	projectDir, library := t.TempDir(), t.TempDir()
	writeTree(t, projectDir, map[string]string{"tsconfig.json": "{}"})
	dir := filepath.Join(t.TempDir(), scriptcEntryDir)
	own := map[string][]string{"modlock": {"own.ts"}, "kit": {"kit.ts"}}
	p := &Project{Dir: projectDir, Manifest: &wasm.Manifest{Language: wasm.Manifest_LANGUAGE_TYPESCRIPT}}
	if err := p.writeScriptcEntry(dir, library, own); err != nil {
		t.Fatal(err)
	}

	// The entry loads the mod, and the profile exists.
	entry, err := os.ReadFile(filepath.Join(dir, "entry.ts"))
	if err != nil || !strings.Contains(string(entry), "import '../main.ts'") {
		t.Errorf("the entry does not load the mod: %v\n%s", err, entry)
	}
	if !isFile(filepath.Join(dir, "profile.json")) {
		t.Error("no profile was written")
	}

	// The configuration holds one library, the project's.
	data, err := os.ReadFile(filepath.Join(dir, "tsconfig.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config scriptcConfig
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	if want := filepath.ToSlash(filepath.Join(projectDir, "tsconfig.json")); config.Extends != want {
		t.Errorf("extends %q, want %q", config.Extends, want)
	}

	// Verify the project's library mappings and the protobuf runtime path.
	paths := config.CompilerOptions.Paths
	if !slices.Equal(paths["modlock"], own["modlock"]) || !slices.Equal(paths["kit"], own["kit"]) || paths["modlock/console"] != nil {
		t.Errorf("paths %v, want the project's library alone", paths)
	}
	runtimePath := filepath.Join(library, js.Scriptc, js.ScriptcProtobuf, "index.ts")
	if !slices.Equal(paths["@aptre/protobuf-es-lite"], []string{runtimePath}) {
		t.Errorf("the protobuf runtime maps to %v, want %s", paths["@aptre/protobuf-es-lite"], runtimePath)
	}
}

// TestLowered checks which files the mirror lowers: TypeScript code and never
// a declaration.
func TestLowered(t *testing.T) {
	for name, want := range map[string]bool{
		"a.ts": true, "a.tsx": true, "a.mts": true,
		"a.d.ts": false, "a.d.mts": false, "a.js": false, "a.json": false, "ts": false,
	} {
		if got := lowered(name); got != want {
			t.Errorf("lowered(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestInDir checks that a directory holds itself and what lies below it, and
// not a sibling whose name it begins.
func TestInDir(t *testing.T) {
	dir := filepath.Join("a", "mod")
	for path, want := range map[string]bool{
		"a/mod": true, "a/mod/main.ts": true, "a/mod/..data/x": true,
		"a": false, "a/mod2/main.ts": false, "b": false,
	} {
		if got := inDir(filepath.FromSlash(path), dir); got != want {
			t.Errorf("inDir(%q, %q) = %v, want %v", path, dir, got, want)
		}
	}
}

// TestMirrorSources mirrors only the program's listed sources, lowering TSX
// and substituting .wasm.ts stand-ins while mapping diagnostics back.
func TestMirrorSources(t *testing.T) {
	// A project that shares a file with its sibling.
	root := t.TempDir()
	projectDir := filepath.Join(root, "mod")
	writeTree(t, root, map[string]string{
		"mod/main.ts":                    "import './hud'\n",
		"mod/hud.tsx":                    "export const hud = 1\n",
		"mod/bench.ts":                   "export const bench = 'quickjs'\n",
		"mod/bench.wasm.ts":              "export const bench = 'wasm'\n",
		"mod/node_modules/pkg/index.ts":  "export {}\n",
		"shared/types.d.ts":              "export type Shared = 1\n",
		"mod/data.json":                  `{"a": 1}` + "\n",
		"unlisted/never-in-the-build.ts": "export {}\n",
	})
	var listed []string
	for _, name := range []string{
		"mod/main.ts", "mod/hud.tsx", "mod/bench.ts", "mod/bench.wasm.ts",
		"mod/node_modules/pkg/index.ts", "shared/types.d.ts", "mod/data.json", "",
	} {
		if name != "" {
			name = filepath.Join(root, filepath.FromSlash(name))
		}
		listed = append(listed, name)
	}
	tsgo := fakeTsgo(t, strings.Join(listed, "\n")+"\n", "0")

	// Mirror it.
	p := &Project{Dir: projectDir}
	files, packages, err := p.programFiles(t.Context(), tsgo)
	if err != nil {
		t.Fatal(err)
	}
	mirror := t.TempDir()
	dir, names, err := p.mirrorSources(files, packages, t.TempDir(), mirror, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(mirror, "mod"); dir != want {
		t.Errorf("the project is at %s, want %s", dir, want)
	}

	// It holds the listed sources alone.
	for name, want := range map[string]string{
		"mod/main.ts":                    "./hud",
		"mod/hud.ts":                     "hud = 1",
		"mod/bench.ts":                   "'wasm'",
		"mod/data.json":                  `{"a": 1}`,
		"shared/types.d.ts":              "Shared",
		"mod/hud.tsx":                    "",
		"mod/bench.wasm.ts":              "",
		"mod/node_modules/pkg/index.ts":  "",
		"unlisted/never-in-the-build.ts": "",
	} {
		data, err := os.ReadFile(filepath.Join(mirror, filepath.FromSlash(name)))
		if want == "" && !os.IsNotExist(err) || want != "" && !strings.Contains(string(data), want) {
			t.Errorf("mirrored %s holds %q, %v; want %q", name, data, err, want)
		}
	}

	// A diagnostic in the mirror names the source it came from.
	for mirrored, source := range map[string]string{
		"mod/main.ts": "mod/main.ts", "mod/hud.ts": "mod/hud.tsx", "mod/bench.ts": "mod/bench.wasm.ts",
	} {
		got := names.Replace(filepath.Join(mirror, filepath.FromSlash(mirrored)) + ":3:1 - error")
		if want := filepath.Join(root, filepath.FromSlash(source)) + ":3:1 - error"; got != want {
			t.Errorf("%s is named %q, want %q", mirrored, got, want)
		}
	}
}

// TestMirrorSourcesFails checks that a type checker that fails, and a source
// it lists that is gone, end the mirror.
func TestMirrorSourcesFails(t *testing.T) {
	// Fail when tsgo exits non-zero or lists a missing file.
	projectDir := t.TempDir()
	p := &Project{Dir: projectDir}
	if _, _, err := p.programFiles(t.Context(), fakeTsgo(t, "", "1")); err == nil {
		t.Error("a failing tsgo succeeded")
	}
	files, packages, err := p.programFiles(t.Context(), fakeTsgo(t, filepath.Join(projectDir, "gone.ts")+"\n", "0"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.mirrorSources(files, packages, t.TempDir(), t.TempDir(), io.Discard); err == nil {
		t.Error("mirroring a missing file succeeded")
	}
}

// TestMirrorTrimsEntities checks which classes the module that the entry's
// configuration maps the entity module to holds, that the build says when it
// keeps every class, and that a diagnostic names the library's own file.
func TestMirrorTrimsEntities(t *testing.T) {
	// A library with three classes, and a package that uses one of them.
	library := t.TempDir()
	entitiesPath := filepath.Join(library, js.Scriptc, "js", "src", entitiesFile)
	writeTree(t, filepath.Dir(entitiesPath), map[string]string{
		entitiesFile: "export class Own {}\n\nexport class Packaged {}\n\nexport class Unused {}\n",
	})
	const packaged = "import { Packaged } from 'modlock/entities'\nnew Packaged()\n"
	for _, test := range []struct {
		name, main, pack, want string
		says                   bool
	}{
		{"a class", "import { Own } from 'modlock/entities'\nnew Own()\n", "", "Own", false},
		{"a class of a package", "import 'pack'\n", packaged, "Packaged", false},
		{"the module by name", "import * as entities from 'modlock/entities'\n", "", "Own Packaged Unused", true},
		{"nothing", "export {}\n", "", "Own Packaged Unused", false},
	} {
		// Mirror the mod and write its entry.
		projectDir := t.TempDir()
		writeTree(t, projectDir, map[string]string{"main.ts": test.main, "node_modules/pack/index.ts": test.pack})
		p := &Project{Dir: projectDir, Manifest: &wasm.Manifest{Language: wasm.Manifest_LANGUAGE_TYPESCRIPT, Entry: "main.ts"}}
		tsgo := fakeTsgo(t, filepath.Join(projectDir, "main.ts")+"\n"+filepath.Join(projectDir, "node_modules", "pack", "index.ts")+"\n", "0")
		files, packages, err := p.programFiles(t.Context(), tsgo)
		if err != nil {
			t.Fatal(err)
		}
		var output strings.Builder
		mirrored, names, err := p.mirrorSources(files, packages, library, t.TempDir(), &output)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(mirrored, scriptcEntryDir)
		if err := p.writeScriptcEntry(dir, library, nil); err != nil {
			t.Fatal(err)
		}
		if says := strings.Contains(output.String(), "main.ts uses modlock/entities"); says != test.says {
			t.Errorf("%s: the build says %q", test.name, &output)
		}

		// Read the module the configuration names.
		data, err := os.ReadFile(filepath.Join(dir, "tsconfig.json"))
		if err != nil {
			t.Fatal(err)
		}
		var config scriptcConfig
		if err := json.Unmarshal(data, &config); err != nil {
			t.Fatal(err)
		}
		module := config.CompilerOptions.Paths["modlock/entities"][0]
		held, err := os.ReadFile(module)
		if err != nil {
			t.Fatal(err)
		}
		classes := strings.NewReplacer("export class ", "", " {}", "").Replace(string(held))
		if got := strings.Join(strings.Fields(classes), " "); got != test.want {
			t.Errorf("%s compiles %q, want %q", test.name, got, test.want)
		}
		if got := names.Replace(module); got != entitiesPath {
			t.Errorf("%s: a diagnostic names %s, want %s", test.name, got, entitiesPath)
		}
	}
}
