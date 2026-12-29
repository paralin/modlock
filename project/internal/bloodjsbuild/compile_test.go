package bloodjsbuild

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWrapBundleEmitsReactorABI(t *testing.T) {
	// Wrap a minimal bundle and verify ambient imports and exported event entry.
	out := string(wrapBundle([]byte("console.log('hi');")))
	for _, want := range []string{
		"declare function host_call(data: Uint8Array): number;",
		"declare function host_read(data: Uint8Array): void;",
		"globalThis.__modlock = {",
		"console.log('hi');",
		"export function event(size: number): Uint8Array {",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("wrapped bundle missing %q:\n%s", want, out)
		}
	}
}

func TestBuildDirectArgs(t *testing.T) {
	// Verify direct hybrid Wasm flags include --direct, --runtime-wasm, and optional --no-intl.
	coreArgs := buildDirectArgs("/tmp/entry.ts", "/tmp/mod.wasm", "/opt/bloodjs-rt-core.wasm", true)
	for _, want := range []string{"--direct", "--wasm-cdylib", "--no-intl", "/opt/bloodjs-rt-core.wasm"} {
		if !slices.Contains(coreArgs, want) {
			t.Fatalf("core direct args missing %q: %v", want, coreArgs)
		}
	}
	fullArgs := buildDirectArgs("/tmp/entry.ts", "/tmp/mod.wasm", "/opt/bloodjs-rt.wasm", false)
	if slices.Contains(fullArgs, "--no-intl") {
		t.Fatalf("full direct args should omit --no-intl: %v", fullArgs)
	}
}

func TestEnsureRuntimeWasmFindsSiblingBinary(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bloodjs")
	rt := filepath.Join(dir, "bloodjs-rt-core.wasm")
	if err := os.WriteFile(bin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rt, []byte("wasm"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BLOODJS_RT_CORE_WASM", "")
	got, err := ensureRuntimeWasm(context.Background(), "", "", bin, "", Options{}, true, nil)
	if err != nil {
		t.Fatalf("ensureRuntimeWasm failed: %v", err)
	}
	if got != rt {
		t.Fatalf("ensureRuntimeWasm = %q; want %q", got, rt)
	}
}
