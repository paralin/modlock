package controllers

import (
	"errors"
	"strings"
	"testing"
)

// TestCacheKeepsTheFirstLibrary tries a failed load again, and configures the
// library it keeps once.
func TestCacheKeepsTheFirstLibrary(t *testing.T) {
	// Fail the first load.
	var c sdlCache
	broken := errors.New("no library")
	if lib, err := c.keep(func() (*sdlLib, error) { return nil, broken }); lib != nil || !errors.Is(err, broken) {
		t.Fatalf("a failed load gave %v, %v", lib, err)
	}

	// Load one, then keep it without another load.
	hints := map[string]int{}
	loaded := &sdlLib{SetHint: func(name, _ string) bool { hints[name]++; return true }}
	for range 2 {
		lib, err := c.keep(func() (*sdlLib, error) { return loaded, nil })
		if lib != loaded || err != nil {
			t.Fatalf("a load gave %v, %v", lib, err)
		}
	}
	if lib, err := c.keep(func() (*sdlLib, error) { return nil, broken }); lib != loaded || err != nil {
		t.Fatalf("a load after one succeeded gave %v, %v", lib, err)
	}
	if len(hints) == 0 {
		t.Fatal("the library was not configured")
	}
	for name, set := range hints {
		if set != 1 {
			t.Errorf("%s was set %d times", name, set)
		}
	}
}

// TestEventFields reads each field from where SDL's C struct keeps it.
func TestEventFields(t *testing.T) {
	// A button event's type is its first word, its joystick the fifth, and its
	// button the first byte of the sixth.
	event := sdlEvent{sdlEventGamepadButtonDown | 0xffffffff<<32, 0, 7 | 0xff15<<32}
	if event.kind() != sdlEventGamepadButtonDown || event.which() != 7 || event.button() != 0x15 {
		t.Fatalf("read event %#x of joystick %d, button %#x", event.kind(), event.which(), event.button())
	}
}

// TestGUIDString writes a GUID's bytes in the order SDL does.
func TestGUIDString(t *testing.T) {
	guid := sdlGUID{lo: 0x0706050403020100, hi: 0x0f0e0d0c0b0a0908}
	if got, want := guid.String(), "000102030405060708090a0b0c0d0e0f"; got != want {
		t.Fatalf("the GUID is %s, want %s", got, want)
	}
}

// TestSession reports a failed start with SDL's reason, and otherwise stops the
// layers it started once the session ends.
func TestSession(t *testing.T) {
	// Stand in for SDL, which refuses the first start.
	var started, stopped, woken int
	lib := &sdlLib{
		InitSubSystem: func(uint32) bool { started++; return started > 1 },
		QuitSubSystem: func(uint32) { stopped++ },
		GetError:      func() string { return "no devices" },
		PushEvent:     func(*sdlEvent) bool { woken++; return true },
	}
	err := lib.withSession(t.Context(), func() error { t.Error("ran without SDL"); return nil })
	if err == nil || !strings.Contains(err.Error(), "no devices") || stopped != 0 {
		t.Fatalf("a refused start gave %v and stopped %d times", err, stopped)
	}

	// Pass on the session's own error.
	broken := errors.New("session failed")
	if err := lib.withSession(t.Context(), func() error { return broken }); !errors.Is(err, broken) || stopped != 1 || woken != 0 {
		t.Fatalf("the session gave %v, stopped %d times and woke %d", err, stopped, woken)
	}
}
