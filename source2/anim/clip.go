package anim

import (
	"encoding/binary"
	"math"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/pkg/errors"
)

// Skeleton holds a parsed .vnmskel_c DATA KV3 block.
type Skeleton struct {
	// BoneIDs is m_boneIDs (ordered bone names).
	BoneIDs []string
	// ParentIndices is m_parentIndices (parent-first order, -1 for root).
	ParentIndices []int
}

// ValueRange is a compressed track range {m_flRangeStart, m_flRangeLength}.
type ValueRange struct {
	// Start is m_flRangeStart.
	Start float32
	// Length is m_flRangeLength.
	Length float32
}

// TrackCompression describes one bone track in .vnmclip_c m_trackCompressionSettings.
type TrackCompression struct {
	// TranslationRangeX is m_translationRangeX.
	TranslationRangeX ValueRange
	// TranslationRangeY is m_translationRangeY.
	TranslationRangeY ValueRange
	// TranslationRangeZ is m_translationRangeZ.
	TranslationRangeZ ValueRange
	// ScaleRange is m_scaleRange.
	ScaleRange ValueRange
	// ConstantRotation is m_constantRotation ([x, y, z, w]).
	ConstantRotation [4]float32
	// IsRotationStatic is m_bIsRotationStatic.
	IsRotationStatic bool
	// IsTranslationStatic is m_bIsTranslationStatic.
	IsTranslationStatic bool
	// IsScaleStatic is m_bIsScaleStatic.
	IsScaleStatic bool
}

// BoneTransform is one unpacked local bone pose (rotation, translation, scale).
type BoneTransform struct {
	// Rotation is the local quaternion [x, y, z, w].
	Rotation [4]float32
	// Translation is the local position [x, y, z].
	Translation [3]float32
	// Scale is the uniform local scale.
	Scale float32
}

// Clip holds a parsed .vnmclip_c DATA KV3 block.
type Clip struct {
	// Duration is m_flDuration in seconds.
	Duration float32
	// CompressedPoseOffsets is m_compressedPoseOffsets (u16 element index per frame).
	CompressedPoseOffsets []int
	// CompressedPoseData is m_compressedPoseData as little-endian u16 words.
	CompressedPoseData []uint16
	// Tracks is m_trackCompressionSettings, one per bone.
	Tracks []TrackCompression
}

// ParseSkeleton extracts m_boneIDs and m_parentIndices from a decoded .vnmskel_c DATA KV3 object.
func ParseSkeleton(data map[string]any) *Skeleton {
	out := &Skeleton{}
	if data == nil {
		return out
	}
	for _, v := range kv3.List(data["m_boneIDs"]) {
		s, _ := v.(string)
		out.BoneIDs = append(out.BoneIDs, s)
	}
	for _, v := range kv3.List(data["m_parentIndices"]) {
		out.ParentIndices = append(out.ParentIndices, int(kv3.Number(v)))
	}
	return out
}

// ParseClip extracts duration, compressed pose stream, and per-bone track
// compression settings from a decoded .vnmclip_c DATA KV3 object.
func ParseClip(data map[string]any) *Clip {
	out := &Clip{}
	if data == nil {
		return out
	}
	out.Duration = float32(kv3.Number(data["m_flDuration"]))
	for _, v := range kv3.List(data["m_compressedPoseOffsets"]) {
		out.CompressedPoseOffsets = append(out.CompressedPoseOffsets, int(kv3.Number(v)))
	}

	// m_compressedPoseData can be stored as a binary KV3 Blob or an integer list.
	if blob, ok := data["m_compressedPoseData"].(kv3.Blob); ok && len(blob.Data) >= 2 {
		words := len(blob.Data) / 2
		out.CompressedPoseData = make([]uint16, words)
		for i := range words {
			out.CompressedPoseData[i] = binary.LittleEndian.Uint16(blob.Data[i*2 : i*2+2])
		}
	} else {
		for _, v := range kv3.List(data["m_compressedPoseData"]) {
			out.CompressedPoseData = append(out.CompressedPoseData, uint16(kv3.Number(v)))
		}
	}

	readRange := func(v any) ValueRange {
		m, _ := v.(map[string]any)
		if m == nil {
			return ValueRange{}
		}
		return ValueRange{
			Start:  float32(kv3.Number(m["m_flRangeStart"])),
			Length: float32(kv3.Number(m["m_flRangeLength"])),
		}
	}
	for _, item := range kv3.List(data["m_trackCompressionSettings"]) {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tr := TrackCompression{
			TranslationRangeX:   readRange(m["m_translationRangeX"]),
			TranslationRangeY:   readRange(m["m_translationRangeY"]),
			TranslationRangeZ:   readRange(m["m_translationRangeZ"]),
			ScaleRange:          readRange(m["m_scaleRange"]),
			ConstantRotation:    [4]float32{0, 0, 0, 1},
			IsRotationStatic:    boolVal(m["m_bIsRotationStatic"]),
			IsTranslationStatic: boolVal(m["m_bIsTranslationStatic"]),
			IsScaleStatic:       boolVal(m["m_bIsScaleStatic"]),
		}
		if q := kv3.List(m["m_constantRotation"]); len(q) >= 4 {
			tr.ConstantRotation = [4]float32{
				float32(kv3.Number(q[0])),
				float32(kv3.Number(q[1])),
				float32(kv3.Number(q[2])),
				float32(kv3.Number(q[3])),
			}
		}
		out.Tracks = append(out.Tracks, tr)
	}
	return out
}

