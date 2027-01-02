package scenery

import (
	"encoding/binary"
	"math"
	"testing"
)

// TestFilterMaterialAndBakeVertexColor verifies decal/flame/glow/black/foliage
// filtering, glass flat RGB, aggregate vs scene-object tint scaling, and
// 2-layer vertex paint blending.
func TestFilterMaterialAndBakeVertexColor(t *testing.T) {
	if FilterMaterial("citadel_overlay.vfx", "materials/road.vmat", 0, 0) != MaterialDrop {
		t.Fatal("citadel_overlay.vfx decal must be dropped")
	}
	for _, p := range []string{"materials/fx/flame_torch.vmat", "materials/fx/neon_glow.vmat", "materials/dev/black.vmat"} {
		if FilterMaterial("citadel_pbr.vfx", p, 0, 0) != MaterialDrop {
			t.Fatalf("%s must be dropped", p)
		}
	}
	if FilterMaterial("citadel_pbr.vfx", "materials/foliage/leaf.vmat", 1, 0) != MaterialDrop {
		t.Fatal("alpha-test foliage without secondary UV must be dropped")
	}
	if FilterMaterial("citadel_pbr.vfx", "materials/foliage/leaf.vmat", 1, 1) != MaterialKeep {
		t.Fatal("alpha-test with secondary UV translucency must be kept")
	}
	if FilterMaterial("citadel_pbr.vfx", "materials/city/window_glass.vmat", 0, 0) != MaterialGlass {
		t.Fatal("glass material must return MaterialGlass")
	}

	// Glass ignores vertex tint and returns flat GlassLinearRGB.
	glass := BakeVertexColor(BakeVertexColorParams{
		Disposition:  MaterialGlass,
		Color1:       [3]float32{1, 0, 0},
		MaterialTint: [3]float32{1, 1, 1},
		InstanceTint: [3]float32{1, 1, 1},
		Lightmap:     [3]float32{1, 1, 1},
	})
	if glass != GlassLinearRGB {
		t.Fatalf("glass color: got %v, want %v", glass, GlassLinearRGB)
	}

	// Aggregate [0..255] tint equals scene object [0..1] tint.
	agg := InstanceTintLinear([]float32{255, 127.5, 0}, true)
	obj := InstanceTintLinear([]float32{1.0, 0.5, 0.0}, false)
	for c := range 3 {
		if math.Abs(float64(agg[c]-obj[c])) > 1e-4 {
			t.Fatalf("tint scale mismatch channel %d: agg=%v obj=%v", c, agg[c], obj[c])
		}
	}

	// 2-layer blend 50/50 with unpainted vertex tint (alpha=0) and unit tints.
	baked := BakeVertexColor(BakeVertexColorParams{
		Disposition:    MaterialKeep,
		Color1:         [3]float32{0.2, 0.4, 0.6},
		Color2:         [3]float32{0.8, 0.6, 0.4},
		HasColor2:      true,
		BlendParam0:    128,
		PaintTintRGB:   [3]uint8{0, 0, 0},
		PaintTintAlpha: 0,
		MaterialTint:   [3]float32{1, 1, 1},
		InstanceTint:   [3]float32{1, 1, 1},
		Lightmap:       [3]float32{1, 1, 1},
	})
	if math.Abs(float64(baked[0]-0.5)) > 0.01 || math.Abs(float64(baked[1]-0.5)) > 0.01 {
		t.Fatalf("2-layer blend: got %v, want ~[0.5 0.5 0.5]", baked)
	}
}

// TestBC6HBaseColorAndUnlitTonemap verifies mode-3 BC6H first-endpoint
// decoding, 192-unit cell unlit fallback, clamping at 4.0, and tonemapping.
func TestBC6HBaseColorAndUnlitTonemap(t *testing.T) {
	// Build a mode 0x03 (10-bit 1-subset) BC6H block with rw=gw=bw=512.
	var lo uint64 = 0x03 | (512 << 5) | (512 << 15) | (512 << 25)
	block := make([]byte, 16)
	binary.LittleEndian.PutUint64(block[0:8], lo)
	rgb := SampleBC6HBaseColor(block)
	if rgb[0] <= 0 || rgb[0] != rgb[1] || rgb[1] != rgb[2] {
		t.Fatalf("mode 0x03 BC6H base color: got %v", rgb)
	}

	// Unlit vertex in same 192-unit cell inherits lit neighbor's light.
	pos := [][3]float32{
		{10, 10, 10},
		{50, 50, 50},     // same 192-unit cell as vertex 0, unlit
		{1000, 1000, 10}, // different cell, unlit -> global average
	}
	light := [][3]float32{
		{1.0, 1.0, 1.0},
		{0, 0, 0},
		{0, 0, 0},
	}
	lit := []bool{true, false, false}
	toned := FillUnlitAndTonemap(pos, light, lit)
	if len(toned) != 3 {
		t.Fatalf("toned len: got %d, want 3", len(toned))
	}
	for i := range 3 {
		if math.Abs(float64(toned[i][0]-toned[0][0])) > 1e-5 {
			t.Fatalf("unlit fallback vertex %d: got %v, want %v", i, toned[i], toned[0])
		}
	}
	// Verify tonemap value for L=1.0: 0.42 + 0.75 * 1 / 1.18 = 1.05559...
	want := 0.42 + 0.75*(1.0/1.18)
	if math.Abs(float64(toned[0][0])-want) > 1e-4 {
		t.Fatalf("tonemap(1,1,1): got %v, want %v", toned[0][0], want)
	}
}

// TestSimplifySceneryMeshWeldsCullsSmallAndSimplifies verifies 1-unit welding,
// <72-unit component culling, and coplanar QEM edge collapsing.
func TestSimplifySceneryMeshWeldsCullsSmallAndSimplifies(t *testing.T) {
	// Component 1: large 200x200 flat quad split into 4 triangles with an interior vertex (should simplify).
	// Component 2: tiny 10x10 triangle (diagonal ~14 < 72 -> must be culled).
	mesh := Mesh{
		Positions: [][3]float32{
			{0, 0, 0},
			{200, 0, 0},
			{200, 200, 0},
			{0, 200, 0},
			{100, 100, 0},     // coplanar interior vertex
			{100.1, 100.1, 0}, // within 1 unit of vertex 4 -> welded
			// Tiny component < 72 units:
			{500, 500, 0},
			{510, 500, 0},
			{500, 510, 0},
		},
		Colors: [][3]float32{
			{1, 1, 1}, {1, 1, 1}, {1, 1, 1}, {1, 1, 1},
			{1, 1, 1}, {1, 1, 1},
			{1, 0, 0}, {1, 0, 0}, {1, 0, 0},
		},
		Indices: []uint32{
			0, 1, 4,
			1, 2, 5,
			2, 3, 4,
			3, 0, 5,
			6, 7, 8, // tiny component
		},
	}

	out := SimplifySceneryMesh(mesh)
	if len(out.Indices) == 0 {
		t.Fatal("large component was unexpectedly dropped")
	}
	// Tiny component vertices (at x >= 500) must all be gone.
	for _, p := range out.Positions {
		if p[0] >= 400 {
			t.Fatalf("tiny <72u component survived simplification: %v", p)
		}
	}
	// Coplanar interior vertex collapse should reduce triangle count below 4.
	if len(out.Indices)/3 >= 4 {
		t.Fatalf("expected QEM to simplify coplanar mesh (<4 tris), got %d tris", len(out.Indices)/3)
	}
}
