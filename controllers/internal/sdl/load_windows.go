//go:build windows && amd64

package sdl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"github.com/paralin/modlock/internal/fetch"
)

// installTimeout bounds the download of SDL3.dll on a PC that lacks it.
const installTimeout = time.Minute

// dll is SDL3's library name on Windows.
const dll = "SDL3.dll"

// loadLib loads SDL3.dll, from beside the executable, then the pinned release
// in the user cache, downloading it there when missing, then the system's
// search path. A failed download is returned with ErrUnavailable when nothing
// else loads.
func loadLib() (*Lib, error) {
	// Prefer the library the application ships beside its executable.
	var lib *Lib
	failures := []error{ErrUnavailable}
	if exe, err := os.Executable(); err == nil {
		if lib, failures = openFirst(failures, filepath.Join(filepath.Dir(exe), dll)); lib != nil {
			return lib, nil
		}
	}

	// Then the pinned release, downloaded once.
	pinned, installErr := installPinned()
	if installErr == nil {
		if lib, failures = openFirst(failures, pinned); lib != nil {
			return lib, nil
		}
	}

	// Then whatever the search path finds.
	if lib, failures = openFirst(failures, dll); lib != nil {
		return lib, nil
	}
	if installErr != nil {
		failures = append(failures, installErr)
	}
	return nil, errors.Join(failures...)
}

// openLib loads the SDL3 library at name and resolves the reader's functions,
// releasing a library that lacks one.
func openLib(name string) (*Lib, error) {
	// Open the library without publishing any of its functions yet.
	handle, err := syscall.LoadLibrary(name)
	if err != nil {
		return nil, err
	}

	// Resolve it, calling the GUID function with the Windows struct return.
	lib, err := newLib(func(symbol string) (uintptr, error) { return syscall.GetProcAddress(handle, symbol) }, syscallGUID)
	if err != nil {
		syscall.FreeLibrary(handle)
		return nil, err
	}
	return lib, nil
}

// syscallGUID calls SDL_GetJoystickGUID at addr directly: Windows x64 returns
// a 16-byte struct through a pointer the caller passes first, which purego
// does not do there.
func syscallGUID(addr uintptr) func(js uintptr) joystickGUID {
	return func(js uintptr) joystickGUID {
		var guid joystickGUID
		syscall.SyscallN(addr, uintptr(unsafe.Pointer(&guid)), js)
		return guid
	}
}

// installPinned returns the path of the pinned SDL3.dll in the user cache,
// downloading it there the first time.
func installPinned() (string, error) {
	dir, err := fetch.Cache("sdl3", Version)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()
	if err := Install(ctx, dir); err != nil {
		return "", err
	}
	return filepath.Join(dir, dll), nil
}
