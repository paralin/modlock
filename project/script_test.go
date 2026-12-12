package project

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if string(written) != scriptConfigFor(wasm.Manifest_LANGUAGE_TYPESCRIPT) {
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
