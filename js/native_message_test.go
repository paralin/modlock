package js

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/paralin/modlock/internal/npm"
	"github.com/paralin/modlock/internal/runtimes"
	"github.com/paralin/modlock/sandbox"
	"github.com/paralin/modlock/src/wasm"
)

// TestNativeMessages compares the QuickJS runtime's protobuf codec with the
// generated one on every message type of the library, by running
// test/quickjs/native-message.ts on the runtime.
func TestNativeMessages(t *testing.T) {
	// Build the runtime, which takes the zig on PATH.
	if _, err := exec.LookPath("zig"); err != nil {
		t.Skip("zig is not on PATH")
	}
	ctx := context.Background()
	path, err := runtimes.QuickJS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	module, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// Run the bundled comparison, keeping the lines it logs.
	var lines []string
	mod, err := sandbox.Load(ctx, module, sandbox.Options{
		Output: os.Stdout,
		Budget: 5 * time.Minute,
		Calls: func(call *wasm.Call) *wasm.Reply {
			line := &wasm.LogRequest{}
			if err := line.UnmarshalVT(call.GetRequest()); err != nil {
				t.Error(err)
			}
			lines = append(lines, line.GetMessage())
			return &wasm.Reply{}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer mod.Close(ctx)
	if err := mod.Deliver(ctx, "Start", &wasm.StartEvent{Source: bundleComparison(t)}, nil); err != nil {
		t.Fatalf("%v; it logged %q", err, lines)
	}

	// Every line before the last names a difference.
	last := len(lines) - 1
	if last < 0 || !strings.HasPrefix(lines[last], "compared ") {
		t.Fatalf("the comparison did not finish; it logged %q", lines)
	}
	t.Log(lines[last])
	for _, line := range lines[:last] {
		t.Error(line)
	}
}

// bundleComparison bundles the comparison as Build bundles the library, with
// library-messages listing every generated module.
func bundleComparison(t *testing.T) []byte {
	// Find the modules.
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	var imports, names strings.Builder
	err = walkSources(root, func(name string, _ []byte) error {
		if strings.HasSuffix(name, ".pb.ts") {
			at := names.Len()
			fmt.Fprintf(&imports, "import * as m%d from './%s'\n", at, strings.TrimSuffix(name, ".ts"))
			fmt.Fprintf(&names, "m%d,", at)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	messages := imports.String() + "export const modules = [" + names.String() + "]\n"

	// Bundle the comparison with the protobuf runtime the library bundles.
	protobuf, err := npm.Package(context.Background(), "@aptre/protobuf-es-lite", protobufVersion)
	if err != nil {
		t.Fatal(err)
	}
	packages := t.TempDir()
	if err := copyTree(protobuf, filepath.Join(packages, "@aptre", "protobuf-es-lite")); err != nil {
		t.Fatal(err)
	}
	result := api.Build(api.BuildOptions{
		AbsWorkingDir: root,
		EntryPoints:   []string{"js/test/quickjs/native-message.ts"},
		Bundle:        true,
		Format:        api.FormatIIFE,
		Target:        api.ES2023,
		Alias:         nativeMessages,
		NodePaths:     []string{packages},
		LogLevel:      api.LogLevelSilent,
		Plugins: []api.Plugin{{Name: "library-messages", Setup: func(build api.PluginBuild) {
			build.OnResolve(api.OnResolveOptions{Filter: "^library-messages$"}, func(api.OnResolveArgs) (api.OnResolveResult, error) {
				return api.OnResolveResult{Path: "library-messages", Namespace: "library-messages"}, nil
			})
			build.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "library-messages"}, func(api.OnLoadArgs) (api.OnLoadResult, error) {
				return api.OnLoadResult{Contents: &messages, ResolveDir: root}, nil
			})
		}}},
	})
	if len(result.Errors) != 0 {
		t.Fatalf("bundle the comparison: %v", result.Errors)
	}
	return result.OutputFiles[0].Contents
}
