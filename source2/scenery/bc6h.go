package scenery

import (
	"encoding/binary"
	"math"
)

// lightmapGridCellSize is the 3D spatial grid cell width (in world units) used
// to estimate light for unlit vertices from nearby lit vertices.
const lightmapGridCellSize = 192.0

// SampleBC6HBaseColor decodes only the first endpoint (base color) of one
// 16-byte unsigned BC6H block across all 14 unsigned modes, unquantizes with
// ((expanded * 31) >> 6), and converts half-float to float32 linear RGB.
func SampleBC6HBaseColor(block []byte) [3]float32 {
	if len(block) < 16 {
		return [3]float32{}
	}
	lo := binary.LittleEndian.Uint64(block[0:8])
	hi := binary.LittleEndian.Uint64(block[8:16])

	readBits := func(at, count uint) uint32 {
		var out uint32
		for i := range count {
			pos := at + i
			var bit uint64
			if pos < 64 {
				bit = (lo >> pos) & 1
			} else {
				bit = (hi >> (pos - 64)) & 1
			}
			out |= uint32(bit) << i
		}
		return out
	}
	readBitsRev := func(at, count uint) uint32 {
		var out uint32
		for i := range count {
			pos := at + i
			var bit uint64
			if pos < 64 {
				bit = (lo >> pos) & 1
			} else {
				bit = (hi >> (pos - 64)) & 1
			}
			out |= uint32(bit) << (count - 1 - i)
		}
		return out
	}

	// Identify the mode from the low 2 bits (0x00, 0x01) or low 5 bits.
	mode := lo & 3
	if mode > 1 {
		mode = lo & 0x1f
	}

	var r, g, b uint32
	var prec uint
	switch mode {
	case 0x00:
		prec = 10
		r, g, b = readBits(5, 10), readBits(15, 10), readBits(25, 10)
	case 0x01:
		prec = 7
		r, g, b = readBits(5, 7), readBits(15, 7), readBits(25, 7)
	case 0x02:
		prec = 11
		r = readBits(5, 10) | (readBits(40, 1) << 10)
		g = readBits(15, 10) | (readBits(49, 1) << 10)
		b = readBits(25, 10) | (readBits(59, 1) << 10)
	case 0x03:
		prec = 10
		r, g, b = readBits(5, 10), readBits(15, 10), readBits(25, 10)
	case 0x06:
		prec = 11
		r = readBits(5, 10) | (readBits(39, 1) << 10)
		g = readBits(15, 10) | (readBits(50, 1) << 10)
		b = readBits(25, 10) | (readBits(59, 1) << 10)
	case 0x07:
		prec = 11
		r = readBits(5, 10) | (readBits(44, 1) << 10)
		g = readBits(15, 10) | (readBits(54, 1) << 10)
		b = readBits(25, 10) | (readBits(64, 1) << 10)
	case 0x0a:
		prec = 11
		r = readBits(5, 10) | (readBits(39, 1) << 10)
		g = readBits(15, 10) | (readBits(49, 1) << 10)
		b = readBits(25, 10) | (readBits(60, 1) << 10)
	case 0x0b:
		prec = 12
		r = readBits(5, 10) | (readBits(44, 1) << 10) | (readBits(43, 1) << 11)
		g = readBits(15, 10) | (readBits(54, 1) << 10) | (readBits(53, 1) << 11)
		b = readBits(25, 10) | (readBits(64, 1) << 10) | (readBits(63, 1) << 11)
	case 0x0e:
		prec = 9
		r, g, b = readBits(5, 9), readBits(15, 9), readBits(25, 9)
	case 0x0f:
		prec = 16
		r = readBits(5, 10) | (readBitsRev(39, 6) << 10)
		g = readBits(15, 10) | (readBitsRev(49, 6) << 10)
		b = readBits(25, 10) | (readBitsRev(59, 6) << 10)
	case 0x12, 0x16, 0x1a:
		prec = 8
		r, g, b = readBits(5, 8), readBits(15, 8), readBits(25, 8)
	case 0x1e:
		prec = 6
		r, g, b = readBits(5, 6), readBits(15, 6), readBits(25, 6)
	default:
		return [3]float32{}
	}

	return [3]float32{
		bc6hUnquantizeF16(r, prec),
		bc6hUnquantizeF16(g, prec),
		bc6hUnquantizeF16(b, prec),
	}
}

// bc6hUnquantizeF16 expands an unsigned prec-bit BC6H endpoint to half-float
// via ((expanded * 31) >> 6) and converts the IEEE 754 binary16 value to float32.
func bc6hUnquantizeF16(v uint32, prec uint) float32 {
	var expanded uint32
	switch {
	case prec >= 15:
		expanded = v
	case v == 0:
		expanded = 0
	case v == (1<<prec)-1:
		expanded = 0xFFFF
	default:
		expanded = ((v << (16 - prec)) + 0x8000) >> 1
	}
	f16 := uint16((expanded * 31) >> 6)
	return halfToFloat32(f16)
}

