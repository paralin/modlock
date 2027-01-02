--!strict
-- screen holds the screen each player has, and the one way it changes: draw
-- lays out the player's view, sends the host what differs and keeps what the
-- host accepted.

local modlock = require("@modlock")
local element = require("@modlock/interface/element")
local place = require("@modlock/interface/place")
local types = require("@modlock/interface/types")
local view = require("@modlock/interface/view")
local wire = require("@modlock/interface/wire")

type GameAction = modlock.GameAction
type Player = modlock.Player
type AbilityRow = types.AbilityRow
type ActionHandler = types.ActionHandler
type Element = types.Element
type Transition = types.Transition
type Screen = place.Screen
type Notice = view.Notice
type View = view.View
type Node = wire.Node

local screen = {}

-- bySlot holds each player's screen by slot.
screen.bySlot = {} :: { [number]: Screen }

-- sheets lists the mod's style sheets, in the order the mod added them.
local sheets: { string } = {}

-- codec sends changes through the host's Ui call and encodes nodes to compare
-- them, once serve has it from the library.
local codec: modlock.InterfaceWire

-- serve takes the interface's events from the library, which loads without
-- this module.
function screen.serve(handlers: modlock.Interface)
	codec = modlock.serveInterface(handlers)
end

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
				ability = if shown and shown.name ~= "" then wire.itemId(shown.name) else 0,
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
			element.new("label", {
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
			})
		)
	end
	return element.new("panel", {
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
	})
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

-- minimapMarkerRows encodes custom minimap markers for the wire.
local function minimapMarkerRows(markers: { types.MinimapMarker }): { Node }
	local encoded: { Node } = {}
	for _, marker in markers do
		table.insert(encoded, {
			id = marker.id,
			x = marker.x,
			y = marker.y,
			image = marker.image or "",
			color = wire.color(marker.color) or 0,
			size = marker.size or 0,
			zIndex = marker.zIndex or 0,
		})
	end
	return encoded
end

-- topBarRows encodes top-bar portrait and badge overrides with live names.
local function topBarRows(rows: { types.TopBarRow }): { Node }
	-- Index active players' names and hero names once.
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

	-- Encode each row's player, hero name, portrait override and badge.
	local encoded: { Node } = {}
	for _, row in rows do
		local slot = row.player.slot
		local pawn = row.player:pawn()
		local name = names[slot] or ""
		local cut = utf8.offset(name, 33)
		if cut then
			name = string.sub(name, 1, cut - 1)
		end
		local hero = if pawn ~= nil then heroNames[pawn.hero] else nil
		local badge: Node? = nil
		if row.badge ~= nil then
			badge = {
				image = row.badge.image or "",
				color = wire.color(row.badge.color) or 0,
				text = row.badge.text or "",
				size = row.badge.size or 0,
			}
		end
		local badges: { Node }? = nil
		if row.badges ~= nil then
			badges = {}
			for _, itemBadge in row.badges do
				table.insert(badges, {
					image = itemBadge.image or "",
					color = wire.color(itemBadge.color) or 0,
					text = itemBadge.text or "",
					size = itemBadge.size or 0,
				})
			end
		end
		table.insert(encoded, {
			player = row.player,
			name = name,
			hero = hero or "",
			portrait = row.portrait or "",
			badge = badge,
			badges = badges,
		})
	end
	return encoded
end

-- itemOverrideRows encodes custom item overrides for the wire.
local function itemOverrideRows(items: { types.ItemDisplayOverride }): { Node }
	local encoded: { Node } = {}
	for _, entry in items do
		table.insert(encoded, {
			item = entry.item,
			cssClass = entry.cssClass or "",
			image = entry.image or "",
			name = entry.name or "",
			description = entry.description or "",
			hideTier = entry.hideTier or false,
			hidePrice = entry.hidePrice or false,
		})
	end
	return encoded
end

-- render lays the view out as nodes, keeping the ids of elements that stayed
-- in place since previous, beside a node for each route.
local function render(previous: Screen?, current: View, display: { Node }): Screen
	-- The root is the full-screen panel the elements hang from, and it lists
	-- the parts of the game's HUD to hide, whether the cursor is free, the
	-- mod's sheets and its last sounds.
	local layout = place.new(previous, current.windows, codec.encode)
	local children = {}
	local root = { current.root or false, #current.notices ~= 0 and notices(current.notices) }
	place.list(layout, root, 2, "/", children)
	place.add(layout, {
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
		minimapMarkers = minimapMarkerRows(current.minimapMarkers),
		minimapBounds = current.minimapBounds,
		topBarDisplay = topBarRows(current.topBarDisplay),
		unsecuredSouls = current.unsecuredSouls,
		itemDisplay = itemOverrideRows(current.itemDisplay),
	})

	-- A route's id holds a colon, which no element's id does.
	for _, route in current.routes do
		place.add(layout, { id = `route:{route.name}`, kind = "route", route = route.name, data = route.data })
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

-- forgetWindows drops current's windows of lists the held screen lacks.
local function forgetWindows(current: View, held: Screen)
	for id in current.windows do
		if not held.lists[id] then
			current.windows[id] = nil
		end
	end
end

-- draw sends what changed in player's interface and notices.
function screen.draw(player: Player): boolean
	-- Render the player's view and any notices against the last screen sent.
	local current = view.of(player)
	local previous = screen.bySlot[player.slot]
	local display = displayRows(player, current.display)
	local next = render(previous, current, display)
	local change = diff(previous, next)

	-- Send the change; a failed send means the player may have left, so send
	-- the screen whole.
	if change and not codec.send(player, change) then
		local whole = render(nil, current, display)
		if not codec.send(player, diff(nil, whole)) then
			screen.bySlot[player.slot] = nil
			return false
		end
		screen.bySlot[player.slot] = whole
		forgetWindows(current, whole)
		return true
	end

	-- Keep the screen the player now holds.
	screen.bySlot[player.slot] = next
	forgetWindows(current, next)
	return true
end

-- drawAll draws every player's interface again.
function screen.drawAll()
	for _, current in view.bySlot do
		screen.draw(current.player)
	end
end

-- addSheet adds the style sheet at path to every interface after those there
-- are, unless it is among them.
function screen.addSheet(path: string)
	if table.find(sheets, path) == nil then
		table.insert(sheets, path)
		screen.drawAll()
	end
end

-- clear removes everything the mod shows player.
function screen.clear(player: Player): boolean
	view.bySlot[player.slot] = nil
	screen.bySlot[player.slot] = nil
	return codec.send(player, { reset = true })
end

return screen
