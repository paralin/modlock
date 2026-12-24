package lightbake

import (
	"math"
	"testing"
)

// TestReflectionEyes checks that each cube map is drawn where the entity with
// its place in the array stands.
func TestReflectionEyes(t *testing.T) {
	// A turned volume, a cube map without probes, and a volume.
	s := &Script{Volumes: []ScriptVolume{
		{Number: cubeNumber("lpv_103_ambientcube.exr"), Volume: Volume{Place: []float32{1, 0, 0, 7, 0, 1, 0, 8, 0, 0, 1, 9}}},
		{Number: cubeNumber("lpv_101_ambientcube.exr"), Volume: Volume{Place: []float32{0, -1, 0, 1, 1, 0, 0, 2, 0, 0, 1, 3}}},
		{},
	}}
	eyes, borrowed, err := s.eyes(nil)
	if err != nil || len(eyes) != 3 || borrowed != 1 {
		t.Fatalf("eyes = %v, %d, %v", eyes, borrowed, err)
	}
	if eyes[0].At != (vec3{1, 2, 3}) || eyes[0].Axes[0] != (vec3{0, 1, 0}) || eyes[1] != eyes[0] || eyes[2].At != (vec3{7, 8, 9}) {
		t.Errorf("eyes = %v", eyes)
	}

	// Given places replace them, and numbers of two maps are refused.
	if eyes, _, _ := s.eyes([]vec3{{4, 5, 6}}); len(eyes) != 1 || eyes[0].At != (vec3{4, 5, 6}) {
		t.Errorf("given eyes = %v", eyes)
	}
	s.Volumes[0].Number = 1 << 30
	if _, _, err := s.eyes(nil); err == nil {
		t.Error("two maps' numbers were taken for one map's")
	}
}

// TestReflectionBlur checks the blur and the harmonics against sums over every
// texel, for a room with one lamp.
func TestReflectionBlur(t *testing.T) {
	// Light the room.
	const across = 64
	lamp := unit(vec3{0.3, -0.5, 0.8})
	top := make([]vec3, 6*across*across)
	towards, shares := make([]vec3, len(top)), make([]float64, len(top))
	for i := range top {
		d := cubeDirection(i/(across*across), (float32(i%across)+0.5)*2/across-1, (float32(i/across%across)+0.5)*2/across-1)
		long := length(d)
		towards[i], shares[i] = scale(d, 1/long), float64(1/(long*long*long))
		top[i] = vec3{0.5, 0.25 * (1 + d[2]/long), 0.1}
		if dot(towards[i], lamp) > 0.95 {
			top[i][0] = 20
		}
	}
	chain := newCubeChain(top, across)

	// Compare the blurs.
	for _, alpha := range []float64{0.1, 0.4096, 1} {
		const size = 8
		blurred := make([]vec3, 6*size*size)
		chain.blur(alpha, blurred, size)
		var off, all float64
		for i := range blurred {
			n := unit(cubeDirection(i/(size*size), (float32(i%size)+0.5)*2/size-1, (float32(i/size%size)+0.5)*2/size-1))
			var sum, total float64
			for k, d := range towards {
				c := float64(dot(n, d))
				if c <= 0 {
					continue
				}
				bottom := (1+c)/2*(alpha*alpha-1) + 1
				weight := alpha * alpha / (bottom * bottom) * c * shares[k]
				sum, total = sum+weight*float64(top[k][0]), total+weight
			}
			want := sum / total
			off, all = off+(want-float64(blurred[i][0]))*(want-float64(blurred[i][0])), all+want*want
		}
		if rms := math.Sqrt(off / all); rms > 0.05 {
			t.Errorf("alpha %v: the blur is %.1f%% off", alpha, rms*100)
		}
	}

	// Compare the light toward the lamp with the light away from it.
	light := chain.harmonics()[0]
	toward := -light[1]*lamp[1] + light[2]*lamp[2] - light[3]*lamp[0]
	mean := 0.0
	total := 0.0
	for i := range top {
		mean, total = mean+float64(top[i][0])*shares[i], total+shares[i]
	}
	if want := mean / total * 4 * math.Pi * 0.28209479; math.Abs(float64(light[0])-want) > want*0.01 || toward <= 0 {
		t.Errorf("harmonics = %v, want a first of %v", light, want)
	}
}
