package symbols

import (
	"testing"

	"github.com/paralin/modlock/src/wasm/profile"
)

// TestTableApplyJSAndWasm resolves a bundle's frame to its source and names a
// WASM function by its index.
func TestTableApplyJSAndWasm(t *testing.T) {
	// Apply a table of both kinds to one stack.
	jsMap := []byte(`{"version":3,"sources":["src/game.ts"],"names":["bytesEqual"],"mappings":"AAAAA"}`)
	wasmSyms := []byte(`{"57126":"Game_frame"}`)
	table := Parse(jsMap, wasmSyms)

	samples := &profile.StackSamples{
		Total: 10,
		Stacks: []*profile.HotStack{{
			Samples: 4,
			Frames: []*profile.StackFrame{
				{Function: "_o", File: "mod.js", Line: 1, Column: 1},
				{Function: "<wasm function 57126>"},
			},
		}},
	}
	table.Apply(samples, "")

	// Each frame takes its symbols.
	f0 := samples.Stacks[0].Frames[0]
	if f0.Function != "bytesEqual" || f0.File != "src/game.ts" || f0.Line != 1 || f0.Column != 1 {
		t.Fatalf("unexpected JS frame: %+v", f0)
	}
	f1 := samples.Stacks[0].Frames[1]
	if f1.Function != "Game_frame" {
		t.Fatalf("unexpected WASM frame: %+v", f1)
	}
}

// TestTableKeepsRawFrames leaves every frame as it was where the table has no
// symbol for it.
func TestTableKeepsRawFrames(t *testing.T) {
	// Tables without readable symbols are empty.
	if !Parse(nil, nil).Empty() || !Parse([]byte("{"), []byte("[]")).Empty() || !(*Table)(nil).Empty() {
		t.Fatal("a table without symbols is not empty")
	}

	// Functions the table does not name keep their raw text.
	table := Parse(nil, []byte(`{"7":"Game_frame","8":""}`))
	for _, function := range []string{"<wasm function 6>", "<wasm function 8>", "<wasm function 7", "wasm function 7", "<wasm function x>"} {
		frame := &profile.StackFrame{Function: function}
		table.Apply(&profile.StackSamples{Stacks: []*profile.HotStack{{Frames: []*profile.StackFrame{frame}}}}, "")
		if frame.Function != function {
			t.Errorf("%s became %s", function, frame.Function)
		}
	}
}
