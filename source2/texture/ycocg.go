package texture

import (
	"image"

	"github.com/paralin/modlock/source2/kv3"
)

// ycocgConversion is what the compiler lists among a texture's special
// dependencies when it stored the image as YCoCg. The header has no flag for
// it. A texture stored as a PNG lists it too, but holds plain colors, which the
// game converts as it loads them.
const ycocgConversion = "Texture Compiler Version Image YCoCg Conversion"

// YCoCg reports whether the stored blocks hold scaled YCoCg in place of colors,
// as the compiler's record says of a DXT5 texture it converted. A texture
// without a record YCoCg can read has plain colors.
func (t *Texture) YCoCg() bool {
	if t.Format != FormatDXT5 {
		return false
	}
	decoded, err := kv3.Decode(t.record)
	if err != nil {
		return false
	}
	record, _ := decoded.(map[string]any)
	for _, entry := range kv3.List(record["m_SpecialDependencies"]) {
		dependency, _ := entry.(map[string]any)
		if dependency["m_String"] == ycocgConversion {
			return true
		}
	}
	return false
}

// colorsOfYCoCg turns an image's scaled YCoCg texels into colors in place.
// Alpha holds the brightness, red and green hold the two color differences
// around 128, and blue holds how much a block's differences were scaled up to
// fill their range: 8 for each step past one.
func colorsOfYCoCg(img *image.NRGBA) {
	for i := 0; i+4 <= len(img.Pix); i += 4 {
		// Undo the scale.
		texel := img.Pix[i : i+4]
		scale := float64(texel[2])/8 + 1
		orange := (float64(texel[0]) - 128) / scale
		green := (float64(texel[1]) - 128) / scale

		// The brightness took alpha's place, so the image has none of its own.
		light := float64(texel[3])
		texel[0] = channel(light + orange - green)
		texel[1] = channel(light + green)
		texel[2] = channel(light - orange - green)
		texel[3] = 255
	}
}

// channel rounds a color to the nearest byte.
func channel(value float64) byte {
	return byte(min(255, max(0, value)) + 0.5)
}
