package lightbake

import "math"

func add(a, b vec3) vec3           { return vec3{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func sub(a, b vec3) vec3           { return vec3{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func scale(a vec3, k float32) vec3 { return vec3{a[0] * k, a[1] * k, a[2] * k} }
func dot(a, b vec3) float32        { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func length(a vec3) float32        { return float32(math.Sqrt(float64(dot(a, a)))) }
func abs(a float32) float32        { return max(a, -a) }

func cross(a, b vec3) vec3 {
	return vec3{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// unit returns a at length one, or zero for a zero vector.
func unit(a vec3) vec3 {
	if n := length(a); n > 0 {
		return scale(a, 1/n)
	}
	return a
}

// face returns a triangle's unit normal by its winding.
func face(p [3]vec3) vec3 { return unit(cross(sub(p[1], p[0]), sub(p[2], p[0]))) }

// centroid returns a triangle's middle.
func centroid(p [3]vec3) vec3 { return scale(add(add(p[0], p[1]), p[2]), 1.0/3) }

// move applies a 3x4 row major transform to a point, or to a direction when
// w is zero; an absent transform moves nothing.
func move(m []float32, v vec3, w float32) vec3 {
	if len(m) != 12 {
		return v
	}
	var out vec3
	for r := range out {
		out[r] = m[r*4]*v[0] + m[r*4+1]*v[1] + m[r*4+2]*v[2] + m[r*4+3]*w
	}
	return out
}

// determinant tells whether a transform mirrors what it moves.
func determinant(m []float32) float32 {
	return dot(vec3{m[0], m[1], m[2]}, cross(vec3{m[4], m[5], m[6]}, vec3{m[8], m[9], m[10]}))
}

// packUnorm packs a color into eight bits a channel.
func packUnorm(c vec3) uint32 {
	var out uint32
	for i := range c {
		out |= uint32(min(max(c[i], 0), 1)*255+0.5) << (8 * i)
	}
	return out
}

// packShared packs a color into nine bits a channel and a shared exponent.
func packShared(c vec3) uint32 {
	// Leave out a color too dark to hold.
	top := max(c[0], c[1], c[2])
	if top < 1.0/(1<<16) {
		return 0
	}

	// Choose the exponent its brightest channel still fits after rounding.
	_, exponent := math.Frexp(float64(top))
	unit := math.Ldexp(1, 9-exponent)
	if math.Floor(float64(top)*unit+0.5) >= 512 {
		exponent++
		unit /= 2
	}

	// Pack the channels beside it.
	var out uint32
	for i := range c {
		out |= min(uint32(float64(max(c[i], 0))*unit+0.5), 511) << (9 * i)
	}
	return out | uint32(exponent+15)<<27
}

// unpackShared undoes packShared.
func unpackShared(v uint32) vec3 {
	unit := float32(math.Ldexp(1, int(v>>27)-24))
	return vec3{float32(v&511) * unit, float32(v>>9&511) * unit, float32(v>>18&511) * unit}
}

// half converts to a 16 bit float.
func half(f float32) uint16 {
	// Take the float apart, with the exponent moved to the narrower bias.
	bits := math.Float32bits(f)
	sign := uint16(bits >> 16 & 0x8000)
	exponent := int(bits>>23&0xff) - 127 + 15
	mantissa := bits & 0x7fffff

	// Drop what is too small, clamp what is too large and round the rest.
	switch {
	case exponent <= 0:
		return sign
	case exponent >= 31:
		return sign | 0x7bff
	}
	return sign | uint16((uint32(exponent)<<10|mantissa>>13)+(mantissa>>12&1))
}

// unhalf converts from a 16 bit float.
func unhalf(h uint16) float32 {
	// Scale the mantissa, with the leading one a normal number leaves out.
	exponent, mantissa := int(h>>10&31), float64(h&1023)
	value := math.Ldexp(mantissa, -24)
	if exponent > 0 {
		value = math.Ldexp(mantissa+1024, exponent-25)
	}

	// Give it its sign.
	if h&0x8000 != 0 {
		value = -value
	}
	return float32(value)
}

func pow(a, b float32) float32 { return float32(math.Pow(float64(a), float64(b))) }
