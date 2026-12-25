package texture

import (
	"math"
	"testing"

	"github.com/paralin/modlock/source2/resource"
)

// TestCubeArray checks that an array of cube maps reads back as it was
// written, with every texel in its own cube, face and row.
func TestCubeArray(t *testing.T) {
	// Give every face its own color, brighter down each and across.
	const size, cubes = 16, 3
	a := &CubeArray{Size: size, Light: make([]Harmonics, cubes)}
	for mip := range 3 {
		across := size >> mip
		texels := make([][3]float32, cubes*6*across*across)
		for i := range texels {
			face, y, x := i/(across*across), i/across%across, i%across
			shade := float32(face+1) * (1 + float32(x+2*y)/float32(across))
			texels[i] = [3]float32{shade, shade / 4, shade * 30}
		}
		a.Mips = append(a.Mips, texels)
	}
	for i := range a.Light {
		for k := range a.Light[i] {
			for band := range a.Light[i][k] {
				a.Light[i][k][band] = float32(i*100 + k*10 + band)
			}
		}
	}

	// Write it and read it back.
	compiled, err := a.Compile(func(count int, work func(int)) {
		for i := range count {
			work(i)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resource.ReadBlock(compiled, "DATA"); err != nil {
		t.Fatal(err)
	}
	back, err := ReadCubes(compiled)
	if err != nil {
		t.Fatal(err)
	}
	if back.Size != size || len(back.Mips) != 3 || len(back.Light) != cubes {
		t.Fatalf("read %d wide, %d mips, %d cubes", back.Size, len(back.Mips), len(back.Light))
	}
	for i := range a.Light {
		if back.Light[i] != a.Light[i] {
			t.Errorf("cube %d's light = %v", i, back.Light[i])
		}
	}
	for mip := range a.Mips {
		for i, want := range a.Mips[mip] {
			for c := range want {
				if got := back.Mips[mip][i][c]; math.Abs(float64(got/want[c]-1)) > 0.06 {
					t.Fatalf("mip %d texel %d = %v, want %v", mip, i, back.Mips[mip][i], want)
				}
			}
		}
	}

	// An array whose mips do not fit its size is refused.
	a.Mips[1] = a.Mips[1][1:]
	if _, err := a.Compile(nil); err == nil {
		t.Error("a short mip was written")
	}
}

// TestCubePartialBlocks checks an array whose smaller mip ends inside its last
// blocks: a face 6 wide takes two blocks across, and the texels past its edge
// are not part of it.
func TestCubePartialBlocks(t *testing.T) {
	// Store one cube 12 wide with two mips, smallest first, each block in a
	// color of its own.
	const size = 12
	a := &CubeArray{Size: size, Mips: [][][3]float32{make([][3]float32, 6*size*size), nil}, Light: make([]Harmonics, 1)}
	data, err := a.header()
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := resource.Write(1, []resource.Block{{Tag: "DATA", Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	for _, across := range []int{2, 3} {
		for n := range 6 * across * across {
			var texels [16][3]float32
			for i := range texels {
				texels[i] = [3]float32{float32(n + 1), 1, 2}
			}
			var block [16]byte
			EncodeBC6H(&texels, block[:])
			compiled = append(compiled, block[:]...)
		}
	}

	// Each texel has the color of the block that covers it.
	back, err := ReadCubes(compiled)
	if err != nil {
		t.Fatal(err)
	}
	for mip, texels := range back.Mips {
		across := size >> mip
		if len(texels) != 6*across*across {
			t.Fatalf("mip %d holds %d texels", mip, len(texels))
		}
		blocks := (across + 3) / 4
		for i, got := range texels {
			face, y, x := i/(across*across), i/across%across, i%across
			want := float64((face*blocks+y/4)*blocks + x/4 + 1)
			if math.Abs(float64(got[0])/want-1) > 0.002 {
				t.Fatalf("mip %d face %d texel %d,%d = %v, want %v", mip, face, x, y, got[0], want)
			}
		}
	}

	// Written again it takes as many bytes and reads back the same.
	run := func(count int, work func(int)) {
		for i := range count {
			work(i)
		}
	}
	again, err := back.Compile(run)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != len(compiled) {
		t.Fatalf("wrote %d bytes, want %d", len(again), len(compiled))
	}
	reread, err := ReadCubes(again)
	if err != nil {
		t.Fatal(err)
	}
	for mip, texels := range back.Mips {
		for i, want := range texels {
			if got := reread.Mips[mip][i]; math.Abs(float64(got[0]/want[0]-1)) > 0.002 {
				t.Fatalf("mip %d texel %d was written as %v, want %v", mip, i, got, want)
			}
		}
	}

	// A texture that ends early is refused, and so is a largest mip that is
	// not whole blocks, which ReadCubes does not take.
	if _, err := ReadCubes(compiled[:len(compiled)-1]); err == nil {
		t.Error("a short texture was read")
	}
	odd := &CubeArray{Size: 6, Mips: back.Mips[1:], Light: back.Light}
	if _, err := odd.Compile(run); err == nil {
		t.Error("an array 6 wide was written")
	}
}

// TestBC6HExtremes checks the colors at the ends of what a block holds, and
// blocks of one color.
func TestBC6HExtremes(t *testing.T) {
	inf := float32(math.Inf(1))
	for _, c := range []struct{ color, want [3]float32 }{
		{[3]float32{}, [3]float32{}},
		{[3]float32{0.18, 1, 400}, [3]float32{0.18, 1, 400}},
		{[3]float32{-1, float32(math.NaN()), inf}, [3]float32{0, 0, 65504}},
	} {
		var texels, back [16][3]float32
		for i := range texels {
			texels[i] = c.color
		}
		var block [16]byte
		EncodeBC6H(&texels, block[:])
		DecodeBC6H(block[:], &back)
		for i := range back {
			for k := range c.want {
				if math.Abs(float64(back[i][k]-c.want[k])) > float64(c.want[k])*0.002 {
					t.Fatalf("%v became %v", c.color, back[i])
				}
			}
		}
	}

	// A reserved mode is black.
	back := [16][3]float32{{1, 1, 1}}
	DecodeBC6H([]byte{0x13, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, &back)
	if back != ([16][3]float32{}) {
		t.Errorf("a reserved mode became %v", back)
	}
}
