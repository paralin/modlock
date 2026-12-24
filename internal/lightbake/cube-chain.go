package lightbake

import (
	"math"

	"github.com/paralin/modlock/source2/texture"
)

const (
	// blurRays is the rays a blurred face takes, spread over its texels, up to
	// 1024 each.
	blurRays = 1 << 19
	// coarsest is how many of the smallest halved copies a blur does not
	// read, since their texels no longer blend across the faces' edges.
	coarsest = 4
)

// cubeFaces are the directions of each face in the cube's axes: what it looks
// toward, and its right and up.
var cubeFaces = [6][3]vec3{
	{{1, 0, 0}, {0, 0, -1}, {0, 1, 0}},
	{{-1, 0, 0}, {0, 0, 1}, {0, 1, 0}},
	{{0, 1, 0}, {1, 0, 0}, {0, 0, -1}},
	{{0, -1, 0}, {1, 0, 0}, {0, 0, 1}},
	{{0, 0, 1}, {1, 0, 0}, {0, 1, 0}},
	{{0, 0, -1}, {-1, 0, 0}, {0, 1, 0}},
}

// cubeChain is a cube map and its halved copies, each texel the mean of four.
type cubeChain struct {
	size int
	mips [][]vec3
}

// newCubeChain halves a cube map until its faces are one texel wide.
func newCubeChain(top []vec3, size int) *cubeChain {
	c := &cubeChain{size: size, mips: [][]vec3{top}}
	for s := size / 2; s > 0; s /= 2 {
		from := c.mips[len(c.mips)-1]
		to := make([]vec3, 6*s*s)
		parallel(6*s, 32, func(first, last int) {
			for row := first; row < last; row++ {
				above := from[(row/s*2*s+row%s*2)*2*s:]
				for x := range s {
					to[row*s+x] = scale(add(add(above[2*x], above[2*x+1]), add(above[2*s+2*x], above[2*s+2*x+1])), 0.25)
				}
			}
		})
		c.mips = append(c.mips, to)
	}
	return c
}

// cubeDirection returns the direction of a point of a face, each from -1 to 1
// rightward and downward, not made one long.
func cubeDirection(face int, u, v float32) vec3 {
	f := &cubeFaces[face]
	return add(f[0], sub(scale(f[1], u), scale(f[2], v)))
}

// cubeTexel returns the direction of the middle of a texel, by its place among
// faces of the given size, not made one long.
func cubeTexel(i, size int) vec3 {
	step := 2 / float32(size)
	return cubeDirection(i/(size*size), (float32(i%size)+0.5)*step-1, (float32(i/size%size)+0.5)*step-1)
}

// at reads the color in a direction from one of the halved copies, blended
// between the four texels around it on its face. A blur calls it millions of
// times, so it works on plain numbers, which the compiler keeps in registers.
func (c *cubeChain) at(x, y, z float32, mip int) (red, green, blue float32) {
	// Find the face and the point on it, rightward and downward.
	var face int
	var u, v, long float32
	switch ax, ay, az := abs(x), abs(y), abs(z); {
	case ax >= ay && ax >= az:
		face, u, v, long = 0, -z, -y, ax
		if x < 0 {
			face, u = 1, z
		}
	case ay >= az:
		face, u, v, long = 2, x, z, ay
		if y < 0 {
			face, v = 3, -z
		}
	default:
		face, u, v, long = 4, x, -y, az
		if z < 0 {
			face, u = 5, -x
		}
	}

	// Blend the four texels, keeping to the face at its edges.
	size := c.size >> mip
	half := float32(size) / 2
	u = min(max((u/long+1)*half-0.5, 0), float32(size-1))
	v = min(max((v/long+1)*half-0.5, 0), float32(size-1))
	column, row := min(int(u), size-2), min(int(v), size-2)
	right, down := u-float32(column), v-float32(row)

	// Weigh each by how near it is.
	first := (face*size+row)*size + column
	above := c.mips[mip][first : first+2 : first+2]
	below := c.mips[mip][first+size : first+size+2 : first+size+2]
	w00, w01, w10, w11 := (1-right)*(1-down), right*(1-down), (1-right)*down, right*down
	red = above[0][0]*w00 + above[1][0]*w01 + below[0][0]*w10 + below[1][0]*w11
	green = above[0][1]*w00 + above[1][1]*w01 + below[0][1]*w10 + below[1][1]*w11
	blue = above[0][2]*w00 + above[1][2]*w01 + below[0][2]*w10 + below[1][2]*w11
	return red, green, blue
}

