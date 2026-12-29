package lightbake

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"

	"github.com/paralin/modlock/cmd/modlock-lightbake/internal/lightbake/exr"
	"github.com/paralin/modlock/cmd/modlock-lightbake/internal/lightbake/vulkan"
	"github.com/pkg/errors"
)

// texel is one light sample as the shaders read it: a lightmap texel, or a
// whole triangle when pixel is none.
type texel struct {
	// Pixel is the texel's x, and its y in the upper half, or none.
	Pixel uint32
	// Triangle is the triangle it lies on.
	Triangle uint32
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

// Lightmap is a finished lightmap: each texel's light and the direction it
// comes from, as the first two bands of spherical harmonics.
type Lightmap struct {
	// size is the width and height in texels.
	size int
	// light is the constant band, and toward the mean direction of the
	// light by luminance, one long when all of it comes one way.
	light, toward []vec3
	// filled marks the texels that hold light.
	filled []bool
}

// evenBand is the constant spherical harmonic, which scales the light the
// game's lightmaps hold.
const evenBand = 0.28209479

// Lightmap reads the lit texels back and fills the ones around them, so
// neither filtering nor compression mixes in an empty one.
func (b *Baker) Lightmap() (*Lightmap, error) {
	// Read both kinds of light.
	direct, err := vulkan.Receive[uint16](b.device, b.direct)
	if err != nil {
		return nil, err
	}
	indirect, err := vulkan.Receive[uint16](b.device, b.indirect)
	if err != nil {
		return nil, err
	}

	// Sum them into the atlas.
	n := len(b.atlas)
	m := &Lightmap{size: b.scene.size, light: make([]vec3, n), toward: make([]vec3, n), filled: make([]bool, n)}
	const halves = 12
	parallel(n, 1<<16, func(from, to int) {
		for i := from; i < to; i++ {
			if b.atlas[i] == none {
				continue
			}
			var sum [6]float32
			for k := range sum {
				at := int(b.atlas[i])*halves + k
				sum[k] = exr.Unhalf(direct[at]) + exr.Unhalf(indirect[at])
			}
			total := vec3(sum[:3])
			m.filled[i] = true
			m.light[i] = scale(total, evenBand)
			if l := luminance(total); l > 0 {
				m.toward[i] = scale(vec3(sum[3:]), 1/l)
			}
		}
	})
	return m, nil
}

// luminance is a linear color's brightness.
func luminance(c vec3) float32 { return dot(c, vec3{0.2126, 0.7152, 0.0722}) }

// Weld averages the light on both sides of each seam, where one surface's
// edge lies in two charts, so the seam does not show. The file holds each
// seam as two edges of two atlas points.
func (m *Lightmap) Weld(path string) error {
	// Read the seams.
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	const seamSize = 32
	if len(data)%seamSize != 0 {
		return errors.Errorf("%s does not hold whole seams", filepath.Base(path))
	}
	point := func(at int) vec2 {
		return vec2{
			math.Float32frombits(binary.LittleEndian.Uint32(data[at:])) * float32(m.size),
			math.Float32frombits(binary.LittleEndian.Uint32(data[at+4:])) * float32(m.size),
		}
	}

	// Sum, along every seam, what each side's texel should meet at.
	meetings := map[int]*meeting{}
	for at := 0; at < len(data); at += seamSize {
		a, b, c, d := point(at), point(at+8), point(at+16), point(at+24)
		steps := int(max(abs(b[0]-a[0]), abs(b[1]-a[1]), abs(d[0]-c[0]), abs(d[1]-c[1]))*2) + 1
		for s := range steps + 1 {
			t := float32(s) / float32(steps)
			i := m.texelAt(vec2{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t})
			j := m.texelAt(vec2{c[0] + (d[0]-c[0])*t, c[1] + (d[1]-c[1])*t})
			if i == j || !m.filled[i] || !m.filled[j] {
				continue
			}
			m.meet(meetings, i, j)
			m.meet(meetings, j, i)
		}
	}

	// Move each side halfway to the other.
	for i, at := range meetings {
		m.light[i] = scale(add(m.light[i], scale(at.light, 1/at.weight)), 0.5)
		m.toward[i] = scale(add(m.toward[i], scale(at.toward, 1/at.weight)), 0.5)
	}
	return nil
}

// meeting sums the light a texel meets across its seams.
type meeting struct {
	light, toward vec3
	weight        float32
}

// meet adds the light of texel j to what texel i meets.
func (m *Lightmap) meet(meetings map[int]*meeting, i, j int) {
	// Start the texel's sum at its first meeting.
	at := meetings[i]
	if at == nil {
		at = &meeting{}
		meetings[i] = at
	}

	// Add the other side.
	at.light = add(at.light, m.light[j])
	at.toward = add(at.toward, m.toward[j])
	at.weight++
}

// texelAt returns the index of the texel a point is in, or the nearest one.
func (m *Lightmap) texelAt(p vec2) int {
	x, y := min(max(int(p[0]), 0), m.size-1), min(max(int(p[1]), 0), m.size-1)
	return y*m.size + x
}

// Fill spreads the lit texels outward over the empty ones, steps texels far.
func (m *Lightmap) Fill(steps int) {
	for range steps {
		// Average the filled neighbors of each empty texel into a list, so a
		// step reads only what the last one wrote.
		type filling struct {
			at            int
			light, toward vec3
		}
		found := make([][]filling, m.size)
		parallel(m.size, 16, func(from, to int) {
			for y := from; y < to; y++ {
				for x := range m.size {
					i := y*m.size + x
					if m.filled[i] {
						continue
					}
					f, weight := filling{at: i}, float32(0)
					for ny := max(y-1, 0); ny <= min(y+1, m.size-1); ny++ {
						for nx := max(x-1, 0); nx <= min(x+1, m.size-1); nx++ {
							if j := ny*m.size + nx; m.filled[j] {
								f.light, f.toward = add(f.light, m.light[j]), add(f.toward, m.toward[j])
								weight++
							}
						}
					}
					if weight > 0 {
						f.light, f.toward = scale(f.light, 1/weight), scale(f.toward, 1/weight)
						found[y] = append(found[y], f)
					}
				}
			}
		})
		for _, row := range found {
			for _, f := range row {
				m.light[f.at], m.toward[f.at], m.filled[f.at] = f.light, f.toward, true
			}
		}
	}
}

// WriteLight writes the constant band.
func (m *Lightmap) WriteLight(path string) error {
	return exr.Write(path, "BGR", m.size, m.size, func(x, y int, out []uint16) {
		c := m.light[y*m.size+x]
		out[0], out[1], out[2] = exr.Half(c[2]), exr.Half(c[1]), exr.Half(c[0])
	})
}

// WriteToward writes the direction, as the linear band's coefficients in
// their usual order and signs, -y, z and -x, each around one half.
func (m *Lightmap) WriteToward(path string) error {
	return exr.Write(path, "BGR", m.size, m.size, func(x, y int, out []uint16) {
		v := m.toward[y*m.size+x]
		if n := length(v); n > 1 {
			v = scale(v, 1/n)
		}
		out[0], out[1], out[2] = exr.Half(0.5-0.5*v[0]), exr.Half(0.5+0.5*v[2]), exr.Half(0.5-0.5*v[1])
	})
}

// writeWhite writes an image of ones, for shadows no light bakes.
func writeWhite(path string, width, height int) error {
	return exr.Write(path, "ABGR", width, height, func(_, _ int, out []uint16) {
		for i := range out {
			out[i] = 0x3c00
		}
	})
}
