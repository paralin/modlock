package scriptcbuild

import (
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
	dir, names, err := Source{Dir: project, Tsgo: tsgo}.mirrorSources(t.Context(), mirror)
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
	project := t.TempDir()
	for want, tsgo := range map[string]string{
		"list the mod's sources":   fakeTsgo(t, "", "1"),
		"mirror the mod's sources": fakeTsgo(t, filepath.Join(project, "gone.ts")+"\n", "0"),
	} {
		_, _, err := Source{Dir: project, Tsgo: tsgo}.mirrorSources(t.Context(), t.TempDir())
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
