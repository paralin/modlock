package ui

import (
	"maps"
	"strings"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// element is a node the renderer draws: it fills its own node.
type element interface {
	Node
	keyed
	// draw fills n, the element's node at place at, and lays out its children.
	draw(b *builder, n *uipb.Node, at string)
}

// shared are the props every drawn element takes, as draw reads them.
type shared struct {
	// class names the element's classes, separated by spaces.
	class string
	// style is the element's own style.
	style *Style
	// hover is drawn over style while the pointer is over the element.
	hover *Style
	// enter is the style the element starts from when it first shows.
	enter *Style
	// exit is the style the element eases to as it leaves.
	exit *Style
	// tooltip is the text the game's tooltip shows over the element.
	tooltip string
	// item names an item whose shop card shows over the element.
	item string
	// ability names an ability whose window shows over the element.
	ability *AbilityTip
	// hoverSound plays as the pointer enters.
	hoverSound string
	// cycle swings the element to another style and back.
	cycle *Cycle
	// measure names the element in placement reports.
	measure string
}

// fill encodes the props every drawn element shares into n.
func (s *shared) fill(n *uipb.Node) {
	// The style and the hover style over it.
	n.Style = wireStyle(s.style)
	n.Hover = wireStyle(s.hover)

	// The game's windows over the element: a tooltip, an item's shop card
	// and an ability's window.
	n.Tooltip = s.tooltip
	if s.item != "" {
		n.Item = mod.ItemID(s.item)
	}
	if s.ability != nil && s.ability.Name != "" {
		n.Ability = mod.ItemID(s.ability.Name)
		n.AbilityPlayer = uint32(s.ability.Player.Slot())
	}

	// The sound, the motion in and out, and the classes.
	n.HoverSound = s.hoverSound
	n.Enter = wireStyle(s.enter)
	n.Exit = wireStyle(s.exit)
	n.Cycle = cycle(s.cycle)
	n.Classes = classes(s.class)
	n.Measure = s.measure
}

// classes splits an element's class into its names, or nil for none.
func classes(names string) []string {
	if strings.TrimSpace(names) == "" {
		return nil
	}
	return strings.Fields(names)
}

// cycle encodes a cycle.
func cycle(value *Cycle) *uipb.Cycle {
	if value == nil {
		return nil
	}
	return &uipb.Cycle{Style: wireStyle(&value.Style), Seconds: value.Seconds, Count: value.Count}
}

// Panel groups its children.
type Panel struct {
	// Key keeps the panel's node in a list while the list changes.
	Key string
	// Class names the panel's classes in the mod's sheets, separated by spaces.
	Class string
	// Style lays out and paints the panel.
	Style Style
	// Hover is drawn over Style while the pointer is over the panel.
	Hover *Style
	// Enter is the style the panel starts from when it first shows.
	Enter *Style
	// Exit is the style the panel eases to as it leaves.
	Exit *Style
	// Cycle swings the panel to another style and back while it shows.
	Cycle *Cycle
	// Tooltip is the text the game's tooltip shows over the panel.
	Tooltip string
	// Item names an item by class name whose shop card shows over the panel.
	Item string
	// Ability names an ability whose window shows over the panel.
	Ability *AbilityTip
	// HoverSound is the game's sound event played as the pointer enters.
	HoverSound string
	// Measure names the panel in the placement reports of FollowPlacement.
	Measure string
	// Children are the nodes the panel holds.
	Children Node
}

// Render returns the panel itself.
func (e Panel) Render() Node {
	return e
}

// key returns the panel's key.
func (e Panel) key() string {
	return e.Key
}

// draw fills the panel's node and lays out its children.
func (e Panel) draw(b *builder, n *uipb.Node, at string) {
	// Encode the props every element shares, then the element's own.
	s := shared{e.Class, &e.Style, e.Hover, e.Enter, e.Exit, e.Tooltip, e.Item, e.Ability, e.HoverSound, e.Cycle, e.Measure}
	s.fill(n)
	n.Kind = uipb.Kind_KIND_PANEL
	n.Children = b.place(e.Children, at+"/", nil)
}

// Button holds its children and calls OnPress with the player who pressed it.
// Players press buttons while they have a cursor. Sound is the game's sound
// event the press plays, such as "UI.MainMenu.Activate", and a disabled
// button takes no presses.
type Button struct {
	// Key keeps the button's node in a list while the list changes.
	Key string
	// Class names the button's classes in the mod's sheets, separated by spaces.
	Class string
	// Style lays out and paints the button.
	Style Style
	// Hover is drawn over Style while the pointer is over the button.
	Hover *Style
	// Enter is the style the button starts from when it first shows.
	Enter *Style
	// Exit is the style the button eases to as it leaves.
	Exit *Style
	// Cycle swings the button to another style and back while it shows.
	Cycle *Cycle
	// Tooltip is the text the game's tooltip shows over the button.
	Tooltip string
	// Item names an item by class name whose shop card shows over the button.
	Item string
	// Ability names an ability whose window shows over the button.
	Ability *AbilityTip
	// HoverSound is the game's sound event played as the pointer enters.
	HoverSound string
	// Measure names the button in the placement reports of FollowPlacement.
	Measure string
	// Sound is the game's sound event the press plays.
	Sound string
	// Disabled makes the button take no presses.
	Disabled bool
	// OnPress runs with the player who pressed the button.
	OnPress func(p mod.Player)
	// Children are the nodes the button holds.
	Children Node
}

// Render returns the button itself.
func (e Button) Render() Node {
	return e
}

// key returns the button's key.
func (e Button) key() string {
	return e.Key
}

// draw fills the button's node.
func (e Button) draw(b *builder, n *uipb.Node, at string) {
	// Encode the props every element shares, then the element's own.
	s := shared{e.Class, &e.Style, e.Hover, e.Enter, e.Exit, e.Tooltip, e.Item, e.Ability, e.HoverSound, e.Cycle, e.Measure}
	s.fill(n)
	n.Kind = uipb.Kind_KIND_BUTTON
	n.Sound = e.Sound
	n.Disabled = e.Disabled

	// A disabled button's press runs nothing, whoever sends it.
	if e.OnPress != nil && !e.Disabled {
		b.record(n.Id, handlers{press: e.OnPress})
	}
	n.Children = b.place(e.Children, at+"/", nil)
}

// Label shows text: Text, or the game's text for Token in the player's
// language, with each {s:name} place in it filled from Variables. A Clock's
// time stands in for Text, or fills Token's {s:clock} place.
type Label struct {
	// Key keeps the label's node in a list while the list changes.
	Key string
	// Class names the label's classes in the mod's sheets, separated by spaces.
	Class string
	// Style lays out and paints the label.
	Style Style
	// Hover is drawn over Style while the pointer is over the label.
	Hover *Style
	// Enter is the style the label starts from when it first shows.
	Enter *Style
	// Exit is the style the label eases to as it leaves.
	Exit *Style
	// Cycle swings the label to another style and back while it shows.
	Cycle *Cycle
	// Tooltip is the text the game's tooltip shows over the label.
	Tooltip string
	// Item names an item by class name whose shop card shows over the label.
	Item string
	// Ability names an ability whose window shows over the label.
	Ability *AbilityTip
	// HoverSound is the game's sound event played as the pointer enters.
	HoverSound string
	// Measure names the label in the placement reports of FollowPlacement.
	Measure string
	// Text is the label's text.
	Text string
	// Token names the game's localized text to show in place of Text.
	Token string
	// Variables fill each {s:name} place in Token's text.
	Variables map[string]string
	// Clock counts a time in the player's game.
	Clock *Clock
}

// Render returns the label itself.
func (e Label) Render() Node {
	return e
}

// key returns the label's key.
func (e Label) key() string {
	return e.Key
}

// draw fills the label's node.
func (e Label) draw(_ *builder, n *uipb.Node, _ string) {
	// Encode the props every element shares, then the element's own.
	s := shared{e.Class, &e.Style, e.Hover, e.Enter, e.Exit, e.Tooltip, e.Item, e.Ability, e.HoverSound, e.Cycle, e.Measure}
	s.fill(n)
	n.Kind = uipb.Kind_KIND_LABEL
	n.Text = e.Text
	n.Token = e.Token
	n.Variables = maps.Clone(e.Variables)
	n.Clock = clock(e.Clock)
}

// Clock counts a label's time in the player's game, so the mod draws it once
// and not every second. It starts at Seconds as the player first sees it and
// counts down to zero, or up when Up is set, unless Paused. A change to any of
// its fields starts the count again from Seconds; change Run to restart the
// same clock, such as at each round.
type Clock struct {
	// Seconds is the time the clock starts from.
	Seconds float64
	// Up counts up from Seconds in place of down to zero.
	Up bool
	// Paused holds the clock at its time.
	Paused bool
	// Format writes the clock's time; unset is ClockMinutes.
	Format ClockFormat
	// Run restarts the same clock each time it changes.
	Run uint32
}

// Image shows an image from the game's content, such as
// "file://{images}/hud/icon.png".
type Image struct {
	// Key keeps the image's node in a list while the list changes.
	Key string
	// Class names the image's classes in the mod's sheets, separated by spaces.
	Class string
	// Style lays out and paints the image.
	Style Style
	// Hover is drawn over Style while the pointer is over the image.
	Hover *Style
	// Enter is the style the image starts from when it first shows.
	Enter *Style
	// Exit is the style the image eases to as it leaves.
	Exit *Style
	// Cycle swings the image to another style and back while it shows.
	Cycle *Cycle
	// Tooltip is the text the game's tooltip shows over the image.
	Tooltip string
	// Item names an item by class name whose shop card shows over the image.
	Item string
	// Ability names an ability whose window shows over the image.
	Ability *AbilityTip
	// HoverSound is the game's sound event played as the pointer enters.
	HoverSound string
	// Measure names the image in the placement reports of FollowPlacement.
	Measure string
	// Src is the image's path in the game's content.
	Src string
	// Scaling fits the picture into the image's box.
	Scaling Scaling
}

// Render returns the image itself.
func (e Image) Render() Node {
	return e
}

// key returns the image's key.
func (e Image) key() string {
	return e.Key
}

// draw fills the image's node.
func (e Image) draw(_ *builder, n *uipb.Node, _ string) {
	// Encode the props every element shares, then the element's own.
	s := shared{e.Class, &e.Style, e.Hover, e.Enter, e.Exit, e.Tooltip, e.Item, e.Ability, e.HoverSound, e.Cycle, e.Measure}
	s.fill(n)
	n.Kind = uipb.Kind_KIND_IMAGE
	n.Image = e.Src
	n.Scaling = scaling(e.Scaling)
}

// Avatar shows the Steam picture of the player with SteamID.
type Avatar struct {
	// Key keeps the avatar's node in a list while the list changes.
	Key string
	// Class names the avatar's classes in the mod's sheets, separated by spaces.
	Class string
	// Style lays out and paints the avatar.
	Style Style
	// Hover is drawn over Style while the pointer is over the avatar.
	Hover *Style
	// Enter is the style the avatar starts from when it first shows.
	Enter *Style
	// Exit is the style the avatar eases to as it leaves.
	Exit *Style
	// Cycle swings the avatar to another style and back while it shows.
	Cycle *Cycle
	// Tooltip is the text the game's tooltip shows over the avatar.
	Tooltip string
	// Item names an item by class name whose shop card shows over the avatar.
	Item string
	// Ability names an ability whose window shows over the avatar.
	Ability *AbilityTip
	// HoverSound is the game's sound event played as the pointer enters.
	HoverSound string
	// Measure names the avatar in the placement reports of FollowPlacement.
	Measure string
	// SteamID is whose picture the avatar shows.
	SteamID uint64
}

// Render returns the avatar itself.
func (e Avatar) Render() Node {
	return e
}

// key returns the avatar's key.
func (e Avatar) key() string {
	return e.Key
}

// draw fills the avatar's node.
func (e Avatar) draw(_ *builder, n *uipb.Node, _ string) {
	// Encode the props every element shares, then the element's own.
	s := shared{e.Class, &e.Style, e.Hover, e.Enter, e.Exit, e.Tooltip, e.Item, e.Ability, e.HoverSound, e.Cycle, e.Measure}
	s.fill(n)
	n.Kind = uipb.Kind_KIND_AVATAR
	n.SteamId = e.SteamID
}

// Hero shows a picture of a hero, by the game's hero id.
type Hero struct {
	// Key keeps the hero's node in a list while the list changes.
	Key string
	// Class names the hero's classes in the mod's sheets, separated by spaces.
	Class string
	// Style lays out and paints the hero.
	Style Style
	// Hover is drawn over Style while the pointer is over the hero.
	Hover *Style
	// Enter is the style the hero starts from when it first shows.
	Enter *Style
	// Exit is the style the hero eases to as it leaves.
	Exit *Style
	// Cycle swings the hero to another style and back while it shows.
	Cycle *Cycle
	// Tooltip is the text the game's tooltip shows over the hero.
	Tooltip string
	// Item names an item by class name whose shop card shows over the hero.
	Item string
	// Ability names an ability whose window shows over the hero.
	Ability *AbilityTip
	// HoverSound is the game's sound event played as the pointer enters.
	HoverSound string
	// Measure names the hero in the placement reports of FollowPlacement.
	Measure string
	// Hero is the hero's id, as Pawn.Hero and mod.Heroes give it.
	Hero uint32
	// Look is which of the game's pictures of the hero to show.
	Look HeroLook
	// Scaling fits the picture into the element's box.
	Scaling Scaling
}

// Render returns the hero itself.
func (e Hero) Render() Node {
	return e
}

// key returns the hero's key.
func (e Hero) key() string {
	return e.Key
}

// draw fills the hero's node.
func (e Hero) draw(_ *builder, n *uipb.Node, _ string) {
	// Encode the props every element shares, then the element's own.
	s := shared{e.Class, &e.Style, e.Hover, e.Enter, e.Exit, e.Tooltip, e.Item, e.Ability, e.HoverSound, e.Cycle, e.Measure}
	s.fill(n)
	n.Kind = uipb.Kind_KIND_HERO_IMAGE
	n.Hero = int32(e.Hero)
	n.HeroLook = heroLook(e.Look)
	n.Scaling = scaling(e.Scaling)
}
