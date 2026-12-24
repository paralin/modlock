package texture

import (
	"bytes"
	"image"
	"image/png"
	"math"

	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// WritePNG encodes img as a compiled texture of FormatPNG with one mip, after
// the given blocks, such as an edit record.
func WritePNG(img *image.NRGBA, blocks ...resource.Block) ([]byte, error) {
	// The header stores each side in 16 bits.
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w == 0 || h == 0 || w > math.MaxUint16 || h > math.MaxUint16 {
		return nil, errors.Errorf("An image %d by %d cannot be a texture", w, h)
	}

	// An empty table of extra data ends the DATA block.
	data := append(fixedHeader(flagNoLOD|flagDilateColor, averageColor(img), w, h, 1, FormatPNG, 1), make([]byte, 8)...)
	compiled, err := resource.Write(1, append(blocks, resource.Block{Tag: "DATA", Data: data}))
	if err != nil {
		return nil, err
	}

	// The mip follows the resource, outside the size its header records.
	out := bytes.NewBuffer(compiled)
	encoder := png.Encoder{CompressionLevel: png.BestCompression}
	if err := encoder.Encode(out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// averageColor returns img's mean linear color, weighted by alpha, and its
// mean alpha, the reflectivity a texture's header stores.
func averageColor(img *image.NRGBA) [4]float32 {
	// Sum the linear channels of every texel.
	var linear [256]float64
	for i := range linear {
		linear[i] = math.Pow(float64(i)/255, 2.2)
	}
	var sum [3]float64
	alpha := 0.0
	for y := range img.Rect.Dy() {
		row := img.Pix[y*img.Stride:][:img.Rect.Dx()*4]
		for x := 0; x < len(row); x += 4 {
			a := float64(row[x+3]) / 255
			for c := range sum {
				sum[c] += linear[row[x+c]] * a
			}
			alpha += a
		}
	}

	// A clear image has no color of its own.
	average := [4]float32{3: float32(alpha / float64(img.Rect.Dx()*img.Rect.Dy()))}
	if alpha != 0 {
		for c := range sum {
			average[c] = float32(sum[c] / alpha)
		}
	}
	return average
}
