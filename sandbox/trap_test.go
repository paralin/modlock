package sandbox

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/entities"
	"github.com/paralin/modlock/src/wasm/players"
)

// trapMoment is when the mod writeTrapMod writes first traps.
type trapMoment int

const (
	// onRequest traps on a command, a service call or the second report of the
	// roster.
	onRequest trapMoment = iota
	// onFirstReport traps on the first report of the roster too.
	onFirstReport
	// onInitialize traps as the module initializes.
	onInitialize
)

// writeTrapMod writes the build of a mod named trap, which traps at moment, and
// returns its directory.
func writeTrapMod(t *testing.T, moment trapMoment) string {
	t.Helper()
	dir := t.TempDir()
	manifest := `{"slug": "trap", "version": "0.1.0", "runtime": "RUNTIME_WASM", "entry": "mod.wasm"}`
	for file, data := range map[string][]byte{"mod.json": []byte(manifest), "mod.wasm": trapModule(moment)} {
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// trapModule is the module of the mod writeTrapMod writes. It places an
// info_target and a bot when it starts, or as it initializes when it traps
// there.
func trapModule(moment trapMoment) []byte {
	// Encode the two calls that place them, one after the other in memory.
	target, _ := (&entities.EntityOptions{DesignerName: "info_target"}).MarshalVT()
	bot, _ := (&players.BotOptions{Hero: &players.BotOptions_HeroId{HeroId: 1}}).MarshalVT()
	createTarget, _ := (&wasm.Call{Method: "CreateEntity", Request: target}).MarshalVT()
	addBot, _ := (&wasm.Call{Method: "AddBot", Request: bot}).MarshalVT()

	// constant pushes an i32 below 8192, and place makes both calls.
	const buffer = 1024
	constant := func(v int) []byte { return []byte{0x41, byte(v&0x7f | 0x80), byte(v >> 7)} }
	place := slices.Concat(
		constant(0), constant(len(createTarget)), []byte{0x10, 0, 0x1a},
		constant(len(createTarget)), constant(len(addBot)), []byte{0x10, 0, 0x1a},
	)

	// The byte after the calls says whether the mod heard of the roster.
	heard := len(createTarget) + len(addBot)
	calls := slices.Concat(createTarget, addBot, []byte{0})
	if moment == onFirstReport {
		calls[heard] = 1
	}

	// when runs body if the second letter of the event's method, which follows
	// the message's tag and length and the first letter, is letter.
	when := func(letter byte, body []byte) []byte {
		return slices.Concat(constant(buffer+3), []byte{0x2d, 0, 0}, constant(int(letter)), []byte{0x46, 0x04, 0x40}, body, []byte{0x0b})
	}
	trap := []byte{0x00}
	report := slices.Concat(
		constant(heard), []byte{0x2d, 0, 0, 0x04, 0x40}, trap, []byte{0x0b},
		constant(heard), constant(1), []byte{0x3a, 0, 0},
	)
	event := slices.Concat(
		constant(buffer), []byte{0x20, 0, 0x10, 1}, // Read the event into buffer.
		when('t', place),  // Start
		when('l', report), // PlayersChanged
		when('o', trap),   // Command
		when('e', trap),   // Serve
		[]byte{0x42, 0, 0x0b},
	)
	initialize := []byte{0x0b}
	if moment == onInitialize {
		initialize = slices.Concat(place, trap, initialize)
	}

	// Assemble the module.
	return wasmModule(
		wasmSection(1, []byte{4, 0x60, 2, 0x7f, 0x7f, 1, 0x7f, 0x60, 2, 0x7f, 0x7f, 0, 0x60, 1, 0x7f, 1, 0x7e, 0x60, 0, 0}),
		wasmSection(2, []byte{2}, wasmName("modlock"), wasmName("host_call"), []byte{0, 0}, wasmName("modlock"), wasmName("host_read"), []byte{0, 1}),
		wasmSection(3, []byte{2, 2, 3}),
		wasmSection(5, []byte{1, 0, 1}),
		wasmSection(7, []byte{3}, wasmName("memory"), []byte{2, 0}, wasmName("modlock_event"), []byte{0, 2}, wasmName("_initialize"), []byte{0, 3}),
		wasmSection(10, []byte{2}, wasmSized([]byte{0}, event), wasmSized([]byte{0}, initialize)),
		wasmSection(11, []byte{1, 0}, constant(0), []byte{0x0b}, wasmSized(calls)),
	)
}

// wasmModule encodes a module of sections.
func wasmModule(sections ...[]byte) []byte {
	return append([]byte("\x00asm\x01\x00\x00\x00"), slices.Concat(sections...)...)
}

// wasmSection encodes the section id of parts.
func wasmSection(id byte, parts ...[]byte) []byte {
	return append([]byte{id}, wasmSized(parts...)...)
}

// wasmName encodes a name.
func wasmName(text string) []byte {
	return wasmSized([]byte(text))
}

// wasmSized encodes parts after their length, as every section, body and name
// is.
func wasmSized(parts ...[]byte) []byte {
	body := slices.Concat(parts...)
	return append(binary.AppendUvarint(nil, uint64(len(body))), body...)
}
