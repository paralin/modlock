package sandbox

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/src/wasm"
)

// eventModule is a module whose modlock_event runs body, over a memory that
// starts with data.
func eventModule(body, data []byte) []byte {
	return wasmModule(
		wasmSection(1, []byte{1, 0x60, 1, 0x7f, 1, 0x7e}),
		wasmSection(3, []byte{1, 0}),
		wasmSection(5, []byte{1, 0, 1}),
		wasmSection(7, []byte{2}, wasmName("memory"), []byte{2, 0}, wasmName("modlock_event"), []byte{0, 0}),
		wasmSection(10, []byte{1}, wasmSized([]byte{0}, body)),
		wasmSection(11, []byte{1, 0, 0x41, 0, 0x0b}, wasmSized(data)),
	)
}

// TestLoadRefuses refuses a module the host could not run, and says why.
func TestLoadRefuses(t *testing.T) {
	memory := slices.Concat(wasmSection(5, []byte{1, 0, 1}), wasmSection(7, []byte{1}, wasmName("memory"), []byte{2, 0}))
	for name, c := range map[string]struct {
		module []byte
		want   string
	}{
		"not a module": {[]byte("export default {}"), "the entry is not a valid WebAssembly module"},
		"foreign import": {wasmModule(
			wasmSection(1, []byte{1, 0x60, 0, 0}),
			wasmSection(2, []byte{1}, wasmName("env"), wasmName("run"), []byte{0, 0}),
		), "the mod imports env.run, which the host does not offer"},
		"imported memory": {wasmModule(
			wasmSection(2, []byte{1}, wasmName("env"), wasmName("memory"), []byte{2, 0, 1}),
		), "the mod imports a memory"},
		"no memory": {wasmModule(), "the mod must export memory"},
		"no event":  {wasmModule(memory), "the mod must export modlock_event"},
		"other event": {wasmModule(
			wasmSection(1, []byte{1, 0x60, 0, 0}),
			wasmSection(3, []byte{1, 0}),
			wasmSection(5, []byte{1, 0, 1}),
			wasmSection(7, []byte{2}, wasmName("memory"), []byte{2, 0}, wasmName("modlock_event"), []byte{0, 0}),
			wasmSection(10, []byte{1}, wasmSized([]byte{0, 0x0b})),
		), "the mod must export modlock_event taking i32 and returning i64"},
		"trap on initialize": {trapModule(onInitialize), "the mod failed to initialize"},
	} {
		t.Run(name, func(t *testing.T) {
			mod, err := Load(t.Context(), c.module, Options{Interpret: true})
			if err == nil {
				_ = mod.Close(t.Context())
				t.Fatal("the module loaded")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("refused with %q, want %q", err, c.want)
			}
		})
	}
}

// TestDeliverFailures reports each way a mod fails an event. A mod that ran out
// of time, or that the session cancelled, is stopped; one that answered badly
// runs on.
func TestDeliverFailures(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	refusal, _ := (&wasm.Reply{Error: "no such round"}).MarshalVT()
	spin := []byte{0x03, 0x40, 0x0c, 0, 0x0b, 0x42, 0, 0x0b}
	for name, c := range map[string]struct {
		ctx     context.Context
		budget  time.Duration
		body    []byte
		data    []byte
		want    string
		stopped bool
	}{
		"out of time":          {t.Context(), 200 * time.Millisecond, spin, nil, "the mod's Frame took longer than 200ms", true},
		"cancelled":            {cancelled, 0, spin, nil, "the mod's Frame was cancelled", true},
		"reply outside memory": {t.Context(), 0, []byte{0x42, 0x7f, 0x0b}, nil, "a reply outside memory", false},
		"malformed reply":      {t.Context(), 0, []byte{0x42, 1, 0x0b}, []byte{0xff}, "an invalid Reply", false},
		"refused":              {t.Context(), 0, []byte{0x42, byte(len(refusal)), 0x0b}, refusal, "the mod's Frame failed: no such round", false},
	} {
		t.Run(name, func(t *testing.T) {
			// Load the mod.
			mod, err := Load(t.Context(), eventModule(c.body, c.data), Options{Interpret: true, Budget: c.budget})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = mod.Close(context.Background()) }()

			// Deliver one event.
			err = mod.Deliver(c.ctx, "Frame", &wasm.FrameEvent{Tick: 1}, nil)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("answered %v, want %q", err, c.want)
			}
			if mod.Stopped() != c.stopped {
				t.Fatalf("stopped %v, want %v", mod.Stopped(), c.stopped)
			}
		})
	}
}

// TestLines passes on each line once it is complete, however it was written.
func TestLines(t *testing.T) {
	var got []string
	out := &lines{write: func(line string) { got = append(got, line) }}
	for _, part := range []string{"one\ntw", "o\r\n", "\nthree"} {
		if n, err := out.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatalf("wrote %d of %d bytes: %v", n, len(part), err)
		}
	}
	if want := []string{"one", "two", ""}; !slices.Equal(got, want) {
		t.Fatalf("got lines %q, want %q", got, want)
	}
}
