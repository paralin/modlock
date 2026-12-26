//go:build darwin || linux

package controllers

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestLibNames looks beside the executable first, and in Steam's own files
// last, on Linux alone.
func TestLibNames(t *testing.T) {
	// Point HOME at a temporary directory and inspect the candidate order.
	home := t.TempDir()
	t.Setenv("HOME", home)
	names := sdlNames()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(names[0]) != filepath.Dir(exe) {
		t.Errorf("looks first at %s, want beside %s", names[0], exe)
	}
	if last := names[len(names)-1]; strings.HasPrefix(last, home) != (runtime.GOOS == "linux") {
		t.Errorf("looks last at %s", last)
	}
}

// TestOpenFirstNamesEachFailure returns every library it could not load.
func TestOpenFirstNamesEachFailure(t *testing.T) {
	// Try two missing paths and check that each appears in the failures.
	missing := []string{filepath.Join(t.TempDir(), "first.so"), filepath.Join(t.TempDir(), "second.so")}
	lib, failures := openFirst(nil, missing...)
	if lib != nil || len(failures) != len(missing) {
		t.Fatalf("loaded %v with the failures %v", lib, failures)
	}
	for i, name := range missing {
		if !strings.Contains(failures[i].Error(), filepath.Base(name)) {
			t.Errorf("the failure %v does not name %s", failures[i], name)
		}
	}
}

// TestIncompleteSDLLibrary loads a real library without SDL symbols and keeps
// its missing-symbol diagnostic instead of panicking in the process loader.
func TestIncompleteSDLLibrary(t *testing.T) {
	name := "libc.so.6"
	if runtime.GOOS == "darwin" {
		name = "/usr/lib/libSystem.B.dylib"
	}
	lib, err := openSDL(name)
	if lib != nil || err == nil || !strings.Contains(err.Error(), "SDL_SetHint") {
		t.Fatalf("incomplete SDL library = %v, %v; want missing SDL_SetHint", lib, err)
	}
}
