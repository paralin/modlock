package lightbake

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
)

// texel is one light sample as the shaders read it: a lightmap texel, or a
// whole triangle when pixel is none.
type texel struct{ Pixel, Triangle uint32 }

// parallel calls work for every index below n across the CPU's threads, in
// runs of step.
func parallel(n, step int, work func(from, to int)) {
	var next atomic.Int64
	var group sync.WaitGroup
	for range runtime.NumCPU() {
		group.Go(func() {
			for {
				from := int(next.Add(int64(step))) - step
				if from >= n {
					return
				}
				work(from, min(from+step, n))
			}
		})
	}
	group.Wait()
}

// texels returns every light sample and the atlas that finds them: each used
// lightmap texel, matched to the nearest triangle of its chart, then one for
// each triangle outside the lightmap.
func (s *Scene) texels() ([]texel, []uint32) {
	// Split the lightmapped triangles where the chart changes, so no two
	// threads write one texel.
	owner := make([]uint32, len(s.chartOf))
	distance := make([]float32, len(s.chartOf))
	for i := range owner {
		owner[i], distance[i] = none, math.MaxFloat32
	}
	var starts []int
	for i := range s.charts {
		if i == 0 || s.charts[i] != s.charts[i-1] {
			starts = append(starts, i)
		}
	}
	starts = append(starts, len(s.charts))

	// Give each texel the triangle its center is in or nearest.
	parallel(len(starts)-1, 64, func(from, to int) {
		for i := starts[from]; i < starts[to]; i++ {
			s.cover(uint32(i), owner, distance)
		}
	})

	// Number the samples, tile by tile so that neighbors light together.
	atlas := make([]uint32, len(owner))
	for i := range atlas {
		atlas[i] = none
	}
	var out []texel
	const tile = 32
	for ty := 0; ty < s.size; ty += tile {
		for tx := 0; tx < s.size; tx += tile {
			for y := ty; y < min(ty+tile, s.size); y++ {
				for x := tx; x < min(tx+tile, s.size); x++ {
					i := y*s.size + x
					if owner[i] == none {
						continue
					}
					atlas[i] = uint32(len(out))
					out = append(out, texel{Pixel: uint32(x) | uint32(y)<<16, Triangle: owner[i]})
				}
			}
		}
	}
	for i := s.lightmapped; i < len(s.triangles); i++ {
		s.triangles[i].Texel = uint32(len(out))
		out = append(out, texel{Pixel: none, Triangle: uint32(i)})
	}
	return out, atlas
}

// cover offers a triangle to every texel of its chart it is on or beside.
func (s *Scene) cover(index uint32, owner []uint32, distance []float32) {
	// Bound the triangle, with a margin for the texels it only touches.
	const margin = 1.5
	uv := s.triangles[index].UV
	chart := s.charts[index]
	low := func(a int) int { return max(int(min(uv[0][a], uv[1][a], uv[2][a])-margin), 0) }
	high := func(a int) int { return min(int(max(uv[0][a], uv[1][a], uv[2][a])+margin), s.size-1) }
	for y := low(1); y <= high(1); y++ {
		for x := low(0); x <= high(0); x++ {
			i := y*s.size + x
			if s.chartOf[i] != chart {
				continue
			}
			if d := apart(uv, vec2{float32(x) + 0.5, float32(y) + 0.5}); d < distance[i] {
				owner[i], distance[i] = index, d
			}
		}
	}
}

// apart returns the squared distance from a point to a triangle, zero inside.
func apart(t [3]vec2, p vec2) float32 {
	inside, best := 0, float32(math.MaxFloat32)
	for k := range 3 {
		// Note which side of the edge the point is on.
		a, b := t[k], t[(k+1)%3]
		ex, ey, px, py := b[0]-a[0], b[1]-a[1], p[0]-a[0], p[1]-a[1]
		side := ex*py - ey*px
		if side > 0 {
			inside++
		} else if side < 0 {
			inside--
		}

		// Measure to the nearest point of the edge.
		along := float32(0)
		if n := ex*ex + ey*ey; n > 0 {
			along = min(max((px*ex+py*ey)/n, 0), 1)
		}
		dx, dy := px-ex*along, py-ey*along
		best = min(best, dx*dx+dy*dy)
	}
	if inside == 3 || inside == -3 {
		return 0
	}
	return best
}
