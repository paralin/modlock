--!strict
-- ui draws each player's interface from a tree of elements. Each element is
-- one table: its props under their names and its children in its list part.
-- A component is a plain function that returns an element.
--
--   local ui = require("@modlock/ui")
--
--   ui.show(player, ui.panel { style = { flow = "down" },
--   	ui.label { style = { fontSize = 32 }, `Round {round}` },
--   	ui.button { onPress = ready, "Ready" },
--   })
--
-- The engine lays the tree out as flat nodes and sends the host only the
-- nodes that changed since the screen the player holds. A node keeps its id
-- while its element keeps its place in the tree; a list child with a key
-- keeps its place by the key, wherever it moves in the list.

local modlock = require("@modlock")
local element = require("@modlock/interface/element")
local list = require("@modlock/interface/list")
local screen = require("@modlock/interface/screen")
local types = require("@modlock/interface/types")
local view = require("@modlock/interface/view")
local wire = require("@modlock/interface/wire")

-- The library's types the interface takes.
type ActionPhase = modlock.ActionPhase
type GameAction = modlock.GameAction
type Overlay = modlock.Overlay
type Player = modlock.Player
type RangeEvent = modlock.RangeEvent
type UiPlacementEvent = modlock.UiPlacementEvent
type Wheel = modlock.Wheel

-- The types of an interface, which @modlock/interface/types describes.
export type Length = types.Length
export type Edges = types.Edges
export type Overflow = types.Overflow
export type Gradient = types.Gradient
export type Shadow = types.Shadow
export type Transition = types.Transition
export type Style = types.Style
export type HudPart = types.HudPart
export type Element = types.Element
export type Child = types.Child
export type AbilityTip = types.AbilityTip
export type Cycle = types.Cycle
export type Scaling = types.Scaling
export type HeroLook = types.HeroLook
export type PanelProps = types.PanelProps
export type LabelProps = types.LabelProps
export type ImageProps = types.ImageProps
export type HeroProps = types.HeroProps
export type AvatarProps = types.AvatarProps
export type ButtonProps = types.ButtonProps
export type EntryProps = types.EntryProps
export type RangeHandle = types.RangeHandle
export type RangeProps = types.RangeProps
export type SliderProps = types.SliderProps
export type ToggleProps = types.ToggleProps
export type DropdownProps = types.DropdownProps
export type ListRow = types.ListRow
export type ListProps = types.ListProps
export type LayoutProps = types.LayoutProps
export type FragmentProps = types.FragmentProps
export type ShownAbility = types.ShownAbility
export type AbilityRow = types.AbilityRow
export type MinimapBounds = types.MinimapBounds
export type MinimapMarker = types.MinimapMarker
export type TopBarBadge = types.TopBarBadge
export type TopBarRow = types.TopBarRow
export type ItemDisplayOverride = types.ItemDisplayOverride
export type AbilityBarHandler = types.AbilityBarHandler
export type ActionHandler = types.ActionHandler
export type OverlayHandler = types.OverlayHandler
export type Binding = types.Binding
export type Placement = types.Placement
export type PlacementHandler = types.PlacementHandler
export type TimelineStep = types.TimelineStep
export type Timeline = types.Timeline

-- Node is one node of the interface tree as the wire carries it.
type Node = wire.Node

local ui = {}

-- generations holds each occupied slot's connection generation from the
-- last player list, to tell a new player in a slot from the one before.
local generations: { [number]: number } = {}

-- now is the game clock at the last frame, in seconds.
local now = 0

-- nextNotice numbers the next notice, which keys it in the stack.
local nextNotice = 0

-- nextCue numbers the next sound, so the renderer plays each once.
local nextCue = 1

-- nextRun numbers the next timeline run, so each play is a new run.
local nextRun = 1

-- panel groups its children.
function ui.panel(props: PanelProps): Element
	return element.new("panel", props)
end

-- label shows its text children, joined, or the game's text for token.
function ui.label(props: LabelProps): Element
	return element.new("label", props)
end

-- image shows an image from the game's content.
function ui.image(props: ImageProps): Element
	return element.new("image", props)
end

-- hero shows a picture of a hero.
function ui.hero(props: HeroProps): Element
	return element.new("hero", props)
end

-- avatar shows a player's Steam picture.
function ui.avatar(props: AvatarProps): Element
	return element.new("avatar", props)
end

-- button holds its children and calls onPress when pressed.
function ui.button(props: ButtonProps): Element
	return element.new("button", props)
end

