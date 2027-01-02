package anim

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/paralin/modlock/source2/kv3"
)

// TestBlendIndicesAndTop4Weights verifies DXGI formats 30/14/12/4 and 28/11
// top-4 weight selection with renormalization to 255.
func TestBlendIndicesAndTop4Weights(t *testing.T) {
	// Format 30 (4x u8).
	idx30, err := DecodeBlendIndices(30, []byte{1, 2, 3, 4})
	if err != nil || len(idx30) != 4 || idx30[3] != 4 {
		t.Fatalf("format 30: got %v (%v)", idx30, err)
	}
	// Format 12 (8x u16) paired with format 11 (8x u8 weights).
	rawIdx := make([]byte, 16)
	for i := range 8 {
		binary.LittleEndian.PutUint16(rawIdx[i*2:], uint16(10+i))
	}
	idx12, err := DecodeBlendIndices(12, rawIdx)
	if err != nil || len(idx12) != 8 {
		t.Fatalf("format 12: got %v (%v)", idx12, err)
	}
	rawW := []byte{10, 80, 5, 60, 2, 40, 20, 1}
	topIdx, topW, err := DecodeTop4Skinning(11, rawW, idx12)
	if err != nil {
		t.Fatal(err)
	}
	// Top 4 weights are 80 (bone 11), 60 (bone 13), 40 (bone 15), 20 (bone 16); sum=200 -> renormalized to 255.
	if topIdx != [4]uint16{11, 13, 15, 16} {
		t.Fatalf("top4 indices: got %v, want [11 13 15 16]", topIdx)
	}
	sum := int(topW[0]) + int(topW[1]) + int(topW[2]) + int(topW[3])
	if sum != 255 {
		t.Fatalf("top4 renormalized weight sum: got %d (%v), want 255", sum, topW)
	}
}

// TestSmallestThreeQuatAndClipSampling verifies 3x u16 smallest-three
// quaternion unpacking, range decompression, and Clip.SampleFrame.
func TestSmallestThreeQuatAndClipSampling(t *testing.T) {
	// Identity quaternion [0, 0, 0, 1]: slot=3 (w omitted), a=b=c=0 -> encoded value 16384 (or 16383).
	const mid = 16384
	first := uint16((1 << 15) | mid)
	second := uint16((1 << 15) | mid)
	third := uint16(mid)
	q := UnpackSmallestThreeQuat(first, second, third)
	if math.Abs(float64(q[3])-1.0) > 1e-3 || math.Abs(float64(q[0])) > 1e-3 {
		t.Fatalf("identity smallest-three quat: got %v", q)
	}

	// Build a 1-frame, 1-bone dynamic clip in KV3 format.
	words := make([]byte, 14) // 3 rot + 3 trans + 1 scale = 7 u16 words
	binary.LittleEndian.PutUint16(words[0:2], first)
	binary.LittleEndian.PutUint16(words[2:4], second)
	binary.LittleEndian.PutUint16(words[4:6], third)
	binary.LittleEndian.PutUint16(words[6:8], 65535) // X = 10 + 20 = 30
	binary.LittleEndian.PutUint16(words[8:10], 0)    // Y = -5
	binary.LittleEndian.PutUint16(words[10:12], 32768)
	binary.LittleEndian.PutUint16(words[12:14], 65535) // scale = 1.0 + 0.5 = 1.5

	clip := ParseClip(map[string]any{
		"m_flDuration":            1.25,
		"m_compressedPoseOffsets": []any{int64(0)},
		"m_compressedPoseData":    kv3.Blob{Size: len(words), Data: words},
		"m_trackCompressionSettings": []any{
			map[string]any{
				"m_translationRangeX":    map[string]any{"m_flRangeStart": 10.0, "m_flRangeLength": 20.0},
				"m_translationRangeY":    map[string]any{"m_flRangeStart": -5.0, "m_flRangeLength": 10.0},
				"m_translationRangeZ":    map[string]any{"m_flRangeStart": 0.0, "m_flRangeLength": 100.0},
				"m_scaleRange":           map[string]any{"m_flRangeStart": 1.0, "m_flRangeLength": 0.5},
				"m_bIsRotationStatic":    false,
				"m_bIsTranslationStatic": false,
				"m_bIsScaleStatic":       false,
			},
		},
	})
	pose, err := clip.SampleFrame(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pose) != 1 || math.Abs(float64(pose[0].Translation[0]-30.0)) > 1e-3 || math.Abs(float64(pose[0].Scale-1.5)) > 1e-3 {
		t.Fatalf("sampled pose: %+v", pose)
	}
}

