// Package scenery implements Source 2 world scenery material filtering,
// 2-layer vertex paint color baking, fast BC6H first-base-color lightmap
// sampling, and adaptive quadric error mesh simplification.
package scenery

import (
	"math"
	"strings"
)

// MaterialDisposition classifies how a scenery material should be handled
// during offline baking.
type MaterialDisposition uint8

const (
	// MaterialKeep retains the material for normal vertex-colored baking.
	MaterialKeep MaterialDisposition = iota
	// MaterialDrop discards decals, flames, glows, /black., and foliage cutouts.
	MaterialDrop
	// MaterialGlass renders glass opaque with flat GlassLinearRGB and no vertex tint.
	MaterialGlass
)

// GlassLinearRGB is the flat linear RGB color assigned to opaque glass scenery.
var GlassLinearRGB = [3]float32{0.10, 0.22, 0.28}

// FilterMaterial classifies a scenery material by shader name, material path,
// and alpha-test flags. Decals (citadel_overlay.vfx), paths containing
// "flame", "glow", or "/black.", and foliage cutouts (F_ALPHA_TEST != 0 unless
// g_bUseSecondaryUvForTranslucency1 != 0) are dropped; "glass" materials are
// flagged as opaque flat glass.
func FilterMaterial(shaderName, materialPath string, alphaTest, useSecondaryUVForTranslucency1 int64) MaterialDisposition {
	if strings.EqualFold(shaderName, "citadel_overlay.vfx") {
		return MaterialDrop
	}
	lower := strings.ToLower(materialPath)
	if strings.Contains(lower, "flame") || strings.Contains(lower, "glow") || strings.Contains(lower, "/black.") {
		return MaterialDrop
	}
	if alphaTest != 0 && useSecondaryUVForTranslucency1 == 0 {
		return MaterialDrop
	}
	if strings.Contains(lower, "glass") {
		return MaterialGlass
	}
	return MaterialKeep
}

// SRGBToLinear converts a normalized [0..1] sRGB component to linear light.
func SRGBToLinear(c float32) float32 {
	if c <= 0 {
		return 0
	}
	if c >= 1 {
		return 1
	}
	return float32(math.Pow(float64(c), 2.2))
}

// InstanceTintLinear converts m_vTintColor into linear RGB. Aggregate meshes
// store sRGB in [0..255], while scene objects store sRGB in [0..1].
func InstanceTintLinear(tint []float32, isAggregate bool) [3]float32 {
	if len(tint) < 3 {
		return [3]float32{1, 1, 1}
	}
	scale := float32(1.0)
	if isAggregate {
		scale = 1.0 / 255.0
	}
	return [3]float32{
		SRGBToLinear(tint[0] * scale),
		SRGBToLinear(tint[1] * scale),
		SRGBToLinear(tint[2] * scale),
	}
}

// BakeVertexColorParams holds all inputs for baking one vertex's linear RGB color.
type BakeVertexColorParams struct {
	// Disposition is the result of FilterMaterial for this draw call.
	Disposition MaterialDisposition
	// Color1 is g_tColor1's average linear RGB from the .vtex_c header.
	Color1 [3]float32
	// Color2 is g_tColor2's average linear RGB for 2-layer vertex paint blends.
	Color2 [3]float32
	// HasColor2 reports whether g_tColor2 is bound on the material.
	HasColor2 bool
	// BlendParam0 is VertexPaintBlendParams byte 0 (0..255) blending Color1 -> Color2.
	BlendParam0 uint8
	// PaintTintRGB is VertexPaintTintColor bytes 0..2 (sRGB 0..255).
	PaintTintRGB [3]uint8
	// PaintTintAlpha is VertexPaintTintColor byte 3 (0..255; 0 = unpainted white).
	PaintTintAlpha uint8
	// MaterialTint is the material's linear RGB tint (defaults to [1,1,1] when unset).
	MaterialTint [3]float32
	// InstanceTint is the linearized instance tint from InstanceTintLinear.
	InstanceTint [3]float32
	// Lightmap is the sampled, tonemapped linear RGB lightmap factor.
	Lightmap [3]float32
}

// BakeVertexColor computes one vertex's baked linear RGB color from average
// texture colors, 2-layer vertex paint, material tint, instance tint, and
// sampled lightmap. Glass materials return flat GlassLinearRGB with no vertex tint.
func BakeVertexColor(p BakeVertexColorParams) [3]float32 {
	if p.Disposition == MaterialGlass {
		return GlassLinearRGB
	}

	// Blend g_tColor1 and g_tColor2 by VertexPaintBlendParams[0] / 255.
	albedo := p.Color1
	if p.HasColor2 {
		t := float32(p.BlendParam0) / 255.0
		for c := range 3 {
			albedo[c] = p.Color1[c]*(1-t) + p.Color2[c]*t
		}
	}

	// Lerp white (1,1,1) toward linearized vertex paint by alpha / 255.
	paintWeight := float32(p.PaintTintAlpha) / 255.0
	var out [3]float32
	for c := range 3 {
		paintLin := SRGBToLinear(float32(p.PaintTintRGB[c]) / 255.0)
		paint := (1 - paintWeight) + paintWeight*paintLin
		out[c] = albedo[c] * paint * p.MaterialTint[c] * p.InstanceTint[c] * p.Lightmap[c]
	}
	return out
}
