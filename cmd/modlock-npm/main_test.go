package main

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestAssemble checks that @modlock/modlock ships the declarations of every
// directory with the modules they declare, and nothing the library keeps for
// the game, the pages or scriptc, and that the packages depend on one another
// at the release's version.
func TestAssemble(t *testing.T) {
	// Lay out a built library and a release's command lines.
	t.Chdir("../..")
	library, dist, out := t.TempDir(), t.TempDir(), t.TempDir()
	shipped := []string{
		"entities.d.ts", "entities.js", "globals.d.ts", "hud.d.ts", "hud/deep/tone.d.ts", "hud/text.d.ts",
		"index.d.ts", "index.js", "kit/hook.d.ts", "kit/index.d.ts", "kit/index.js",
	}
	kept := []string{
		"layout.js", "preview/index.html", "preview/layout.js", "renderer.js",
		"scriptc/js/src/globals.d.ts", "scriptc/js/src/index.ts", "studio/studio.js",
	}
	for _, name := range slices.Concat(shipped, kept) {
		writeFile(t, filepath.Join(library, filepath.FromSlash(name)), name)
	}
	commands := map[string]string{
		"darwin-arm64": "modlock-darwin-arm64", "darwin-x64": "modlock-darwin-amd64", "linux-arm64": "modlock-linux-arm64",
		"linux-x64": "modlock-linux-amd64", "win32-x64": "modlock-windows-amd64.exe",
	}
	for _, command := range commands {
		writeFile(t, filepath.Join(dist, command), command)
	}
	if err := assemble("1.2.3", dist, library, out); err != nil {
		t.Fatal(err)
	}

	// The library's package holds each file where the library has it.
	files := readTree(t, filepath.Join(out, "modlock"))
	want := slices.Sorted(slices.Values(slices.Concat(shipped, []string{"LICENSE", "README.md", "bin/modlock.js", "package.json"})))
	if got := slices.Sorted(maps.Keys(files)); !slices.Equal(got, want) {
		t.Errorf("@modlock/modlock holds %v; want %v", got, want)
	}
	for _, name := range shipped {
		if files[name] != name {
			t.Errorf("%s holds %q", name, files[name])
		}
	}

	// It installs each system's command line, which stays executable.
	manifest := readManifest(t, filepath.Join(out, "modlock"))
	if manifest.Name != "@modlock/modlock" || manifest.Version != "1.2.3" || len(manifest.OptionalDependencies) != len(commands) {
		t.Errorf("@modlock/modlock is %+v", manifest)
	}
	for name, command := range commands {
		if manifest.OptionalDependencies["@modlock/"+name] != "1.2.3" {
			t.Errorf("@modlock/modlock does not install @modlock/%s", name)
		}
		binary := filepath.Join(out, name, "bin", "modlock"+filepath.Ext(command))
		if data, err := os.ReadFile(binary); err != nil || string(data) != command {
			t.Errorf("@modlock/%s holds %q, %v; want %s", name, data, err, command)
		}
		if info, err := os.Stat(binary); err != nil || info.Mode().Perm()&0o100 == 0 {
			t.Errorf("@modlock/%s's command line is not executable", name)
		}
	}

	// The creator runs the same release.
	if creator := readManifest(t, filepath.Join(out, "create")); creator.Dependencies["@modlock/modlock"] != "1.2.3" {
		t.Errorf("@modlock/create is %+v", creator)
	}
}

// TestAssembleNeedsLibrary checks that a checkout whose library is not built
// fails with the command that builds it, before writing any package.
func TestAssembleNeedsLibrary(t *testing.T) {
	t.Chdir("../..")
	out := t.TempDir()
	err := assemble("1.2.3", t.TempDir(), t.TempDir(), out)
	if err == nil || !strings.Contains(err.Error(), "go run -tags=library ./cmd/modlock-gen library") {
		t.Errorf("err = %v; want the command that builds the library", err)
	}
	if files := readTree(t, out); len(files) != 0 {
		t.Errorf("wrote %v", slices.Sorted(maps.Keys(files)))
	}
}

// writeFile writes data to a new file at name, creating its directory.
func writeFile(t *testing.T, name, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// readTree returns the contents of the files under dir by slash path.
func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	root := os.DirFS(dir)
	err := fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(root, name)
		files[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// manifest is what the tests read from a package.json.
type manifest struct {
	Name                 string            `json:"name"`
	Version              string            `json:"version"`
	Dependencies         map[string]string `json:"dependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
}

// readManifest reads the package.json in dir.
func readManifest(t *testing.T, dir string) manifest {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}
