package project

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paralin/modlock/project/internal/starter"
	"github.com/paralin/modlock/src/wasm"
)

// TestBuildWithoutScriptConfig checks that a TypeScript mod written by hand,
// with no tsconfig.json, builds: the build writes the configuration modlock
// new writes and type checks with it.
func TestBuildWithoutScriptConfig(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads the type checker")
	}
	ctx := context.Background()
	p, err := New(ctx, filepath.Join(t.TempDir(), "probe"), "", wasm.Manifest_LANGUAGE_TYPESCRIPT, "", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(p.Dir, "tsconfig.json")
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer
	if err := p.Build(ctx, &output, Dev); err != nil {
		t.Fatalf("build without tsconfig.json: %v\n%s", err, output.String())
	}
	written, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if string(written) != starter.ScriptConfig(wasm.Manifest_LANGUAGE_TYPESCRIPT) {
		t.Fatalf("wrote tsconfig.json:\n%s", written)
	}
	if !strings.Contains(output.String(), "wrote tsconfig.json") {
		t.Fatalf("build output does not say it wrote tsconfig.json:\n%s", output.String())
	}
}

// TestWriteMissingScriptConfig checks that a JavaScript mod with no
// configuration gets one that checks JavaScript, and that a project's own
// configuration is left as it is, without a note in the output.
func TestWriteMissingScriptConfig(t *testing.T) {
	// A JavaScript mod without a configuration gets the one that checks it.
	dir := t.TempDir()
	p := &Project{Dir: dir, Manifest: &wasm.Manifest{Language: wasm.Manifest_LANGUAGE_JAVASCRIPT}}
	if err := p.writeMissingScriptConfig(io.Discard); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "tsconfig.json")
	written, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(written), `"checkJs": true`) {
		t.Fatalf("a JavaScript mod's tsconfig.json does not check JavaScript:\n%s", written)
	}

	// A project's own configuration stays.
	own := []byte(`{"compilerOptions": {"strict": false}}` + "\n")
	if err := os.WriteFile(config, own, 0o644); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := p.writeMissingScriptConfig(&output); err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kept, own) || output.Len() != 0 {
		t.Fatalf("replaced the project's tsconfig.json with:\n%s\noutput: %q", kept, output.String())
	}
}

// TestInstallDeclarations checks that a project gets the declarations of every
// directory of the library and nothing else, and that an install over an older
// library removes the files and directories the new one lacks.
func TestInstallDeclarations(t *testing.T) {
	// A built library holds more than declarations, scriptc's source included,
	// and the project holds what an older library installed.
	library, dir := t.TempDir(), t.TempDir()
	installed := filepath.Join(dir, libraryDir)
	for root, names := range map[string][]string{
		library:   {"index.js", "index.d.ts", "kit/index.js", "kit/index.d.ts", "hud/text.d.ts", "hud/deep/tone.d.ts", "preview/index.html", "scriptc/js/src/globals.d.ts"},
		installed: {"index.d.ts", "index.js", "kit/gone.d.ts", "hud/old/gone.d.ts", "gone/index.d.ts"},
	} {
		for _, name := range names {
			file := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(root+name), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := installDeclarations(library, dir); err != nil {
		t.Fatal(err)
	}

	// List what the project holds now, directories included.
	var names []string
	err := fs.WalkDir(os.DirFS(installed), ".", func(name string, _ fs.DirEntry, err error) error {
		names = append(names, name)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".", "hud", "hud/deep", "hud/deep/tone.d.ts", "hud/text.d.ts", "index.d.ts", "kit", "kit/index.d.ts", "package.json"}
	if !slices.Equal(names, want) {
		t.Fatalf("installed %v; want %v", names, want)
	}
	if data, err := os.ReadFile(filepath.Join(installed, "index.d.ts")); err != nil || string(data) != library+"index.d.ts" {
		t.Fatalf("index.d.ts = %q, %v; want the library's", data, err)
	}
}

func TestUseScriptcCompilerDefault(t *testing.T) {
	t.Setenv("MODLOCK_WASM_COMPILER", "")
	if useScriptcCompiler() {
		t.Fatal("default release compiler should be BloodJS, not scriptc")
	}
	t.Setenv("MODLOCK_WASM_COMPILER", "bloodjs")
	if useScriptcCompiler() {
		t.Fatal("MODLOCK_WASM_COMPILER=bloodjs should select BloodJS")
	}
	t.Setenv("MODLOCK_WASM_COMPILER", "scriptc")
	if !useScriptcCompiler() {
		t.Fatal("MODLOCK_WASM_COMPILER=scriptc should opt back into scriptc")
	}
}