// halfToFloat32 converts an IEEE 754 binary16 half-float to float32.
func halfToFloat32(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32((h >> 10) & 0x1f)
	mant := uint32(h & 0x3ff)
	switch exp {
	case 0:
		if mant == 0 {
			return math.Float32frombits(sign)
		}
		for mant&0x400 == 0 {
			mant <<= 1
			exp--
		}
		exp++
		mant &^= 0x400
		return math.Float32frombits(sign | ((exp + 112) << 23) | (mant << 13))
	case 31:
		return math.Float32frombits(sign | 0x7f800000 | (mant << 13))
	default:
		return math.Float32frombits(sign | ((exp + 112) << 23) | (mant << 13))
	}
}

// SampleBC6HUV samples a single-mip BC6H texture using 16-bit normalized
// lightmap UVs (TEXCOORD 3) via SampleBC6HBaseColor.
func SampleBC6HUV(blocks []byte, width, height int, u16, v16 uint16) [3]float32 {
	blocksX := max(1, (width+3)/4)
	blocksY := max(1, (height+3)/4)
	bx := min(blocksX-1, max(0, int(float64(u16)/65535.0*float64(blocksX))))
	by := min(blocksY-1, max(0, int(float64(v16)/65535.0*float64(blocksY))))
	off := (by*blocksX + bx) * 16
	if off+16 > len(blocks) {
		return [3]float32{}
	}
	return SampleBC6HBaseColor(blocks[off : off+16])
}

// FillUnlitAndTonemap fills unlit vertices from the average light of lit
// vertices in their 192-unit 3D grid cell (falling back to the global lit
// average), clamps each channel to 4.0, and applies tonemapping:
// tone = 0.42 + 0.75 * L / (L + 0.18) with damped chroma pow(clamp(c/L, 0.5, 1.8), 0.3).
func FillUnlitAndTonemap(positions [][3]float32, light [][3]float32, lit []bool) [][3]float32 {
	n := len(positions)
	if n == 0 || len(light) != n || len(lit) != n {
		return nil
	}

	// Accumulate per-192-unit-cell and global averages of lit vertices.
	type cellKey [3]int32
	type accum struct {
		sum   [3]float64
		count int
	}
	cells := make(map[cellKey]*accum)
	var global accum
	for i := range n {
		if !lit[i] {
			continue
		}
		k := cellKey{
			int32(math.Floor(float64(positions[i][0]) / lightmapGridCellSize)),
			int32(math.Floor(float64(positions[i][1]) / lightmapGridCellSize)),
			int32(math.Floor(float64(positions[i][2]) / lightmapGridCellSize)),
		}
		a := cells[k]
		if a == nil {
			a = &accum{}
			cells[k] = a
		}
		for c := range 3 {
			v := float64(light[i][c])
			a.sum[c] += v
			global.sum[c] += v
		}
		a.count++
		global.count++
	}

	globalAvg := [3]float32{1, 1, 1}
	if global.count > 0 {
		for c := range 3 {
			globalAvg[c] = float32(global.sum[c] / float64(global.count))
		}
	}

	// Resolve unlit vertices and tonemap every vertex.
	out := make([][3]float32, n)
	for i := range n {
		rgb := light[i]
		if !lit[i] {
			k := cellKey{
				int32(math.Floor(float64(positions[i][0]) / lightmapGridCellSize)),
				int32(math.Floor(float64(positions[i][1]) / lightmapGridCellSize)),
				int32(math.Floor(float64(positions[i][2]) / lightmapGridCellSize)),
			}
			if a := cells[k]; a != nil && a.count > 0 {
				for c := range 3 {
					rgb[c] = float32(a.sum[c] / float64(a.count))
				}
			} else {
				rgb = globalAvg
			}
		}
		out[i] = TonemapLight(rgb)
	}
	return out
}

// TonemapLight clamps linear light channels to 4.0 and applies
// tone = 0.42 + 0.75 * L / (L + 0.18) with damped chroma pow(clamp(c / L, 0.5, 1.8), 0.3).
func TonemapLight(rgb [3]float32) [3]float32 {
	r := min(4.0, max(0.0, float64(rgb[0])))
	g := min(4.0, max(0.0, float64(rgb[1])))
	b := min(4.0, max(0.0, float64(rgb[2])))
	lum := max(0.2126*r+0.7152*g+0.0722*b, 1e-4)
	tone := 0.42 + 0.75*lum/(lum+0.18)
	damped := func(c float64) float32 {
		ratio := min(1.8, max(0.5, c/lum))
		return float32(tone * math.Pow(ratio, 0.3))
	}
	return [3]float32{damped(r), damped(g), damped(b)}
}
