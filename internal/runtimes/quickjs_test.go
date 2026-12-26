package runtimes_test

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/paralin/modlock/internal/toolchain"
	"github.com/paralin/modlock/sandbox"
	"github.com/paralin/modlock/src/wasm"
)

// checks is a bundle that logs each check of the runtime's own globals that
// fails, then "done".
const checks = `
const { equal, log } = globalThis.__modlock
const check = (name, got, want) => {
  if (got !== want) log(name + ': got ' + JSON.stringify(got) + ', want ' + JSON.stringify(want))
}
const press = () => {}
class Player { constructor() { this.slot = 1 } }
const player = new Player()
const element = (props) => ({ type: 'panel', props, key: undefined })
const cycle = () => { const value = {}; value.self = value; return value }
const thrower = () => ({ get value() { throw new Error('read') } })

// Each row is two values and whether they are equal.
const rows = {
  'equal numbers': [1, 1, true],
  'an integer and the same float': [2, 1.5 + 0.5, true],
  'numbers': [1, 2, false],
  'not a number twice': [{ x: NaN }, { x: NaN }, true],
  'zero and minus zero': [0, -0, true],
  'a number and its text': [1, '1', false],
  'equal text': ['ab', 'a' + 'b', true],
  'big integers': [5n, 5n, true],
  'null and undefined': [null, undefined, false],
  'null and an object': [null, {}, false],
  'equal arrays': [[1, [2]], [1, [2]], true],
  'arrays of two sizes': [[1], [1, 2], false],
  'an array and an object': [[], {}, false],
  'an object and an array': [{}, [], false],
  'equal objects': [{ a: 1, b: { c: [2] } }, { b: { c: [2] }, a: 1 }, true],
  'objects with one entry changed': [{ a: 1, b: 2 }, { a: 1, b: 3 }, false],
  'an entry more': [{ a: 1 }, { a: 1, b: 2 }, false],
  'an entry fewer': [{ a: 1, b: 2 }, { a: 1 }, false],
  'undefined under another name': [{ a: undefined }, { b: 5 }, false],
  'undefined under both': [{ a: undefined }, { a: undefined }, true],
  'one function': [{ press }, { press }, true],
  'two functions': [{ press: () => {} }, { press: () => {} }, false],
  'one instance': [{ player }, { player }, true],
  'two instances': [{ player }, { player: new Player() }, false],
  'elements': [element({ children: [element({ text: 'a' })] }), element({ children: [element({ text: 'a' })] }), true],
  'the never property': [element({ speaking: player }), element({ speaking: player }), false],
  'the never property left undefined': [{ speaking: undefined }, { speaking: undefined }, true],
  'cycles': [cycle(), cycle(), false],
}
for (const [name, [a, b, want]] of Object.entries(rows)) check(name, equal(a, b, 'speaking'), want)

// A getter that throws throws from equal.
let thrown = ''
try { equal(thrower(), thrower(), 'speaking') } catch (error) { thrown = error.message }
check('a throwing getter', thrown, 'read')

// TextDecoder reads a view of any type, and only its own bytes.
const bytes = new TextEncoder().encode('xhéy')
check('a byte view', new TextDecoder().decode(bytes.subarray(1, 4)), 'hé')
check('a data view', new TextDecoder().decode(new DataView(bytes.buffer, bytes.byteOffset + 1, 3)), 'hé')
check('a buffer', new TextDecoder().decode(bytes.slice().buffer), 'xhéy')
check('nothing', new TextDecoder().decode(), '')
log('done')
globalThis.__modlock.event = () => new Uint8Array()
`

// TestQuickJS checks the globals the QuickJS runtime gives a bundle.
func TestQuickJS(t *testing.T) {
	// Build the runtime, which takes the zig on PATH.
	if _, err := exec.LookPath("zig"); err != nil {
		t.Skip("zig is not on PATH")
	}
	ctx := context.Background()
	path, err := toolchain.QuickJS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	module, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// Run the checks as a mod's bundle, keeping the lines it logs.
	var lines []string
	mod, err := sandbox.Load(ctx, module, sandbox.Options{
		Output: os.Stdout,
		Budget: time.Minute,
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
	if err := mod.Deliver(ctx, "Start", &wasm.StartEvent{Source: []byte(checks)}, nil); err != nil {
		t.Fatal(err)
	}

	// Every line before the last names a check that failed.
	if len(lines) == 0 || lines[len(lines)-1] != "done" {
		t.Fatalf("the checks did not finish; they logged %q", lines)
	}
	for _, line := range lines[:len(lines)-1] {
		t.Error(line)
	}
}
