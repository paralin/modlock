package lightbake

import "math"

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

// WriteFog writes the light in a volume's air for the game's volumetric fog:
// the mean light over the sphere at each cell, as an image of the volume's
// slices side by side. It is read from the probes of a coarser volume over the
// same box. A probe inside a solid is left out of its neighbors' average, and
// a cell with only such probes around it stays dark.
func WriteFog(path string, v, coarse Volume, probes []float32) error {
	// Average each probe's six sides, and count those in open air.
	n := coarse.Cells
	air := make([][4]float32, n[0]*n[1]*n[2])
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

	// Find each cell's place between the probes along each axis.
	type between struct {
		low, high int
		share     float32
	}
	var along [3][]between
	for a := range along {
		along[a] = make([]between, v.Cells[a])
		for i := range along[a] {
			at := (float64(i)+0.5)*float64(n[a])/float64(v.Cells[a]) - 0.5
			low := math.Floor(at)
			along[a][i] = between{
				low:   min(max(int(low), 0), n[a]-1),
				high:  min(max(int(low)+1, 0), n[a]-1),
				share: float32(at - low),
			}
		}
	}

	// Blend the eight around each cell.
	return writeEXR(path, "BGR", v.Cells[0]*v.Cells[2], v.Cells[1], func(x, y int, out []uint16) {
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
		for c := range 3 {
			out[c] = half(sum[2-c] / max(sum[3], 1e-6))
		}
	})
}