// blur writes the cube map as a surface of the given GGX alpha reflects it
// when seen face on, to faces of the given size. It follows fixed directions
// spread as the surface scatters light, each reading a copy of the cube map
// about as coarse as the gap to the next.
func (c *cubeChain) blur(alpha float64, to []vec3, size int) {
	// Lay out the directions around the axis.
	type ray struct {
		toward vec3
		weight float32
		mip    int
	}
	rays := min(blurRays/(size*size), 1024)
	var spread []ray
	total := float32(0)
	texel := 4 * math.Pi / float64(6*c.size*c.size)
	for i := range rays {
		// Pick a facet by the surface's distribution, then mirror the axis.
		u := (float64(i) + 0.5) / float64(rays)
		angle := 2 * math.Pi * math.Mod(float64(i)*0.6180339887498949, 1)
		cosine2 := (1 - u) / (1 + (alpha*alpha-1)*u)
		cosine := math.Sqrt(cosine2)
		up := 2*cosine2 - 1
		if up <= 0 {
			continue
		}
		side := 2 * cosine * math.Sqrt(max(1-cosine2, 0))

		// Read as coarsely as the ray's share of the sphere.
		bottom := cosine2*(alpha*alpha-1) + 1
		density := alpha * alpha / (math.Pi * bottom * bottom) / 4
		coarse := max(0.5*math.Log2(4/(float64(rays)*density*texel)), 0)
		coarse = min(coarse, float64(len(c.mips)-coarsest))
		r := ray{
			toward: vec3{float32(side * math.Cos(angle)), float32(side * math.Sin(angle)), float32(up)},
			weight: float32(up), mip: int(coarse + 0.5),
		}
		spread, total = append(spread, r), total+r.weight
	}

	// Gather them around each texel.
	parallel(len(to), 256, func(first, last int) {
		for i := first; i < last; i++ {
			// Stand the axis along the texel's direction.
			n := unit(cubeTexel(i, size))
			side := unit(cross(cubeFaces[i/(size*size)][2], n))
			up := cross(n, side)

			// Sum what each ray finds.
			var red, green, blue float32
			for k := range spread {
				r := &spread[k]
				a, b, d := r.toward[0], r.toward[1], r.toward[2]
				r0, g0, b0 := c.at(side[0]*a+up[0]*b+n[0]*d, side[1]*a+up[1]*b+n[1]*d, side[2]*a+up[2]*b+n[2]*d, r.mip)
				red, green, blue = red+r0*r.weight, green+g0*r.weight, blue+b0*r.weight
			}
			to[i] = vec3{red / total, green / total, blue / total}
		}
	})
}

// harmonics sums up the cube map's light as spherical harmonics, with the
// signs the game stores them with.
func (c *cubeChain) harmonics() texture.Harmonics {
	// Every texel weighs as much as the part of the sphere it covers.
	const mip = 2
	size := c.size >> mip
	var out texture.Harmonics
	total := float32(0)
	for i, light := range c.mips[mip] {
		// Find the texel's direction and its weight.
		d := cubeTexel(i, size)
		long := length(d)
		weight := 1 / (long * long * long)
		total += weight

		// Add its light to every band.
		x, y, z := d[0]/long, d[1]/long, d[2]/long
		for band, basis := range [9]float32{
			0.28209479, -0.48860251 * y, 0.48860251 * z, -0.48860251 * x,
			1.0925485 * x * y, -1.0925485 * y * z, 0.31539157 * (3*z*z - 1), -1.0925485 * x * z, 0.54627424 * (x*x - y*y),
		} {
			for k := range out {
				out[k][band] += light[k] * basis * weight
			}
		}
	}

	// Scale the sums to the whole sphere.
	for k := range out {
		for band := range out[k] {
			out[k][band] *= 4 * math.Pi / total
		}
	}
	return out
}
