package scenery

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
)

const (
	// MinComponentDiagonal discards disconnected scenery pieces smaller than 72 units.
	MinComponentDiagonal = 72.0
	// BorderQuadricWeight penalizes boundary-edge distortion during QEM simplification.
	BorderQuadricWeight = 10.0
	// minNormalDot rejects collapses that invert or sharply fold an incident triangle.
	minNormalDot = 0.2
	// parallelTriThreshold avoids worker-pool overhead on small meshes.
	parallelTriThreshold = 2048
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
	v := q[0]*x*x + 2*q[1]*x*y + 2*q[2]*x*z + 2*q[3]*x +
		q[4]*y*y + 2*q[5]*y*z + 2*q[6]*y +
		q[7]*z*z + 2*q[8]*z + q[9]
	if v < 0 {
		return 0
	}
	return v
}

// AdaptiveErrorBound returns clamp(partDiag * 0.025, 1.0, 6.0).
func AdaptiveErrorBound(partDiag float64) float64 {
	return min(6.0, max(1.0, partDiag*0.025))
}

// SimplifyOptions configures scenery mesh welding, small-component culling,
// and iterative quadric error simplification. Zero-valued numeric fields use
// the package defaults.
type SimplifyOptions struct {
	// WeldGrid is the vertex welding grid spacing in world units.
	// Values <= 0 default to 1.0.
	WeldGrid float64
	// MinComponentDiagonal discards disconnected components whose bounding
	// diagonal is smaller than this threshold. Zero defaults to
	// MinComponentDiagonal (72.0); negative values disable component culling.
	MinComponentDiagonal float64
	// ErrorScale multiplies each component's bounding diagonal to form the
	// adaptive QEM error bound. Values <= 0 default to 0.025.
	ErrorScale float64
	// MinError is the minimum QEM error bound in world units. Values <= 0
	// default to 1.0 (clamped to MaxError when MaxError is smaller).
	MinError float64
	// MaxError is the maximum QEM error bound in world units. Values <= 0
	// default to 6.0.
	MaxError float64
	// BorderQuadricWeight penalizes boundary-edge distortion during QEM.
	// Values <= 0 default to BorderQuadricWeight (10.0).
	BorderQuadricWeight float64
	// SkipQEM skips iterative edge collapse after welding and component culling.
	SkipQEM bool
}

type resolvedSimplifyOptions struct {
	weldGrid            float64
	minDiag             float64
	errorScale          float64
	minError            float64
	maxError            float64
	borderQuadricWeight float64
	skipQEM             bool
}

func resolveSimplifyOptions(opts SimplifyOptions) resolvedSimplifyOptions {
	weldGrid := opts.WeldGrid
	if weldGrid <= 0 {
		weldGrid = 1.0
	}
	minDiag := opts.MinComponentDiagonal
	if minDiag == 0 {
		minDiag = MinComponentDiagonal
	} else if minDiag < 0 {
		minDiag = 0
	}
	errorScale := opts.ErrorScale
	if errorScale <= 0 {
		errorScale = 0.025
	}
	maxErr := opts.MaxError
	if maxErr <= 0 {
		maxErr = 6.0
	}
	minErr := opts.MinError
	if minErr <= 0 {
		minErr = min(1.0, maxErr)
	} else if minErr > maxErr {
		minErr = maxErr
	}
	borderWeight := opts.BorderQuadricWeight
	if borderWeight <= 0 {
		borderWeight = BorderQuadricWeight
	}
	return resolvedSimplifyOptions{
		weldGrid:            weldGrid,
		minDiag:             minDiag,
		errorScale:          errorScale,
		minError:            minErr,
		maxError:            maxErr,
		borderQuadricWeight: borderWeight,
		skipQEM:             opts.SkipQEM,
	}
}

func (o resolvedSimplifyOptions) errorBound(partDiag float64) float64 {
	return min(o.maxError, max(o.minError, partDiag*o.errorScale))
}

type sceneryComponent struct {
	positions [][3]float32
	colors    [][3]float32
	tris      [][3]int
	diag      float64
}

