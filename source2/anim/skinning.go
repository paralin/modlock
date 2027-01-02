// Package anim decodes Source 2 .vmdl_c skinning metadata, .vnmskel_c
// skeletons, .vnmclip_c AnimGraph2 clips, cloth bone rebinding, recursive
// RERL .vnmgraph_c clip discovery, and material visibility helpers.
package anim

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/pkg/errors"
)

// AnimGraph2Ref names one AnimGraph2 reference stored on a .vmdl_c resource.
type AnimGraph2Ref struct {
	// Identifier is m_sIdentifier (empty for the primary .vnmgraph).
	Identifier string
	// Graph is m_hGraph (resource path to .vnmgraph).
	Graph string
}

// ModelSkeleton holds the bind-pose bone hierarchy from .vmdl_c m_modelSkeleton.
type ModelSkeleton struct {
	// BoneNames is m_boneName.
	BoneNames []string
	// Parents is m_nParent (-1 for root bones).
	Parents []int
	// PosParent is m_bonePosParent (bind-pose local translations).
	PosParent [][3]float32
	// RotParent is m_boneRotParent (bind-pose local quaternions [x, y, z, w]).
	RotParent [][4]float32
}

// ModelSkinning holds skinning and animation references extracted from a
// .vmdl_c DATA KV3 block.
type ModelSkinning struct {
	// RemappingTable is m_remappingTable mapping vertex BLENDINDICES to bone indices.
	RemappingTable []uint16
	// RemappingTableStarts is m_remappingTableStarts (per-mesh base offset).
	RemappingTableStarts []int
	// Skeleton is m_modelSkeleton.
	Skeleton ModelSkeleton
	// NmSkeletonRefs is m_vecNmSkeletonRefs (.vnmskel paths).
	NmSkeletonRefs []string
	// AnimGraph2Refs is m_animGraph2Refs (.vnmgraph references).
	AnimGraph2Refs []AnimGraph2Ref
}

// ParseModelSkinning extracts skinning metadata from a decoded .vmdl_c DATA KV3 object.
func ParseModelSkinning(data map[string]any) *ModelSkinning {
	out := &ModelSkinning{}
	if data == nil {
		return out
	}

	// Remapping table and per-mesh starts.
	for _, v := range kv3.List(data["m_remappingTable"]) {
		out.RemappingTable = append(out.RemappingTable, uint16(kv3.Number(v)))
	}
	for _, v := range kv3.List(data["m_remappingTableStarts"]) {
		out.RemappingTableStarts = append(out.RemappingTableStarts, int(kv3.Number(v)))
	}

	// Bind-pose model skeleton.
	if skel, ok := data["m_modelSkeleton"].(map[string]any); ok {
		for _, v := range kv3.List(skel["m_boneName"]) {
			s, _ := v.(string)
			out.Skeleton.BoneNames = append(out.Skeleton.BoneNames, s)
		}
		for _, v := range kv3.List(skel["m_nParent"]) {
			out.Skeleton.Parents = append(out.Skeleton.Parents, int(kv3.Number(v)))
		}
		for _, v := range kv3.List(skel["m_bonePosParent"]) {
			vec := kv3.List(v)
			if len(vec) >= 3 {
				out.Skeleton.PosParent = append(out.Skeleton.PosParent, [3]float32{
					float32(kv3.Number(vec[0])),
					float32(kv3.Number(vec[1])),
					float32(kv3.Number(vec[2])),
				})
			}
		}
		for _, v := range kv3.List(skel["m_boneRotParent"]) {
			q := kv3.List(v)
			if len(q) >= 4 {
				out.Skeleton.RotParent = append(out.Skeleton.RotParent, [4]float32{
					float32(kv3.Number(q[0])),
					float32(kv3.Number(q[1])),
					float32(kv3.Number(q[2])),
					float32(kv3.Number(q[3])),
				})
			}
		}
	}

	// Skeleton and AnimGraph2 references.
	for _, v := range kv3.List(data["m_vecNmSkeletonRefs"]) {
		if s, ok := v.(string); ok && s != "" {
			out.NmSkeletonRefs = append(out.NmSkeletonRefs, s)
		}
	}
	for _, v := range kv3.List(data["m_animGraph2Refs"]) {
		entry, ok := v.(map[string]any)
		if !ok {
			continue
		}
		id, _ := entry["m_sIdentifier"].(string)
		graph, _ := entry["m_hGraph"].(string)
		if graph != "" {
			out.AnimGraph2Refs = append(out.AnimGraph2Refs, AnimGraph2Ref{Identifier: id, Graph: graph})
		}
	}
	return out
}

