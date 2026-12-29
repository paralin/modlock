//go:build !windows

package vulkan

import (
	"runtime"

	"github.com/ebitengine/purego"
	"github.com/pkg/errors"
)

// loader opens the system's Vulkan loader and returns the address of
// vkGetInstanceProcAddr.
func loader() (uintptr, error) {
	// macOS names the library its own way.
	name := "libvulkan.so.1"
	if runtime.GOOS == "darwin" {
		name = "libvulkan.1.dylib"
	}

	// Open it for as long as the program runs.
	library, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return 0, errors.Wrap(err, "no Vulkan loader")
	}
	return purego.Dlsym(library, "vkGetInstanceProcAddr")
}
