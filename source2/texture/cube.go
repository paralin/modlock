package texture

import (
	"encoding/binary"
	"math"
	"slices"

	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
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
	t, header, err := readHeader(compiled)
	if err != nil {
		return nil, err
	}
	if t.Flags&(FlagCube|FlagArray) != FlagCube|FlagArray || t.Format != FormatBC6H || t.Width != t.Height {
		return nil, errors.New("The texture is not a BC6H array of cube maps")
	}

	// Read each mip, smallest first. An array keeps its length in every mip,
	// and a block takes a byte for each of its texels.
	a := &CubeArray{Size: t.Width, Mips: make([][][3]float32, t.Mips), Light: make([]Harmonics, t.Depth)}
	pixels := t.Pixels
	for mip := t.Mips - 1; mip >= 0; mip-- {
		size, err := a.mipSize(mip)
		if err != nil {
			return nil, err
		}
		count := t.Depth * 6 * size * size
		if count > len(pixels) {
			return nil, errors.New("The texture is shorter than its mips")
		}
		a.Mips[mip] = make([][3]float32, count)
		var texels [16][3]float32
		for n := range count / 16 {
			DecodeBC6H(pixels[n*16:], &texels)
			for i, color := range texels {
				a.Mips[mip][texelOf(n, i, size)] = color
			}
		}
		pixels = pixels[count:]
	}

	// Read the light, when it is stored whole. Its data opens with an offset
	// to the floats, counted from the offset itself.
	for kind, extra := range extraData(header) {
		if kind != extraHarmonics || len(extra) < 8 {
			continue
		}
		start := int(binary.LittleEndian.Uint32(extra))
		if start >= 0 && start+binary.Size(a.Light) <= len(extra) {
			_, _ = binary.Decode(extra[start:], binary.LittleEndian, a.Light)
		}
	}
	return a, nil
}

// mipSize returns the width of a face of a mip, which must be whole blocks.
func (a *CubeArray) mipSize(mip int) (int, error) {
	size := a.Size >> mip
	if size < 4 || size%4 != 0 {
		return 0, errors.Errorf("Mip %d is %d wide, which is not whole blocks", mip, size)
	}
	return size, nil
}

// texelOf returns where texel i of a mip's block n lies among its texels, for
// faces of the given size.
func texelOf(n, i, size int) int {
	across := size / 4
	face, in := n/(across*across), n%(across*across)
	x, y := in%across*4+i%4, in/across*4+i/4
	return (face*size+y)*size + x
}

// Compile encodes the array as a compiled texture. run calls work for every
// block number below count, in any order and on as many threads as it likes.
func (a *CubeArray) Compile(run func(count int, work func(block int))) ([]byte, error) {
	// The header stores the sizes in 16 bits.
	cubes := len(a.Light)
	if a.Size > math.MaxUint16 || cubes == 0 || cubes > math.MaxUint16 || len(a.Mips) == 0 {
		return nil, errors.Errorf("%d cubes %d wide with %d mips cannot be a texture", cubes, a.Size, len(a.Mips))
	}
	total := 0
	for mip, texels := range a.Mips {
		size, err := a.mipSize(mip)
		if err != nil {
			return nil, err
		}
		if len(texels) != cubes*6*size*size {
			return nil, errors.Errorf("Mip %d holds %d texels for %d cubes %d wide", mip, len(texels), cubes, size)
		}
		total += len(texels)
	}

	// Average the first mip's color.
	var sum [3]float64
	for _, color := range a.Mips[0] {
		for c := range sum {
			sum[c] += float64(color[c])
		}
	}
	color := [4]float32{3: 1}
	for c := range sum {
		color[c] = float32(sum[c] / float64(len(a.Mips[0])))
	}

	// The table of extra data has one entry, the light: its kind, offset and
	// size, then the offset and count of its floats.
	data := fixedHeader(FlagCube|FlagArray, color, a.Size, a.Size, cubes, FormatBC6H, len(a.Mips))
	for _, word := range []int{8, 1, extraHarmonics, 8, 8, 8, binary.Size(a.Light) / 4} {
		data = binary.LittleEndian.AppendUint32(data, uint32(word))
	}
	data, err := binary.Append(data, binary.LittleEndian, a.Light)
	if err != nil {
		return nil, err
	}
	out, err := resource.Write(1, []resource.Block{{Tag: "DATA", Data: data}})
	if err != nil {
		return nil, err
	}

	// The mips follow the resource, smallest first.
	at := len(out)
	out = append(out, make([]byte, total)...)
	for mip, texels := range slices.Backward(a.Mips) {
		size, pixels := a.Size>>mip, out[at:]
		run(len(texels)/16, func(n int) {
			var block [16][3]float32
			for i := range block {
				block[i] = texels[texelOf(n, i, size)]
			}
			EncodeBC6H(&block, pixels[n*16:n*16+16])
		})
		at += len(texels)
	}
	return out, nil
}
