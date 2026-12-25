package vulkan

import (
	"syscall"

	"github.com/pkg/errors"
)

// loader opens the system's Vulkan loader and returns the address of
// vkGetInstanceProcAddr.
func loader() (uintptr, error) {
	library, err := syscall.LoadLibrary("vulkan-1.dll")
	if err != nil {
		return 0, errors.Wrap(err, "no Vulkan loader")
	}
	return syscall.GetProcAddress(library, "vkGetInstanceProcAddr")
}
