package scriptcbuild

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// writeTree writes files, by slash path, below dir.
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

// fakeTsgo writes a type checker that prints output and exits with code, and
// returns its path.
func fakeTsgo(t *testing.T, output string, code string) string {
	// A script stands in for the program, which Windows cannot run.
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake type checker is a shell script")
	}

	// Print the output from a file, so it needs no quoting.
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"output": output})
	tsgo := filepath.Join(dir, "tsgo")
	script := "#!/bin/sh\ncat \"$(dirname \"$0\")/output\"\nexit " + code + "\n"
	if err := os.WriteFile(tsgo, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return tsgo
}

// TestMirrorSources checks that the mirror holds the program's own sources
// with each stand-in in place of its namesake, lowers TSX, reaches sources
// beside the project, and names each mirrored file by its source.
func TestMirrorSources(t *testing.T) {
	// A project that shares a file with its sibling.
	root := t.TempDir()
	project := filepath.Join(root, "mod")
	writeTree(t, root, map[string]string{
		"mod/main.ts":                    "import './hud'\n",
		"mod/hud.tsx":                    "export const hud = 1\n",
		"mod/bench.ts":                   "export const bench = 'quickjs'\n",
		"mod/bench.wasm.ts":              "export const bench = 'wasm'\n",
		"mod/node_modules/pkg/index.ts":  "export {}\n",
		"shared/types.d.ts":              "export type Shared = 1\n",
		"mod/data.json":                  "{\"a\": 1}\n",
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
	mirror := t.TempDir()
	dir, names, err := Source{Dir: project, Tsgo: tsgo}.mirrorSources(t.Context(), mirror, io.Discard)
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

// TestMirrorTrimsEntities checks which classes the module that the entry's
// configuration maps the entity module to holds, that the build says when it
// keeps every class, and that a diagnostic names the library's own file.
func TestMirrorTrimsEntities(t *testing.T) {
	// A library with three classes, and a package that uses one of them.
	library := t.TempDir()
	writeTree(t, filepath.Dir(Source{Library: library}.entities()), map[string]string{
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
		project := t.TempDir()
		writeTree(t, project, map[string]string{"main.ts": test.main, "node_modules/pack/index.ts": test.pack})
		source := Source{Dir: project, Entry: "main.ts", Library: library, Tsgo: fakeTsgo(t,
			filepath.Join(project, "main.ts")+"\n"+filepath.Join(project, "node_modules", "pack", "index.ts")+"\n", "0")}
		var output strings.Builder
		mirrored, names, err := source.mirrorSources(t.Context(), t.TempDir(), &output)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(mirrored, entryDir)
		if err := source.writeEntry(dir, nil); err != nil {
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
		var config tsConfig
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
		if got := names.Replace(module); got != source.entities() {
			t.Errorf("%s: a diagnostic names %s, want %s", test.name, got, source.entities())
		}
	}
}

// TestMirrorSourcesFails checks that a type checker that fails, and a source
// it lists that is gone, end the mirror.
func TestMirrorSourcesFails(t *testing.T) {
	project := t.TempDir()
	for want, tsgo := range map[string]string{
		"list the mod's sources":   fakeTsgo(t, "", "1"),
		"mirror the mod's sources": fakeTsgo(t, filepath.Join(project, "gone.ts")+"\n", "0"),
	} {
		_, _, err := Source{Dir: project, Tsgo: tsgo}.mirrorSources(t.Context(), t.TempDir(), io.Discard)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %q", err, want)
		}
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
