package texture

import "strconv"

// Format is how a texture encodes its texels, by the number its header
// stores.
type Format uint8

// The texture formats Deadlock ships.
const (
	// FormatDXT1 is BC1: 4x4 blocks of 8 bytes, two 565 colors.
	FormatDXT1 Format = 1
	// FormatDXT5 is BC3: a BC4 alpha block before a BC1 color block.
	FormatDXT5 Format = 2
	// FormatRGBA8888 stores four bytes per texel, red first.
	FormatRGBA8888 Format = 4
	// FormatPNG stores each image as a PNG, which the game decodes to
	// RGBA8888 when it loads the texture.
	FormatPNG Format = 16
	// FormatPNGDXT5 stores each image as a PNG, which the game compresses to
	// DXT5 when it loads the texture.
	FormatPNGDXT5 Format = 18
	// FormatBC6H is half-float color in 16 byte blocks.
	FormatBC6H Format = 19
	// FormatBC7 is 8-bit color and alpha in 16 byte blocks.
	FormatBC7 Format = 20
	// FormatATI2N is BC5: two BC4 blocks, red then green.
	FormatATI2N Format = 21
	// FormatATI1N is BC4: one channel in 8 byte blocks.
	FormatATI1N Format = 27
	// FormatBGRA8888 stores four bytes per texel, blue first.
	FormatBGRA8888 Format = 28
)

// formatInfo is what the package knows about a format.
type formatInfo struct {
	// name is the format's name.
	name string
	// block is the bytes in each 4x4 block, or zero when the format has none.
	block int
	// texel is the bytes in each texel of an uncompressed format, or zero.
	texel int
	// decode decodes one block, or is nil when no 8-bit image can hold it.
	decode blockDecoder
}

// formats describes the formats Deadlock ships.
var formats = map[Format]formatInfo{
	FormatDXT1:     {name: "DXT1", block: 8, decode: decodeBC1},
	FormatDXT5:     {name: "DXT5", block: 16, decode: decodeBC3},
	FormatRGBA8888: {name: "RGBA8888", texel: 4},
	FormatPNG:      {name: "PNG"},
	FormatPNGDXT5:  {name: "PNG as DXT5"},
	FormatBC6H:     {name: "BC6H", block: 16},
	FormatBC7:      {name: "BC7", block: 16, decode: decodeBC7},
	FormatATI2N:    {name: "BC5", block: 16, decode: decodeBC5},
	FormatATI1N:    {name: "BC4", block: 8, decode: decodeBC4},
	FormatBGRA8888: {name: "BGRA8888", texel: 4},
}

// String names the format, or gives its number.
func (f Format) String() string {
	if info, ok := formats[f]; ok {
		return info.name
	}
	return "format " + strconv.Itoa(int(f))
}

// BlockBytes returns the bytes in each 4x4 block of a block-compressed
// format, and zero for any other.
func (f Format) BlockBytes() int { return formats[f].block }

// Size returns the bytes one w by h image takes in the format, and false
// for a format whose size is unknown.
func (f Format) Size(w, h int) (int, bool) {
	info := formats[f]
	if info.block != 0 {
		return (w + 3) / 4 * ((h + 3) / 4) * info.block, true
	}
	return w * h * info.texel, info.texel != 0
}
