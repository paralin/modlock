package sdl

import (
	"errors"
	"testing"
)

// TestCacheKeepsTheFirstLibrary tries a failed load again, and configures the
// library it keeps once.
func TestCacheKeepsTheFirstLibrary(t *testing.T) {
	// Fail the first load.
	var c cache
	broken := errors.New("no library")
	if lib, err := c.keep(func() (*Lib, error) { return nil, broken }); lib != nil || !errors.Is(err, broken) {
		t.Fatalf("a failed load gave %v, %v", lib, err)
	}

	// Load one, then keep it without another load.
	hints := map[string]int{}
	loaded := &Lib{SetHint: func(name, _ string) bool { hints[name]++; return true }}
	for range 2 {
		lib, err := c.keep(func() (*Lib, error) { return loaded, nil })
		if lib != loaded || err != nil {
			t.Fatalf("a load gave %v, %v", lib, err)
		}
	}
	if lib, err := c.keep(func() (*Lib, error) { return nil, broken }); lib != loaded || err != nil {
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
