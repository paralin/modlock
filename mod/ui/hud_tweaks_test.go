package ui

import (
	"testing"

	"github.com/paralin/modlock/mod"
)

// TestHudTweaks verifies minimap markers, top-bar overrides, unsecured souls
// and item overrides reach the root node and clear cleanly.
func TestHudTweaks(t *testing.T) {
	_, client := useLibrary(t)
	viewer := mod.PlayerOf(1)
	other := mod.PlayerOf(2)

	// Set every HUD override on viewer.
	MinimapMarkers(
		viewer,
		&MinimapBounds{MinX: -10752, MinY: -10752, MaxX: 10752, MaxY: 10752},
		MinimapMarker{
			ID:     "beacon",
			X:      512,
			Y:      -256,
			Image:  "file://{images}/{addon}/beacon.png",
			Color:  "#ffaa00",
			Size:   28,
			ZIndex: 5,
		},
	)
	TopBarDisplay(viewer, TopBarRow{
		Player:   other,
		Portrait: "file://{images}/{addon}/admin.png",
		Badge:    &TopBarBadge{Color: "#ffd24a", Text: "VIP", Size: 18},
		Badges:   []TopBarBadge{{Color: "#ff3322", Text: "HUNTED", Size: 18}},
	})
	souls := int32(1250)
	UnsecuredSouls(viewer, &souls)
	ItemDisplay(viewer, ItemOverride{
		Item:        "upgrade_ability_power_shard",
		CSSClass:    "powerShard",
		Image:       "file://{images}/{addon}/relic.png",
		Name:        "Relic",
		Description: "Triggers a custom effect.",
		HideTier:    true,
		HidePrice:   true,
	})

	// Check the root node carries each override.
	root := client.nodes[""]
	if markers := root.GetMinimapMarkers(); len(markers) != 1 || markers[0].GetId() != "beacon" || markers[0].GetColor() != 0xffaa00ff {
		t.Fatalf("unexpected minimap markers: %v", markers)
	}
	if bounds := root.GetMinimapBounds(); bounds.GetMaxX() != 10752 || bounds.GetMinX() != -10752 {
		t.Fatalf("unexpected minimap bounds: %v", bounds)
	}
	if rows := root.GetTopBarDisplay(); len(rows) != 1 || rows[0].GetPlayer() != 2 || rows[0].GetBadge().GetText() != "VIP" || len(rows[0].GetBadges()) != 1 || rows[0].GetBadges()[0].GetText() != "HUNTED" {
		t.Fatalf("unexpected top bar rows: %v", rows)
	}
	if root.UnsecuredSouls == nil || root.GetUnsecuredSouls() != 1250 {
		t.Fatalf("unexpected unsecured souls: %v", root.UnsecuredSouls)
	}
	if items := root.GetItemDisplay(); len(items) != 1 || items[0].GetItem() != "upgrade_ability_power_shard" || items[0].GetCssClass() != "powerShard" || !items[0].GetHideTier() || !items[0].GetHidePrice() {
		t.Fatalf("unexpected item display: %v", items)
	}

	// Clearing every override restores the game's defaults.
	MinimapMarkers(viewer, nil)
	TopBarDisplay(viewer)
	UnsecuredSouls(viewer, nil)
	ItemDisplay(viewer)
	cleared := client.nodes[""]
	if len(cleared.GetMinimapMarkers()) != 0 || cleared.GetMinimapBounds().GetMaxX() != 0 || len(cleared.GetTopBarDisplay()) != 0 || cleared.UnsecuredSouls != nil || len(cleared.GetItemDisplay()) != 0 {
		t.Fatalf("overrides remained after clear: %+v", cleared)
	}
}
