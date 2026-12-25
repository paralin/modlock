package ui

import (
	"slices"
	"strings"

	"github.com/aperturerobotics/fastjson"
	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// Show replaces the interface the mod shows player with root. A player who
// left and a mod that restarted show nothing until the next call.
func Show(p mod.Player, root Node) bool {
	return lib.update(p, func(v *view) { v.root = root })
}

// Hide removes the interface, the routes and the notices the mod shows player.
func Hide(p mod.Player) bool {
	return lib.hide(p)
}

// hide forgets what the mod shows player and clears their screen.
func (l *library) hide(p mod.Player) bool {
	delete(l.views, p.Slot())
	l.retained.invalidate(p.Slot())
	return l.retained.send(p, &uipb.Change{Reset_: true})
}

// HideHud hides parts of the game's own HUD from player until the next call;
// no parts shows them all again.
func HideHud(p mod.Player, parts ...HudPart) bool {
	return lib.update(p, func(v *view) {
		v.hud = v.hud[:0]
		for _, part := range parts {
			v.hud = append(v.hud, hudPart(part))
		}
	})
}

// FreeCursor shows player's mouse cursor while free is true, so they can click
// the mod's panels, such as a pick screen, without holding Tab. A false free
// puts the cursor away and gives the mouse back to aiming. While the cursor is
// up, a click on one of the mod's panels goes to that panel, and the hero does
// not shoot. A click anywhere else fires the weapon, and the camera and
// movement keep working. If the player should not shoot while the screen is up,
// block the fire buttons with p.BlockInput, and release them when the screen
// hides. Blocking cannot stop the camera turning or the hero walking, because
// the game reads those from the mouse and movement axes, not from the buttons.
// If the player dismisses the cursor using game keybinds, it remains hidden
// across subsequent screen draws until FreeCursor(p, true) is called again.
func FreeCursor(p mod.Player, free bool) bool {
	return lib.update(p, func(v *view) {
		v.cursor = free
		if free {
			v.asks++
		}
	})
}

// CursorFree reports whether player's mouse cursor is up now, whether the mod
// freed it with FreeCursor or the player freed it with the game's own keys. ok
// is false while the player does not have a hero, because the game keeps the
// cursor's state on the hero.
func CursorFree(p mod.Player) (free, ok bool) {
	// Read the flag from the player's hero.
	pawn, err := p.Pawn()
	if err != nil || pawn == nil {
		return false, false
	}
	value, err := mod.ReadField(pawn.GetEntity(), "CCitadelPlayer_MovementServices", "m_bHasFreeCursor", mod.FieldTypeBool)
	free, ok = value.(bool)
	return free, ok && err == nil
}

// InHudFrame draws player's interface inside the HUD's frame instead of the
// whole screen. The frame is the screen itself, except on a screen wider
// than 16:9 where the player keeps the HUD in its middle 16:9, so an
// interface aligned to the frame's edges lines up with the game's HUD.
func InHudFrame(p mod.Player, on bool) bool {
	return lib.update(p, func(v *view) { v.hudFrame = on })
}

// OverShop keeps player's interface visible and clickable while the player has
// the stock shop open, in a client that otherwise hides interfaces under it.
// It covers the whole interface, so show only what belongs beside the shop
// while FollowOverlay reports the shop. The escape menu and popups still hide
// it.
func OverShop(p mod.Player, on bool) bool {
	return lib.update(p, func(v *view) { v.overShop = on })
}

// Sheet adds the style sheet at path in the mod's content styles directory,
// such as "hud.css", to every interface the mod shows, after the sheets added
// before it. Adding a sheet again changes nothing. A path is letters, digits,
// '_', '-' and '.' in segments separated by '/', ending in ".css"; another
// adds nothing and returns false.
func Sheet(path string) bool {
	return lib.sheet(path)
}

// sheet adds the style sheet at path and redraws every interface with it.
func (l *library) sheet(path string) bool {
	// Refuse a path the renderer cannot load, and keep a sheet added before.
	if !strings.HasSuffix(path, ".css") {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		if !plainName(part) || part == ".." {
			return false
		}
	}
	if slices.Contains(l.sheets, path) {
		return true
	}

	// Redraw every interface with the new sheet.
	l.sheets = append(l.sheets, path)
	for _, v := range l.views {
		l.draw(v)
	}
	return true
}

// Route sends player the JSON text value under name, for every layout of the
// mod to read with Modlock.route, until the next call; "" removes it. A name
// is letters, digits, '_', '-' and '.'. A route with another name, or a value
// that is not JSON, sends nothing and returns false.
func Route(p mod.Player, name, value string) bool {
	return lib.route(p, name, value)
}

// route stores, replaces or removes one route of the player's view.
func (l *library) route(p mod.Player, name, value string) bool {
	// Refuse a name no attribute can carry and a value that is not JSON.
	if !plainName(name) || (value != "" && fastjson.Validate(value) != nil) {
		return false
	}

	// Store the value in the route's place, or forget the route, and redraw.
	v := l.viewOf(p)
	at := slices.IndexFunc(v.routes, func(r route) bool { return r.name == name })
	switch {
	case value == "" && at >= 0:
		v.routes = slices.Delete(v.routes, at, at+1)
	case value == "":
	case at >= 0:
		v.routes[at].data = value
	default:
		v.routes = append(v.routes, route{name: name, data: value})
	}
	return l.draw(v)
}

// plainName reports whether name is letters, digits, '_', '-' and '.' alone.
func plainName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// Sound plays the game's sound event sound, such as "UI.ItemDraft.Start", in
// player's game alone, once; seconds above 0 cuts it after that long, keeping
// only its start. It plays with the next screen the player reads, and not at
// all if the player reads it only after the mod's next few sounds.
// PlayTimeline times a run of sounds, such as a wheel's ticks.
func Sound(p mod.Player, sound string, seconds float32) bool {
	return lib.sound(p, sound, seconds)
}

// maxCues is how many sounds a view keeps, so a player whose screens come
// slower than the mod plays sounds misses none of the last few.
const maxCues = 8

// sound adds a sound to the player's view, which plays it with the next draw.
func (l *library) sound(p mod.Player, sound string, seconds float32) bool {
	// Add the sound, keeping only the newest few.
	v := l.viewOf(p)
	v.cues = append(v.cues, &uipb.Cue{Number: l.nextCue, Sound: sound, Seconds: seconds})
	l.nextCue++
	if len(v.cues) > maxCues {
		v.cues = slices.Delete(v.cues, 0, len(v.cues)-maxCues)
	}
	return l.draw(v)
}
