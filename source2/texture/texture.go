// Package texture reads Source 2 compiled textures (.vtex_c): the header in
// the resource's DATA block, the mips stored after it, smallest first, and
// the top mip decoded to an image. It writes PNG textures and arrays of cube
// maps.
package texture

import (
	"encoding/binary"
	"iter"
	"math"

	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

const (
	// FlagCube marks a cube map, whose every mip holds six faces in turn.
	FlagCube = 0x10
	// FlagVolume marks a volume, whose every mip halves its depth as well.
	FlagVolume = 0x20
	// FlagArray marks an array of textures, whose depth counts them.
	FlagArray = 0x40

	// flagNoLOD keeps the texture at full size at every texture quality.
	flagNoLOD = 0x8
	// flagDilateColor marks an image whose clear texels take the color of
	// their neighbors, so filtering draws no dark fringe.
	flagDilateColor = 0x80
)

const (
	// extraFill is the extra data of a texture padded to a power of two, which
	// records the size of the image inside the padding.
	extraFill = 3
	// extraHarmonics is the extra data of a cube map that holds its light as
	// spherical harmonics.
	extraHarmonics = 5
)

// Texture is a compiled texture's header and its stored mips.
type Texture struct {
	// AverageColor is the stored linear RGB reflectivity used as the shader's
	// color-correction pivot, without a gamma conversion.
	AverageColor [3]float32
	// Width is the top mip's width in texels.
	Width int
	// Height is the top mip's height in texels.
	Height int
	// Depth is the top mip's slices for a volume and how many textures an
	// array holds, at least one.
	Depth int
	// Format is how the mips encode their texels.
	Format Format
	// Mips counts the stored mips, at least one.
	Mips int
	// Flags holds the header's flags, such as FlagCube.
	Flags int
	// VisibleWidth is the width of the image inside any padding.
	VisibleWidth int
	// VisibleHeight is the height of the image inside any padding.
	VisibleHeight int
	// Pixels holds every mip as stored, smallest first, and aliases the
	// resource Read was given.
	Pixels []byte
}

// Read reads a compiled texture's header and locates its mips.
func Read(compiled []byte) (*Texture, error) {
	t, _, err := readHeader(compiled)
	return t, err
}

// readHeader reads a compiled texture as Read does, and returns its DATA block
// as well.
func readHeader(compiled []byte) (*Texture, []byte, error) {
	// The fixed header opens the DATA block.
	blocks, err := resource.Read(compiled)
	if err != nil {
		return nil, nil, err
	}
	d, ok := resource.Find(blocks, "DATA")
	if !ok || len(d) < 40 {
		return nil, nil, errors.New("The resource has no texture header")
	}
	short := func(at int) int { return int(binary.LittleEndian.Uint16(d[at:])) }
	t := &Texture{
		Width:  short(20),
		Height: short(22),
		Depth:  max(1, short(24)),
		Format: Format(d[26]),
		Mips:   max(1, int(d[27])),
		Flags:  short(2),
	}
	for i := range t.AverageColor {
		t.AverageColor[i] = math.Float32frombits(binary.LittleEndian.Uint32(d[4+i*4:]))
	}

	// The mips follow the DATA block. Its slice shares compiled's backing
	// array to the end, so the two capacities differ by the block's start;
	// lengths would not, since the array may run past compiled.
	t.Pixels = compiled[cap(compiled)-cap(d)+len(d):]

	// A fill entry names the visible size.
	t.VisibleWidth, t.VisibleHeight = t.Width, t.Height
	for kind, extra := range extraData(d) {
		if kind != extraFill || len(extra) < 6 {
			continue
		}
		w, h := int(binary.LittleEndian.Uint16(extra[2:])), int(binary.LittleEndian.Uint16(extra[4:]))
		if w > 0 && h > 0 && w <= t.Width && h <= t.Height {
			t.VisibleWidth, t.VisibleHeight = w, h
		}
	}
	return t, d, nil
}

// extraData yields the kind of each extra data entry a header's DATA block
// lists, with the block from the entry's data on. Entries follow their table's
// offset field, and each counts its data from its own offset field.
func extraData(d []byte) iter.Seq2[uint32, []byte] {
	return func(yield func(uint32, []byte) bool) {
		at := 32 + int(binary.LittleEndian.Uint32(d[32:]))
		for range binary.LittleEndian.Uint32(d[36:]) {
			if at < 0 || at+12 > len(d) {
				return
			}
			start := at + 4 + int(binary.LittleEndian.Uint32(d[at+4:]))
			if start >= 0 && start <= len(d) && !yield(binary.LittleEndian.Uint32(d[at:]), d[start:]) {
				return
			}
			at += 12
		}
	}
}

// fixedHeader returns the start of a texture's DATA block up to the table of
// extra data. color is the average linear color and alpha.
func fixedHeader(flags int, color [4]float32, w, h, depth int, format Format, mips int) []byte {
	// The version and flags come first, then the color, the size, the format
	// and the mips.
	data := binary.LittleEndian.AppendUint16(nil, 1)
	data = binary.LittleEndian.AppendUint16(data, uint16(flags))
	for _, channel := range color {
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(channel))
	}
	for _, size := range [3]int{w, h, depth} {
		data = binary.LittleEndian.AppendUint16(data, uint16(size))
	}
	return append(data, byte(format), byte(mips), 0, 0, 0, 0)
}

// MipSize returns the bytes one mip takes, every face and slice included,
// and false for a format whose size is unknown.
func (t *Texture) MipSize(mip int) (int, bool) {
	// A volume halves its slices with each mip; an array keeps every texture,
	// and a cube its six faces.
	layers := max(1, t.Depth)
	if t.Flags&FlagVolume != 0 {
		layers = max(1, t.Depth>>mip)
	}
	if t.Flags&FlagCube != 0 {
		layers *= 6
	}
	size, ok := t.Format.Size(max(1, t.Width>>mip), max(1, t.Height>>mip))
	return size * layers, ok
}

// Stored returns the stored bytes of every mip from the given one down to
// the smallest, smallest first as the file holds them: one range, read in
// place.
func (t *Texture) Stored(from int) ([]byte, error) {
	// Sum the mips; the smaller ones come first, so the range starts at the
	// pixels.
	if from < 0 || from >= t.Mips {
		return nil, errors.Errorf("The texture has no mip %d", from)
	}
	size := 0
	for mip := from; mip < t.Mips; mip++ {
		stored, ok := t.MipSize(mip)
		if !ok {
			return nil, errors.Errorf("%s textures are not supported", t.Format)
		}
		size += stored
	}

	// Slice them out of the pixels.
	if size > len(t.Pixels) {
		return nil, errors.New("The texture is shorter than its mips")
	}
	return t.Pixels[:size], nil
}

// Reflectivity returns the stored linear RGB reflectivity as a three-element
// slice, suitable for serialization without aliasing AverageColor.
func (t *Texture) Reflectivity() []float32 {
	color := t.AverageColor
	return color[:]
}
