package lightbake

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"

	"github.com/paralin/modlock/internal/vulkan"
	"github.com/pkg/errors"
)

// Lightmap is a finished lightmap: each texel's light and the direction it
// comes from, as the first two bands of spherical harmonics.
type Lightmap struct {
	size int
	// light is the constant band, and toward the mean direction of the
	// light by luminance, one long when all of it comes one way.
	light, toward []vec3
	filled        []bool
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
				sum[k] = unhalf(direct[at]) + unhalf(indirect[at])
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
	type meeting struct {
		light, toward vec3
		weight        float32
	}
	meetings := map[int]*meeting{}
	meet := func(i, j int) {
		if i == j || !m.filled[i] || !m.filled[j] {
			return
		}
		at := meetings[i]
		if at == nil {
			at = &meeting{}
			meetings[i] = at
		}
		at.light = add(at.light, m.light[j])
		at.toward = add(at.toward, m.toward[j])
		at.weight++
	}
	texel := func(p vec2) int {
		x, y := min(max(int(p[0]), 0), m.size-1), min(max(int(p[1]), 0), m.size-1)
		return y*m.size + x
	}
	for at := 0; at < len(data); at += seamSize {
		a, b, c, d := point(at), point(at+8), point(at+16), point(at+24)
		steps := int(max(abs(b[0]-a[0]), abs(b[1]-a[1]), abs(d[0]-c[0]), abs(d[1]-c[1]))*2) + 1
		for s := range steps + 1 {
			t := float32(s) / float32(steps)
			i := texel(vec2{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t})
			j := texel(vec2{c[0] + (d[0]-c[0])*t, c[1] + (d[1]-c[1])*t})
			meet(i, j)
			meet(j, i)
		}
	}

	// Move each side halfway to the other.
	for i, at := range meetings {
		m.light[i] = scale(add(m.light[i], scale(at.light, 1/at.weight)), 0.5)
		m.toward[i] = scale(add(m.toward[i], scale(at.toward, 1/at.weight)), 0.5)
	}
	return nil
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
	return writeEXR(path, "BGR", m.size, m.size, func(x, y int, out []uint16) {
		c := m.light[y*m.size+x]
		out[0], out[1], out[2] = half(c[2]), half(c[1]), half(c[0])
	})
}

// WriteToward writes the direction, as the linear band's coefficients in
// their usual order and signs, -y, z and -x, each around one half.
func (m *Lightmap) WriteToward(path string) error {
	return writeEXR(path, "BGR", m.size, m.size, func(x, y int, out []uint16) {
		v := m.toward[y*m.size+x]
		if n := length(v); n > 1 {
			v = scale(v, 1/n)
		}
		out[0], out[1], out[2] = half(0.5-0.5*v[0]), half(0.5+0.5*v[2]), half(0.5-0.5*v[1])
	})
}

// writeWhite writes an image of ones, for shadows no light bakes.
func writeWhite(path string, width, height int) error {
	return writeEXR(path, "ABGR", width, height, func(_, _ int, out []uint16) {
		for i := range out {
			out[i] = 0x3c00
		}
	})
}

// WriteVolume writes a volume's probes: a block of rows for each of six
// sides, with the slices of the volume side by side, then a block that marks
// the probes standing in the open.
func WriteVolume(path string, v Volume, probes []float32) error {
	// Fill each buried probe from its nearest neighbors in the open.
	nx, ny, nz := v.Cells[0], v.Cells[1], v.Cells[2]
	const buried = 0.4
	count := nx * ny * nz
	open := make([]bool, count)
	for i := range open {
		open[i] = probes[i*probeFloats+18] < buried
	}
	valid := append([]bool(nil), open...)
	for changed := true; changed; {
		changed = false
		next := append([]bool(nil), open...)
		for i := range count {
			if open[i] {
				continue
			}
			x, y, z := i%nx, i/nx%ny, i/(nx*ny)
			weight := float32(0)
			var sum [18]float32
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

	// Write them.
	const sides, mark = 6, 0.3
	return writeEXR(path, "ABGR", nx*nz, ny*(sides+1), func(x, y int, out []uint16) {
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
		if valid[i] {
			out[0] = 0
		}
		at := i*probeFloats + y/ny*3
		out[1], out[2], out[3] = half(probes[at+2]), half(probes[at+1]), half(probes[at])
	})
}