// SimplifySceneryMesh welds vertices on a 1-unit grid, discards disconnected
// components with bounding diagonal under 72 units, and runs iterative
// lowest-cost-first position-preserving quadric error simplification with
// adaptive geometric error bound clamp(part_diag * 0.025, 1.0, 6.0) and
// border weight 10.0.
func SimplifySceneryMesh(in Mesh) Mesh {
	return SimplifySceneryMeshWithOptions(in, SimplifyOptions{})
}

// SimplifySceneryMeshWithOptions runs scenery vertex welding, connected
// component culling, and optional iterative QEM simplification using opts.
func SimplifySceneryMeshWithOptions(in Mesh, opts SimplifyOptions) Mesh {
	if len(in.Positions) == 0 || len(in.Indices) < 3 {
		return Mesh{}
	}
	cfg := resolveSimplifyOptions(opts)

	// Step 1: grid weld, averaging colors of welded vertices.
	welded := weldMesh(in, cfg.weldGrid)
	if len(welded.Indices) < 3 {
		return Mesh{}
	}

	// Step 2: find connected components and discard pieces below minDiag.
	comps, totalTris := extractComponents(welded, cfg.minDiag)
	if len(comps) == 0 {
		return Mesh{}
	}

	// Step 3: simplify each component independently with iterative min-heap QEM,
	// or emit the welded components directly when SkipQEM is set.
	results := make([]Mesh, len(comps))
	if cfg.skipQEM {
		for i := range comps {
			results[i] = componentToMesh(&comps[i])
		}
	} else {
		workers := runtime.NumCPU()
		if len(comps) <= 1 || totalTris < parallelTriThreshold || workers <= 1 {
			for i := range comps {
				results[i] = simplifyComponent(&comps[i], cfg)
			}
		} else {
			if workers > len(comps) {
				workers = len(comps)
			}
			var next atomic.Int64
			var wg sync.WaitGroup
			wg.Add(workers)
			for range workers {
				go func() {
					defer wg.Done()
					for {
						idx := int(next.Add(1) - 1)
						if idx >= len(comps) {
							return
						}
						results[idx] = simplifyComponent(&comps[idx], cfg)
					}
				}()
			}
			wg.Wait()
		}
	}

	// Merge simplified components in deterministic order.
	hasColors := len(welded.Colors) == len(welded.Positions)
	var totalVerts, totalIdx int
	for i := range results {
		totalVerts += len(results[i].Positions)
		totalIdx += len(results[i].Indices)
	}
	if totalIdx == 0 {
		return Mesh{}
	}
	out := Mesh{
		Positions: make([][3]float32, 0, totalVerts),
		Indices:   make([]uint32, 0, totalIdx),
	}
	if hasColors {
		out.Colors = make([][3]float32, 0, totalVerts)
	}
	for i := range results {
		r := &results[i]
		if len(r.Indices) == 0 {
			continue
		}
		base := uint32(len(out.Positions))
		out.Positions = append(out.Positions, r.Positions...)
		if hasColors {
			out.Colors = append(out.Colors, r.Colors...)
		}
		for _, idx := range r.Indices {
			out.Indices = append(out.Indices, base+idx)
		}
	}
	return out
}

