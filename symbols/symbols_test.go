package symbols

import (
	"testing"

	"github.com/paralin/modlock/src/wasm/profile"
)

func TestTableApplyJSAndWasm(t *testing.T) {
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

	f0 := samples.Stacks[0].Frames[0]
	if f0.Function != "bytesEqual" || f0.File != "src/game.ts" || f0.Line != 1 || f0.Column != 1 {
		t.Fatalf("unexpected JS frame: %+v", f0)
	}
	f1 := samples.Stacks[0].Frames[1]
	if f1.Function != "Game_frame" {
		t.Fatalf("unexpected WASM frame: %+v", f1)
	}
}