// DecodeBlendIndices decodes vertex BLENDINDICES for Source 2 DXGI formats:
// 30 (4x u8), 14 (4x u16), 12 (8x u16), and 4 (8x u16).
func DecodeBlendIndices(format int, raw []byte) ([]uint16, error) {
	switch format {
	case 30:
		if len(raw) < 4 {
			return nil, errors.New("anim: truncated format 30 blend indices")
		}
		return []uint16{uint16(raw[0]), uint16(raw[1]), uint16(raw[2]), uint16(raw[3])}, nil
	case 14:
		if len(raw) < 8 {
			return nil, errors.New("anim: truncated format 14 blend indices")
		}
		return []uint16{
			binary.LittleEndian.Uint16(raw[0:2]),
			binary.LittleEndian.Uint16(raw[2:4]),
			binary.LittleEndian.Uint16(raw[4:6]),
			binary.LittleEndian.Uint16(raw[6:8]),
		}, nil
	case 12, 4:
		if len(raw) < 16 {
			return nil, errors.Errorf("anim: truncated format %d blend indices", format)
		}
		out := make([]uint16, 8)
		for i := range 8 {
			out[i] = binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
		}
		return out, nil
	default:
		return nil, errors.Errorf("anim: unsupported BLENDINDICES DXGI format %d", format)
	}
}

// DecodeTop4Skinning decodes BLENDWEIGHT[S] for DXGI formats 28 (4x u8) and
// 11 (8x u8), pairs them with indices, keeps the top 4 weights, and
// renormalizes the kept weights so they sum to 255.
func DecodeTop4Skinning(weightFormat int, rawWeights []byte, indices []uint16) ([4]uint16, [4]uint8, error) {
	var count int
	switch weightFormat {
	case 28:
		count = 4
	case 11:
		count = 8
	default:
		return [4]uint16{}, [4]uint8{}, errors.Errorf("anim: unsupported BLENDWEIGHT DXGI format %d", weightFormat)
	}
	if len(rawWeights) < count || len(indices) < count {
		return [4]uint16{}, [4]uint8{}, errors.New("anim: truncated blend weights or indices")
	}

	type pair struct {
		idx uint16
		w   uint8
	}
	pairs := make([]pair, count)
	for i := range count {
		pairs[i] = pair{idx: indices[i], w: rawWeights[i]}
	}
	// Sort descending by weight, keeping stable order on ties.
	slices.SortStableFunc(pairs, func(a, b pair) int {
		if a.w > b.w {
			return -1
		}
		if a.w < b.w {
			return 1
		}
		return 0
	})

	var outIdx [4]uint16
	var outW [4]uint8
	sum := 0
	for i := range 4 {
		outIdx[i] = pairs[i].idx
		outW[i] = pairs[i].w
		sum += int(pairs[i].w)
	}
	if sum == 0 {
		outW[0] = 255
		return outIdx, outW, nil
	}
	if sum != 255 {
		scaledSum := 0
		for i := range 4 {
			w := int(math.Round(float64(outW[i]) * 255.0 / float64(sum)))
			if w > 255 {
				w = 255
			}
			outW[i] = uint8(w)
			scaledSum += w
		}
		// Absorb any ±1 rounding residual on the largest weight.
		diff := 255 - scaledSum
		outW[0] = uint8(max(0, min(255, int(outW[0])+diff)))
	}
	return outIdx, outW, nil
}

// bodyBonePrefixes lists the valid target prefixes for cloth bone rebinding.
var bodyBonePrefixes = []string{
	"pelvis", "spine_", "neck_", "head", "clavicle_", "arm_", "leg_",
}

