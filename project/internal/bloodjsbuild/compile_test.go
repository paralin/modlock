package bloodjsbuild

import (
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
