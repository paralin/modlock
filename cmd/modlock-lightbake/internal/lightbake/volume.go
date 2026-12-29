package lightbake

import (
	_ "embed"
	"math"
	"slices"

	"github.com/paralin/modlock/cmd/modlock-lightbake/internal/lightbake/exr"
	"github.com/paralin/modlock/cmd/modlock-lightbake/internal/lightbake/vulkan"
)

// Volume is a box of light probes.
type Volume struct {
	// Cells is how many probes stand along each axis.
	Cells [3]int
	// Low is the box's low corner in its own space.
	Low vec3
	// High is its high corner.
	High vec3
	// Place is the 3x4 row major transform that moves it into the world.
	Place []float32
}

// probeColors is the numbers in a probe's six colors, one for each side.
const probeColors = 18

// probeFloats is what the shader writes for each probe: its colors and the
// share of its rays that met a surface's back.
const probeFloats = probeColors + 1

// buried is the share of such rays that marks a probe as inside a solid.
const buried = 0.4

// fogStep is how many of the haze's cells along each axis share one probe. The
// light in open air changes slowly, and the game reads it blurred over a far
// coarser grid than the one the map compiler asks for.
const fogStep = 4

// coarser is the volume with a probe for every step cells along each axis.
func (v Volume) coarser(step int) Volume {
	for a, n := range v.Cells {
		v.Cells[a] = max(1, (n+step/2)/step)
	}
	return v
}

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
	count := v.Cells[0] * v.Cells[1] * v.Cells[2]
	buffer, err := room(b.device, &b.job.Probes, count*probeFloats*4)
	if err != nil {
		return nil, err
	}
	defer buffer.Free()
	if err := b.sendJob(); err != nil {
		return nil, err
	}
	if err := over(b, "probe", count, &probes, &probes.span); err != nil {
		return nil, err
	}
	return vulkan.Receive[float32](b.device, buffer)
}

// WriteVolume writes a volume's probes: a block of rows for each of six
// sides, with the slices of the volume side by side, then a block that marks
// the probes standing in the open.
func WriteVolume(path string, v Volume, probes []float32) error {
	// Fill the buried probes, and keep which stood in the open.
	nx, ny, nz := v.Cells[0], v.Cells[1], v.Cells[2]
	valid := fillBuried(v.Cells, probes)

	// Write them.
	const sides, mark = 6, 0.3
	return exr.Write(path, "ABGR", nx*nz, ny*(sides+1), func(x, y int, out []uint16) {
		// Mark each probe in the last block.
		i := (x/nx*ny+y%ny)*nx + x%nx
		out[0] = exr.Half(1)
		if y/ny == sides {
			c := exr.Half(0)
			if valid[i] {
				c = exr.Half(mark)
			}
			out[1], out[2], out[3] = c, c, c
			return
		}

		// Write the color of the block's side.
		if valid[i] {
			out[0] = 0
		}
		at := i*probeFloats + y/ny*3
		out[1], out[2], out[3] = exr.Half(probes[at+2]), exr.Half(probes[at+1]), exr.Half(probes[at])
	})
}

// WriteFog writes the light in a volume's air for the game's volumetric fog:
// the mean light over the sphere at each cell, as an image of the volume's
// slices side by side. It is read from the probes of a coarser volume over the
// same box. A probe inside a solid is left out of its neighbors' average, and
// a cell with only such probes around it stays dark.
func WriteFog(path string, v, coarse Volume, probes []float32) error {
	// Find each cell's place between the probes along each axis.
	air, n := airLight(coarse, probes), coarse.Cells
	var along [3][]between
	for a := range along {
		along[a] = placeBetween(v.Cells[a], n[a])
	}

	// Blend the eight around each cell.
	return exr.Write(path, "BGR", v.Cells[0]*v.Cells[2], v.Cells[1], func(x, y int, out []uint16) {
		// Weigh each probe by how near it is, and one in a solid by nothing.
		px, py, pz := along[0][x%v.Cells[0]], along[1][y], along[2][x/v.Cells[0]]
		var sum [4]float32
		for corner := range 8 {
			ix, iy, iz := px.low, py.low, pz.low
			wx, wy, wz := 1-px.share, 1-py.share, 1-pz.share
			if corner&1 != 0 {
				ix, wx = px.high, px.share
			}
			if corner&2 != 0 {
				iy, wy = py.high, py.share
			}
			if corner&4 != 0 {
				iz, wz = pz.high, pz.share
			}
			cell := air[ix+n[0]*(iy+n[1]*iz)]
			for c := range sum {
				sum[c] += cell[c] * wx * wy * wz
			}
		}

		// Average over the weight that counted.
		for c := range 3 {
			out[c] = exr.Half(sum[2-c] / max(sum[3], 1e-6))
		}
	})
}

// airLight returns the mean of each probe's six sides, followed by one for a
// probe in open air. A buried probe is all zeros.
func airLight(v Volume, probes []float32) [][4]float32 {
	air := make([][4]float32, v.Cells[0]*v.Cells[1]*v.Cells[2])
	for i := range air {
		probe := probes[i*probeFloats:]
		if probe[probeFloats-1] >= buried {
			continue
		}
		air[i][3] = 1
		for side := range 6 {
			for c := range 3 {
				air[i][c] += probe[side*3+c] / 6
			}
		}
	}
	return air
}

// between is a place between two probes along one axis.
type between struct {
	// low and high are the probes on either side, the same one past an end.
	low, high int
	// share is how far it is from low to high.
	share float32
}

// placeBetween returns the place of each of an axis's cells between the
// probes that share the axis.
func placeBetween(cells, probes int) []between {
	out := make([]between, cells)
	for i := range out {
		at := (float64(i)+0.5)*float64(probes)/float64(cells) - 0.5
		low := math.Floor(at)
		out[i] = between{
			low:   min(max(int(low), 0), probes-1),
			high:  min(max(int(low)+1, 0), probes-1),
			share: float32(at - low),
		}
	}
	return out
}

// fillBuried gives each probe inside a solid the light of its nearest
// neighbors in the open, a cell further each pass, and returns which probes
// stood in the open.
func fillBuried(cells [3]int, probes []float32) []bool {
	// Mark the probes in the open.
	nx, ny, nz := cells[0], cells[1], cells[2]
	valid := make([]bool, nx*ny*nz)
	for i := range valid {
		valid[i] = probes[i*probeFloats+probeFloats-1] < buried
	}

	// Average the lit neighbors of each dark probe until none changes. A pass
	// reads only what the last one lit.
	open := valid
	for changed := true; changed; {
		changed = false
		next := slices.Clone(open)
		for i := range open {
			if open[i] {
				continue
			}
			x, y, z := i%nx, i/nx%ny, i/(nx*ny)
			weight := float32(0)
			var sum [probeColors]float32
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
			if weight > 0 {
				for k := range sum {
					probes[i*probeFloats+k] = sum[k] / weight
				}
				next[i], changed = true, true
			}
		}
		open = next
	}
	return valid
}
