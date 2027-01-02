package scenery

import (
	"math"
	"slices"
	"testing"
)

// makeFlatGrid builds an nx x ny tessellated flat quad in the XY plane
// spanning [0, width] x [0, height].
func makeFlatGrid(nx, ny int, width, height float32, offset [3]float32) Mesh {
	var m Mesh
	for j := 0; j <= ny; j++ {
		for i := 0; i <= nx; i++ {
			x := offset[0] + width*float32(i)/float32(nx)
			y := offset[1] + height*float32(j)/float32(ny)
			m.Positions = append(m.Positions, [3]float32{x, y, offset[2]})
			m.Colors = append(m.Colors, [3]float32{0.5, 0.6, 0.7})
		}
	}
	stride := nx + 1
	for j := 0; j < ny; j++ {
		for i := 0; i < nx; i++ {
			v00 := uint32(j*stride + i)
			v10 := uint32(j*stride + i + 1)
			v01 := uint32((j+1)*stride + i)
			v11 := uint32((j+1)*stride + i + 1)
			m.Indices = append(m.Indices, v00, v10, v11, v00, v11, v01)
		}
	}
	return m
}

// TestSimplifyIterativeFlatGrid verifies that multi-step min-heap QEM collapses
// a densely tessellated flat plane down to just a few triangles while preserving
// its outer boundary corners.
func TestSimplifyIterativeFlatGrid(t *testing.T) {
	// 16x16 grid = 512 triangles, 320x320 units (diagonal ~452 >= 72).
	grid := makeFlatGrid(16, 16, 320, 320, [3]float32{0, 0, 0})
	out := SimplifySceneryMesh(grid)

	outTris := len(out.Indices) / 3
	if outTris == 0 {
		t.Fatal("simplified grid is empty")
	}
	// Iterative QEM should reduce 512 coplanar triangles to <= 16 (ideally 2).
	if outTris > 16 {
		t.Fatalf("expected iterative QEM to collapse 512-tri flat grid to <=16 tris, got %d", outTris)
	}

	// Verify outer bounding box is preserved (border quadric penalty prevents shrinking).
	minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY := float32(-math.MaxFloat32), float32(-math.MaxFloat32)
	for _, p := range out.Positions {
		minX = min(minX, p[0])
		minY = min(minY, p[1])
		maxX = max(maxX, p[0])
		maxY = max(maxY, p[1])
	}
	if minX > 1 || minY > 1 || maxX < 319 || maxY < 319 {
		t.Fatalf("border collapsed inward: bounds [%.1f..%.1f] x [%.1f..%.1f], want [0..320] x [0..320]",
			minX, maxX, minY, maxY)
	}

	// All surviving triangles must retain upward (+Z) normals (no face flips).
	for i := 0; i+2 < len(out.Indices); i += 3 {
		a, b, c := out.Positions[out.Indices[i]], out.Positions[out.Indices[i+1]], out.Positions[out.Indices[i+2]]
		_, _, nz, length := triNormal(a, b, c)
		if length <= 1e-6 || nz < 0.99 {
			t.Fatalf("triangle %d has invalid or flipped normal: nz=%.4f len=%.4f", i/3, nz, length)
		}
	}
}

// TestSimplifyFaceFlipGuard verifies that wouldFlipFace rejects a collapse that
// would invert an incident triangle's normal.
func TestSimplifyFaceFlipGuard(t *testing.T) {
	// Two triangles sharing an edge:
	// T0 = (0, 1, 2) with normal +Z
	// T1 = (1, 3, 2) with normal +Z
	// Collapsing vertex 1 -> vertex 4 where vertex 4 is behind the (2,3) line flips T1 to -Z.
	pos := [][3]float32{
		{0, 0, 0},     // 0
		{100, 0, 0},   // 1 (remove)
		{50, 100, 0},  // 2
		{150, 100, 0}, // 3
		{50, 200, 0},  // 4 (keep: moving 1 -> 4 flips T1=(1,3,2) -> (4,3,2) to -Z)
	}
	tris := [][3]int{
		{0, 1, 2},
		{1, 3, 2},
	}
	alive := []bool{true, true}
	inc := []int{0, 1}

	if !wouldFlipFace(4, 1, pos, tris, alive, inc) {
		t.Fatal("expected wouldFlipFace to reject normal-inverting collapse")
	}
	// Moving vertex 1 -> vertex 0 leaves T1=(0,3,2) with +Z normal (not flipped).
	if wouldFlipFace(0, 1, pos, tris, alive, inc) {
		t.Fatal("expected wouldFlipFace to allow non-inverting collapse")
	}
}

