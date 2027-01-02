package scenery

import (
	"math"
)

const (
	// MinComponentDiagonal discards disconnected scenery pieces smaller than 72 units.
	MinComponentDiagonal = 72.0
	// BorderQuadricWeight penalizes boundary-edge distortion during QEM simplification.
	BorderQuadricWeight = 10.0
)

// Mesh is a vertex-colored triangle mesh in Source 2 world units.
type Mesh struct {
	// Positions holds per-vertex (x, y, z) coordinates.
	Positions [][3]float32
	// Colors holds optional per-vertex linear RGB colors (same length as Positions when present).
	Colors [][3]float32
	// Indices holds triangle vertex triples (length divisible by 3).
	Indices []uint32
}

// symQuadric is a symmetric 4x4 error quadric stored as 10 upper-triangular entries.
type symQuadric [10]float64

func (q *symQuadric) addPlane(a, b, c, d, weight float64) {
	q[0] += weight * a * a
	q[1] += weight * a * b
	q[2] += weight * a * c
	q[3] += weight * a * d
	q[4] += weight * b * b
	q[5] += weight * b * c
	q[6] += weight * b * d
	q[7] += weight * c * c
	q[8] += weight * c * d
	q[9] += weight * d * d
}

func (q *symQuadric) add(other symQuadric) {
	for i := range 10 {
		q[i] += other[i]
	}
}

func (q symQuadric) eval(p [3]float32) float64 {
	x, y, z := float64(p[0]), float64(p[1]), float64(p[2])
	return q[0]*x*x + 2*q[1]*x*y + 2*q[2]*x*z + 2*q[3]*x +
		q[4]*y*y + 2*q[5]*y*z + 2*q[6]*y +
		q[7]*z*z + 2*q[8]*z + q[9]
}

// AdaptiveErrorBound returns clamp(partDiag * 0.025, 1.0, 6.0).
func AdaptiveErrorBound(partDiag float64) float64 {
	return min(6.0, max(1.0, partDiag*0.025))
}

// SimplifySceneryMesh welds vertices on a 1-unit grid, discards disconnected
// components with bounding diagonal under 72 units, and runs position-preserving
// quadric error simplification with adaptive geometric error bound
// clamp(part_diag * 0.025, 1.0, 6.0) and border weight 10.0.
func SimplifySceneryMesh(in Mesh) Mesh {
	if len(in.Positions) == 0 || len(in.Indices) < 3 {
		return Mesh{}
	}

	// Step 1: 1-unit grid weld, averaging colors of welded vertices.
	welded := weldMesh1Unit(in)
	if len(welded.Indices) < 3 {
		return Mesh{}
	}

	// Step 2: find connected components and discard pieces with diagonal < 72 units.
	nVerts := len(welded.Positions)
	parent := make([]int, nVerts)
	for i := range nVerts {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[rb] = ra
		}
	}
	for t := 0; t+2 < len(welded.Indices); t += 3 {
		a, b, c := int(welded.Indices[t]), int(welded.Indices[t+1]), int(welded.Indices[t+2])
		union(a, b)
		union(b, c)
	}

	type aabb struct {
		minP, maxP [3]float64
		init       bool
	}
	compBounds := make(map[int]*aabb)
	for i, p := range welded.Positions {
		r := find(i)
		b := compBounds[r]
		if b == nil {
			b = &aabb{
				minP: [3]float64{float64(p[0]), float64(p[1]), float64(p[2])},
				maxP: [3]float64{float64(p[0]), float64(p[1]), float64(p[2])},
				init: true,
			}
			compBounds[r] = b
			continue
		}
		for c := range 3 {
			v := float64(p[c])
			if v < b.minP[c] {
				b.minP[c] = v
			}
			if v > b.maxP[c] {
				b.maxP[c] = v
			}
		}
	}

	compDiag := make(map[int]float64, len(compBounds))
	for r, b := range compBounds {
		dx := b.maxP[0] - b.minP[0]
		dy := b.maxP[1] - b.minP[1]
		dz := b.maxP[2] - b.minP[2]
		compDiag[r] = math.Sqrt(dx*dx + dy*dy + dz*dz)
	}

	// Keep only triangles belonging to components with diagonal >= 72 units.
	var keptTris [][3]int
	for t := 0; t+2 < len(welded.Indices); t += 3 {
		a, b, c := int(welded.Indices[t]), int(welded.Indices[t+1]), int(welded.Indices[t+2])
		if compDiag[find(a)] < MinComponentDiagonal {
			continue
		}
		keptTris = append(keptTris, [3]int{a, b, c})
	}
	if len(keptTris) == 0 {
		return Mesh{}
	}

	// Step 3: position-preserving QEM edge collapses per component error bound.
	quadrics := make([]symQuadric, nVerts)
	type edgeKey [2]int
	edgeCount := make(map[edgeKey]int, len(keptTris)*3)
	edgeTri := make(map[edgeKey][3]int, len(keptTris)*3)
	for _, tri := range keptTris {
		pa, pb, pc := welded.Positions[tri[0]], welded.Positions[tri[1]], welded.Positions[tri[2]]
		nx, ny, nz, length := triNormal(pa, pb, pc)
		if length <= 1e-8 {
			continue
		}
		d := -(nx*float64(pa[0]) + ny*float64(pa[1]) + nz*float64(pa[2]))
		quadrics[tri[0]].addPlane(nx, ny, nz, d, 1.0)
		quadrics[tri[1]].addPlane(nx, ny, nz, d, 1.0)
		quadrics[tri[2]].addPlane(nx, ny, nz, d, 1.0)
		for e := range 3 {
			u, v := tri[e], tri[(e+1)%3]
			k := edgeKey{min(u, v), max(u, v)}
			edgeCount[k]++
			edgeTri[k] = tri
		}
	}

	// Add border-edge penalty planes weighted by BorderQuadricWeight (10.0).
	for k, cnt := range edgeCount {
		if cnt != 1 {
			continue
		}
		tri := edgeTri[k]
		nx, ny, nz, length := triNormal(welded.Positions[tri[0]], welded.Positions[tri[1]], welded.Positions[tri[2]])
		if length <= 1e-8 {
			continue
		}
		pu, pv := welded.Positions[k[0]], welded.Positions[k[1]]
		ex, ey, ez := float64(pv[0]-pu[0]), float64(pv[1]-pu[1]), float64(pv[2]-pu[2])
		bx := ey*nz - ez*ny
		by := ez*nx - ex*nz
		bz := ex*ny - ey*nx
		bl := math.Sqrt(bx*bx + by*by + bz*bz)
		if bl <= 1e-8 {
			continue
		}
		bx, by, bz = bx/bl, by/bl, bz/bl
		bd := -(bx*float64(pu[0]) + by*float64(pu[1]) + bz*float64(pu[2]))
		quadrics[k[0]].addPlane(bx, by, bz, bd, BorderQuadricWeight)
		quadrics[k[1]].addPlane(bx, by, bz, bd, BorderQuadricWeight)
	}

	// Perform greedy position-preserving collapses within each component's error bound.
	remap := make([]int, nVerts)
	for i := range nVerts {
		remap[i] = i
	}
	resolve := func(v int) int {
		for remap[v] != v {
			remap[v] = remap[remap[v]]
			v = remap[v]
		}
		return v
	}

	for k := range edgeCount {
		u, v := resolve(k[0]), resolve(k[1])
		if u == v {
			continue
		}
		maxErr := AdaptiveErrorBound(compDiag[find(u)])
		maxCost := maxErr * maxErr
		combined := quadrics[u]
		combined.add(quadrics[v])
		costU := combined.eval(welded.Positions[u])
		costV := combined.eval(welded.Positions[v])
		if costU <= costV && costU <= maxCost {
			remap[v] = u
			quadrics[u] = combined
		} else if costV <= maxCost {
			remap[u] = v
			quadrics[v] = combined
		}
	}

	// Compact surviving vertices and non-degenerate triangles.
	hasColors := len(welded.Colors) == len(welded.Positions)
	newIdx := make(map[int]uint32, nVerts)
	var out Mesh
	emitVert := func(v int) uint32 {
		if idx, ok := newIdx[v]; ok {
			return idx
		}
		idx := uint32(len(out.Positions))
		newIdx[v] = idx
		out.Positions = append(out.Positions, welded.Positions[v])
		if hasColors {
			out.Colors = append(out.Colors, welded.Colors[v])
		}
		return idx
	}
	for _, tri := range keptTris {
		a, b, c := resolve(tri[0]), resolve(tri[1]), resolve(tri[2])
		if a == b || b == c || c == a {
			continue
		}
		out.Indices = append(out.Indices, emitVert(a), emitVert(b), emitVert(c))
	}
	return out
}

