package lightbake

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/paralin/modlock/cmd/modlock-lightbake/internal/lightbake/vulkan"
	"github.com/paralin/modlock/source2/texture"
	"github.com/pkg/errors"
)

// The shape of the reflections the game's own maps have.
const (
	// reflectionSize is the width of a cube map's face.
	reflectionSize = 256
	// reflectionMips is how many sizes each has, down to one block.
	reflectionMips = 7
	// roughest is the first mip blurred for the roughest surface. The game
	// blurs each mip for a roughness of the square of its share of this one.
	roughest = 5
	// blurRays is the rays a blurred face takes, spread over its texels, up to
	// 1024 each.
	blurRays = 1 << 19
	// coarsest is how many of the smallest halved copies a blur does not
	// read, since their texels no longer blend across the faces' edges.
	coarsest = 4
	// mostReflections is more cube maps than any map has.
	mostReflections = 512
)

// Eye is where a cube map is drawn from and how its axes lie in the world.
type Eye struct {
	// At is the point it is drawn from.
	At vec3
	// Axes are the cube map's axes in the world.
	Axes [3]vec3
}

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

// eyes returns where each of the map's cube maps is drawn from, by its place in
// the array. given, when there are any, are all of them in that order.
//
// Otherwise they are the script's light probe volumes, which the map draws a
// cube map for at each one's own middle, along its axes. The compiler numbers
// a map's cube maps in a row, so a number between two volumes that neither
// has is a cube map without probes, which only the map knows the place of. It
// takes the one before it; borrowed counts those.
func (s *Script) eyes(given []vec3) (out []Eye, borrowed int, err error) {
	// Take the given places.
	world := [3]vec3{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
	for _, at := range given {
		out = append(out, Eye{At: at, Axes: world})
	}
	if len(out) > 0 {
		return out, 0, nil
	}

	// Put the volumes in the order of their numbers.
	var volumes []scriptVolume
	for _, v := range s.Volumes {
		if v.Number > 0 {
			volumes = append(volumes, v)
		}
	}
	slices.SortStableFunc(volumes, func(a, b scriptVolume) int { return a.Number - b.Number })
	for i, v := range volumes {
		// Fill the places the map's other cube maps have.
		if i > 0 {
			missing := v.Number - volumes[i-1].Number - 1
			if missing < 0 || len(out)+missing >= mostReflections {
				return nil, 0, errors.Errorf("the light probe volumes %d and %d do not number one map's cube maps", volumes[i-1].Number, v.Number)
			}
			for range missing {
				out = append(out, out[len(out)-1])
			}
			borrowed += missing
		}

		// Stand in the middle of the volume.
		eye := Eye{At: move(v.Place, vec3{}, 1)}
		for a, axis := range world {
			eye.Axes[a] = unit(move(v.Place, axis, 0))
		}
		out = append(out, eye)
	}
	return out, borrowed, nil
}

// Reflections draws the lit scene all around each eye, after Light, and blurs
// it for rougher and rougher surfaces.
func (b *Baker) Reflections(eyes []Eye, samples int) (*texture.CubeArray, error) {
	// Draw each cube map.
	began := time.Now()
	const across = reflectionSize
	drawn, err := b.drawCubes(eyes, samples)
	if err != nil {
		return nil, err
	}
	a := &texture.CubeArray{Size: across, Mips: make([][][3]float32, reflectionMips), Light: make([]texture.Harmonics, len(eyes))}
	a.Mips[0] = drawn
	b.step("reflected", began, "%d cube maps, %d rays a texel", len(eyes), samples)

	// Make room for the smaller mips.
	began = time.Now()
	for mip := 1; mip < reflectionMips; mip++ {
		size := across >> mip
		a.Mips[mip] = make([][3]float32, len(eyes)*6*size*size)
	}

	// Blur each mip from the first, and sum up the light.
	const texels = 6 * across * across
	for cube := range eyes {
		chain := newCubeChain(drawn[cube*texels:][:texels], across)
		a.Light[cube] = chain.harmonics()
		for mip := 1; mip < reflectionMips; mip++ {
			size := across >> mip
			share := min(float64(mip)/roughest, 1)
			chain.blur(share*share*share*share, a.Mips[mip][cube*6*size*size:][:6*size*size], size)
		}
	}
	b.step("blurred", began, "%d mips", reflectionMips-1)
	return a, nil
}

// drawCubes draws the lit scene all around each eye and returns the six faces
// of each in a row.
func (b *Baker) drawCubes(eyes []Eye, samples int) ([]vec3, error) {
	// Make room for one face on the device.
	const across = reflectionSize
	const face = across * across
	buffer, err := room(b.device, &b.job.Probes, face*12)
	if err != nil {
		return nil, err
	}
	defer buffer.Free()
	if err := b.sendJob(); err != nil {
		return nil, err
	}

	// Draw each face.
	out := make([]vec3, 0, len(eyes)*6*face)
	for _, eye := range eyes {
		for _, toward := range cubeFaces {
			// Turn the face into the world.
			var turned [3]vec3
			for k, d := range toward {
				for axis, part := range d {
					turned[k] = add(turned[k], scale(eye.Axes[axis], part))
				}
			}

			// Draw it and keep its pixels.
			view := camera{
				Samples: uint32(samples), Width: across, Height: across, Eye: eye.At,
				Forward: turned[0], Slope: 1, Right: turned[1], Up: turned[2],
			}
			if err := over(b, "view", face, &view, &view.span); err != nil {
				return nil, err
			}
			pixels, err := vulkan.Receive[vec3](b.device, buffer)
			if err != nil {
				return nil, err
			}
			out = append(out, pixels[:face]...)
		}
	}
	return out, nil
}

// cubeChain is a cube map and its halved copies, each texel the mean of four.
type cubeChain struct {
	// size is the width of the first copy's faces.
	size int
	// mips are the cube map and its copies, each the six faces in a row.
	mips [][]vec3
}

// newCubeChain halves a cube map with faces of the given size down to one
// texel a face.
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

	// Place the point among the face's texels, keeping to the face at its
	// edges.
	size := c.size >> mip
	half := float32(size) / 2
	u = min(max((u/long+1)*half-0.5, 0), float32(size-1))
	v = min(max((v/long+1)*half-0.5, 0), float32(size-1))
	column, row := min(int(u), size-2), min(int(v), size-2)
	right, down := u-float32(column), v-float32(row)

	// Find the four texels around it.
	first := (face*size+row)*size + column
	above := c.mips[mip][first : first+2 : first+2]
	below := c.mips[mip][first+size : first+size+2 : first+size+2]

	// Blend them.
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
		bottom := cosine2*(alpha*alpha-1) + 1
		density := alpha * alpha / (math.Pi * bottom * bottom) / 4

		// Read as coarsely as the ray's share of the sphere.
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
			face, y, x := i/(size*size), i/size%size, i%size
			step := 2 / float32(size)
			n := unit(cubeDirection(face, (float32(x)+0.5)*step-1, (float32(y)+0.5)*step-1))
			side := unit(cross(cubeFaces[face][2], n))
			up := cross(n, side)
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
		step := 2 / float32(size)
		d := cubeDirection(i/(size*size), (float32(i%size)+0.5)*step-1, (float32(i/size%size)+0.5)*step-1)
		long := length(d)
		weight := 1 / (long * long * long)
		total += weight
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
	for k := range out {
		for band := range out[k] {
			out[k][band] *= 4 * math.Pi / total
		}
	}
	return out
}

