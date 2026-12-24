package ui

import (
	"slices"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// AbilityRow is the four abilities, in slot order, AbilityDisplay shows for
// one player.
type AbilityRow struct {
	// Player is whose abilities the row replaces.
	Player mod.Player
	// Abilities holds slots 0 to 3; a nil slot shows the game's own.
	Abilities []*ShownAbility
}

// ShownAbility is the ability AbilityDisplay shows in one slot.
type ShownAbility struct {
	// Name is the ability's class name, whose window the game shows over it.
	Name string
	// Image is its picture, a path in the game's content as an image's src.
	Image string
	// Upgrades holds its bought tiers as Ability.Upgrades: bit 0 unlocks it.
	Upgrades uint32
}

// AbilityTip is the game's own window for an ability, in the player's
// language: Name is the ability's class name, such as "ability_bebop_hook",
// and Player is whose hero the window reads its numbers from, a hero that
// stands on the map, such as a bot that plays it.
type AbilityTip struct {
	// Name is the ability's class name.
	Name string
	// Player is whose hero the window reads its numbers from.
	Player mod.Player
}

// AbilityDisplay shows viewer each row's abilities in place of the ones the
// game shows for that player's hero: on the player's row of the game's Tab
// screen, and for viewer's own row on viewer's ability bar too, in the game's
// frame, ring and pips, with the game's ability window over each. Without
// rows the game's own come back, as they do when viewer leaves or the session
// ends. Rows match the Tab screen's by the player's name and else by the
// hero's, so each row's player should have a hero.
func AbilityDisplay(viewer mod.Player, rows ...AbilityRow) bool {
	return lib.update(viewer, func(v *view) { v.display = slices.Clone(rows[:min(len(rows), maxDisplay)]) })
}

// maxDisplay is the most rows AbilityDisplay shows.
const maxDisplay = 64

// maxNameRunes is the longest player name a row carries: a Steam name is at
// most 32 characters, within the host's 128 bytes.
const maxNameRunes = 32

// maxAbilitySlots is how many ability slots a row shows.
const maxAbilitySlots = 4

// displayRows puts rows on the wire for viewer, with each player's name and
// hero as the Tab screen shows them now.
func displayRows(viewer mod.Player, rows []AbilityRow) []*uipb.AbilityRow {
	// Index the players' names by slot once.
	if len(rows) == 0 {
		return nil
	}
	players, _ := mod.Players()
	names := make(map[int32]string, len(players))
	for _, c := range players {
		names[c.GetPlayer()] = c.GetName()
	}

	// Encode each row's player and the name of their hero.
	wire := make([]*uipb.AbilityRow, len(rows))
	for i, row := range rows {
		slot := row.Player.Slot()
		w := &uipb.AbilityRow{Player: uint32(slot), Own: slot == viewer.Slot(), Name: truncateRunes(names[slot], maxNameRunes)}
		if pawn, err := row.Player.Pawn(); err == nil && pawn != nil {
			for _, hero := range mod.Heroes {
				if hero.ID == pawn.GetHero() {
					w.Hero = hero.Name
					break
				}
			}
		}

		// Each of the slots shows its ability, or the game's own.
		for _, shown := range row.Abilities[:min(maxAbilitySlots, len(row.Abilities))] {
			a := &uipb.ShownAbility{}
			if shown != nil {
				if shown.Name != "" {
					a.Ability = mod.ItemID(shown.Name)
				}
				a.Image, a.Upgrades = shown.Image, shown.Upgrades
			}
			w.Abilities = append(w.Abilities, a)
		}
		wire[i] = w
	}
	return wire
}

// truncateRunes returns text cut to at most limit characters.
func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	return string(runes[:min(limit, len(runes))])
}