// isBodyBone reports whether a bone name is a valid cloth-rebinding target.
func isBodyBone(name string) bool {
	upper := strings.ToUpper(name)
	if strings.Contains(upper, "IKTARGET") || strings.Contains(upper, "OFFSET") {
		return false
	}
	lower := strings.ToLower(name)
	for _, p := range bodyBonePrefixes {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	return false
}

// BindPoseWorldPositions computes bind-pose world positions for every bone in skel.
func (skel *ModelSkeleton) BindPoseWorldPositions() [][3]float32 {
	n := len(skel.BoneNames)
	worldPos := make([][3]float32, n)
	worldRot := make([][4]float32, n)
	for i := range n {
		localPos := [3]float32{}
		if i < len(skel.PosParent) {
			localPos = skel.PosParent[i]
		}
		localRot := [4]float32{0, 0, 0, 1}
		if i < len(skel.RotParent) {
			localRot = skel.RotParent[i]
		}
		parent := -1
		if i < len(skel.Parents) {
			parent = skel.Parents[i]
		}
		if parent >= 0 && parent < i {
			rp := rotateVecByQuat(localPos, worldRot[parent])
			worldPos[i] = [3]float32{
				worldPos[parent][0] + rp[0],
				worldPos[parent][1] + rp[1],
				worldPos[parent][2] + rp[2],
			}
			worldRot[i] = mulQuat(worldRot[parent], localRot)
		} else {
			worldPos[i] = localPos
			worldRot[i] = localRot
		}
	}
	return worldPos
}

// RebindClothBones returns a copy of skel.Parents where unparented or root
// cloth/physics bones absent from animatedBones are rebound in bind pose to
// the nearest Euclidean animated body bone (matching pelvis/spine_/neck_/head/
// clavicle_/arm_/leg_ and excluding IKTARGET/OFFSET).
func RebindClothBones(skel *ModelSkeleton, animatedBones []string) []int {
	n := len(skel.BoneNames)
	parents := make([]int, n)
	for i := range n {
		if i < len(skel.Parents) {
			parents[i] = skel.Parents[i]
		} else {
			parents[i] = -1
		}
	}
	animated := make(map[string]bool, len(animatedBones))
	for _, name := range animatedBones {
		animated[name] = true
	}

	// Collect candidate animated body bone indices and compute bind-pose positions.
	worldPos := skel.BindPoseWorldPositions()
	var bodyBones []int
	for i, name := range skel.BoneNames {
		if animated[name] && isBodyBone(name) {
			bodyBones = append(bodyBones, i)
		}
	}
	if len(bodyBones) == 0 {
		return parents
	}

	// Determine which bones already have an animated bone in their ancestor chain.
	hasAnimatedAncestor := make([]bool, n)
	for i := range n {
		if animated[skel.BoneNames[i]] {
			hasAnimatedAncestor[i] = true
			continue
		}
		for p := parents[i]; p >= 0 && p < n; p = parents[p] {
			if animated[skel.BoneNames[p]] {
				hasAnimatedAncestor[i] = true
				break
			}
		}
	}

	// Rebind only root/unparented cloth bones (whose parent is -1 or also lacks
	// an animated ancestor) so child cloth bones follow their rebound root.
	for i := range n {
		if hasAnimatedAncestor[i] {
			continue
		}
		parent := parents[i]
		if parent >= 0 && parent < n && !hasAnimatedAncestor[parent] {
			continue
		}
		best := -1
		bestDistSq := float32(math.MaxFloat32)
		pi := worldPos[i]
		for _, b := range bodyBones {
			pb := worldPos[b]
			dx, dy, dz := pi[0]-pb[0], pi[1]-pb[1], pi[2]-pb[2]
			d2 := dx*dx + dy*dy + dz*dz
			if d2 < bestDistSq {
				bestDistSq = d2
				best = b
			}
		}
		if best >= 0 {
			parents[i] = best
		}
	}
	return parents
}

// KeepTranslucentMaterial reports whether a material draw with F_TRANSLUCENT
// or F_ADDITIVE_BLEND should be kept. Standard heroes and units skip them,
// while Patrons (npc_boss_tier3) preserve them.
func KeepTranslucentMaterial(unitClass string, translucent, additive bool) bool {
	if !translucent && !additive {
		return true
	}
	return unitClass == "npc_boss_tier3"
}

// ApplyColorTint1 reports whether g_vColorTint1 should be multiplied globally
// onto albedo. When g_bMaskColorTint1 is non-zero, the tint is mask-driven.
func ApplyColorTint1(maskColorTint1 int64) bool {
	return maskColorTint1 == 0
}

// rotateVecByQuat rotates vector v by unit quaternion q ([x, y, z, w]).
func rotateVecByQuat(v [3]float32, q [4]float32) [3]float32 {
	qx, qy, qz, qw := q[0], q[1], q[2], q[3]
	tx := 2 * (qy*v[2] - qz*v[1])
	ty := 2 * (qz*v[0] - qx*v[2])
	tz := 2 * (qx*v[1] - qy*v[0])
	return [3]float32{
		v[0] + qw*tx + (qy*tz - qz*ty),
		v[1] + qw*ty + (qz*tx - qx*tz),
		v[2] + qw*tz + (qx*ty - qy*tx),
	}
}

// mulQuat multiplies two quaternions a * b in [x, y, z, w] order.
func mulQuat(a, b [4]float32) [4]float32 {
	return [4]float32{
		a[3]*b[0] + a[0]*b[3] + a[1]*b[2] - a[2]*b[1],
		a[3]*b[1] - a[0]*b[2] + a[1]*b[3] + a[2]*b[0],
		a[3]*b[2] + a[0]*b[1] - a[1]*b[0] + a[2]*b[3],
		a[3]*b[3] - a[0]*b[0] - a[1]*b[1] - a[2]*b[2],
	}
}
