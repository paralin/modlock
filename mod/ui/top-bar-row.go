package ui

import (
	"slices"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// TopBarRow customizes one player's portrait and badge on the game's top bar.
type TopBarRow struct {
	// Player is whose top-bar portrait the row customizes.
	Player mod.Player
	// Portrait replaces the player's hero portrait (supporting "{addon}").
	Portrait string
	// Badge draws a small badge over the player's portrait when non-nil.
	Badge *TopBarBadge
	// Badges draws additional small badges side-by-side over the portrait (at most 4 total).
	Badges []TopBarBadge
}

// TopBarDisplay customizes players' portraits and badges on viewer's top bar.
// Passing no rows restores the game's own portraits and removes badges.
func TopBarDisplay(viewer mod.Player, rows ...TopBarRow) bool {
	return lib.update(viewer, func(v *view) {
		v.topBarDisplay = slices.Clone(rows[:min(len(rows), maxDisplay)])
	})
}

// wireTopBarRows encodes top-bar portrait and badge rows with live names.
func wireTopBarRows(rows []TopBarRow) []*uipb.TopBarPlayer {
	// Index the active players' names by slot once.
	if len(rows) == 0 {
		return nil
	}
	players, _ := mod.Players()
	names := make(map[int32]string, len(players))
	for _, c := range players {
		names[c.GetPlayer()] = c.GetName()
	}

	// Encode each row's player, hero name, portrait override and badge.
	out := make([]*uipb.TopBarPlayer, len(rows))
	for i, row := range rows {
		slot := row.Player.Slot()
		entry := &uipb.TopBarPlayer{
			Player:   uint32(slot),
			Name:     truncateRunes(names[slot], maxNameRunes),
			Portrait: row.Portrait,
		}
		if pawn, err := row.Player.Pawn(); err == nil && pawn != nil {
			for _, hero := range mod.Heroes {
				if hero.ID == pawn.GetHero() {
					entry.Hero = hero.Name
					break
				}
			}
		}
		if row.Badge != nil {
			entry.Badge = wireTopBarBadge(*row.Badge)
		}
		if len(row.Badges) > 0 {
			entry.Badges = make([]*uipb.TopBarBadge, len(row.Badges))
			for j, badge := range row.Badges {
				entry.Badges[j] = wireTopBarBadge(badge)
			}
		}
		out[i] = entry
	}
	return out
}

// wireTopBarBadge encodes one top-bar portrait badge for the wire.
func wireTopBarBadge(badge TopBarBadge) *uipb.TopBarBadge {
	return &uipb.TopBarBadge{
		Image: badge.Image,
		Color: color(badge.Color),
		Text:  badge.Text,
		Size:  badge.Size,
	}
}