// extractComponents partitions welded triangles into connected components,
// dropping components with bounding-box diagonal below minDiag.
func extractComponents(welded Mesh, minDiag float64) ([]sceneryComponent, int) {
	nVerts := len(welded.Positions)
	parent := make([]int, nVerts)
	for i := range nVerts {
		parent[i] = i
	}
	find := func(x int) int {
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
	}
	compBounds := make(map[int]*aabb)
	for i, p := range welded.Positions {
		r := find(i)
		b := compBounds[r]
		if b == nil {
			compBounds[r] = &aabb{
				minP: [3]float64{float64(p[0]), float64(p[1]), float64(p[2])},
				maxP: [3]float64{float64(p[0]), float64(p[1]), float64(p[2])},
			}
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

	hasColors := len(welded.Colors) == len(welded.Positions)
	rootToComp := make(map[int]int)
	vertRemap := make([]int, nVerts)
	for i := range vertRemap {
		vertRemap[i] = -1
	}

	var comps []sceneryComponent
	totalTris := 0
	for t := 0; t+2 < len(welded.Indices); t += 3 {
		a, b, c := int(welded.Indices[t]), int(welded.Indices[t+1]), int(welded.Indices[t+2])
		r := find(a)
		diag := compDiag[r]
		if diag < minDiag {
			continue
		}
		ci, ok := rootToComp[r]
		if !ok {
			ci = len(comps)
			rootToComp[r] = ci
			comps = append(comps, sceneryComponent{diag: diag})
		}
		comp := &comps[ci]
		var tri [3]int
		raw := [3]int{a, b, c}
		for k, gv := range raw {
			lv := vertRemap[gv]
			if lv < 0 {
				lv = len(comp.positions)
				vertRemap[gv] = lv
				comp.positions = append(comp.positions, welded.Positions[gv])
				if hasColors {
					comp.colors = append(comp.colors, welded.Colors[gv])
				}
			}
			tri[k] = lv
		}
		comp.tris = append(comp.tris, tri)
		totalTris++
	}
	return comps, totalTris
}

// collapseCand is one candidate edge collapse in the QEM priority queue.
type collapseCand struct {
	cost      float64
	keep      int
	remove    int
	verKeep   uint32
	verRemove uint32
}

func (a collapseCand) less(b collapseCand) bool {
	if a.cost != b.cost {
		return a.cost < b.cost
	}
	if a.keep != b.keep {
		return a.keep < b.keep
	}
	return a.remove < b.remove
}

type collapseHeap []collapseCand

func (h *collapseHeap) push(c collapseCand) {
	s := append(*h, c)
	i := len(s) - 1
	for i > 0 {
		p := (i - 1) >> 1
		if !s[i].less(s[p]) {
			break
		}
		s[i], s[p] = s[p], s[i]
		i = p
	}
	*h = s
}

func (h *collapseHeap) pop() collapseCand {
	s := *h
	top := s[0]
	last := len(s) - 1
	s[0] = s[last]
	s = s[:last]
	i := 0
	for {
		l := 2*i + 1
		if l >= len(s) {
			break
		}
		best := l
		if r := l + 1; r < len(s) && s[r].less(s[l]) {
			best = r
		}
		if !s[best].less(s[i]) {
			break
		}
		s[i], s[best] = s[best], s[i]
		i = best
	}
	*h = s
	return top
}

func edgeKeyU64(a, b int) uint64 {
	if a > b {
		a, b = b, a
	}
	return (uint64(uint32(a)) << 32) | uint64(uint32(b))
}

func componentToMesh(comp *sceneryComponent) Mesh {
	if len(comp.positions) == 0 || len(comp.tris) == 0 {
		return Mesh{}
	}
	out := Mesh{
		Positions: comp.positions,
		Colors:    comp.colors,
		Indices:   make([]uint32, 0, len(comp.tris)*3),
	}
	for _, t := range comp.tris {
		if t[0] == t[1] || t[1] == t[2] || t[2] == t[0] {
			continue
		}
		out.Indices = append(out.Indices, uint32(t[0]), uint32(t[1]), uint32(t[2]))
	}
	return out
}

func simplifyComponent(comp *sceneryComponent, cfg resolvedSimplifyOptions) Mesh {
	nV := len(comp.positions)
	nT := len(comp.tris)
	if nV == 0 || nT == 0 {
		return Mesh{}
	}

	maxErr := cfg.errorBound(comp.diag)
	maxCost := maxErr * maxErr

	pos := comp.positions
	triVerts := comp.tris
	triAlive := make([]bool, nT)
	quadrics := make([]symQuadric, nV)
	borderQ := make([]symQuadric, nV)
	planeCnt := make([]float64, nV)
	vertDeg := make([]int, nV)

	type edgeInfo struct {
		count int
		tri   int
	}
	edges := make(map[uint64]edgeInfo, nT*2)

	for ti := range nT {
		tri := triVerts[ti]
		nx, ny, nz, length := triNormal(pos[tri[0]], pos[tri[1]], pos[tri[2]])
		if length <= 1e-8 {
			continue
		}
		triAlive[ti] = true
		d := -(nx*float64(pos[tri[0]][0]) + ny*float64(pos[tri[0]][1]) + nz*float64(pos[tri[0]][2]))
		quadrics[tri[0]].addPlane(nx, ny, nz, d, 1.0)
		quadrics[tri[1]].addPlane(nx, ny, nz, d, 1.0)
		quadrics[tri[2]].addPlane(nx, ny, nz, d, 1.0)
		planeCnt[tri[0]]++
		planeCnt[tri[1]]++
		planeCnt[tri[2]]++
		vertDeg[tri[0]]++
		vertDeg[tri[1]]++
		vertDeg[tri[2]]++
		for e := range 3 {
			u, v := tri[e], tri[(e+1)%3]
			k := edgeKeyU64(u, v)
			info := edges[k]
			info.count++
			info.tri = ti
			edges[k] = info
		}
	}

	// Build per-vertex incident triangle lists.
	vertTris := make([][]int, nV)
	for v := range nV {
		if vertDeg[v] > 0 {
			vertTris[v] = make([]int, 0, vertDeg[v])
		}
	}
	for ti := range nT {
		if !triAlive[ti] {
			continue
		}
		tri := triVerts[ti]
		vertTris[tri[0]] = append(vertTris[tri[0]], ti)
		vertTris[tri[1]] = append(vertTris[tri[1]], ti)
		vertTris[tri[2]] = append(vertTris[tri[2]], ti)
	}

	// Add border-edge penalty planes weighted by BorderQuadricWeight (10.0).
	for k, info := range edges {
		if info.count != 1 {
			continue
		}
		tri := triVerts[info.tri]
		nx, ny, nz, length := triNormal(pos[tri[0]], pos[tri[1]], pos[tri[2]])
		if length <= 1e-8 {
			continue
		}
		u := int(k >> 32)
		v := int(uint32(k))
		pu, pv := pos[u], pos[v]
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
		borderQ[u].addPlane(bx, by, bz, bd, cfg.borderQuadricWeight)
		borderQ[v].addPlane(bx, by, bz, bd, cfg.borderQuadricWeight)
	}

	alive := make([]bool, nV)
	for v := range nV {
		alive[v] = vertDeg[v] > 0
	}
	ver := make([]uint32, nV)

	evalEdge := func(u, v int) (keep, remove int, cost float64, ok bool) {
		comb := quadrics[u]
		comb.add(quadrics[v])
		combB := borderQ[u]
		combB.add(borderQ[v])
		invN := 1.0 / max(1.0, planeCnt[u]+planeCnt[v])
		costU := comb.eval(pos[u])*invN + combB.eval(pos[u])
		costV := comb.eval(pos[v])*invN + combB.eval(pos[v])
		if costU < costV || (costU == costV && u < v) {
			keep, remove, cost = u, v, costU
		} else {
			keep, remove, cost = v, u, costV
		}
		return keep, remove, cost, cost <= maxCost
	}

	// Populate min-heap with all initial edges within the error bound.
	heap := make(collapseHeap, 0, len(edges))
	for k := range edges {
		u := int(k >> 32)
		v := int(uint32(k))
		if keep, remove, cost, ok := evalEdge(u, v); ok {
			heap.push(collapseCand{
				cost:      cost,
				keep:      keep,
				remove:    remove,
				verKeep:   0,
				verRemove: 0,
			})
		}
	}

	// Iteratively collapse lowest-cost valid edges and re-score affected neighbors.
	seenStamp := make([]uint32, nV)
	var curStamp uint32

	for len(heap) > 0 {
		cand := heap.pop()
		keep, remove := cand.keep, cand.remove
		if !alive[keep] || !alive[remove] || ver[keep] != cand.verKeep || ver[remove] != cand.verRemove {
			continue
		}

		// Guard against face flips / normal inversions on incident triangles.
		if wouldFlipFace(keep, remove, pos, triVerts, triAlive, vertTris[remove]) {
			// Check whether collapsing in the reverse direction is valid and within budget.
			comb := quadrics[keep]
			comb.add(quadrics[remove])
			combB := borderQ[keep]
			combB.add(borderQ[remove])
			invN := 1.0 / max(1.0, planeCnt[keep]+planeCnt[remove])
			revCost := comb.eval(pos[remove])*invN + combB.eval(pos[remove])
			if revCost > maxCost || wouldFlipFace(remove, keep, pos, triVerts, triAlive, vertTris[keep]) {
				continue
			}
			keep, remove = remove, keep
		}

		// Commit collapse: remove -> keep.
		alive[remove] = false
		quadrics[keep].add(quadrics[remove])
		borderQ[keep].add(borderQ[remove])
		planeCnt[keep] += planeCnt[remove]
		ver[keep]++

		for _, ti := range vertTris[remove] {
			if !triAlive[ti] {
				continue
			}
			t := triVerts[ti]
			if t[0] == keep || t[1] == keep || t[2] == keep {
				triAlive[ti] = false
				continue
			}
			if t[0] == remove {
				t[0] = keep
			} else if t[1] == remove {
				t[1] = keep
			} else if t[2] == remove {
				t[2] = keep
			}
			triVerts[ti] = t
			vertTris[keep] = append(vertTris[keep], ti)
		}
		vertTris[remove] = nil

		// Compact vertTris[keep] to drop dead triangles and collect unique alive neighbors.
		curStamp++
		if curStamp == 0 {
			clear(seenStamp)
			curStamp = 1
		}
		seenStamp[keep] = curStamp

		dst := 0
		kTris := vertTris[keep]
		for _, ti := range kTris {
			if !triAlive[ti] {
				continue
			}
			kTris[dst] = ti
			dst++
			t := triVerts[ti]
			for c := range 3 {
				nb := t[c]
				if alive[nb] && seenStamp[nb] != curStamp {
					seenStamp[nb] = curStamp
					if nk, nr, ncost, ok := evalEdge(keep, nb); ok {
						heap.push(collapseCand{
							cost:      ncost,
							keep:      nk,
							remove:    nr,
							verKeep:   ver[nk],
							verRemove: ver[nr],
						})
					}
				}
			}
		}
		vertTris[keep] = kTris[:dst]
		if dst == 0 {
			alive[keep] = false
		}
	}

	// Compact surviving vertices and triangles.
	hasColors := len(comp.colors) == nV
	remap := make([]int32, nV)
	for i := range remap {
		remap[i] = -1
	}
	var out Mesh
	emitVert := func(v int) uint32 {
		if idx := remap[v]; idx >= 0 {
			return uint32(idx)
		}
		idx := uint32(len(out.Positions))
		remap[v] = int32(idx)
		out.Positions = append(out.Positions, pos[v])
		if hasColors {
			out.Colors = append(out.Colors, comp.colors[v])
		}
		return idx
	}
	for ti := range nT {
		if !triAlive[ti] {
			continue
		}
		t := triVerts[ti]
		if t[0] == t[1] || t[1] == t[2] || t[2] == t[0] {
			continue
		}
		out.Indices = append(out.Indices, emitVert(t[0]), emitVert(t[1]), emitVert(t[2]))
	}
	return out
}

// wouldFlipFace reports whether collapsing remove -> keep would invert or
// collapse to zero area any surviving triangle incident to remove.
func wouldFlipFace(
	keep, remove int,
	pos [][3]float32,
	triVerts [][3]int,
	triAlive []bool,
	incTris []int,
) bool {
	pKeep := pos[keep]
	for _, ti := range incTris {
		if !triAlive[ti] {
			continue
		}
		t := triVerts[ti]
		if t[0] == keep || t[1] == keep || t[2] == keep {
			continue
		}
		onx, ony, onz, olen := triNormal(pos[t[0]], pos[t[1]], pos[t[2]])
		if olen <= 1e-8 {
			continue
		}
		p0, p1, p2 := pos[t[0]], pos[t[1]], pos[t[2]]
		if t[0] == remove {
			p0 = pKeep
		} else if t[1] == remove {
			p1 = pKeep
		} else {
			p2 = pKeep
		}
		nnx, nny, nnz, nlen := triNormal(p0, p1, p2)
		if nlen <= 1e-8 {
			return true
		}
		if onx*nnx+ony*nny+onz*nnz < minNormalDot {
			return true
		}
	}
	return false
}

// weldMesh welds vertices on a uniform grid of spacing grid, averaging colors
// of merged vertices.
func weldMesh(in Mesh, grid float64) Mesh {
	type gridKey [3]int64
	invGrid := 1.0 / grid
	hasColors := len(in.Colors) == len(in.Positions)
	indexMap := make(map[gridKey]uint32, len(in.Positions))
	remap := make([]uint32, len(in.Positions))
	var out Mesh
	var colorCounts []int

	for i, p := range in.Positions {
		k := gridKey{
			int64(math.Round(float64(p[0]) * invGrid)),
			int64(math.Round(float64(p[1]) * invGrid)),
			int64(math.Round(float64(p[2]) * invGrid)),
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