-- entry is a box the player types a line into.
function ui.entry(props: EntryProps): Element
	return element.new("entry", props)
end

-- slider is a bar the player drags to a number.
function ui.slider(props: SliderProps): Element
	return element.new("slider", props)
end

-- range is a track with several handles the player drags.
function ui.range(props: RangeProps): Element
	return element.new("range", props)
end

-- list scrolls rows far more numerous than an interface's nodes may be, such
-- as a leaderboard of every player; the player's game builds panels only for
-- the rows in view.
function ui.list(props: ListProps): Element
	return element.new("list", props)
end

-- toggle is a box the player checks.
function ui.toggle(props: ToggleProps): Element
	return element.new("toggle", props)
end

-- dropdown lets the player pick one of its options.
function ui.dropdown(props: DropdownProps): Element
	return element.new("dropdown", props)
end

-- layout loads a layout from the mod's content addon.
function ui.layout(props: LayoutProps): Element
	return element.new("layout", props)
end

-- fragment groups children without a panel of its own, and keys them as one
-- list child. A component that returns several children returns a fragment.
function ui.fragment(props: FragmentProps): Element
	return element.new("fragment", props)
end

-- children returns the children in the list part of props as an element's
-- children: nil for none, the child itself for one, and a list for more. A
-- component passes its own children on with it.
ui.children = element.children

-- show replaces the interface the mod shows player with root. A player who
-- left and a mod that restarted show nothing until the next call.
function ui.show(player: Player, root: Child?): boolean
	view.of(player).root = root
	return screen.draw(player)
end

-- hideHud hides parts of the game's own HUD from player until the next call;
-- an empty list shows them all again.
function ui.hideHud(player: Player, parts: { HudPart }): boolean
	view.of(player).hud = table.clone(parts)
	return screen.draw(player)
end

-- freeCursor shows player's mouse cursor while free is true, so they can click
-- the mod's panels, such as a pick screen, without holding Tab. Passing false
-- puts the cursor away and gives the mouse back to aiming. While the cursor is
-- up, a click on one of the mod's panels goes to that panel, and the hero does
-- not shoot. A click anywhere else fires the weapon, and the camera and
-- movement keep working. If the player should not shoot while the screen is up,
-- block the fire buttons with player:blockInput, and release them when the
-- screen hides. Blocking cannot stop the camera turning or the hero walking,
-- because the game reads those from the mouse and movement axes, not from the
-- buttons. The player can also put the cursor away with the game's own keys. It
-- then stays away when the mod draws a new screen, until the next call with
-- true shows it again.
function ui.freeCursor(player: Player, free: boolean): boolean
	local current = view.of(player)
	current.cursor = free
	if free then
		current.asks += 1
	end
	return screen.draw(player)
end

-- abilityBarPresses calls onPress with the slot, 0 to 3, each time player
-- clicks the icon or upgrade pips of an ability on the game's own ability
-- bar, as the game does when it trains one with Tab held; without onPress
-- the clicks stop reaching the mod. The game answers a click from the hero's
-- own abilities, and sends nothing for an ability replaceAbility gave, so a
-- mod that replaces abilities answers here, with trainAbility. A click the
-- game answers itself, with upgrade_ability, reaches the mod both ways.
-- Clicks reach the mod only while its screen holds the player's HUD: a
-- player who left, or whose session ended, sends none.
function ui.abilityBarPresses(player: Player, onPress: AbilityBarHandler?): boolean
	view.of(player).bar = onPress
	return screen.draw(player)
end

-- followAction calls onPhase with each phase of action, a game action such
-- as "scoreboard", each time player uses it, on whichever key they bound it
-- to: "pressed" once, then "released" or "cancelled" once. The game still
-- does what the action does. A press made while a stock overlay, such as
-- chat, the shop or the escape menu, has the player's input reports nothing,
-- and one held as such an overlay opens is cancelled. Without onPhase the mod
-- stops following. Actions reach the mod only while its screen holds the
-- player's HUD.
function ui.followAction(player: Player, action: GameAction, onPhase: ActionHandler?): boolean
	view.of(player).actions[action] = onPhase
	return screen.draw(player)
end

-- followOverlay calls onChange with the stock overlay, such as "chat",
-- "shop" or "escapeMenu", that holds player's input: first the current one,
-- then each time a different one takes it, or "none" as the game gets it
-- back. When several are open it names the first of chat, the shop, the build
-- editor, the item draft, a popup and the escape menu. Without onChange the
-- mod stops following.
function ui.followOverlay(player: Player, onChange: OverlayHandler?): boolean
	view.of(player).overlay = onChange
	return screen.draw(player)
