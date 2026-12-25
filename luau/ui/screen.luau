-- Notice is one toast, shown until the game clock passes expires.
type Notice = {
	-- id numbers the notice, which keys it in the stack.
	id: number,
	-- text is what it says.
	text: string,
	-- expires is when it ends, on the game clock.
	expires: number,
}

-- Cue is one sound the renderer plays once.
type Cue = {
	-- number orders the cue, so the renderer plays each once.
	number: number,
	-- sound is the game's sound event.
	sound: string,
	-- seconds cuts the sound after that long, or 0 to play it whole.
	seconds: number,
}

-- Route is one value the mod sends a player's layouts under a name.
type Route = {
	-- name is the route's name.
	name: string,
	-- data is its value as JSON.
	data: string,
}

-- View is what the mod shows one player: its interface and its notices.
type View = {
	-- player is whom the view is for.
	player: Player,
	-- root is the interface the mod shows.
	root: Child?,
	-- hud lists the parts of the game's HUD to hide.
	hud: { HudPart },
	-- cursor is true while the mod frees the player's mouse cursor.
	cursor: boolean,
	-- asks counts the mod's calls that freed the cursor.
	asks: number,
	-- routes are the routes in the order the mod first set them.
	routes: { Route },
	-- cues are the last sounds played, which the renderer plays once each.
	cues: { Cue },
	-- timelines are the timelines the mod plays, in the order first played.
	timelines: { Node },
	-- bar takes clicks on the game's ability bar, while the mod asks for them.
	bar: AbilityBarHandler?,
	-- actions takes each phase of the game actions the mod follows.
	actions: { [GameAction]: ActionHandler },
	-- overlay takes each stock overlay change, while the mod follows them.
	overlay: OverlayHandler?,
	-- placement takes each placement report, while the mod follows placement.
	placement: PlacementHandler?,
	-- hudFrame is true while the interface is drawn in the HUD's frame.
	hudFrame: boolean,
	-- overShop is true while the interface stays up over the stock shop.
	overShop: boolean,
	-- display is the abilities shown on Tab's rows and the ability bar.
	display: { AbilityRow },
	-- notices are the toasts showing, oldest first.
	notices: { Notice },
	-- windows holds the window the player's screen shows of each list, by
	-- the list's node id.
	windows: { [string]: ListWindow },
}

-- views holds what the mod shows each player, by slot.
local views: { [number]: View } = {}

-- screens holds each player's interface by slot.
local screens: { [number]: Screen } = {}

-- generations holds each occupied slot's connection generation from the
-- last player list, to tell a new player in a slot from the one before.
local generations: { [number]: number } = {}

-- sheets lists the mod's style sheets, in the order the mod added them.
local sheets: { string } = {}

-- now is the game clock at the last frame, in seconds.
local now = 0

-- nextNotice numbers the next notice, which keys it in the stack.
local nextNotice = 0

-- nextCue numbers the next sound, so the renderer plays each once.
local nextCue = 1

-- nextRun numbers the next timeline run, so each play is a new run.
local nextRun = 1

-- maxCues is how many sounds the root keeps, so a player whose screens come
-- slower than the mod plays sounds misses none of the last few.
local maxCues = 8

-- maxNotices bounds the stack; a newer notice pushes out the oldest.
local maxNotices = 4

-- noticeTransition slides a notice in and fades it out as it expires.
local noticeTransition: Transition = { seconds = 0.25, easing = "out" }

-- displayRows puts rows on the wire for viewer, with each player's name and
-- hero as the Tab screen shows them now.
local function displayRows(viewer: Player, rows: { AbilityRow }): { Node }
	-- Read the names once, and each hero's class from its id.
	if #rows == 0 then
		return {}
	end
	local names: { [number]: string } = {}
	for _, connection in modlock.players() do
		names[connection.player.slot] = connection.name
	end
	local heroNames: { [number]: string } = {}
	for _, hero in modlock.heroes do
		heroNames[hero.id] = hero.name
	end

	-- Write each row's player, name, hero and up to four abilities.
	local out: { Node } = {}
	for _, row in rows do
		local pawn = row.player:pawn()
		local name = names[row.player.slot] or ""
		-- A Steam name is at most 32 characters, within the host's 128 bytes.
		local cut = utf8.offset(name, 33)
		if cut then
			name = string.sub(name, 1, cut - 1)
		end
		local abilities = {}
		for i = 1, math.min(4, table.maxn(row.abilities)) do
			local shown = row.abilities[i]
			table.insert(abilities, {
				ability = if shown and shown.name ~= "" then itemId(shown.name) else 0,
				image = if shown then shown.image else "",
				upgrades = if shown then shown.upgrades or 0 else 0,
			})
		end
		table.insert(out, {
			player = row.player,
			name = name,
			hero = if pawn then heroNames[pawn.hero] or "" else "",
			own = row.player.slot == viewer.slot,
			abilities = abilities,
		} :: Node)
	end
	return out
