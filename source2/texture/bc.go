package texture

import "encoding/binary"

// decodeBC1 decodes a BC1 (DXT1) block, whose endpoint order selects the
// three color mode with transparent black.
func decodeBC1(block []byte, texels *[64]byte) {
	colorBlock(block, texels, binary.LittleEndian.Uint16(block) <= binary.LittleEndian.Uint16(block[2:]))
}

// decodeBC3 decodes a BC3 (DXT5) block: an alpha block, then a color block
// that is always four colors.
func decodeBC3(block []byte, texels *[64]byte) {
	colorBlock(block[8:], texels, false)
	channelBlock(block, texels, 3)
}

// decodeBC4 decodes a BC4 block to gray.
func decodeBC4(block []byte, texels *[64]byte) {
	channelBlock(block, texels, 0)
	for t := 0; t < 64; t += 4 {
		texels[t+1], texels[t+2], texels[t+3] = texels[t], texels[t], 255
	}
}

// decodeBC5 decodes a BC5 block to red and green.
func decodeBC5(block []byte, texels *[64]byte) {
	channelBlock(block, texels, 0)
	channelBlock(block[8:], texels, 1)
	for t := 0; t < 64; t += 4 {
		texels[t+2], texels[t+3] = 0, 255
	}
}

// colorBlock decodes the 8 byte color half of a BC1 or BC3 block, whose fourth
// color is transparent black when it has three.
func colorBlock(block []byte, texels *[64]byte, threeColor bool) {
	// Build the palette from the two 565 endpoints.
	var palette [4][4]byte
	for i := range 2 {
		c := int(binary.LittleEndian.Uint16(block[i*2:]))
		palette[i] = [4]byte{expand(c>>11, 5), expand(c>>5&63, 6), expand(c&31, 5), 255}
	}
	for i := range 4 {
		a, b := int(palette[0][i]), int(palette[1][i])
		if threeColor {
			palette[2][i] = byte((a + b) / 2)
			continue
		}
		palette[2][i], palette[3][i] = byte((2*a+b)/3), byte((a+2*b)/3)
	}

	// Sixteen 2 bit indexes follow, low bits first.
	indexes := binary.LittleEndian.Uint32(block[4:])
	for t := range 16 {
		copy(texels[t*4:], palette[indexes>>(2*t)&3][:])
	}
}

// channelBlock decodes an 8 byte BC4 block into one channel of texels.
func channelBlock(block []byte, texels *[64]byte, channel int) {
	// Build the eight value palette from the two endpoints: six steps between
	// them, or four and then the ends of the range.
	a, b := int(block[0]), int(block[1])
	values := [8]byte{byte(a), byte(b), 7: 255}
	steps := 5
	if a > b {
		steps = 7
	}
	for i := 1; i < steps; i++ {
		values[i+1] = byte(((steps-i)*a + i*b) / steps)
	}

	// Sixteen 3 bit indexes follow in 48 bits, low bits first.
	indexes := binary.LittleEndian.Uint64(block) >> 16
	for t := range 16 {
		texels[t*4+channel] = values[indexes>>(3*t)&7]
	}
}

// expand widens a value of n bits to 8 by repeating its high bits.
func expand(v, n int) byte {
	v <<= 8 - n
	return byte(v | v>>n)
}