end

-- followPlacement calls onPlace with where player's screen places the
-- interface: the whole placement first, then again each time any part of it
-- moves, such as when the player changes resolution or an element's layout
-- settles. Elements that share a measure report one box. Without onPlace the
-- mod stops following.
function ui.followPlacement(player: Player, onPlace: PlacementHandler?): boolean
	view.of(player).placement = onPlace
	return screen.draw(player)
end

-- inHudFrame draws player's interface inside the HUD's frame instead of the
-- whole screen. The frame is the screen itself, except on a screen wider
-- than 16:9 where the player keeps the HUD in its middle 16:9, so an
-- interface aligned to the frame's edges lines up with the game's HUD.
function ui.inHudFrame(player: Player, on: boolean): boolean
	view.of(player).hudFrame = on
	return screen.draw(player)
end

-- overShop keeps player's interface visible and clickable while the player
-- has the stock shop open, in a client that otherwise hides interfaces under
-- it. It covers the whole interface, so show only what belongs beside the
-- shop while followOverlay reports 'shop'. The escape menu and popups still
-- hide it.
function ui.overShop(player: Player, on: boolean): boolean
	view.of(player).overShop = on
	return screen.draw(player)
end

-- abilityDisplay shows viewer each row's abilities in place of the ones the
-- game shows for that player's hero: on the player's row of the game's Tab
-- screen, and for viewer's own row on viewer's ability bar too, in the
-- game's frame, ring and pips, with the game's ability window over each. The
-- game draws these from the hero's standard abilities, so one replaceAbility
-- gave shows as the ability it replaced. Without rows the game's own come
-- back, as they do when viewer leaves or the session ends. Rows match the Tab
-- screen's by the player's name and else by the hero's, which a bot's row
-- shows, so each row's player should have a hero.
function ui.abilityDisplay(viewer: Player, rows: { AbilityRow }?): boolean
	local shown = {}
	for i, row in rows or {} do
		if i > 64 then
			break
		end
		table.insert(shown, row)
	end
	view.of(viewer).display = shown
	return screen.draw(viewer)
end

-- minimapMarkers places custom markers on viewer's minimap at world
-- coordinates. Passing an empty list or nil removes them.
function ui.minimapMarkers(viewer: Player, markers: { MinimapMarker }?, bounds: MinimapBounds?): boolean
	local shown = {}
	for i, marker in markers or {} do
		if i > 64 then
			break
		end
		table.insert(shown, marker)
	end
	local current = view.of(viewer)
	current.minimapMarkers = shown
	current.minimapBounds = bounds
	return screen.draw(viewer)
end

-- topBarDisplay customizes players' portraits and badges on viewer's top bar.
-- Passing an empty list or nil restores stock portraits and removes badges.
function ui.topBarDisplay(viewer: Player, rows: { TopBarRow }?): boolean
	local shown = {}
	for i, row in rows or {} do
		if i > 64 then
			break
		end
		table.insert(shown, row)
	end
	view.of(viewer).topBarDisplay = shown
	return screen.draw(viewer)
end

-- unsecuredSouls overrides the unsecured-souls readout under viewer's souls.
-- Pass 0 to hide the readout, or nil to restore the game's own readout.
function ui.unsecuredSouls(viewer: Player, amount: number?): boolean
	view.of(viewer).unsecuredSouls = amount
	return screen.draw(viewer)
end

-- itemDisplay replaces base items' icons, names and descriptions in HUD slots
-- and item tooltips for viewer.
function ui.itemDisplay(viewer: Player, items: { ItemDisplayOverride }?): boolean
	local shown = {}
	for i, item in items or {} do
		if i > 32 then
			break
		end
		table.insert(shown, item)
	end
	view.of(viewer).itemDisplay = shown
	return screen.draw(viewer)
end

-- cursorFree reports whether player's mouse cursor is up now, whether the mod
-- freed it with freeCursor or the player freed it with the game's own keys. It
-- is nil while the player does not have a hero, because the game keeps the
-- cursor's state on the hero.
function ui.cursorFree(player: Player): boolean?
	local pawn = player:pawn()
	if pawn == nil then
		return nil
	end
	local free = modlock.readField(pawn.entity, "CCitadelPlayer_MovementServices", "m_bHasFreeCursor", "bool")
	return if type(free) == "boolean" then free else nil
end