end

-- notices stacks the notices at the lower left, newest at the bottom, clear
-- of the game's health, weapon and spirit stats and the status icons above
-- them. The stack fades with its last notice.
local function notices(stack: { Notice }): Element
	local labels = {}
	for _, notice in stack do
		table.insert(
			labels,
			ui.label {
				key = notice.id,
				style = {
					horizontalAlign = "left",
					margin = { 4, 0, 0, 0 },
					padding = { 5, 10 },
					background = "#101418d8",
					color = "#f2f2f2",
					fontSize = 16,
					borderRadius = 4,
					transition = noticeTransition,
				},
				enter = { opacity = 0, translate = { -16, 0 } },
				exit = { opacity = 0 },
				notice.text,
			}
		)
	end
	return ui.panel {
		style = {
			width = "fit",
			height = "fit",
			flow = "down",
			horizontalAlign = "left",
			verticalAlign = "bottom",
			margin = { 0, 0, 340, 24 },
			transition = noticeTransition,
		},
		exit = { opacity = 0 },
		labels,
	}
end

-- followed lists the game actions in actions, sorted so a screen encodes the
-- same each time.
local function followed(actions: { [GameAction]: ActionHandler }): { GameAction }
	local list = {}
	for action in actions do
		table.insert(list, action)
	end
	table.sort(list)
	return list
end

