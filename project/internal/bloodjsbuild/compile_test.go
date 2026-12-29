package bloodjsbuild

import (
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
