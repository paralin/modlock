package ui

import (
	"strings"

	"github.com/paralin/modlock/mod"
)

// AbilityBarPresses calls onPress with the slot, 0 to 3, each time player
// clicks the icon or upgrade pips of an ability on the game's own ability bar,
// as the game does when it trains one with Tab held; a nil onPress stops the
// clicks reaching the mod. The game answers a click from the hero's own
// abilities, and sends nothing for an ability the mod replaced, so a mod that
// replaces abilities answers here. Clicks reach the mod only while its screen
// holds the player's HUD.
func AbilityBarPresses(p mod.Player, onPress func(p mod.Player, slot int)) bool {
	return lib.update(p, func(v *view) { v.bar = onPress })
}

// abilitySlot returns the slot a click on the game's ability bar names.
func abilitySlot(node string) (int, bool) {
	digit, ok := strings.CutPrefix(node, "ability:")
	if !ok || len(digit) != 1 || digit[0] < '0' || digit[0] >= '0'+maxAbilitySlots {
		return 0, false
	}
	return int(digit[0] - '0'), true
}

// FollowAction calls onPhase with each phase of action, a game action such
// as mod.GameActionScoreboard, each time player uses it, on whichever key
// they bound it to: pressed once, then released or cancelled once. The game
// still does what the action does. A press made while a stock overlay, such
// as chat, the shop or the escape menu, has the player's input reports
// nothing, and one held as such an overlay opens is cancelled. A nil onPhase
// stops following. Actions reach the mod only while its screen holds the
// player's HUD.
func FollowAction(p mod.Player, action mod.GameAction, onPhase func(p mod.Player, phase mod.ActionPhase)) bool {
	return lib.update(p, func(v *view) {
		switch {
		case onPhase == nil:
			delete(v.actions, action)
		case v.actions == nil:
			v.actions = map[mod.GameAction]func(mod.Player, mod.ActionPhase){action: onPhase}
		default:
			v.actions[action] = onPhase
		}
	})
}

// act runs the handler of the game action the player pressed.
func (l *library) act(event *mod.UiActionEvent) {
	p := mod.PlayerOf(event.GetPlayer())
	if v := l.views[p.Slot()]; v != nil {
		if h := v.actions[event.GetAction()]; h != nil {
			h(p, event.GetPhase())
		}
	}
}

// FollowOverlay calls onChange with the stock overlay, such as
// mod.OverlayChat, mod.OverlayShop or mod.OverlayEscapeMenu, that holds
// player's input: first the current one, then each time a different one
// takes it, or mod.OverlayNone as the game gets it back. When several are
// open it names the first of chat, the shop, the build editor, the item
// draft, a popup and the escape menu. A nil onChange stops following.
func FollowOverlay(p mod.Player, onChange func(p mod.Player, overlay mod.Overlay)) bool {
	return lib.update(p, func(v *view) { v.overlay = onChange })
}

// overlaid runs the handler of the mod that follows the player's overlays.
func (l *library) overlaid(event *mod.UiOverlayEvent) {
	p := mod.PlayerOf(event.GetPlayer())
	if v := l.views[p.Slot()]; v != nil && v.overlay != nil {
		v.overlay(p, event.GetOverlay())
	}
}

// Placement is where a player's screen places the interface, in layout
// units from the screen's top left, where the screen is 1080 units tall.
type Placement struct {
	// Screen is the whole screen, at 0, 0.
	Screen *mod.Bounds
	// Hud is the HUD's frame: the screen, or the middle 16:9 of a wider
	// screen whose player keeps the HUD there.
	Hud *mod.Bounds
	// Measured holds the box of each element whose Measure names it, once
	// the screen has laid it out.
	Measured map[string]*mod.Bounds
}

// FollowPlacement calls onPlace with where player's screen places the
// interface: the whole placement first, then again each time any part of it
// moves, such as when the player changes resolution or an element's layout
// settles. Elements that share a Measure report one box. A nil onPlace stops
// following.
func FollowPlacement(p mod.Player, onPlace func(p mod.Player, placement Placement)) bool {
	return lib.update(p, func(v *view) { v.placement = onPlace })
}

// placed runs the handler of the mod that follows the player's placement.
func (l *library) placed(event *mod.UiPlacementEvent) {
	p := mod.PlayerOf(event.GetPlayer())
	if v := l.views[p.Slot()]; v != nil && v.placement != nil {
		measured := make(map[string]*mod.Bounds, len(event.GetMeasured()))
		for _, each := range event.GetMeasured() {
			measured[each.GetName()] = each.GetBounds()
		}
		v.placement(p, Placement{Screen: event.GetScreen(), Hud: event.GetHud(), Measured: measured})
	}
}