-- render lays the view out as nodes, keeping the ids of elements that stayed
-- in place since previous, beside a node for each route.
local function render(previous: Screen?, current: View, display: { Node }): Screen
	-- The root is the full-screen panel the elements hang from, and it lists
	-- the parts of the game's HUD to hide, whether the cursor is free, the
	-- mod's sheets and its last sounds.
	local layout: Layout = { previous = previous, screen = newScreen(if previous then previous.next else 0), windows = current.windows }
	local children = {}
	local root = { current.root or false, #current.notices ~= 0 and notices(current.notices) }
	placeList(layout, root, 2, "/", children)
	add(layout, {
		id = "",
		kind = "panel",
		children = children,
		hideHud = table.clone(current.hud),
		freeCursor = current.cursor,
		freeCursorAsks = current.asks,
		sheets = table.clone(sheets),
		cues = table.clone(current.cues),
		timelines = table.clone(current.timelines),
		abilityBarPresses = current.bar ~= nil,
		gameActions = followed(current.actions),
		followsOverlay = current.overlay ~= nil,
		followsPlacement = current.placement ~= nil,
		frame = if current.hudFrame then "hud" else "screen",
		overShop = current.overShop,
		abilityDisplay = display,
	})

	-- A route's id holds a colon, which no element's id does.
	for _, route in current.routes do
		add(layout, { id = `route:{route.name}`, kind = "route", route = route.name, data = route.data })
	end
	return layout.screen
end

-- diff returns the change from previous to next, or nil when nothing
-- changed.
local function diff(previous: Screen?, next: Screen): Node?
	local set = {}
	for _, node in next.nodes do
		if previous == nil or previous.encoded[node.id] ~= next.encoded[node.id] then
			table.insert(set, node)
		end
	end
	local removed = {}
	if previous then
		for _, node in previous.nodes do
			if next.encoded[node.id] == nil then
				table.insert(removed, node.id)
			end
		end
	end
	if previous and #set == 0 and #removed == 0 then
		return nil
	end
	return { reset = previous == nil, set = set, removed = removed }
end

-- view returns what the mod shows player, made empty the first time.
local function view(player: Player): View
	local found = views[player.slot]
	if found then
		return found
	end
	local made: View = {
		player = player,
		hud = {},
		cursor = false,
		asks = 0,
		routes = {},
		cues = {},
		timelines = {},
		actions = {},
		hudFrame = false,
		overShop = false,
		display = {},
		notices = {},
		windows = {},
	}
	views[player.slot] = made
	return made
end

-- draw sends what changed in player's interface and notices.
local function draw(player: Player): boolean
	-- Render the player's view and any notices against the last screen sent.
	local current = view(player)
	local previous = screens[player.slot]
	local display = displayRows(player, current.display)
	local screen = render(previous, current, display)

	-- Send the change; a failed send means the player may have left, so send
	-- the screen whole.
	local change = diff(previous, screen)
	if change and not wireCodec.send(player, change) then
		screen = render(nil, current, display)
		if not wireCodec.send(player, diff(nil, screen)) then
			screens[player.slot] = nil
			return false
		end
	end

	-- Keep the screen the player now holds, and drop the windows of the lists
	-- it lost.
	screens[player.slot] = screen
	for list in current.windows do
		if not screen.lists[list] then
			current.windows[list] = nil
		end
	end
	return true
end

-- show replaces the interface the mod shows player with root. A player who
-- left and a mod that restarted show nothing until the next call.
function ui.show(player: Player, root: Child?): boolean
	view(player).root = root
	return draw(player)
end

-- hideHud hides parts of the game's own HUD from player until the next call;
-- an empty list shows them all again.
function ui.hideHud(player: Player, parts: { HudPart }): boolean
	view(player).hud = table.clone(parts)
	return draw(player)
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
	local current = view(player)
	current.cursor = free
	if free then
		current.asks += 1
	end
	return draw(player)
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
	view(player).bar = onPress
	return draw(player)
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
	view(player).actions[action] = onPhase
	return draw(player)
end

-- followOverlay calls onChange with the stock overlay, such as "chat",
-- "shop" or "escapeMenu", that holds player's input: first the current one,
-- then each time a different one takes it, or "none" as the game gets it
-- back. When several are open it names the first of chat, the shop, the build
-- editor, the item draft, a popup and the escape menu. Without onChange the
-- mod stops following.
function ui.followOverlay(player: Player, onChange: OverlayHandler?): boolean
	view(player).overlay = onChange
	return draw(player)
end

-- followPlacement calls onPlace with where player's screen places the
-- interface: the whole placement first, then again each time any part of it
-- moves, such as when the player changes resolution or an element's layout
-- settles. Elements that share a measure report one box. Without onPlace the
-- mod stops following.
function ui.followPlacement(player: Player, onPlace: PlacementHandler?): boolean
	view(player).placement = onPlace
	return draw(player)
end

-- inHudFrame draws player's interface inside the HUD's frame instead of the
-- whole screen. The frame is the screen itself, except on a screen wider
-- than 16:9 where the player keeps the HUD in its middle 16:9, so an
-- interface aligned to the frame's edges lines up with the game's HUD.
function ui.inHudFrame(player: Player, on: boolean): boolean
	view(player).hudFrame = on
	return draw(player)
end

-- overShop keeps player's interface visible and clickable while the player
-- has the stock shop open, in a client that otherwise hides interfaces under
-- it. It covers the whole interface, so show only what belongs beside the
-- shop while followOverlay reports 'shop'. The escape menu and popups still
-- hide it.
function ui.overShop(player: Player, on: boolean): boolean
	view(player).overShop = on
	return draw(player)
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
	view(viewer).display = table.move(rows or {}, 1, 64, 1, {})
	return draw(viewer)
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
	-- Refuse a path the renderer cannot load, and keep a sheet added before.
	if not rules.isSheetPath(path) then
		return false
	end
	if table.find(sheets, path) then
		return true
	end

	-- Redraw every interface with the new sheet.
	table.insert(sheets, path)
	for _, current in views do
		draw(current.player)
	end
	return true
end

-- indexBy returns where the item whose field is value is in list, or nil.
local function indexBy(list: { any }, field: string, value: string): number?
	for i, item in list do
		if item[field] == value then
			return i
		end
	end
	return nil
end

-- route sends player value under name, for every layout of the mod to read
-- with Modlock.route, until the next call; nil removes it. A name is
-- letters, digits, "_", "-" and ".", and the value is anything JSON holds. A
-- route with another name, or a value JSON cannot hold, sends nothing and
-- returns false.
function ui.route(player: Player, name: string, value: any): boolean
	-- Refuse a name no attribute can carry and a value JSON cannot hold.
	local encoded = if value == nil then nil else json(value)
	if not rules.isRouteName(name) or (value ~= nil and encoded == nil) then
		return false
	end

	-- Store the value in its place, or forget the route, and redraw.
	local routes = view(player).routes
	local at = indexBy(routes, "name", name)
	if encoded ~= nil then
		routes[at or #routes + 1] = { name = name, data = encoded :: string }
	elseif at then
		table.remove(routes, at)
	end
	return draw(player)
end

-- A returning player's client lost its interface, so it goes whole.
modlock.onPlayerReturn(function(returned)
	local player = returned.connection.player
	if views[player.slot] then
		screens[player.slot] = nil
		table.clear(views[player.slot].windows)
		draw(player)
	end
end)

-- hide removes the interface, the routes and the notices the mod shows
-- player.
function ui.hide(player: Player): boolean
	views[player.slot] = nil
	screens[player.slot] = nil
	return wireCodec.send(player, { reset = true })
end

-- toast shows player text in a notice at the lower left for seconds, 4
-- unless set. Notices stack, newest last, slide in, and fade as they expire.
function ui.toast(player: Player, text: string, seconds: number?): boolean
	local current = view(player)
	table.insert(current.notices, { id = nextNotice, text = text, expires = now + (seconds or 4) })
	nextNotice += 1
	if #current.notices > maxNotices then
		table.remove(current.notices, 1)
	end
	return draw(player)
end

-- uiSound plays the game's sound event sound, such as "UI.ItemDraft.Start",
-- in player's game alone, once; seconds cuts it after that long, keeping
-- only its start. It plays with the next screen the player reads, and not at
-- all if the player reads it only after the mod's next few sounds.
function ui.uiSound(player: Player, sound: string, options: { seconds: number? }?): boolean
	local current = view(player)
	table.insert(current.cues, { number = nextCue, sound = sound, seconds = if options then options.seconds or 0 else 0 })
	nextCue += 1
	if #current.cues > maxCues then
		table.remove(current.cues, 1)
	end
	return draw(player)
end

-- playTimeline starts timeline id in player's interface, or starts it again
-- from its start, taking back the looks its last run gave. A finished
-- timeline keeps its last looks until it is played again or cancelled. A
-- renderer that reloads mid-run shows the run's last looks and plays none of
-- its sounds.
function ui.playTimeline(player: Player, id: string, timeline: Timeline): boolean
	-- Encode the run, numbered after every earlier one.
	local steps = {}
	for i, step in timeline.steps do
		steps[i] = wireTimelineStep(step)
	end
	local wire = { id = id, run = nextRun, clock = timeline.clock or "wall", steps = steps }
	nextRun += 1

	-- Replace the timeline of that id, or add it.
	local timelines = view(player).timelines
	timelines[indexBy(timelines, "id", id) or #timelines + 1] = wire
	return draw(player)
end

-- cancelTimeline stops timeline id in player's interface, taking back its
-- looks and playing none of its sounds still to come.
function ui.cancelTimeline(player: Player, id: string): boolean
	local timelines = view(player).timelines
	local at = indexBy(timelines, "id", id)
	if at == nil then
		return true
	end
	table.remove(timelines, at)
	return draw(player)
end

-- act runs the handler of the game action the player used.
local function act(player: Player, action: GameAction, phase: ActionPhase)
	local current = views[player.slot]
	local handler = if current then current.actions[action] else nil
	if handler then
		handler(player, phase)
	end
end

-- overlaid runs the handler of the mod that follows the player's overlays.
local function overlaid(player: Player, overlay: Overlay)
	local current = views[player.slot]
	local handler = if current then current.overlay else nil
	if handler then
		handler(player, overlay)
	end
end

-- placed runs the handler of the mod that follows the player's placement.
local function placed(event: UiPlacementEvent)
	local current = views[event.player.slot]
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
		local current = views[player.slot]
		if current and current.bar then
			current.bar(player, tonumber(slot) :: number)
		end
		return
	end

	-- Any other press names a button of the screen the player holds.
	local screen = screens[player.slot]
	local key = if action ~= "" then `{node} {action}` else node
	local handler = if screen then screen.presses[key] else nil
	if handler then
		handler(player)
	end
end

-- change runs the handler of the input the player changed, with its value as
-- the host checked it; a wheel step goes to the slider's onWheel, and a
-- range's hold, the one table with a phase, to its handler.
local function change(player: Player, node: string, value: (string | number | boolean | Wheel | RangeEvent)?)
	-- Find the handler for the value's shape.
	local screen = screens[player.slot]
	if screen == nil then
		return
	end
	local handlers: any = if type(value) ~= "table"
		then screen.changes
		elseif (value :: any).phase ~= nil then screen.holds
		else screen.wheels

	-- A disabled input, or one the screen lost, has none.
	local handler: ((player: Player, value: any) -> ())? = handlers[node]
	if handler then
		handler(player, value)
	end
end

-- windowed draws the window of a list a player's screen asks for.
local function windowed(event: modlock.UiWindowEvent)
	local current, screen = views[event.player.slot], screens[event.player.slot]
	if current == nil or screen == nil or not screen.lists[event.node] then
		return
	end
	current.windows[event.node] = {
		first = event.first or 0,
		count = math.min(event.count or 0, maxWindow),
		focus = event.focus or "",
	}
	draw(event.player)
end

-- tick advances the clock to the frame at seconds and fades expiring
-- notices.
local function tick(seconds: number)
	now = seconds
	for _, current in views do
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
		draw(current.player)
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
			views[slot] = nil
			screens[slot] = nil
		end
	end
	generations = present
end

-- Take the interface's events from the library, which loads without this
-- module.
wireCodec = modlock.serveInterface({ press = press, change = change, act = act, overlay = overlaid, placement = placed, window = windowed, tick = tick, players = forget })

return ui
