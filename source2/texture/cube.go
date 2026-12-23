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
	a := &CubeArray{Size: t.Width, Mips: make([][][3]float32, t.Mips), Light: make([]Harmonics, t.Depth)}

	// Read each mip, smallest first. An array keeps its length in every mip.
	at := 0
	for mip := t.Mips - 1; mip >= 0; mip-- {
		size := t.Width >> mip
		if size < 4 {
			return nil, errors.Errorf("Mip %d is smaller than a block", mip)
		}
		faces := t.Depth * 6
		count := faces * size * size
		if at+count > len(t.Pixels) {
			return nil, errors.New("The texture is shorter than its mips")
		}
		a.Mips[mip] = make([][3]float32, count)
		var texels [16][3]float32
		for n := range count / 16 {
			DecodeBC6H(t.Pixels[at+n*16:], &texels)
			for i, c := range texels {
				a.Mips[mip][texelOf(n, i, size)] = c
			}
		}
		at += count
	}

	// Read the light, when it is stored.
	data, err := resource.ReadBlock(compiled, "DATA")
	if err != nil {
		return nil, err
	}
	table := 32 + int(binary.LittleEndian.Uint32(data[32:]))
	for i := range int(binary.LittleEndian.Uint32(data[36:])) {
		entry := table + i*12
		if entry+12 > len(data) || binary.LittleEndian.Uint32(data[entry:]) != extraHarmonics {
			continue
		}
		start := entry + 4 + int(binary.LittleEndian.Uint32(data[entry+4:]))
		if start+8 > len(data) {
			break
		}
		start += int(binary.LittleEndian.Uint32(data[start:]))
		if start+len(a.Light)*27*4 > len(data) {
			break
		}
		_ = binary.Read(bytes.NewReader(data[start:]), binary.LittleEndian, a.Light)
	}
	return a, nil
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
	if a.Size < 4 || a.Size > math.MaxUint16 || cubes == 0 || cubes > math.MaxUint16 || len(a.Mips) == 0 || a.Size>>(len(a.Mips)-1) < 4 {
		return nil, errors.Errorf("%d cubes %d wide with %d mips cannot be a texture", cubes, a.Size, len(a.Mips))
	}
	total := 0
	for mip, texels := range a.Mips {
		size := a.Size >> mip
		if len(texels) != cubes*6*size*size {
			return nil, errors.Errorf("Mip %d holds %d texels for %d cubes %d wide", mip, len(texels), cubes, size)
		}
		total += len(texels)
	}

	// The fixed header: version, flags, average color, size, format and mips,
	// then the one entry of extra data, the light.
	data := binary.LittleEndian.AppendUint16(nil, 1)
	data = binary.LittleEndian.AppendUint16(data, FlagCube|FlagArray)
	var mean [3]float64
	for _, c := range a.Mips[0] {
		for k := range mean {
			mean[k] += float64(c[k])
		}
	}
	for _, sum := range mean {
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(float32(sum/float64(len(a.Mips[0])))))
	}
	data = binary.LittleEndian.AppendUint32(data, math.Float32bits(1))
	for _, n := range []int{a.Size, a.Size, cubes} {
		data = binary.LittleEndian.AppendUint16(data, uint16(n))
	}
	data = append(data, byte(FormatBC6H), byte(len(a.Mips)))
	const floats = 27
	for _, word := range []int{0, 8, 1, extraHarmonics, 8, 8, 8, cubes * floats} {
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
	for mip := len(a.Mips) - 1; mip >= 0; mip-- {
		texels, size, pixels := a.Mips[mip], a.Size>>mip, out[at:]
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
