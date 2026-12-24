package lightbake

import (
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/paralin/modlock/internal/vulkan"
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
	// mostReflections is more cube maps than any map has.
	mostReflections = 512
)

// Eye is where a cube map is drawn from and how its axes lie in the world.
type Eye struct {
	// At is where it is drawn from.
	At vec3
	// Axes are its axes, each one long.
	Axes [3]vec3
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
	var volumes []ScriptVolume
	for _, v := range s.Volumes {
		if v.Number > 0 {
			volumes = append(volumes, v)
		}
	}
	slices.SortStableFunc(volumes, func(a, b ScriptVolume) int { return a.Number - b.Number })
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
	// Make room for the drawn faces.
	began := time.Now()
	const across, face = reflectionSize, reflectionSize * reflectionSize
	a := &texture.CubeArray{Size: across, Mips: make([][][3]float32, reflectionMips), Light: make([]texture.Harmonics, len(eyes))}
	a.Mips[0] = make([][3]float32, 0, len(eyes)*6*face)
	buffer, err := b.output(face * 12)
	if err != nil {
		return nil, err
	}
	defer buffer.Free()

	// Draw each face.
	for _, eye := range eyes {
		for _, toward := range cubeFaces {
			// Turn the face into the world.
			var turned [3]vec3
			for k, d := range toward {
				for axis, part := range d {
					turned[k] = add(turned[k], scale(eye.Axes[axis], part))
				}
			}

			// Draw it and read it back.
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
			a.Mips[0] = append(a.Mips[0], pixels[:face]...)
		}
	}
	b.step("reflected", began, "%d cube maps, %d rays a texel", len(eyes), samples)

	// Blur each mip from the first, and sum up the light.
	began = time.Now()
	for mip := 1; mip < reflectionMips; mip++ {
		size := across >> mip
		a.Mips[mip] = make([][3]float32, len(eyes)*6*size*size)
	}
	for cube := range eyes {
		chain := newCubeChain(a.Mips[0][cube*6*face:][:6*face], across)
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

	// Draw them.
	cubes, err := b.Reflections(eyes, q.Reflect)
	if err != nil {
		return err
	}

	// Compile the texture.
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

	// Write it where the map looks.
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
