package js

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// TestReachable checks that a module in any directory ships once a module mods
// import needs it, that the library's own modules stay out, and that a module
// that ships may not import one the installed library lacks.
func TestReachable(t *testing.T) {
	// Build a virtual declarations tree and check what ships.
	message := "import type { Node } from '../../../src/wasm/ui/ui.pb.js';\n"
	files := map[string][]byte{
		"index.d.ts":         []byte("export { Text } from './hud/text.js';\n"),
		"style.d.ts":         []byte("export type Style = import('./hud/deep/tone.js').Tone;\n"),
		"hud/text.d.ts":      []byte("import type { Style } from '../style.js';\n"),
		"hud/deep/tone.d.ts": []byte("export type Tone = string;\n"),
		"kit/index.d.ts":     []byte("import { Player } from 'modlock';\n"),
		"ui/place.d.ts":      []byte("import { encode } from './wire.js';\n"),
		"ui/wire.d.ts":       []byte(message),
	}
	toFS := func(m map[string][]byte) fstest.MapFS {
		out := make(fstest.MapFS, len(m))
		for k, v := range m {
			out[k] = &fstest.MapFile{Data: v}
		}
		return out
	}

	ships, err := reachable(toFS(files))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"hud/deep/tone.d.ts", "hud/text.d.ts", "index.d.ts", "kit/index.d.ts", "style.d.ts"}
	if got := slices.Sorted(maps.Keys(ships)); !slices.Equal(got, want) {
		t.Fatalf("ships %v; want %v", got, want)
	}

	// Reach a message from the top, the kit, a directory and another module.
	for _, broken := range []struct{ name, data, reaches string }{
		{"index.d.ts", "import type { Node } from '../../src/wasm/ui/ui.pb.js';\n", "index.d.ts"},
		{"kit/index.d.ts", message, "kit/index.d.ts"},
		{"hud/deep/tone.d.ts", "import type { Node } from '../../../../src/wasm/ui/ui.pb.js';\n", "hud/deep/tone.d.ts"},
		{"style.d.ts", "import { place } from './ui/place.js';\n", "ui/wire.d.ts"},
	} {
		changed := maps.Clone(files)
		changed[broken.name] = []byte(broken.data)
		if _, err := reachable(toFS(changed)); err == nil || !strings.Contains(err.Error(), broken.reaches+" imports ../") {
			t.Errorf("%s: err = %v; want %s to import a message", broken.name, err, broken.reaches)
		}
	}
}
