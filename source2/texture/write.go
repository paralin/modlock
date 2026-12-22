package texture

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"math"

	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// The flags the compiler gives an interface image.
const (
	// flagNoLOD keeps the texture at full size at every texture quality.
	flagNoLOD = 0x8
	// flagDilateColor marks an image whose clear texels take the color of
	// their neighbors, so filtering draws no dark fringe.
	flagDilateColor = 0x80
)

// WritePNG encodes img as a compiled texture of FormatPNG with one mip, after
// the given blocks, such as an edit record.
func WritePNG(img *image.NRGBA, blocks ...resource.Block) ([]byte, error) {
	// The header stores each side in 16 bits.
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w == 0 || h == 0 || w > math.MaxUint16 || h > math.MaxUint16 {
		return nil, errors.Errorf("An image %d by %d cannot be a texture", w, h)
	}

	// The fixed header: version, flags, average color, size, format and mips,
	// then an empty table of extra data.
	data := binary.LittleEndian.AppendUint16(nil, 1)
	data = binary.LittleEndian.AppendUint16(data, flagNoLOD|flagDilateColor)
	for _, channel := range averageColor(img) {
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(channel))
	}
	data = binary.LittleEndian.AppendUint16(data, uint16(w))
	data = binary.LittleEndian.AppendUint16(data, uint16(h))
	data = binary.LittleEndian.AppendUint16(data, 1)
	data = append(data, byte(FormatPNG), 1)
	data = append(data, make([]byte, 12)...)

	// The mip follows the resource, outside the size its header records.
	out := bytes.Buffer{}
	compiled, err := resource.Write(1, append(blocks, resource.Block{Tag: "DATA", Data: data}))
	if err != nil {
		return nil, err
	}
	out.Write(compiled)
	encoder := png.Encoder{CompressionLevel: png.BestCompression}
	if err := encoder.Encode(&out, img); err != nil {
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
			for i := range sum {
				sum[i] += linear[row[x+i]] * a
			}
			alpha += a
		}
	}

	// A clear image has no color of its own.
	average := [4]float32{3: float32(alpha / float64(img.Rect.Dx()*img.Rect.Dy()))}
	if alpha != 0 {
		for i := range sum {
			average[i] = float32(sum[i] / alpha)
		}
	}
	return average
}
