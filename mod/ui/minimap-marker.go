package ui

import (
	"slices"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// maxMinimapMarkers mirrors the host limit on custom minimap markers.
const maxMinimapMarkers = 64

// MinimapMarker draws one custom marker on the game's minimap at world (X, Y).
type MinimapMarker struct {
	// ID names the marker so updates move or recolor it in place.
	ID string
	// X is the marker's world X coordinate.
	X float32
	// Y is the marker's world Y coordinate.
	Y float32
	// Image is a content image path (supporting "{addon}"); empty draws a dot.
	Image string
	// Color tints the image or fills the dot as "#rrggbb" or "#rrggbbaa".
	Color string
	// Size is the marker's width and height in pixels (4 to 128; 0 defaults to 24).
	Size float32
	// ZIndex sets stacking order on the minimap (0 defaults to 25).
	ZIndex int32
}

// MinimapMarkers places custom markers on viewer's minimap at world coordinates.
// Passing no markers removes them. Optional bounds override the map's world bounds.
func MinimapMarkers(viewer mod.Player, bounds *MinimapBounds, markers ...MinimapMarker) bool {
	return lib.update(viewer, func(v *view) {
		v.minimapMarkers = slices.Clone(markers[:min(len(markers), maxMinimapMarkers)])
		if bounds != nil {
			b := *bounds
			v.minimapBounds = &b
		} else {
			v.minimapBounds = nil
		}
	})
}

// wireMinimapMarkers encodes custom minimap markers for the wire.
func wireMinimapMarkers(markers []MinimapMarker) []*uipb.MinimapMarker {
	if len(markers) == 0 {
		return nil
	}
	out := make([]*uipb.MinimapMarker, len(markers))
	for i, m := range markers {
		out[i] = &uipb.MinimapMarker{
			Id:     m.ID,
			X:      m.X,
			Y:      m.Y,
			Image:  m.Image,
			Color:  color(m.Color),
			Size:   m.Size,
			ZIndex: m.ZIndex,
		}
	}
	return out
}
