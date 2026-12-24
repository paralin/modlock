//go:build darwin || linux

package controllers

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/ebitengine/purego"
)

// steamSDL lists the 64-bit SDL3 libraries that Steam's Linux client ships
// for itself, under each place Steam installs: the native and distribution
// packages behind ~/.steam/root, and the Flatpak. A player of a Steam game has
// one, so a reader with no SDL3 of its own or the system's still loads.
// Each depends only on libc, and SDL keeps its ABI within a major version.
var steamSDL = []string{
	".steam/root/ubuntu12_64/libSDL3.so.0",
	".steam/root/steamrt64/libSDL3.so.0",
	".var/app/com.valvesoftware.Steam/.local/share/Steam/ubuntu12_64/libSDL3.so.0",
	".var/app/com.valvesoftware.Steam/.local/share/Steam/steamrt64/libSDL3.so.0",
}

// sdlNames lists the SDL3 library names to try, beside the executable first,
// then where the system loader and package managers put it, and on Linux last
// Steam's own copy.
func sdlNames() []string {
	// Name the library as each system's loader does.
	name := "libSDL3.so.0"
	system := []string{"libSDL3.so.0", "libSDL3.so"}
	if runtime.GOOS == "darwin" {
		name = "libSDL3.dylib"
		system = []string{"libSDL3.dylib", "/opt/homebrew/lib/libSDL3.dylib", "/usr/local/lib/libSDL3.dylib"}
	}

	// Look beside the executable first.
	var names []string
	if exe, err := os.Executable(); err == nil {
		names = append(names, filepath.Join(filepath.Dir(exe), name))
	}
	names = append(names, system...)

	// Fall back to Steam's copy on Linux.
	if home, err := os.UserHomeDir(); err == nil && runtime.GOOS == "linux" {
		for _, rel := range steamSDL {
			names = append(names, filepath.Join(home, rel))
		}
	}
	return names
}

// loadSDL loads the first SDL3 library sdlNames finds, or joins every
// candidate's failure.
func loadSDL() (*sdlLib, error) {
	lib, failures := openFirst([]error{ErrUnavailable}, sdlNames()...)
	if lib != nil {
		return lib, nil
	}
	return nil, errors.Join(failures...)
}

// openSDL loads the SDL3 library at name and resolves the reader's functions,
// releasing a library that lacks one.
func openSDL(name string) (*sdlLib, error) {
	// Open the library without publishing any of its functions yet.
	handle, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}

	// Resolve it, calling the GUID function with the Unix struct return.
	lib, err := newSDL(func(symbol string) (uintptr, error) { return purego.Dlsym(handle, symbol) }, puregoGUID)
	if err != nil {
		purego.Dlclose(handle)
		return nil, err
	}
	return lib, nil
}

// puregoGUID binds SDL_GetJoystickGUID at addr through purego, which returns
// a 16-byte struct in registers on Unix.
func puregoGUID(addr uintptr) func(js uintptr) sdlGUID {
	var guid func(js uintptr) sdlGUID
	purego.RegisterFunc(&guid, addr)
	return guid
}