// TestSimplifySmallComponentCutoff verifies that disconnected components with
// bounding diagonal < 72 units are dropped while >= 72 units are kept.
func TestSimplifySmallComponentCutoff(t *testing.T) {
	small := makeFlatGrid(2, 2, 40, 40, [3]float32{0, 0, 0})     // diag ~56.6 < 72
	large := makeFlatGrid(2, 2, 100, 100, [3]float32{500, 0, 0}) // diag ~141.4 >= 72

	combined := Mesh{
		Positions: append(slices.Clone(small.Positions), large.Positions...),
		Colors:    append(slices.Clone(small.Colors), large.Colors...),
		Indices:   slices.Clone(small.Indices),
	}
	base := uint32(len(small.Positions))
	for _, idx := range large.Indices {
		combined.Indices = append(combined.Indices, base+idx)
	}

	out := SimplifySceneryMesh(combined)
	if len(out.Indices) == 0 {
		t.Fatal("expected large component to survive")
	}
	for _, p := range out.Positions {
		if p[0] < 400 {
			t.Fatalf("small component vertex survived cutoff: %v", p)
		}
	}
}

// TestSimplifyDeterministic verifies that repeated calls on a multi-component
// mesh (exercising the parallel component worker pool) produce byte-identical output.
func TestSimplifyDeterministic(t *testing.T) {
	var combined Mesh
	// 8 disconnected 16x16 grids = 4096 triangles (above parallelTriThreshold).
	for k := range 8 {
		g := makeFlatGrid(16, 16, 200, 200, [3]float32{float32(k * 500), 0, 0})
		base := uint32(len(combined.Positions))
		combined.Positions = append(combined.Positions, g.Positions...)
		combined.Colors = append(combined.Colors, g.Colors...)
		for _, idx := range g.Indices {
			combined.Indices = append(combined.Indices, base+idx)
		}
	}

	ref := SimplifySceneryMesh(combined)
	if len(ref.Indices) == 0 {
		t.Fatal("empty reference output")
	}
	for iter := range 5 {
		got := SimplifySceneryMesh(combined)
		if !slices.Equal(ref.Positions, got.Positions) ||
			!slices.Equal(ref.Colors, got.Colors) ||
			!slices.Equal(ref.Indices, got.Indices) {
			t.Fatalf("non-deterministic output on iteration %d", iter)
		}
	}
}

// TestSimplifyWithOptionsTightError verifies that a tight MaxError and WeldGrid
// preserve fine geometric steps that the default 6-unit error bound collapses.
func TestSimplifyWithOptionsTightError(t *testing.T) {
	// Build a 16x16 grid (320x320 units, diag ~452) with a 2-unit-tall raised ridge
	// along the interior columns. Default MaxError=6.0 collapses the 2-unit step;
	// MaxError=0.25 with WeldGrid=0.25 must preserve the ridge elevation.
	grid := makeFlatGrid(16, 16, 320, 320, [3]float32{0, 0, 0})
	for i := range grid.Positions {
		x := grid.Positions[i][0]
		if x >= 100 && x <= 220 {
			grid.Positions[i][2] = 2.0
		}
	}

	coarse := SimplifySceneryMesh(grid)
	fine := SimplifySceneryMeshWithOptions(grid, SimplifyOptions{
		WeldGrid: 0.25,
		MaxError: 0.25,
	})

	maxZ := func(m Mesh) float32 {
		var hi float32
		for _, p := range m.Positions {
			if p[2] > hi {
				hi = p[2]
			}
		}
		return hi
	}
	if len(fine.Indices) <= len(coarse.Indices) {
		t.Fatalf("expected tight MaxError=0.25 to retain more detail than default: fine=%d tris, coarse=%d tris",
			len(fine.Indices)/3, len(coarse.Indices)/3)
	}
	if got := maxZ(fine); got < 1.9 {
		t.Fatalf("expected tight MaxError=0.25 to preserve 2-unit ridge, got maxZ=%.3f", got)
	}
}

// TestSimplifyWithOptionsSkipQEM verifies that SkipQEM preserves triangle count
// on a clean mesh and that negative MinComponentDiagonal disables culling.
func TestSimplifyWithOptionsSkipQEM(t *testing.T) {
	grid := makeFlatGrid(4, 4, 40, 40, [3]float32{0, 0, 0}) // 32 tris, diag ~56.6 < 72
	// With MinComponentDiagonal=-1 and SkipQEM=true, all 32 triangles survive.
	out := SimplifySceneryMeshWithOptions(grid, SimplifyOptions{
		WeldGrid:             0.25,
		MinComponentDiagonal: -1,
		SkipQEM:              true,
	})
	if got, want := len(out.Indices)/3, len(grid.Indices)/3; got != want {
		t.Fatalf("SkipQEM triangle count = %d, want %d", got, want)
	}

	// Default MinComponentDiagonal=72 drops the 56.6-unit component even with SkipQEM=true.
	culled := SimplifySceneryMeshWithOptions(grid, SimplifyOptions{
		WeldGrid: 0.25,
		SkipQEM:  true,
	})
	if len(culled.Indices) != 0 {
		t.Fatalf("expected 56.6-unit component to be culled by default cutoff, got %d tris", len(culled.Indices)/3)
	}
}
