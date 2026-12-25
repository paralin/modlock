package ui

import (
	"testing"

	"github.com/paralin/modlock/mod"
)

// TestAbilityDisplay shows a player's own row on their ability bar, the game's
// own ability in a slot without one, and at most four slots.
func TestAbilityDisplay(t *testing.T) {
	_, client := useLibrary(t)
	hook := &ShownAbility{Name: "ability_bebop_hook", Image: "hook.png", Upgrades: 3}
	AbilityDisplay(mod.PlayerOf(1),
		AbilityRow{Player: mod.PlayerOf(1), Abilities: []*ShownAbility{hook, nil, {}, hook, hook}},
		AbilityRow{Player: mod.PlayerOf(2)},
	)
	rows := client.nodes[""].GetAbilityDisplay()
	if len(rows) != 2 || !rows[0].GetOwn() || rows[1].GetOwn() || rows[1].GetPlayer() != 2 {
		t.Fatalf("the screen shows %v", rows)
	}
	shown := rows[0].GetAbilities()
	if len(shown) != maxAbilitySlots || shown[0].GetAbility() != mod.ItemID("ability_bebop_hook") || shown[0].GetUpgrades() != 3 || shown[1].GetAbility() != 0 {
		t.Fatalf("the row shows %v", shown)
	}
	AbilityDisplay(mod.PlayerOf(1))
	if rows := client.nodes[""].GetAbilityDisplay(); len(rows) != 0 {
		t.Fatalf("the screen still shows %v", rows)
	}
}

// TestTruncateRunes cuts between characters.
func TestTruncateRunes(t *testing.T) {
	for text, want := range map[string]string{"": "", "ab": "ab", "abcd": "abc", "\u00e9\u00e9\u00e9\u00e9": "\u00e9\u00e9\u00e9"} {
		if got := truncateRunes(text, 3); got != want {
			t.Errorf("truncateRunes(%q) = %q, want %q", text, got, want)
		}
	}
}