// weldMesh1Unit welds vertices within 1 unit by rounding to integer coordinates.
func weldMesh1Unit(in Mesh) Mesh {
	type gridKey [3]int32
	hasColors := len(in.Colors) == len(in.Positions)
	indexMap := make(map[gridKey]uint32, len(in.Positions))
	remap := make([]uint32, len(in.Positions))
	var out Mesh
	var colorCounts []int

	for i, p := range in.Positions {
		k := gridKey{
			int32(math.Round(float64(p[0]))),
			int32(math.Round(float64(p[1]))),
			int32(math.Round(float64(p[2]))),
		}
		if idx, ok := indexMap[k]; ok {
			remap[i] = idx
			if hasColors {
				for c := range 3 {
					out.Colors[idx][c] += in.Colors[i][c]
				}
				colorCounts[idx]++
			}
			continue
		}
		idx := uint32(len(out.Positions))
		indexMap[k] = idx
		remap[i] = idx
		out.Positions = append(out.Positions, p)
		if hasColors {
			out.Colors = append(out.Colors, in.Colors[i])
			colorCounts = append(colorCounts, 1)
		}
	}
	if hasColors {
		for i, cnt := range colorCounts {
			if cnt > 1 {
				inv := float32(1.0 / float64(cnt))
				for c := range 3 {
					out.Colors[i][c] *= inv
				}
			}
		}
	}
	for t := 0; t+2 < len(in.Indices); t += 3 {
		a, b, c := remap[in.Indices[t]], remap[in.Indices[t+1]], remap[in.Indices[t+2]]
		if a == b || b == c || c == a {
			continue
		}
		out.Indices = append(out.Indices, a, b, c)
	}
	return out
}

// triNormal returns the unit normal (nx, ny, nz) and raw cross-product magnitude.
func triNormal(a, b, c [3]float32) (nx, ny, nz, length float64) {
	ux, uy, uz := float64(b[0]-a[0]), float64(b[1]-a[1]), float64(b[2]-a[2])
	vx, vy, vz := float64(c[0]-a[0]), float64(c[1]-a[1]), float64(c[2]-a[2])
	cx := uy*vz - uz*vy
	cy := uz*vx - ux*vz
	cz := ux*vy - uy*vx
	length = math.Sqrt(cx*cx + cy*cy + cz*cz)
	if length <= 1e-8 {
		return 0, 0, 0, 0
	}
	return cx / length, cy / length, cz / length, length
}