// TestRebindClothBonesAndDiscovery verifies cloth bone rebinding (excluding
// IKTARGET/OFFSET), recursive RERL discovery, creep clips/ fallback, and
// Patron translucent preservation.
func TestRebindClothBonesAndDiscovery(t *testing.T) {
	skel := &ModelSkeleton{
		BoneNames: []string{"pelvis", "spine_1", "spine_1_IKTARGET", "coat_root", "coat_tip"},
		Parents:   []int{-1, 0, 1, -1, 3},
		PosParent: [][3]float32{
			{0, 0, 40},
			{0, 0, 20},  // world Z = 60
			{0, 0, 1},   // world Z = 61 (closer to coat_root, but IKTARGET must be excluded!)
			{0, 0, 62},  // unparented cloth root near spine_1
			{0, 0, -15}, // cloth child
		},
	}
	rebound := RebindClothBones(skel, []string{"pelvis", "spine_1", "spine_1_IKTARGET"})
	if rebound[3] != 1 {
		t.Fatalf("coat_root rebound parent: got %d, want 1 (spine_1)", rebound[3])
	}
	if rebound[4] != 3 {
		t.Fatalf("coat_tip parent changed: got %d, want 3 (coat_root)", rebound[4])
	}

	// Build a synthetic RERL block pointing to a child graph and a clip.
	makeRERL := func(paths ...string) []byte {
		tableOff := 8
		strStart := tableOff + len(paths)*16
		var strs []byte
		offsets := make([]int, len(paths))
		for i, p := range paths {
			offsets[i] = strStart + len(strs)
			strs = append(strs, p...)
			strs = append(strs, 0)
		}
		buf := make([]byte, strStart+len(strs))
		binary.LittleEndian.PutUint32(buf[0:4], uint32(tableOff))
		binary.LittleEndian.PutUint32(buf[4:8], uint32(len(paths)))
		for i, off := range offsets {
			entryPos := tableOff + i*16
			binary.LittleEndian.PutUint32(buf[entryPos+8:entryPos+12], uint32(off-(entryPos+8)))
		}
		copy(buf[strStart:], strs)
		return buf
	}
	rerlParsed, err := ParseRERL(makeRERL("anims/sub.vnmgraph", "anims/hero_run.vnmclip"))
	if err != nil || len(rerlParsed) != 2 || rerlParsed[1] != "anims/hero_run.vnmclip" {
		t.Fatalf("ParseRERL: got %v (%v)", rerlParsed, err)
	}

	// DiscoverClips with creep fallback when graph has no Run clip.
	clips := DiscoverClips(
		[]string{"models/creep/creep.vnmgraph"},
		"models/creep/creep.vmdl_c",
		"models/creep/creep.vnmskel_c",
		func(string) ([]string, error) { return []string{"models/creep/idle.vnmclip"}, nil },
		func() []string {
			return []string{
				"models/creep/clips/run+var.vnmclip_c",
				"models/creep/clips/run.vnmclip_c",
			}
		},
	)
	runClip, ok := SelectClip(clips, "run")
	if !ok || runClip != "models/creep/clips/run.vnmclip_c" {
		t.Fatalf("creep fallback Run clip: got %q (%v) from %v", runClip, ok, clips)
	}

	// Patron translucent preservation & masked tint guard.
	if KeepTranslucentMaterial("npc_trooper", true, false) {
		t.Fatal("standard unit should skip translucent material")
	}
	if !KeepTranslucentMaterial("npc_boss_tier3", true, false) {
		t.Fatal("Patron (npc_boss_tier3) must keep translucent material")
	}
	if ApplyColorTint1(1) || !ApplyColorTint1(0) {
		t.Fatal("ApplyColorTint1 guard mismatch")
	}
}
