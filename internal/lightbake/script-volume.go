package lightbake

import (
	"strconv"
	"strings"
)

// ScriptVolume is a light probe volume and the files it is written to.
type ScriptVolume struct {
	Volume

	// Light is the file of the probes' light.
	Light string
	// Shadows is the file of the shadows no light bakes, if any.
	Shadows string
	// Fog is the file of the light in the volume's air. It is set instead of
	// the others on the volume that lights the map's haze.
	Fog string
	// Number is what the compiler numbers the volume's cube map with, or zero
	// for none.
	Number int
}

// cubeNumber returns the number in the name of a volume's light file, which
// its cube map shares, or zero for a name without one.
func cubeNumber(name string) int {
	_, rest, _ := strings.Cut(name, "lpv_")
	digits, _, _ := strings.Cut(rest, "_")
	n, _ := strconv.Atoi(digits)
	return n
}
