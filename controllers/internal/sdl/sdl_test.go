package sdl

import (
	"errors"
	"strings"
	"testing"
)

// TestGUIDString writes a GUID's bytes in the order SDL does.
func TestGUIDString(t *testing.T) {
	guid := joystickGUID{lo: 0x0706050403020100, hi: 0x0f0e0d0c0b0a0908}
	if got, want := guid.String(), "000102030405060708090a0b0c0d0e0f"; got != want {
		t.Fatalf("the GUID is %s, want %s", got, want)
	}
}

// TestSession reports a failed start with SDL's reason, and otherwise stops the
// layers it started once the session ends.
func TestSession(t *testing.T) {
	// Stand in for SDL, which refuses the first start.
	var started, stopped, woken int
	lib := &Lib{
		InitSubSystem: func(uint32) bool { started++; return started > 1 },
		QuitSubSystem: func(uint32) { stopped++ },
		GetError:      func() string { return "no devices" },
		PushEvent:     func(*Event) bool { woken++; return true },
	}
	err := lib.Session(t.Context(), func() error { t.Error("ran without SDL"); return nil })
	if err == nil || !strings.Contains(err.Error(), "no devices") || stopped != 0 {
		t.Fatalf("a refused start gave %v and stopped %d times", err, stopped)
	}

	// Pass on the session's own error.
	broken := errors.New("session failed")
	if err := lib.Session(t.Context(), func() error { return broken }); !errors.Is(err, broken) || stopped != 1 || woken != 0 {
		t.Fatalf("the session gave %v, stopped %d times and woke %d", err, stopped, woken)
	}
}

// TestMissingSDLSymbol checks both an early and a late missing function without
// invoking any of the partially registered native functions.
func TestMissingSDLSymbol(t *testing.T) {
	for _, missing := range []string{"SDL_SetHint", "SDL_UpdateJoysticks"} {
		t.Run(missing, func(t *testing.T) {
			lib := &Lib{}
			err := lib.register(func(name string) (uintptr, error) {
				if name == missing {
					return 0, errors.New("missing " + name)
				}
				return 1, nil
			})
			if err == nil || !strings.Contains(err.Error(), missing) {
				t.Fatalf("register = %v; want missing %s", err, missing)
			}
		})
	}
}
