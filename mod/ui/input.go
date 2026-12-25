package ui

import (
	"slices"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// Entry is a box the player types a line into: Value is its text, Placeholder
// the faint text it shows empty, and MaxLength its limit in characters, 100
// unless set, and at most 240 bytes of text. A disabled entry takes no
// changes.
type Entry struct {
	// Key keeps the entry's node in a list while the list changes.
	Key string
	// Class names the entry's classes in the mod's sheets, separated by spaces.
	Class string
	// Style lays out and paints the entry.
	Style Style
	// Hover is drawn over Style while the pointer is over the entry.
	Hover *Style
	// Enter is the style the entry starts from when it first shows.
	Enter *Style
	// Exit is the style the entry eases to as it leaves.
	Exit *Style
	// Cycle swings the entry to another style and back while it shows.
	Cycle *Cycle
	// Tooltip is the text the game's tooltip shows over the entry.
	Tooltip string
	// Item names an item by class name whose shop card shows over the entry.
	Item string
	// Ability names an ability whose window shows over the entry.
	Ability *AbilityTip
	// HoverSound is the game's sound event played as the pointer enters.
	HoverSound string
	// Measure names the entry in the placement reports of FollowPlacement.
	Measure string
	// Disabled makes the entry take no changes.
	Disabled bool
	// Value is the entry's text.
	Value string
	// Placeholder is the faint text the entry shows empty.
	Placeholder string
	// MaxLength is the entry's limit in characters.
	MaxLength uint32
	// OnChange runs with the text the player typed.
	OnChange func(p mod.Player, text string)
}

// Render returns the entry itself.
func (e Entry) Render() Node {
	return e
}

// key returns the entry's key.
func (e Entry) key() string {
	return e.Key
}

// draw fills the entry's node.
func (e Entry) draw(b *builder, n *uipb.Node, _ string) {
	// Encode the props every element shares, then the element's own.
	s := shared{e.Class, &e.Style, e.Hover, e.Enter, e.Exit, e.Tooltip, e.Item, e.Ability, e.HoverSound, e.Cycle, e.Measure}
	s.fill(n)
	n.Kind = uipb.Kind_KIND_INPUT
	n.Disabled = e.Disabled
	if e.OnChange != nil && !e.Disabled {
		b.record(n.Id, handlers{text: e.OnChange})
	}
	n.Input = &uipb.Node_TextEntry{TextEntry: &uipb.TextEntry{Text: e.Value, Placeholder: e.Placeholder, MaxLength: e.MaxLength}}
}

// Dropdown lets the player pick one of Options; Selected is its index. A
// disabled dropdown takes no changes.
type Dropdown struct {
	// Key keeps the dropdown's node in a list while the list changes.
	Key string
	// Class names the dropdown's classes in the mod's sheets, separated by spaces.
	Class string
	// Style lays out and paints the dropdown.
	Style Style
	// Hover is drawn over Style while the pointer is over the dropdown.
	Hover *Style
	// Enter is the style the dropdown starts from when it first shows.
	Enter *Style
	// Exit is the style the dropdown eases to as it leaves.
	Exit *Style
	// Cycle swings the dropdown to another style and back while it shows.
	Cycle *Cycle
	// Tooltip is the text the game's tooltip shows over the dropdown.
	Tooltip string
	// Item names an item by class name whose shop card shows over the dropdown.
	Item string
	// Ability names an ability whose window shows over the dropdown.
	Ability *AbilityTip
	// HoverSound is the game's sound event played as the pointer enters.
	HoverSound string
	// Measure names the dropdown in the placement reports of FollowPlacement.
	Measure string
	// Disabled makes the dropdown take no changes.
	Disabled bool
	// Options are the choices, in order.
	Options []string
	// Selected is the index of the chosen option.
	Selected int
	// OnChange runs with the index of the option the player picked.
	OnChange func(p mod.Player, index int)
}

// Render returns the dropdown itself.
func (e Dropdown) Render() Node {
	return e
}

// key returns the dropdown's key.
func (e Dropdown) key() string {
	return e.Key
}

// draw fills the dropdown's node.
func (e Dropdown) draw(b *builder, n *uipb.Node, _ string) {
	// Encode the props every element shares, then the element's own.
	s := shared{e.Class, &e.Style, e.Hover, e.Enter, e.Exit, e.Tooltip, e.Item, e.Ability, e.HoverSound, e.Cycle, e.Measure}
	s.fill(n)
	n.Kind = uipb.Kind_KIND_INPUT
	n.Disabled = e.Disabled
	if e.OnChange != nil && !e.Disabled {
		b.record(n.Id, handlers{choice: e.OnChange})
	}
	n.Input = &uipb.Node_Dropdown{Dropdown: &uipb.Dropdown{Options: slices.Clone(e.Options), Selected: uint32(max(0, e.Selected))}}
}

// Slider is a bar the player drags to a number from Min to Max, 0 to 1 unless
// set, stopping at each Step when Step is set. A disabled slider takes no
// changes.
type Slider struct {
	// Key keeps the slider's node in a list while the list changes.
	Key string
	// Class names the slider's classes in the mod's sheets, separated by spaces.
	Class string
	// Style lays out and paints the slider.
	Style Style
	// Hover is drawn over Style while the pointer is over the slider.
	Hover *Style
	// Enter is the style the slider starts from when it first shows.
	Enter *Style
	// Exit is the style the slider eases to as it leaves.
	Exit *Style
	// Cycle swings the slider to another style and back while it shows.
	Cycle *Cycle
	// Tooltip is the text the game's tooltip shows over the slider.
	Tooltip string
	// Item names an item by class name whose shop card shows over the slider.
	Item string
	// Ability names an ability whose window shows over the slider.
	Ability *AbilityTip
	// HoverSound is the game's sound event played as the pointer enters.
	HoverSound string
	// Measure names the slider in the placement reports of FollowPlacement.
	Measure string
	// Disabled makes the slider take no changes.
	Disabled bool
	// Value is the slider's number.
	Value float32
	// Min is the least number; with Max also 0 the range is 0 to 1.
	Min float32
	// Max is the greatest number.
	Max float32
	// Step is the distance between the stops, or 0 for none.
	Step float32
	// OnChange runs with the number the player dragged to.
	OnChange func(p mod.Player, value float32)
	// OnWheel receives one wheel step and its pointer anchor while enabled.
	OnWheel func(p mod.Player, wheel *mod.Wheel)
}

// Render returns the slider itself.
func (e Slider) Render() Node {
	return e
}

// key returns the slider's key.
func (e Slider) key() string {
	return e.Key
}

// draw fills the slider's node.
func (e Slider) draw(b *builder, n *uipb.Node, _ string) {
	// Encode the props every element shares, then the element's own.
	s := shared{e.Class, &e.Style, e.Hover, e.Enter, e.Exit, e.Tooltip, e.Item, e.Ability, e.HoverSound, e.Cycle, e.Measure}
	s.fill(n)
	n.Kind = uipb.Kind_KIND_INPUT
	n.Disabled = e.Disabled
	if !e.Disabled && (e.OnChange != nil || e.OnWheel != nil) {
		b.record(n.Id, handlers{number: e.OnChange, wheel: e.OnWheel})
	}
	n.Input = &uipb.Node_Slider{Slider: &uipb.Slider{
		Value: e.Value,
		Min:   e.Min,
		Max:   e.Max,
		Step:  e.Step,
		Wheel: e.OnWheel != nil && !e.Disabled,
	}}
}

// Toggle is a box the player checks, labeled by Text. A disabled toggle takes
// no changes.
type Toggle struct {
	// Key keeps the toggle's node in a list while the list changes.
	Key string
	// Class names the toggle's classes in the mod's sheets, separated by spaces.
	Class string
	// Style lays out and paints the toggle.
	Style Style
	// Hover is drawn over Style while the pointer is over the toggle.
	Hover *Style
	// Enter is the style the toggle starts from when it first shows.
	Enter *Style
	// Exit is the style the toggle eases to as it leaves.
	Exit *Style
	// Cycle swings the toggle to another style and back while it shows.
	Cycle *Cycle
	// Tooltip is the text the game's tooltip shows over the toggle.
	Tooltip string
	// Item names an item by class name whose shop card shows over the toggle.
	Item string
	// Ability names an ability whose window shows over the toggle.
	Ability *AbilityTip
	// HoverSound is the game's sound event played as the pointer enters.
	HoverSound string
	// Measure names the toggle in the placement reports of FollowPlacement.
	Measure string
	// Disabled makes the toggle take no changes.
	Disabled bool
	// Text labels the toggle.
	Text string
	// On checks the box.
	On bool
	// OnChange runs with whether the player checked the box.
	OnChange func(p mod.Player, on bool)
}

// Render returns the toggle itself.
func (e Toggle) Render() Node {
	return e
}

// key returns the toggle's key.
func (e Toggle) key() string {
	return e.Key
}

// draw fills the toggle's node.
func (e Toggle) draw(b *builder, n *uipb.Node, _ string) {
	// Encode the props every element shares, then the element's own.
	s := shared{e.Class, &e.Style, e.Hover, e.Enter, e.Exit, e.Tooltip, e.Item, e.Ability, e.HoverSound, e.Cycle, e.Measure}
	s.fill(n)
	n.Kind = uipb.Kind_KIND_INPUT
	n.Disabled = e.Disabled
	if e.OnChange != nil && !e.Disabled {
		b.record(n.Id, handlers{on: e.OnChange})
	}
	n.Text = e.Text
	n.Input = &uipb.Node_Toggle{Toggle: &uipb.Toggle{On: e.On}}
}

// Range is a track with one to eight named handles the player drags, such as
// a minimum, a favored value and a maximum, each a number from Min to Max, 0
// to 1 unless set, stopping at each Step when Step is set. The handles keep
// their order: a handle stops at its neighbors. While the player holds a
// handle a redraw leaves the handles where the player has them, and letting go
// reports every value. Left and right step the active handle from the
// keyboard or a controller, confirm makes the next handle active, and each
// step reports every value at once, as a release. A disabled range takes no
// changes. Changing the handles' names draws a new range.
type Range struct {
	// Key keeps the range's node in a list while the list changes.
	Key string
	// Class names the range's classes in the mod's sheets, separated by spaces.
	Class string
	// Style lays out and paints the range.
	Style Style
	// Hover is drawn over Style while the pointer is over the range.
	Hover *Style
	// Enter is the style the range starts from when it first shows.
	Enter *Style
	// Exit is the style the range eases to as it leaves.
	Exit *Style
	// Cycle swings the range to another style and back while it shows.
	Cycle *Cycle
	// Tooltip is the text the game's tooltip shows over the range.
	Tooltip string
	// Item names an item by class name whose shop card shows over the range.
	Item string
	// Ability names an ability whose window shows over the range.
	Ability *AbilityTip
	// HoverSound is the game's sound event played as the pointer enters.
	HoverSound string
	// Measure names the range in the placement reports of FollowPlacement.
	Measure string
	// Disabled makes the range take no changes.
	Disabled bool
	// Handles are the handles in track order, their values non-decreasing.
	Handles []RangeHandle
	// Min is the least number; with Max also 0 the range is 0 to 1.
	Min float32
	// Max is the greatest number.
	Max float32
	// Step is the distance between the stops, or 0 for none.
	Step float32
	// OnChange runs with every handle's value, in order, when the player lets
	// go of a handle.
	OnChange func(p mod.Player, values []float32)
	// OnHold runs as the player grabs a handle, lets it go, or loses it to a
	// stock overlay, with the handle's name.
	OnHold func(p mod.Player, handle string, phase mod.ActionPhase)
	// OnMove runs with every handle's value, in order, while the player drags
	// a handle, at most ten times a second, so the mod can preview where the
	// hold would land. A mod that previews shows its own values again when
	// OnHold hears the hold cancelled.
	OnMove func(p mod.Player, values []float32)
}

// RangeHandle is one handle of a range: its name, 1 to 64 letters, digits,
// '_', '-' or '.', distinct within the range, and its value.
type RangeHandle struct {
	// Name names the handle in the range's reports.
	Name string
	// Value is where the handle sits on the track.
	Value float32
}

// Render returns the range itself.
func (e Range) Render() Node {
	return e
}

// key returns the range's key.
func (e Range) key() string {
	return e.Key
}

// draw fills the range's node.
func (e Range) draw(b *builder, n *uipb.Node, _ string) {
	// Encode the props every element shares, then the element's own.
	s := shared{e.Class, &e.Style, e.Hover, e.Enter, e.Exit, e.Tooltip, e.Item, e.Ability, e.HoverSound, e.Cycle, e.Measure}
	s.fill(n)
	n.Kind = uipb.Kind_KIND_INPUT
	n.Disabled = e.Disabled
	if !e.Disabled && (e.OnChange != nil || e.OnHold != nil || e.OnMove != nil) {
		b.record(n.Id, handlers{hold: e.hold})
	}

	// Encode the handles in track order.
	handles := make([]*uipb.RangeHandle, len(e.Handles))
	for i, h := range e.Handles {
		handles[i] = &uipb.RangeHandle{Name: h.Name, Value: h.Value}
	}
	n.Input = &uipb.Node_Range{Range: &uipb.Range{
		Handles: handles,
		Min:     e.Min,
		Max:     e.Max,
		Step:    e.Step,
	}}
}

// hold passes a move's values to OnMove, each other phase of a hold to
// OnHold, and a release's values to OnChange.
func (e Range) hold(p mod.Player, event *mod.RangeEvent) {
	if event.GetPhase() == mod.ActionPhaseMoved {
		if e.OnMove != nil {
			e.OnMove(p, event.GetValues())
		}
		return
	}
	if e.OnHold != nil {
		e.OnHold(p, event.GetHandle(), event.GetPhase())
	}
	if e.OnChange != nil && event.GetPhase() == mod.ActionPhaseReleased {
		e.OnChange(p, event.GetValues())
	}
}
