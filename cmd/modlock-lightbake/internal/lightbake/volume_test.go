package lightbake

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/paralin/modlock/cmd/modlock-lightbake/internal/lightbake/exr"
)

// TestWriteFog checks that a cell blends the probes around it, leaving out the
// ones inside a solid.
func TestWriteFog(t *testing.T) {
	// Put a lit probe, a buried one and a dark one along x.
	v := Volume{Cells: [3]int{12, 4, 4}}
	coarse := v.coarser(4)
	if coarse.Cells != [3]int{3, 1, 1} {
		t.Fatalf("coarse cells %v", coarse.Cells)
	}
	probes := make([]float32, 3*probeFloats)
	for side := range 6 {
		probes[side*3] = 2
		probes[probeFloats+side*3] = 100
	}
	probes[2*probeFloats-1] = 1
	path := filepath.Join(t.TempDir(), "fog.exr")
	if err := WriteFog(path, v, coarse, probes); err != nil {
		t.Fatal(err)
	}

	// Read the last row's reds, which end the file.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reds := data[len(data)-12*4*2:]
	red := func(x int) float32 { return exr.Unhalf(binary.LittleEndian.Uint16(reds[x*2:])) }
	for x, want := range []float32{0: 2, 3: 2, 5: 2, 8: 0, 11: 0} {
		if x == 0 || x == 3 || x == 5 || x >= 8 {
			if got := red(x); got != want {
				t.Errorf("cell %d has red %v, want %v", x, got, want)
			}
		}
	}
}