-- sheet adds the style sheet at path in the mod's content styles directory,
-- such as "hud.css", to every interface the mod shows, after the sheets
-- added before it. Adding a sheet again changes nothing. A path is letters,
-- digits, "_", "-" and "." in segments separated by "/", ending in ".css";
-- another adds nothing and returns false.
function ui.sheet(path: string): boolean
	-- Refuse a path the renderer cannot load.
	if string.sub(path, -4) ~= ".css" then
		return false
	end
	for _, part in string.split(path, "/") do
		if not string.match(part, "^[%w_%.%-]+$") or part == ".." then
			return false
		end
	end

	-- Draw every interface with it.
	screen.addSheet(path)
	return true
end

-- route sends player value under name, for every layout of the mod to read
-- with Modlock.route, until the next call; nil removes it. A name is
-- letters, digits, "_", "-" and ".", and the value is anything JSON holds. A
-- route with another name, or a value JSON cannot hold, sends nothing and
-- returns false.
function ui.route(player: Player, name: string, value: any): boolean
	-- Refuse a name no attribute can carry and a value JSON cannot hold.
	local encoded = if value == nil then nil else wire.json(value)
	if not string.match(name, "^[%w_%.%-]+$") or (value ~= nil and encoded == nil) then
		return false
	end

	-- Store the value in its place, or forget the route, and redraw.
	local routes = view.of(player).routes
	local at = nil
	for i, route in routes do
		if route.name == name then
			at = i
		end
	end
	if encoded == nil then
		if at then
			table.remove(routes, at)
		end
		return screen.draw(player)
	end
	if at then
		routes[at].data = encoded :: string
	else
		table.insert(routes, { name = name, data = encoded :: string })
	end
	return screen.draw(player)
end

-- A returning player's client lost its interface, so it goes whole.
modlock.onPlayerReturn(function(returned)
	local player = returned.connection.player
	if view.bySlot[player.slot] then
		screen.bySlot[player.slot] = nil
		table.clear(view.bySlot[player.slot].windows)
		screen.draw(player)
	end
end)

-- hide removes the interface, the routes and the notices the mod shows
-- player.
function ui.hide(player: Player): boolean
	return screen.clear(player)
end

-- maxNotices bounds the stack; a newer notice pushes out the oldest.
local maxNotices = 4

-- toast shows player text in a notice at the lower left for seconds, 4
-- unless set. Notices stack, newest last, slide in, and fade as they expire.
function ui.toast(player: Player, text: string, seconds: number?): boolean
	local current = view.of(player)
	table.insert(current.notices, { id = nextNotice, text = text, expires = now + (seconds or 4) })
	nextNotice += 1
	if #current.notices > maxNotices then
		table.remove(current.notices, 1)
	end
	return screen.draw(player)
end

-- maxCues is how many sounds the root keeps, so a player whose screens come
-- slower than the mod plays sounds misses none of the last few.
local maxCues = 8

-- uiSound plays the game's sound event sound, such as "UI.ItemDraft.Start",
-- in player's game alone, once; seconds cuts it after that long, keeping
-- only its start. It plays with the next screen the player reads, and not at
-- all if the player reads it only after the mod's next few sounds.
function ui.uiSound(player: Player, sound: string, options: { seconds: number? }?): boolean
	local current = view.of(player)
	table.insert(current.cues, { number = nextCue, sound = sound, seconds = if options then options.seconds or 0 else 0 })
	nextCue += 1
	if #current.cues > maxCues then
		table.remove(current.cues, 1)
	end
	return screen.draw(player)
end

-- indexOfTimeline returns where timeline id is in timelines, or nil.
local function indexOfTimeline(timelines: { Node }, id: string): number?
	for i, each in timelines do
		if each.id == id then
			return i
		end
	end
	return nil
end

-- playTimeline starts timeline id in player's interface, or starts it again
-- from its start, taking back the looks its last run gave. A finished
-- timeline keeps its last looks until it is played again or cancelled. A
-- renderer that reloads mid-run shows the run's last looks and plays none of
-- its sounds.
function ui.playTimeline(player: Player, id: string, timeline: Timeline): boolean
	-- Encode the run, numbered after every earlier one.
	local steps = {}
	for _, step in timeline.steps do
		table.insert(steps, {
			at = step.at,
			measure = step.measure or "",
			classes = wire.classes(step.class),
			style = wire.style(step.style),
			sound = step.sound or "",
			seconds = step.seconds or 0,
		})
	end
	local run = { id = id, run = nextRun, clock = timeline.clock or "wall", steps = steps }
	nextRun += 1

	-- Replace the timeline of that id, or add it.
	local current = view.of(player)
	local at = indexOfTimeline(current.timelines, id)
	if at then
		current.timelines[at] = run
	else
		table.insert(current.timelines, run)
	end
	return screen.draw(player)
