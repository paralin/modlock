--!strict
-- types holds the types of an interface: the style and the props each element
-- takes, and what its handlers receive. @modlock/ui exports each of them, for
-- a mod to name as ui.Style.

local modlock = require("@modlock")

-- Player, Wheel and the others are the library's types the interface takes.
type Player = modlock.Player
type GameAction = modlock.GameAction
type ActionPhase = modlock.ActionPhase
type Overlay = modlock.Overlay
type Bounds = modlock.Bounds
type UiPlacementEvent = modlock.UiPlacementEvent
type Wheel = modlock.Wheel
type RangeEvent = modlock.RangeEvent

-- Length is a size: pixels, a percentage of the parent such as "50%", "fit"
-- to size to the children, or "fill" to share the space left in the parent's
-- flow.
export type Length = number | string

-- Edges are distances in pixels: one for every side, { vertical, horizontal },
-- or { top, right, bottom, left }.
export type Edges = number | { number }

-- Overflow decides what happens to children that do not fit: "squish" shrinks
-- them, "clip" cuts them off, "scroll" lets the player scroll to them, and
-- "show" draws them outside the element.
export type Overflow = "squish" | "clip" | "scroll" | "show"

-- Gradient blends colors across an element in place of its background. The
-- colors run down by default; at places each color from 0 to 1, spaced evenly
-- when unset.
export type Gradient = {
	-- shape is the direction the colors run, or "radial" from the center.
	shape: ("down" | "right" | "up" | "left" | "radial")?,
	-- colors are the colors in order.
	colors: { string },
	-- at places each color, from 0 to 1.
	at: { number }?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- Shadow is a soft shadow, offset by x and y and softened by blur, in pixels.
-- Spread grows a box's shadow in pixels, or strengthens a text shadow, where
-- 0 draws it at full strength; inset draws a box's shadow inside its edge.
export type Shadow = {
	-- x and y offset the shadow.
	x: number?,
	y: number?,
	-- blur softens it.
	blur: number?,
	-- spread grows or strengthens it.
	spread: number?,
	-- color is its color.
	color: string,
	-- inset draws it inside the box's edge.
	inset: boolean?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- Transition animates each change of an element's style, and the move to its
-- hover style and back, over seconds after delay. Easing is "out" unless set.
export type Transition = {
	-- seconds is how long each change takes.
	seconds: number,
	-- delay is how long each change waits first.
	delay: number?,
	-- easing shapes the change's speed.
	easing: ("out" | "in" | "inOut" | "linear")?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- Style lays out and paints an element. Colors are "#rrggbb" or "#rrggbbaa".
export type Style = {
	-- width and height size the element.
	width: Length?,
	height: Length?,
	-- minWidth, maxWidth, minHeight and maxHeight bound the element's size.
	minWidth: Length?,
	maxWidth: Length?,
	minHeight: Length?,
	maxHeight: Length?,
	-- flow places the children in a column or a row, or in columns or rows
	-- that wrap where one is full; unset stacks them.
	flow: ("down" | "right" | "downWrap" | "rightWrap")?,
	-- x and y place the element at an offset from its parent's top left
	-- corner, in pixels or a percent of the parent, outside the parent's flow.
	x: Length?,
	y: Length?,
	-- zIndex draws the element above its siblings with a lower index.
	zIndex: number?,
	-- overflow decides what children that do not fit do, across and down.
	overflow: Overflow?,
	-- overflowX and overflowY set overflow for one direction.
	overflowX: Overflow?,
	overflowY: Overflow?,
	-- horizontalAlign and verticalAlign place the element in its parent.
	horizontalAlign: ("left" | "center" | "right")?,
	verticalAlign: ("top" | "center" | "bottom")?,
	-- margin is the space outside the element, padding the space inside.
	margin: Edges?,
	padding: Edges?,
	-- background fills the element, and color colors its text.
	background: string?,
	color: string?,
	-- fontSize is the text's size in pixels.
	fontSize: number?,
	-- bold sets the text in bold.
	bold: boolean?,
	-- textAlign aligns the text in the element.
	textAlign: ("left" | "center" | "right")?,
	-- borderRadius rounds the corners, in pixels.
	borderRadius: number?,
	-- opacity fades the element and its children, from 0 to 1.
	opacity: number?,
	-- face is one of the game's typefaces: "body" its text, "block" the
	-- capitals of its clock and titles, "serif" its menus.
	face: ("body" | "block" | "serif")?,
	-- uppercase sets the text in capitals.
	uppercase: boolean?,
	-- letterSpacing widens the space between letters, in pixels.
	letterSpacing: number?,
	-- shadow draws a soft drop shadow under the text, to read over the world.
	shadow: boolean?,
	-- textShadow draws this shadow under the text in place of shadow's.
	textShadow: Shadow?,
	-- borderWidth and borderColor draw a line around the element's edge; it
	-- shows only when both are set.
	borderWidth: number?,
	borderColor: string?,
	-- gradient fills the element in place of its background.
	gradient: Gradient?,
	-- boxShadow draws a shadow around or inside the element's box.
	boxShadow: Shadow?,
	-- tint washes the element and its children with a color, recoloring a
	-- white icon.
	tint: string?,
	-- saturation, brightness and contrast scale the colors; 1 leaves them.
	saturation: number?,
	brightness: number?,
	contrast: number?,
	-- blur blurs the element and its children by a radius in pixels.
	blur: number?,
	-- italic slants the text.
	italic: boolean?,
	-- weight sets the text's weight in place of bold.
	weight: ("thin" | "light" | "normal" | "medium" | "semiBold" | "bold" | "black")?,
	-- lineHeight is the height of each line of text, in pixels.
	lineHeight: number?,
	-- noWrap keeps the text on one line.
	noWrap: boolean?,
	-- textOverflow ends text that does not fit with an "ellipsis", "shrink"s
	-- it until it fits, or "clip"s it at the edge.
	textOverflow: ("ellipsis" | "shrink" | "clip")?,
	-- decoration draws a line under or through the text.
	decoration: ("underline" | "strike")?,
	-- translate moves the element as drawn by { x, y } pixels.
	translate: { number }?,
	-- scale scales the element as drawn: one factor, or { x, y }.
	scale: (number | { number })?,
	-- rotate turns the element clockwise, in degrees.
	rotate: number?,
	-- origin is the point the element scales and turns about, as { x, y }
	-- percents of its size; unset is its center.
	origin: { number }?,
	-- transition animates each change of the style: seconds, or a Transition.
	-- Animate transform, opacity and colors; size and placement animate too,
	-- but move the element's neighbors each frame.
	transition: (number | Transition)?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- HudPart is a part of the game's own HUD: "levelUp" the notice for each
-- boon, ability point and power increase, "ownHealth" the player's health bar
-- with its shields and regeneration, "topBar" the bar of team scores,
-- portraits and clock across the top, "ammo" the clip ring, count and ammo
-- warnings at the crosshair, "souls" the souls and level readout, "minimap"
-- the minimap with its hints and district name, "abilities" the ability and
-- active item bar, "status" the game's mark in the top-left corner, "stats"
-- the weapon, spirit and vitality stats at the lower left, "heroPicker" the
-- screen a player without a hero picks one on, "brokerCountdown" the
-- countdown in the Broker's window, "minimapPlayers" every player's icon on
-- the minimap, the player's own included, "inventory" the purchased items
-- beside the stats, "crosshair" the crosshair with its clip ring, ammo count
-- and stamina pips, "castFailed" the notice of an ability the player could
-- not cast, "eventIndicators" the icons and numbers the game floats at each
-- event that affects the player, "statusIndicators" only those that name a
-- crowd control status, such as a stun, "killFeed" the feed of kills and
-- other match events, "objectives" the health of each team's objectives,
-- "hints" the game's tips beside the crosshair, "offscreenAttackers" the
-- markers at the screen's edge that point to an enemy out of view,
-- "damagedTarget" the badge and health bar of the enemy the player last hurt,
-- "damageReport" the report of damage taken and dealt after a death,
-- "testingTools" the sandbox's test tools panel, "playtestNotice" the notice
-- over a playtest build's HUD, "shopPrompt" the shop's sign and prompt while
-- the player stands at a shop, "unitMarkers" the markers with a distance over
-- players and other units, "flexSlotNotice" the notice that a flex item slot
-- unlocked, "abilityReminders" the reminders under the abilities to hold a
-- key to unlock or upgrade one, "quickbuy" the bar of the next items the
-- player marked to buy, beside the items, and "all" the whole HUD but the
-- mods' own interfaces, the game's menus, tooltips and its chat, for a screen
-- that takes the player's whole view. Whatever a part does not name stays.
export type HudPart =
	"levelUp"
	| "ownHealth"
	| "topBar"
	| "ammo"
	| "souls"
	| "minimap"
	| "abilities"
	| "status"
	| "stats"
	| "heroPicker"
	| "brokerCountdown"
	| "minimapPlayers"
	| "inventory"
	| "crosshair"
	| "castFailed"
	| "eventIndicators"
	| "statusIndicators"
	| "killFeed"
	| "objectives"
	| "hints"
	| "offscreenAttackers"
	| "damagedTarget"
	| "damageReport"
	| "testingTools"
	| "playtestNotice"
	| "shopPrompt"
	| "unitMarkers"
	| "flexSlotNotice"
	| "abilityReminders"
	| "quickbuy"
	| "all"

-- Element is one element of an interface, as its function builds it.
export type Element = {
	-- type names the element, such as "panel".
	type: string,
	-- props are the table the element was built from.
	props: { [any]: any },
	-- key keeps the element's place in a list.
	key: string?,
}

-- Child is anything an element may hold: an element, text, which becomes a
-- label, a list of children, or false or nil for nothing. A list holds any
-- values, so a typed list such as { Element } passes as it is; each element
-- in it was checked as its function built it.
export type Child = Element | string | number | boolean | { any }

-- AbilityTip is the game's own window for an ability, in the player's
-- language: name is the ability's class name, such as "ability_bebop_hook",
-- and player is whose hero the window reads its numbers from, a hero that
-- stands on the map, such as a bot that plays it.
export type AbilityTip = {
	-- name is the ability's class name.
	name: string,
	-- player is whose hero the window reads.
	player: Player,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- Cycle swings an element from its style to style and back, each way taking
-- seconds, count times or, without a count, while it shows.
export type Cycle = {
	-- style is the style the element swings to.
	style: Style,
	-- seconds is how long each way takes.
	seconds: number,
	-- count is how many times it swings.
	count: number?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- Scaling fits a picture into its element's box: "fit" shows it whole,
-- "cover" fills the box and crops, "stretch" fills the box and stretches,
-- "fitWidth" and "fitHeight" fit one side, and "none" draws it at its own
-- size.
export type Scaling = "fit" | "cover" | "stretch" | "fitWidth" | "fitHeight" | "none"

-- HeroLook is one of the game's pictures of a hero: "small" the square
-- portrait of the kill feed, "card" the hero picker's tall card, "icon" the
-- round icon, "vertical" the hero grid's narrow portrait, "topBar" the top
-- bar's portrait and "minimap" the minimap icon.
export type HeroLook = "small" | "card" | "icon" | "vertical" | "topBar" | "minimap"

-- Each element's props below repeat the props every drawn element takes, so
-- a strict mod's table is checked against one sealed type: class names the
-- element's classes in the mod's sheets, separated by spaces; hover is the
-- style drawn over style while the pointer is over the element; tooltip is
-- the text the game's tooltip shows then, item names an item by class name,
-- such as "upgrade_ability_power_shard", whose shop card shows instead,
-- ability names an ability whose window shows instead of either, and
-- hoverSound is the game's sound event played as the pointer enters, such as
-- "UI.MainMenu.Hover"; measure names the element in the placement reports
-- of followPlacement; enter is the style the element starts from when it
-- first shows, exit the style it eases to as it leaves, and cycle swings it
-- to another style and back while it shows. key keeps a list child's place.
-- An element with a tooltip, item, ability or hoverSound takes the pointer,
-- so the game behind it does not.

-- PanelProps lay out a panel, which groups its children.
export type PanelProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	hover: Style?,
	tooltip: string?,
	item: string?,
	ability: AbilityTip?,
	hoverSound: string?,
	measure: string?,
	enter: Style?,
	exit: Style?,
	cycle: Cycle?,
	[number]: Child?,
}

-- LabelProps show text: the label's text children, joined, or the game's
-- text for token in the player's language, with each {s:name} place in it
-- filled from variables.
export type LabelProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	hover: Style?,
	tooltip: string?,
	item: string?,
	ability: AbilityTip?,
	hoverSound: string?,
	measure: string?,
	enter: Style?,
	exit: Style?,
	cycle: Cycle?,
	token: string?,
	variables: { [string]: string | number }?,
	[number]: Child?,
}

-- ImageProps show an image from the game's content, such as
-- "file://{images}/hud/icon.png".
export type ImageProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	hover: Style?,
	tooltip: string?,
	item: string?,
	ability: AbilityTip?,
	hoverSound: string?,
	measure: string?,
	enter: Style?,
	exit: Style?,
	cycle: Cycle?,
	src: string,
	scaling: Scaling?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- HeroProps show a picture of hero, by the game's hero id.
export type HeroProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	hover: Style?,
	tooltip: string?,
	item: string?,
	ability: AbilityTip?,
	hoverSound: string?,
	measure: string?,
	enter: Style?,
	exit: Style?,
	cycle: Cycle?,
	hero: number,
	look: HeroLook?,
	scaling: Scaling?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- AvatarProps show the Steam picture of the player with steamId, a decimal
-- string as Connection.steamId holds it.
export type AvatarProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	hover: Style?,
	tooltip: string?,
	item: string?,
	ability: AbilityTip?,
	hoverSound: string?,
	measure: string?,
	enter: Style?,
	exit: Style?,
	cycle: Cycle?,
	steamId: string,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- ButtonProps make a button, which holds its children and calls onPress with
-- the player who pressed it. Players press buttons while they have a cursor.
-- sound is the game's sound event the press plays, such as
-- "UI.MainMenu.Activate", and a disabled button takes no presses.
export type ButtonProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	hover: Style?,
	tooltip: string?,
	item: string?,
	ability: AbilityTip?,
	hoverSound: string?,
	measure: string?,
	enter: Style?,
	exit: Style?,
	cycle: Cycle?,
	sound: string?,
	disabled: boolean?,
	onPress: ((player: Player) -> ())?,
	[number]: Child?,
}

-- EntryProps make a box the player types a line into: value is its text,
-- placeholder the faint text it shows empty, and maxLength its limit in
-- characters, 100 unless set, and at most 240 bytes of text. A disabled
-- input takes no changes.
export type EntryProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	hover: Style?,
	tooltip: string?,
	item: string?,
	ability: AbilityTip?,
	hoverSound: string?,
	measure: string?,
	enter: Style?,
	exit: Style?,
	cycle: Cycle?,
	disabled: boolean?,
	value: string?,
	placeholder: string?,
	maxLength: number?,
	onChange: ((player: Player, text: string) -> ())?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- RangeHandle is one handle of a range: its name, 1 to 64 letters, digits,
-- '_', '-' or '.', distinct within the range, and its value.
export type RangeHandle = {
	name: string,
	value: number,
}

-- RangeProps make a track with one to eight handles the player drags, in
-- order, each a number from min to max, 0 to 1 unless set, stopping at each
-- step when step is set. A handle stops at its neighbors. While the player
-- holds a handle a redraw leaves the handles where the player has them.
-- onChange runs with every value as the player lets go of a handle, and
-- onHold with each grab, release and cancellation by the handle's name.
-- onMove runs with every value while the player drags a handle, at most ten
-- times a second, so the mod can preview the hold; on a cancellation the mod
-- shows its own values again. Left and right step the active handle from the
-- keyboard or a controller, confirm makes the next handle active, and each
-- step reports every value at once, as a release. Changing the handles' names
-- draws a new range.
export type RangeProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	hover: Style?,
	tooltip: string?,
	item: string?,
	ability: AbilityTip?,
	hoverSound: string?,
	measure: string?,
	enter: Style?,
	exit: Style?,
	cycle: Cycle?,
	disabled: boolean?,
	handles: { RangeHandle },
	min: number?,
	max: number?,
	step: number?,
	onChange: ((player: Player, values: { number }) -> ())?,
	onHold: ((player: Player, handle: string, phase: ActionPhase) -> ())?,
	onMove: ((player: Player, values: { number }) -> ())?,
	[number]: never,
}

-- SliderProps make a bar the player drags to a number from min to max, 0 to
-- 1 unless set, stopping at each step when step is set. onWheel receives one
-- wheel step and its pointer anchor while enabled.
export type SliderProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	hover: Style?,
	tooltip: string?,
	item: string?,
	ability: AbilityTip?,
	hoverSound: string?,
	measure: string?,
	enter: Style?,
	exit: Style?,
	cycle: Cycle?,
	disabled: boolean?,
	value: number?,
	min: number?,
	max: number?,
	step: number?,
	onChange: ((player: Player, value: number) -> ())?,
	onWheel: ((player: Player, wheel: Wheel) -> ())?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- ToggleProps make a box the player checks, labeled by its text children.
export type ToggleProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	hover: Style?,
	tooltip: string?,
	item: string?,
	ability: AbilityTip?,
	hoverSound: string?,
	measure: string?,
	enter: Style?,
	exit: Style?,
	cycle: Cycle?,
	disabled: boolean?,
	on: boolean?,
	onChange: ((player: Player, on: boolean) -> ())?,
	[number]: Child?,
}

-- DropdownProps let the player pick one of options; selected is its index,
-- from 0.
export type DropdownProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	hover: Style?,
	tooltip: string?,
	item: string?,
	ability: AbilityTip?,
	hoverSound: string?,
	measure: string?,
	enter: Style?,
	exit: Style?,
	cycle: Cycle?,
	disabled: boolean?,
	options: { string },
	selected: number?,
	onChange: ((player: Player, index: number) -> ())?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- ListRow is one row of a list: its key, 1 to 64 bytes, the rank and sort
-- text that order the rows, least rank first, then by key, and
-- the fields its template's "{field}" names show, at most sixteen, each named
-- by letters, digits and '_'.
export type ListRow = {
	key: string,
	rank: number?,
	sort: string?,
	fields: { [string]: string }?,
}

-- ListProps make a list that scrolls its rows, drawing only those in view.
-- rowHeight is each row's height in pixels, from 1 to 1000, and row the
-- template each row is drawn from: a panel, label or image holding at most
-- fifteen more, with no buttons or inputs. The mod holds the rows, and the
-- list's node carries only the window of them the player's screen shows,
-- which the screen asks for as the player scrolls, so a list of ten thousand
-- rows costs a draw what a list of a hundred does. Of two rows with one key,
-- the last counts. The rows table is ordered once, so drawing the same table
-- again costs its window; a mod changes the rows by passing a new table. The
-- host takes at most 20,000 rows in a list.
--
-- The player focuses a row with the arrow keys or the controller, and
-- chooses it with Enter, the controller's confirm or a click, which calls
-- onChange with the row's key. The focus stays on its row as rows come and
-- go. The mod keeps the chosen row and draws it back as selected, which shows
-- while its row is in the list. focusStyle and selectedStyle paint the
-- focused and the selected row over the row's own style.
export type ListProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	hover: Style?,
	tooltip: string?,
	item: string?,
	ability: AbilityTip?,
	hoverSound: string?,
	measure: string?,
	enter: Style?,
	exit: Style?,
	cycle: Cycle?,
	rowHeight: number,
	row: Child,
	rows: { ListRow },
	selected: string?,
	focusStyle: Style?,
	selectedStyle: Style?,
	onChange: ((player: Player, key: string) -> ())?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- LayoutProps load a layout from the mod's content addon: src is its path
-- there, such as "shop.xml", and data is the JSON value its script reads
-- with Modlock.data.
export type LayoutProps = {
	key: (string | number)?,
	class: string?,
	style: Style?,
	src: string,
	data: any,
	-- measure names the layout in the placement reports of followPlacement.
	measure: string?,
	-- bindings name panels of the layout by id and set each one's text,
	-- visibility, classes, style or image, or take its presses, while the layout keeps its own fonts,
	-- art and localization. A property a binding leaves unset keeps the
	-- layout's own value. A layout with bindings takes presses only from its
	-- bindings that have onPress.
	bindings: { [string]: Binding }?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- FragmentProps group children without a panel of their own.
export type FragmentProps = {
	key: (string | number)?,
	[number]: Child?,
}

-- ShownAbility is the ability abilityDisplay shows in one slot.
export type ShownAbility = {
	-- name is the ability's class name, whose window the game shows over it.
	name: string,
	-- image is its picture, a path in the game's content as an image's src.
	image: string,
	-- upgrades holds its bought tiers as Ability.upgrades: bit 0 unlocks it.
	upgrades: number?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- AbilityRow is the four abilities, in slot order, shown for one player.
export type AbilityRow = {
	-- player is whose row it is.
	player: Player,
	-- abilities holds slots 1 to 4; a nil slot shows the game's own.
	abilities: { ShownAbility? },
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- MinimapBounds gives the world-space X and Y bounds of a map's minimap.
export type MinimapBounds = {
	-- minX is the west world coordinate.
	minX: number,
	-- minY is the south world coordinate.
	minY: number,
	-- maxX is the east world coordinate.
	maxX: number,
	-- maxY is the north world coordinate.
	maxY: number,
	-- A key of another name is a mistake.
	[number]: never,
}

-- MinimapMarker draws one custom marker on the game's minimap at world (x, y).
export type MinimapMarker = {
	-- id names the marker so updates move or recolor it in place.
	id: string,
	-- x is the world X coordinate.
	x: number,
	-- y is the world Y coordinate.
	y: number,
	-- image is a content image path (supporting "{addon}"); nil draws a dot.
	image: string?,
	-- color tints the image or fills the dot as "#rrggbb" or "#rrggbbaa".
	color: string?,
	-- size is the marker's width and height in pixels (4 to 128).
	size: number?,
	-- zIndex is the stacking order on the minimap.
	zIndex: number?,
	-- A key of another name is a mistake.
	[number]: never,
}

-- TopBarBadge draws a small badge over a corner of a player's top-bar portrait.
export type TopBarBadge = {
	-- image is a content image path (supporting "{addon}").
	image: string?,
	-- color tints the image or fills the badge background.
	color: string?,
	-- text is an optional short label on the badge.
	text: string?,
	-- size is the badge's size in pixels (8 to 40).
	size: number?,
	-- A key of another name is a mistake.
	[number]: never,
}

-- TopBarRow customizes one player's portrait and badge on the game's top bar.
export type TopBarRow = {
	-- player is whose top-bar portrait the row customizes.
	player: Player,
	-- portrait replaces the player's hero portrait (supporting "{addon}").
	portrait: string?,
	-- badge draws a small badge over the player's portrait.
	badge: TopBarBadge?,
	-- badges draws additional small badges side-by-side over the portrait (at most 4 total).
	badges: { TopBarBadge }?,
	-- A key of another name is a mistake.
	[number]: never,
}

-- ItemDisplayOverride replaces a base item's icon, name and description.
export type ItemDisplayOverride = {
	-- item is the base item's class name, such as "upgrade_magic_carpet".
	item: string,
	-- cssClass is the base item's Panorama CSS class from abilities.vdata.
	cssClass: string?,
	-- image replaces the item's icon (supporting "{addon}").
	image: string?,
	-- name replaces the item's display name on the active bar and tooltip.
	name: string?,
	-- description replaces the item's description body in its tooltip.
	description: string?,
	-- hideTier hides the base item's tier badge, tier bonus and broker tier label in its tooltip.
	hideTier: boolean?,
	-- hidePrice hides the base item's soul cost in its tooltip.
	hidePrice: boolean?,
	-- A key of another name is a mistake.
	[number]: never,
}

-- AbilityBarHandler takes a click on the ability in slot, 0 to 3.
export type AbilityBarHandler = (player: Player, slot: number) -> ()

-- ActionHandler takes one phase of a game action player used.
export type ActionHandler = (player: Player, phase: ActionPhase) -> ()

-- OverlayHandler takes the stock overlay that now holds player's input.
export type OverlayHandler = (player: Player, overlay: Overlay) -> ()

-- Binding sets one named panel of a layout: text replaces its text, or token
-- with the game's text for it in the player's language, each {s:name} place
-- filled from variables. visible shows or hides it, class adds classes from
-- the layout's sheets, and style sets its inline style. A property the
-- binding drops returns to the author's value, except src, which sets an
-- image's picture from the game's content and stays until the layout loads
-- again, since the game cannot read a picture back. onPress runs with the
-- player who pressed it.
export type Binding = {
	text: string?,
	token: string?,
	variables: { [string]: string | number }?,
	visible: boolean?,
	class: string?,
	style: Style?,
	src: string?,
	onPress: ((player: Player) -> ())?,
}

-- Placement is where a player's screen places the interface, in layout units
-- from the screen's top left, where the screen is 1080 units tall: the
-- screen's size, the HUD's frame, which is the middle 16:9 of a wider screen
-- whose player keeps the HUD there, and the box of each element whose
-- measure names it.
export type Placement = {
	screen: Bounds,
	hud: Bounds,
	measured: { [string]: Bounds },
}

-- PlacementHandler takes where player's screen places the interface.
export type PlacementHandler = (player: Player, placement: Placement) -> ()

-- TimelineStep is one moment of a timeline, at seconds from its start, 0 to
-- 60. From then on the elements whose measure the step names take its look:
-- class adds classes from the mod's sheets, separated by spaces, and style is
-- laid over each element's own, setting, as a hover does, only what the
-- element's style sets or what has a resting value. A step's look replaces
-- the look an earlier step gave the same measure. sound plays the game's
-- sound event, cut after seconds unless seconds is zero.
export type TimelineStep = {
	at: number,
	measure: string?,
	class: string?,
	style: Style?,
	sound: string?,
	seconds: number?,
}

-- Timeline is a timed presentation: its steps run on the player's own time,
-- or, with clock "game", hold while the game is paused.
export type Timeline = {
	clock: ("wall" | "game")?,
	steps: { TimelineStep },
}

return {}