// WriteReflections draws the map's reflections and writes them as the compiled
// texture its entities already name, in the game folder around dir. It writes
// nothing for a map without any.
func (b *Baker) WriteReflections(dir string, script *Script, given []vec3, q Quality) error {
	// Find where they are drawn from.
	eyes, borrowed, err := script.eyes(given)
	if err != nil {
		return err
	}
	if len(eyes) == 0 || script.Map == "" {
		return nil
	}
	if borrowed > 0 {
		b.note("%d cube maps have no light probes, so each reflects the one before it; list every place in the lights file to draw them", borrowed)
	}

	// Draw them and pack them into a texture.
	cubes, err := b.Reflections(eyes, q.Reflect)
	if err != nil {
		return err
	}
	began := time.Now()
	compiled, err := cubes.Compile(func(count int, work func(int)) {
		parallel(count, 256, func(from, to int) {
			for i := from; i < to; i++ {
				work(i)
			}
		})
	})
	if err != nil {
		return err
	}

	// Write it where the entities look for it.
	path := filepath.Join(dir, "..", "maps", script.Map, "cubemaps", "env_cubemap_array.vtex_c")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, compiled, 0o644); err != nil {
		return err
	}
	b.step("packed", began, "%.1f MB of reflections", float64(len(compiled))/1e6)
	return nil
}