end

-- cancelTimeline stops timeline id in player's interface, taking back its
-- looks and playing none of its sounds still to come.
function ui.cancelTimeline(player: Player, id: string): boolean
	local current = view.of(player)
	local at = indexOfTimeline(current.timelines, id)
	if not at then
		return true
	end
	table.remove(current.timelines, at)
	return screen.draw(player)
end

-- act runs the handler of the game action the player used.
local function act(player: Player, action: GameAction, phase: ActionPhase)
	local current = view.bySlot[player.slot]
	local handler = if current then current.actions[action] else nil
	if handler then
		handler(player, phase)
	end
end

-- overlaid runs the handler of the mod that follows the player's overlays.
local function overlaid(player: Player, overlay: Overlay)
	local current = view.bySlot[player.slot]
	local handler = if current then current.overlay else nil
	if handler then
		handler(player, overlay)
	end
end

-- placed runs the handler of the mod that follows the player's placement.
local function placed(event: UiPlacementEvent)
	local current = view.bySlot[event.player.slot]
	local handler = if current then current.placement else nil
	if handler then
		local measured = {}
		for _, each in event.measured do
			measured[each.name] = each.bounds
		end
		handler(event.player, { screen = event.screen, hud = event.hud, measured = measured })
	end
end

-- press runs the handler of the button the player pressed, or of the layout
-- binding whose panel action names.
local function press(player: Player, node: string, action: string)
	-- A click on the game's ability bar names its slot, which no button's id
	-- does.
	local slot = string.match(node, "^ability:([0-3])$")
	if slot then
		local current = view.bySlot[player.slot]
		if current and current.bar then
			current.bar(player, tonumber(slot) :: number)
		end
		return
	end
	local held = screen.bySlot[player.slot]
	local key = if action ~= "" then `{node} {action}` else node
	local handler = if held then held.presses[key] else nil
	if handler then
		handler(player)
	end
end

-- change runs the handler of the input the player changed, with its value as
-- the host checked it; a wheel step goes to the slider's onWheel, and a
-- range's hold, the one table with a phase, to its handler.
local function change(player: Player, node: string, value: (string | number | boolean | Wheel | RangeEvent)?)
	local held = screen.bySlot[player.slot]
	if held == nil then
		return
	end
	if type(value) == "table" then
		if (value :: any).phase ~= nil then
			local handler = held.holds[node]
			if handler then
				handler(player, value :: RangeEvent)
			end
			return
		end
		local handler = held.wheels[node]
		if handler then
			handler(player, value :: Wheel)
		end
		return
	end
	local handler = held.changes[node]
	if handler then
		handler(player, value)
	end
end

-- windowed draws the window of a list a player's screen asks for.
local function windowed(event: modlock.UiWindowEvent)
	local current, held = view.bySlot[event.player.slot], screen.bySlot[event.player.slot]
	if current == nil or held == nil or not held.lists[event.node] then
		return
	end
	current.windows[event.node] = {
		first = event.first or 0,
		count = math.min(event.count or 0, list.maxWindow),
		focus = event.focus or "",
	}
	screen.draw(event.player)
end

-- tick advances the clock to the frame at seconds and fades expiring
-- notices.
local function tick(seconds: number)
	now = seconds
	for _, current in view.bySlot do
		if #current.notices == 0 then
			continue
		end
		local kept = {}
		for _, notice in current.notices do
			if notice.expires > now then
				table.insert(kept, notice)
			end
		end
		current.notices = kept
		screen.draw(current.player)
	end
end

-- forget drops the view and screen of each slot whose player left, or whose
-- connection a new player took, so a new player starts from nothing.
local function forget(players: { modlock.Connection })
	local present: { [number]: number } = {}
	for _, connection in players do
		present[connection.player.slot] = connection.generation
	end
	for slot, generation in generations do
		if present[slot] ~= generation then
			view.bySlot[slot] = nil
			screen.bySlot[slot] = nil
		end
	end
	generations = present
end

-- Take the interface's events from the library.
screen.serve({
	press = press,
	change = change,
	act = act,
	overlay = overlaid,
	placement = placed,
	window = windowed,
	tick = tick,
	players = forget,
})

return ui
