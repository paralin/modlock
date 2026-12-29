package lightbake

import "math"

// bvhNode is one node of the binary bounding volume hierarchy the compute-only
// shaders traverse. When Count is positive, it is a leaf covering Count
// triangles starting at First; otherwise First is the left child and First+1
// is the right child.
type bvhNode struct {
	Min   vec3
	First uint32
	Max   vec3
	Count uint32
}

// bvhTri is one triangle laid out for Möller-Trumbore intersection.
type bvhTri struct {
	V0    vec3
	E1    vec3
	E2    vec3
	Index uint32
}

// bvhBox is an axis-aligned bounding box.
type bvhBox struct {
	low, high vec3
}

func emptyBox() bvhBox {
	return bvhBox{
		low:  vec3{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32},
		high: vec3{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32},
	}
}

func (b *bvhBox) growPoint(p vec3) {
	for a := range 3 {
		if p[a] < b.low[a] {
			b.low[a] = p[a]
		}
		if p[a] > b.high[a] {
			b.high[a] = p[a]
		}
	}
}

func (b *bvhBox) growBox(o bvhBox) {
	for a := range 3 {
		if o.low[a] < b.low[a] {
			b.low[a] = o.low[a]
		}
		if o.high[a] > b.high[a] {
			b.high[a] = o.high[a]
		}
	}
}

func (b bvhBox) area() float32 {
	dx, dy, dz := b.high[0]-b.low[0], b.high[1]-b.low[1], b.high[2]-b.low[2]
	if dx < 0 || dy < 0 || dz < 0 {
		return 0
	}
	return dx*dy + dy*dz + dz*dx
}

// buildBVH builds a binned surface-area-heuristic BVH2 over triangles for
// GPUs without hardware ray queries.
func buildBVH(triangles []triangle) ([]bvhNode, []bvhTri) {
	n := len(triangles)
	if n == 0 {
		return []bvhNode{{}}, []bvhTri{{}}
	}

	// Precompute each triangle's bounds and centroid.
	type item struct {
		box      bvhBox
		centroid vec3
		index    uint32
	}
	items := make([]item, n)
	parallel(n, 4096, func(from, to int) {
		for i := from; i < to; i++ {
			p := triangles[i].Position
			box := emptyBox()
			box.growPoint(p[0])
			box.growPoint(p[1])
			box.growPoint(p[2])
			items[i] = item{
				box: box,
				centroid: vec3{
					(p[0][0] + p[1][0] + p[2][0]) / 3,
					(p[0][1] + p[1][1] + p[2][1]) / 3,
					(p[0][2] + p[1][2] + p[2][2]) / 3,
				},
				index: uint32(i),
			}
		}
	})

	// Build nodes into a flat slice, keeping depth below the GPU stack size.
	const (
		bins     = 8
		leafSize = 4
		maxDepth = 56
	)
	nodes := make([]bvhNode, 1, min(2*n, n+1))
	var split func(nodeIdx, first, count, depth int)
	split = func(nodeIdx, first, count, depth int) {
		bounds := emptyBox()
		centroids := emptyBox()
		for i := first; i < first+count; i++ {
			bounds.growBox(items[i].box)
			centroids.growPoint(items[i].centroid)
		}
		nodes[nodeIdx].Min, nodes[nodeIdx].Max = bounds.low, bounds.high
		if count <= leafSize || depth >= maxDepth {
			nodes[nodeIdx].First = uint32(first)
			nodes[nodeIdx].Count = uint32(count)
			return
		}

		// Evaluate binned SAH splits on all three axes.
		parentArea := bounds.area()
		bestCost := float32(count) // leaf cost
		bestAxis := -1
		bestSplit := float32(0)
		for axis := range 3 {
			span := centroids.high[axis] - centroids.low[axis]
			if span < 1e-6 {
				continue
			}
			var binBox [bins]bvhBox
			var binCount [bins]int
			for b := range bins {
				binBox[b] = emptyBox()
			}
			scale := float32(bins) / span
			for i := first; i < first+count; i++ {
				b := min(int((items[i].centroid[axis]-centroids.low[axis])*scale), bins-1)
				binCount[b]++
				binBox[b].growBox(items[i].box)
			}

			// Prefix and suffix areas across the bins.
			var leftArea, rightArea [bins - 1]float32
			var leftCount, rightCount [bins - 1]int
			lb, rb := emptyBox(), emptyBox()
			lc, rc := 0, 0
			for b := range bins - 1 {
				lc += binCount[b]
				lb.growBox(binBox[b])
				leftCount[b], leftArea[b] = lc, lb.area()

				r := bins - 1 - b
				rc += binCount[r]
				rb.growBox(binBox[r])
				rightCount[r-1], rightArea[r-1] = rc, rb.area()
			}
			for b := range bins - 1 {
				if leftCount[b] == 0 || rightCount[b] == 0 {
					continue
				}
				cost := 0.5 + (float32(leftCount[b])*leftArea[b]+float32(rightCount[b])*rightArea[b])/max(parentArea, 1e-9)
				if cost < bestCost {
					bestCost = cost
					bestAxis = axis
					bestSplit = centroids.low[axis] + float32(b+1)*span/float32(bins)
				}
			}
		}

		// Partition around the winning split, or stop as a leaf when nothing
		// improves on one.
		if bestAxis < 0 {
			nodes[nodeIdx].First = uint32(first)
			nodes[nodeIdx].Count = uint32(count)
			return
		}
		mid := first
		for i := first; i < first+count; i++ {
			if items[i].centroid[bestAxis] < bestSplit {
				items[mid], items[i] = items[i], items[mid]
				mid++
			}
		}
		if mid == first || mid == first+count {
			mid = first + count/2
		}

		leftIdx := len(nodes)
		nodes = append(nodes, bvhNode{}, bvhNode{})
		nodes[nodeIdx].First = uint32(leftIdx)
		nodes[nodeIdx].Count = 0
		split(leftIdx, first, mid-first, depth+1)
		split(leftIdx+1, mid, first+count-mid, depth+1)
	}
	split(0, 0, n, 0)

	// Pack triangles in leaf order for cache-friendly GPU traversal.
	tris := make([]bvhTri, n)
	parallel(n, 4096, func(from, to int) {
		for i := from; i < to; i++ {
			idx := items[i].index
			p := triangles[idx].Position
			tris[i] = bvhTri{
				V0:    p[0],
				E1:    sub(p[1], p[0]),
				E2:    sub(p[2], p[0]),
				Index: idx,
			}
		}
	})
	return nodes, tris
}