// UnpackSmallestThreeQuat unpacks a smallest-three 3x u16 quaternion into
// [x, y, z, w].
func UnpackSmallestThreeQuat(first, second, third uint16) [4]float32 {
	const half = math.Sqrt2 / 2.0
	const step = (2.0 * half) / 32767.0
	slot := ((first >> 15) << 1) | (second >> 15)
	a := float64(first&0x7FFF)*step - half
	b := float64(second&0x7FFF)*step - half
	c := float64(third)*step - half
	omitted := math.Sqrt(max(0.0, 1.0-a*a-b*b-c*c))
	switch slot {
	case 0:
		return [4]float32{float32(omitted), float32(a), float32(b), float32(c)}
	case 1:
		return [4]float32{float32(a), float32(omitted), float32(b), float32(c)}
	case 2:
		return [4]float32{float32(a), float32(b), float32(omitted), float32(c)}
	default:
		return [4]float32{float32(a), float32(b), float32(c), float32(omitted)}
	}
}

// DecompressRange unpacks a u16 track sample as start + length * (raw / 65535.0).
func DecompressRange(r ValueRange, raw uint16) float32 {
	return r.Start + r.Length*(float32(raw)/65535.0)
}

// SampleFrame unpacks all bone transforms for frameIndex from c's compressed pose stream.
func (c *Clip) SampleFrame(frameIndex int) ([]BoneTransform, error) {
	if c == nil || frameIndex < 0 || frameIndex >= len(c.CompressedPoseOffsets) {
		return nil, errors.Errorf("anim: frame index %d out of range", frameIndex)
	}
	wordPos := c.CompressedPoseOffsets[frameIndex]
	if wordPos < 0 || wordPos > len(c.CompressedPoseData) {
		return nil, errors.New("anim: compressed pose offset out of range")
	}

	out := make([]BoneTransform, len(c.Tracks))
	for i, tr := range c.Tracks {
		bt := BoneTransform{
			Rotation: tr.ConstantRotation,
			Translation: [3]float32{
				tr.TranslationRangeX.Start,
				tr.TranslationRangeY.Start,
				tr.TranslationRangeZ.Start,
			},
			Scale: tr.ScaleRange.Start,
		}
		if !tr.IsRotationStatic {
			if wordPos+3 > len(c.CompressedPoseData) {
				return nil, errors.New("anim: truncated dynamic rotation words")
			}
			bt.Rotation = UnpackSmallestThreeQuat(
				c.CompressedPoseData[wordPos],
				c.CompressedPoseData[wordPos+1],
				c.CompressedPoseData[wordPos+2],
			)
			wordPos += 3
		}
		if !tr.IsTranslationStatic {
			if wordPos+3 > len(c.CompressedPoseData) {
				return nil, errors.New("anim: truncated dynamic translation words")
			}
			bt.Translation = [3]float32{
				DecompressRange(tr.TranslationRangeX, c.CompressedPoseData[wordPos]),
				DecompressRange(tr.TranslationRangeY, c.CompressedPoseData[wordPos+1]),
				DecompressRange(tr.TranslationRangeZ, c.CompressedPoseData[wordPos+2]),
			}
			wordPos += 3
		}
		if !tr.IsScaleStatic {
			if wordPos+1 > len(c.CompressedPoseData) {
				return nil, errors.New("anim: truncated dynamic scale word")
			}
			bt.Scale = DecompressRange(tr.ScaleRange, c.CompressedPoseData[wordPos])
			wordPos++
		}
		out[i] = bt
	}
	return out, nil
}

// boolVal reads a KV3 boolean value stored as bool or numeric 0/1.
func boolVal(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return kv3.Number(v) != 0
}
