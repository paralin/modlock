package ui

import uipb "github.com/paralin/modlock/src/wasm/ui"

// MinimapBounds gives the world-space X and Y bounds of a map's minimap.
type MinimapBounds struct {
	// MinX is the west world coordinate of the minimap's left edge.
	MinX float32
	// MinY is the south world coordinate of the minimap's bottom edge.
	MinY float32
	// MaxX is the east world coordinate of the minimap's right edge.
	MaxX float32
	// MaxY is the north world coordinate of the minimap's top edge.
	MaxY float32
}

// wireMinimapBounds encodes optional minimap bounds for the wire.
func wireMinimapBounds(bounds *MinimapBounds) *uipb.MinimapBounds {
	if bounds == nil {
		return nil
	}
	return &uipb.MinimapBounds{
		MinX: bounds.MinX,
		MinY: bounds.MinY,
		MaxX: bounds.MaxX,
		MaxY: bounds.MaxY,
	}
}
