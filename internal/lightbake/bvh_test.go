package lightbake

import (
	"math"
	"testing"
)

func TestBuildBVH(t *testing.T) {
	// Build a grid of triangles spanning all three axes.
	var tris []triangle
	for z := range 4 {
		for y := range 4 {
			for x := range 4 {
				fx, fy, fz := float32(x*10), float32(y*10), float32(z*10)
				tris = append(tris, triangle{
					Position: [3]vec3{
						{fx, fy, fz},
						{fx + 5, fy, fz},
						{fx, fy + 5, fz + 2},
					},
				})
			}
		}
	}

	nodes, packed := buildBVH(tris)
	if len(nodes) == 0 {
		t.Fatal("expected non-empty BVH nodes")
	}
	if len(packed) != len(tris) {
		t.Fatalf("packed %d triangles, want %d", len(packed), len(tris))
	}

	// Verify every triangle appears once and lies inside its leaf and ancestor
	// boxes, and that tree depth stays well within the GPU stack limit.
	seen := make([]bool, len(tris))
	var walk func(idx, depth int) bvhBox
	walk = func(idx, depth int) bvhBox {
		if depth >= 64 {
			t.Fatalf("BVH depth %d exceeds GPU stack limit", depth)
		}
		node := nodes[idx]
		box := emptyBox()
		if node.Count > 0 {
			for k := uint32(0); k < node.Count; k++ {
				tri := packed[node.First+k]
				if int(tri.Index) >= len(tris) {
					t.Fatalf("triangle index %d out of range", tri.Index)
				}
				if seen[tri.Index] {
					t.Fatalf("duplicate triangle %d in BVH", tri.Index)
				}
				seen[tri.Index] = true
				v1 := add(tri.V0, tri.E1)
				v2 := add(tri.V0, tri.E2)
				box.growPoint(tri.V0)
				box.growPoint(v1)
				box.growPoint(v2)
			}
		} else {
			box.growBox(walk(int(node.First), depth+1))
			box.growBox(walk(int(node.First+1), depth+1))
		}
		for a := range 3 {
			if node.Min[a] > box.low[a]+1e-4 || node.Max[a] < box.high[a]-1e-4 {
				t.Fatalf("node %d bounds [%v, %v] do not contain [%v, %v]", idx, node.Min, node.Max, box.low, box.high)
			}
		}
		return box
	}
	walk(0, 0)
	for i, ok := range seen {
		if !ok {
			t.Fatalf("triangle %d missing from BVH", i)
		}
	}
}

func TestGlowLinearTintAndAlbedoFactor(t *testing.T) {
	// Self-illum tint is already linear in compiled vmat_c; albedoFactor = 0
	// emits pure tint without multiplying by dark albedo.
	g := &GameMaterials{}
	p := &parameters{
		textures: map[string]string{},
		numbers: map[string]float32{
			"F_SELF_ILLUM":               1,
			"g_flSelfIllumScale1":        4,
			"g_flSelfIllumAlbedoFactor1": 0,
		},
		vectors: map[string][]float32{
			"g_vSelfIllumTint1": {1, 0.45, 0.1},
		},
	}
	strength, tint, factor := g.glow(p)
	if strength != 4 {
		t.Fatalf("strength = %v, want 4", strength)
	}
	if factor != 0 {
		t.Fatalf("albedoFactor = %v, want 0", factor)
	}
	if math.Abs(float64(tint[1]-0.45)) > 1e-5 {
		t.Fatalf("tint = %v, want linear {1, 0.45, 0.1}", tint)
	}
}
