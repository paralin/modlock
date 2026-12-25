package texture

import (
	"bytes"
	"encoding/binary"
	"math"

	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

const (
	// FlagArray marks an array of textures, whose depth counts them.
	FlagArray = 0x40

	// extraHarmonics is the extra data entry of a cube map that holds its
	// light as spherical harmonics.
	extraHarmonics = 5
	// harmonicFloats is how many floats a cube's light takes.
	harmonicFloats = 27
)

// Harmonics is a cube map's light as the first nine spherical harmonics of
// each color, red's first.
type Harmonics [3][9]float32

// CubeArray is an array of cube maps, as the game reads a map's reflections.
type CubeArray struct {
	// Size is the width of a face of the first mip.
	Size int
	// Mips holds the linear colors of each mip, largest first: every cube's
	// six faces, +x, -x, +y, -y, +z and -z, row by row.
	Mips [][][3]float32
	// Light is each cube's light.
	Light []Harmonics
}

// ReadCubes decodes a compiled BC6H array of cube maps.
func ReadCubes(compiled []byte) (*CubeArray, error) {
	// Check that it is one.
	t, err := Read(compiled)
	if err != nil {
		return nil, err
	}
	if t.Flags&(FlagCube|FlagArray) != FlagCube|FlagArray || t.Format != FormatBC6H || t.Width != t.Height || t.Width%4 != 0 {
		return nil, errors.New("The texture is not a BC6H array of cube maps")
	}

	// Decode its mips, then its light, when that is stored.
	mips, err := t.cubeMips()
	if err != nil {
		return nil, err
	}
	data, err := resource.ReadBlock(compiled, "DATA")
	if err != nil {
		return nil, err
	}
	a := &CubeArray{Size: t.Width, Mips: mips, Light: make([]Harmonics, t.Depth)}
	readHarmonics(data, a.Light)
	return a, nil
}

// cubeMips decodes the mips of a BC6H array of cube maps, largest first. An
// array keeps its length in every mip.
func (t *Texture) cubeMips() ([][][3]float32, error) {
	mips := make([][][3]float32, t.Mips)
	at := 0
	for mip := t.Mips - 1; mip >= 0; mip-- {
		// Find the mip's blocks.
		size := t.Width >> mip
		if size < 4 {
			return nil, errors.Errorf("Mip %d is smaller than a block", mip)
		}
		blocks := cubeBlocks(t.Depth, size)
		if at+blocks*16 > len(t.Pixels) {
			return nil, errors.New("The texture is shorter than its mips")
		}

		// Decode each block and put its texels in their faces' rows, leaving
		// out those past a face's edge.
		mips[mip] = make([][3]float32, t.Depth*6*size*size)
		var texels [16][3]float32
		for n := range blocks {
			DecodeBC6H(t.Pixels[at+n*16:], &texels)
			for i, c := range texels {
				if texel, inside := texelOf(n, i, size); inside {
					mips[mip][texel] = c
				}
			}
		}
		at += blocks * 16
	}
	return mips, nil
}

// readHarmonics reads each cube's light from the header d, leaving light as it
// is when the header does not hold it all.
func readHarmonics(d []byte, light []Harmonics) {
	for start := range extras(d, extraHarmonics) {
		// The entry is an array: the offset of its floats, then their count.
		if start+8 > len(d) {
			return
		}
		start += int(binary.LittleEndian.Uint32(d[start:]))
		if start+len(light)*harmonicFloats*4 > len(d) {
			return
		}
		_ = binary.Read(bytes.NewReader(d[start:]), binary.LittleEndian, light)
	}
}

// cubeBlocks returns how many blocks of 16 bytes a mip of cubes takes, for
// faces of the given size. A face that is not whole blocks wide ends inside its
// last ones.
func cubeBlocks(cubes, size int) int {
	across := (size + 3) / 4
	return cubes * 6 * across * across
}

// texelOf returns where texel i of a mip's block n lies among its texels, for
// faces of the given size, and whether it is inside its face. For a texel past
// the edge it returns the nearest one inside.
func texelOf(n, i, size int) (texel int, inside bool) {
	across := (size + 3) / 4
	face, in := n/(across*across), n%(across*across)
	x, y := in%across*4+i%4, in/across*4+i/4
	return (face*size+min(y, size-1))*size + min(x, size-1), x < size && y < size
}

// Compile encodes the array as a compiled texture. run calls work for every
// block number below count, in any order and on as many threads as it likes.
func (a *CubeArray) Compile(run func(count int, work func(block int))) ([]byte, error) {
	// The header stores the sizes in 16 bits, and the largest mip is whole
	// blocks.
	cubes := len(a.Light)
	if a.Size < 4 || a.Size%4 != 0 || a.Size > math.MaxUint16 || cubes == 0 || cubes > math.MaxUint16 || len(a.Mips) == 0 || a.Size>>(len(a.Mips)-1) < 4 {
		return nil, errors.Errorf("%d cubes %d wide with %d mips cannot be a texture", cubes, a.Size, len(a.Mips))
	}

	// Each mip holds every cube's faces, stored in blocks.
	blocks := 0
	for mip, texels := range a.Mips {
		size := a.Size >> mip
		if len(texels) != cubes*6*size*size {
			return nil, errors.Errorf("Mip %d holds %d texels for %d cubes %d wide", mip, len(texels), cubes, size)
		}
		blocks += cubeBlocks(cubes, size)
	}

	// The mips follow the resource, smallest first.
	data, err := a.header()
	if err != nil {
		return nil, err
	}
	out, err := resource.Write(1, []resource.Block{{Tag: "DATA", Data: data}})
	if err != nil {
		return nil, err
	}
	at := len(out)
	out = append(out, make([]byte, blocks*16)...)
	for mip := len(a.Mips) - 1; mip >= 0; mip-- {
		texels, size, pixels := a.Mips[mip], a.Size>>mip, out[at:]
		count := cubeBlocks(cubes, size)
		run(count, func(n int) {
			var block [16][3]float32
			for i := range block {
				texel, _ := texelOf(n, i, size)
				block[i] = texels[texel]
			}
			EncodeBC6H(&block, pixels[n*16:n*16+16])
		})
		at += count * 16
	}
	return out, nil
}

// header writes the array's DATA block: the fixed header, then one entry of
// extra data, the light.
func (a *CubeArray) header() ([]byte, error) {
	// Find the average color of the largest mip.
	var mean [3]float64
	for _, c := range a.Mips[0] {
		for k := range mean {
			mean[k] += float64(c[k])
		}
	}

	// Write the version, flags, average color, size, format and mips.
	data := binary.LittleEndian.AppendUint16(nil, 1)
	data = binary.LittleEndian.AppendUint16(data, FlagCube|FlagArray)
	for _, sum := range mean {
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(float32(sum/float64(len(a.Mips[0])))))
	}
	data = binary.LittleEndian.AppendUint32(data, math.Float32bits(1))
	for _, n := range []int{a.Size, a.Size, len(a.Light)} {
		data = binary.LittleEndian.AppendUint16(data, uint16(n))
	}
	data = append(data, byte(FormatBC6H), byte(len(a.Mips)))

	// Write where the table of extra data starts and its length, the entry's
	// type, offset and size, and the array's offset and length. Each offset
	// counts from its own field.
	for _, word := range []int{0, 8, 1, extraHarmonics, 8, 8, 8, len(a.Light) * harmonicFloats} {
		data = binary.LittleEndian.AppendUint32(data, uint32(word))
	}
	return binary.Append(data, binary.LittleEndian, a.Light)
}
