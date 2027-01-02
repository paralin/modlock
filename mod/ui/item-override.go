package ui

import (
	"slices"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// maxItemOverrides mirrors the host limit on custom item HUD overrides.
const maxItemOverrides = 32

// ItemOverride replaces a base item's icon, name and description on HUD slots
// and item tooltips.
type ItemOverride struct {
	// Item is the base item's class name, such as "upgrade_magic_carpet".
	Item string
	// CSSClass is the base item's Panorama CSS class from abilities.vdata.
	CSSClass string
	// Image replaces the item's icon (supporting "{addon}").
	Image string
	// Name replaces the item's display name on the active bar and tooltip.
	Name string
	// Description replaces the item's description body in its tooltip.
	Description string
	// HideTier hides the base item's tier badge, tier bonus and broker tier label in its tooltip.
	HideTier bool
	// HidePrice hides the base item's soul cost in its tooltip.
	HidePrice bool
}

// ItemDisplay swaps base items' icons, names and descriptions in HUD slots and
// tooltips for viewer. Passing no overrides restores the stock item UI.
func ItemDisplay(viewer mod.Player, items ...ItemOverride) bool {
	return lib.update(viewer, func(v *view) {
		v.itemDisplay = slices.Clone(items[:min(len(items), maxItemOverrides)])
	})
}

// UnsecuredSouls sets the unsecured-souls readout under viewer's souls. Pass
// nil to restore the game's own readout, or a pointer to 0 to hide it.
func UnsecuredSouls(viewer mod.Player, amount *int32) bool {
	return lib.update(viewer, func(v *view) {
		if amount != nil {
			n := *amount
			v.unsecuredSouls = &n
		} else {
			v.unsecuredSouls = nil
		}
	})
}

// wireItemOverrides encodes custom item overrides for the wire.
func wireItemOverrides(items []ItemOverride) []*uipb.ItemOverride {
	if len(items) == 0 {
		return nil
	}
	out := make([]*uipb.ItemOverride, len(items))
	for i, item := range items {
		out[i] = &uipb.ItemOverride{
			Item:        item.Item,
			CssClass:    item.CSSClass,
			Image:       item.Image,
			Name:        item.Name,
			Description: item.Description,
			HideTier:    item.HideTier,
			HidePrice:   item.HidePrice,
		}
	}
	return out
}
