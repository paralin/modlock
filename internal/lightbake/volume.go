package lightbake

import (
	"slices"

	"github.com/paralin/modlock/internal/vulkan"
)

// Volume is a box of light probes.
type Volume struct {
	// Cells is how many probes stand along each axis.
	Cells [3]int
	// Low is the box's lowest corner in its own space.
	Low vec3
	// High is its highest.
	High vec3
	// Place is the transform that moves it into the world.
	Place []float32
}

// probes returns how many probes the volume has.
func (v Volume) probes() int { return v.Cells[0] * v.Cells[1] * v.Cells[2] }

// coarser is the volume with a probe for every step cells along each axis.
func (v Volume) coarser(step int) Volume {
	for a, n := range v.Cells {
		v.Cells[a] = max(1, (n+step/2)/step)
	}
	return v
}

// probeFloats is what the shader writes for each probe: six colors and the
// share of its rays that met a surface's back.
const probeFloats = 19

// buried is the share of such rays that marks a probe as inside a solid.
const buried = 0.4

// Probes lights a volume's probes, after Light.
func (b *Baker) Probes(v Volume, q Quality) ([]float32, error) {
	// Find the first probe and the steps between them.
	probes := struct {
		span
		Samples, Seed uint32
		Corner        vec3
		Across        uint32
		StepX         vec3
		Deep          uint32
		StepY         vec3
		Brightest     float32
		StepZ         vec3
	}{Samples: uint32(q.Probe), Seed: 77, Across: uint32(v.Cells[0]), Deep: uint32(v.Cells[1]), Brightest: 64}
	corner := v.Low
	for a, step := range []*vec3{&probes.StepX, &probes.StepY, &probes.StepZ} {
		var along vec3
		along[a] = (v.High[a] - v.Low[a]) / float32(v.Cells[a])
		corner[a] += along[a] / 2
		*step = move(v.Place, along, 0)
	}
	probes.Corner = move(v.Place, corner, 1)

	// Light them.
	buffer, err := b.output(v.probes() * probeFloats * 4)
	if err != nil {
		return nil, err
	}
	defer buffer.Free()
	if err := over(b, "probe", v.probes(), &probes, &probes.span); err != nil {
		return nil, err
	}
	return vulkan.Receive[float32](b.device, buffer)
}

// WriteVolume writes a volume's probes: a block of rows for each of six
// sides, with the slices of the volume side by side, then a block that marks
// the probes standing in the open. It fills the buried probes in place.
func WriteVolume(path string, v Volume, probes []float32) error {
	// Fill the buried probes, keeping which ones stood in the open.
	nx, ny, nz := v.Cells[0], v.Cells[1], v.Cells[2]
	valid := make([]bool, v.probes())
	for i := range valid {
		valid[i] = probes[i*probeFloats+probeFloats-1] < buried
	}
	for open := valid; open != nil; {
		open = v.unbury(probes, open)
	}

	// Write them.
	const sides, mark = 6, 0.3
	return writeEXR(path, "ABGR", nx*nz, ny*(sides+1), func(x, y int, out []uint16) {
		// Mark the open probes in the last block.
		i := (x/nx*ny+y%ny)*nx + x%nx
		out[0] = half(1)
		if y/ny == sides {
			c := half(0)
			if valid[i] {
				c = half(mark)
			}
			out[1], out[2], out[3] = c, c, c
			return
		}

		// Write the side's color, with alpha on the buried probes.
		if valid[i] {
			out[0] = 0
		}
		at := i*probeFloats + y/ny*3
		out[1], out[2], out[3] = half(probes[at+2]), half(probes[at+1]), half(probes[at])
	})
}

// unbury fills each probe that is not open from the open ones beside it, and
// returns which are open afterward, or nil when it filled none.
func (v Volume) unbury(probes []float32, open []bool) []bool {
	// Leave the given list alone, so light moves one probe a pass.
	nx, ny, nz := v.Cells[0], v.Cells[1], v.Cells[2]
	next, changed := slices.Clone(open), false
	for i := range open {
		if open[i] {
			continue
		}

		// Average the open neighbors.
		x, y, z := i%nx, i/nx%ny, i/(nx*ny)
		weight := float32(0)
		var sum [probeFloats - 1]float32
		for _, step := range [][3]int{{1, 0, 0}, {-1, 0, 0}, {0, 1, 0}, {0, -1, 0}, {0, 0, 1}, {0, 0, -1}} {
			a, b, c := x+step[0], y+step[1], z+step[2]
			if a < 0 || b < 0 || c < 0 || a >= nx || b >= ny || c >= nz {
				continue
			}
			if j := (c*ny+b)*nx + a; open[j] {
				for k := range sum {
					sum[k] += probes[j*probeFloats+k]
				}
				weight++
			}
		}
		if weight == 0 {
			continue
		}

		// Give the probe their light.
		for k := range sum {
			probes[i*probeFloats+k] = sum[k] / weight
		}
		next[i], changed = true, true
	}
	if !changed {
		return nil
	}
	return next
}
