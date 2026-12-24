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
local rules = require("@modlock/rules")

-- Player and Wheel are the library's types the interface takes.
type Player = modlock.Player
type GameAction = modlock.GameAction
type ActionPhase = modlock.ActionPhase
type Overlay = modlock.Overlay
type Bounds = modlock.Bounds
type UiPlacementEvent = modlock.UiPlacementEvent
type Wheel = modlock.Wheel
type RangeEvent = modlock.RangeEvent

local ui = {}

-- None is the list part of a table that takes no children. Naming it closes
-- the table to a strict mod: the checker reports a key of another name, such
-- as a misspelled style.
type None = never

-- Length is a size: pixels, a percentage of the parent such as "50%", "fit"
-- to size to the children, or "fill" to share the space left in the parent's
-- flow.
export type Length = number | string

-- Edges are distances in pixels: one for every side, { vertical, horizontal },
-- or { top, right, bottom, left }.
export type Edges = number | { number }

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
	[number]: None,
}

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
	[number]: None,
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
	[number]: None,
}

-- AbilityRow is the four abilities, in slot order, shown for one player.
export type AbilityRow = {
	-- player is whose row it is.
	player: Player,
	-- abilities holds slots 1 to 4; a nil slot shows the game's own.
	abilities: { ShownAbility? },
	[number]: None,
}

-- AbilityBarHandler takes a click on the ability in slot, 0 to 3.
export type AbilityBarHandler = (player: Player, slot: number) -> ()

-- ActionHandler takes one phase of a game action player used.
export type ActionHandler = (player: Player, phase: ActionPhase) -> ()

-- OverlayHandler takes the stock overlay that now holds player's input.
export type OverlayHandler = (player: Player, overlay: Overlay) -> ()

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

-- Timeline is a timed presentation: its steps run on the player's own time,
-- or, with clock "game", hold while the game is paused.
export type Timeline = {
	clock: ("wall" | "game")?,
	steps: { TimelineStep },
}

-- Node is one node of the interface tree as the wire carries it.
type Node = { [string]: any }

-- elementMeta marks the tables the element functions build, which tells an
-- element from a list of children.
local elementMeta = {}

-- element builds an element of type from props.
local function element(kind: string, props: any): Element
	local key = props.key
	return setmetatable({ type = kind, props = props, key = if key ~= nil then tostring(key) else nil }, elementMeta) :: any
end

-- isElement reports whether child is an element rather than a list.
local function isElement(child: any): boolean
	return type(child) == "table" and getmetatable(child) == elementMeta
end

-- fragment groups children without a panel of its own, and keys them as one
-- list child. A component that returns several children returns a fragment.
function ui.fragment(props: FragmentProps): Element
	return element("fragment", props)
end

-- children returns the children in the list part of props as an element's
-- children: nil for none, the child itself for one, and a list for more. A
-- component passes its own children on with it.
function ui.children(props: { [any]: any }): Child?
	local count = table.maxn(props)
	if count == 0 then
		return nil
	elseif count == 1 then
		return props[1]
	end
	local list = table.create(count)
	for i = 1, count do
		list[i] = props[i]
	end
	return list :: any
end

-- itemMultiplier is MurmurHash2's mixing constant.
local itemMultiplier = 0x5bd1e995

-- multiply returns a * b modulo 2^32 for 32-bit a and b, in 16-bit halves so
-- no product loses bits.
local function multiply(a: number, b: number): number
	local low = bit32.band(a, 0xffff) * b
	local high = bit32.band(bit32.rshift(a, 16) * bit32.band(b, 0xffff), 0xffff)
	return bit32.band(low + bit32.lshift(high, 16), 0xffffffff)
end

-- itemId returns the game's id of an item or ability by its class name: the
-- MurmurHash2 of the name with the game's seed.
local function itemId(name: string): number
	-- Seed the hash with the name's length.
	local h = bit32.bxor(0x31415926, #name)
	local i = 1

	-- Mix in every whole four bytes.
	while #name - i + 1 >= 4 do
		local k: any = string.unpack("<I4", name, i)
		k = multiply(k, itemMultiplier)
		k = bit32.bxor(k, bit32.rshift(k, 24))
		k = multiply(k, itemMultiplier)
		h = bit32.bxor(multiply(h, itemMultiplier), k)
		i += 4
	end

	-- Mix in the last one to three bytes, then finish.
	local rest = #name - i + 1
	if rest >= 3 then
		h = bit32.bxor(h, bit32.lshift(string.byte(name, i + 2), 16))
	end
	if rest >= 2 then
		h = bit32.bxor(h, bit32.lshift(string.byte(name, i + 1), 8))
	end
	if rest >= 1 then
		h = multiply(bit32.bxor(h, string.byte(name, i)), itemMultiplier)
	end
	h = multiply(bit32.bxor(h, bit32.rshift(h, 13)), itemMultiplier)
	return bit32.bxor(h, bit32.rshift(h, 15))
end

-- tokenOf returns the game's id of an item or ability, or nil for no name.
local function tokenOf(name: string): number?
	return if name ~= "" then itemId(name) else nil
end

-- escapes maps each character JSON escapes by a short name to its escape.
local escapes: { [string]: string } = { ['"'] = '\\"', ["\\"] = "\\\\", ["\n"] = "\\n", ["\r"] = "\\r", ["\t"] = "\\t" }

-- jsonString returns text as a JSON string.
local function jsonString(text: string): string
	local escaped = string.gsub(text, '[%c"\\]', function(c: string): string
		return escapes[c] or string.format("\\u%04x", string.byte(c))
	end)
	return `"{escaped}"`
end

-- json returns value as JSON, or nil when JSON cannot hold it, such as a
-- function. A table with a first element is an array; any other table is an
-- object with string keys in sorted order.
local function json(value: any): string?
	-- Write the plain values.
	local kind = type(value)
	if kind == "boolean" then
		return tostring(value)
	elseif kind == "number" then
		return if value == value and value ~= math.huge and value ~= -math.huge then tostring(value) else "null"
	elseif kind == "string" then
		return jsonString(value)
	elseif kind ~= "table" then
		return nil
	end

	-- Write an array's items, or an object's members.
	local parts = {}
	if value[1] ~= nil then
		for i = 1, #value do
			local item = json(value[i])
			if item == nil then
				return nil
			end
			table.insert(parts, item)
		end
		return `[{table.concat(parts, ",")}]`
	end
	local names = {}
	for name in value do
		if type(name) ~= "string" then
			return nil
		end
		table.insert(names, name)
	end
	table.sort(names)
	for _, name in names do
		local member = json(value[name])
		if member == nil then
			return nil
		end
		table.insert(parts, `{jsonString(name)}:{member}`)
	end
	return `\{{table.concat(parts, ",")}}`
end

-- color encodes "#rrggbb" or "#rrggbbaa" as 0xRRGGBBAA, or nil for another
-- value.
local function color(value: string): number?
	local hex = string.gsub(value, "^#", "")
	if not (string.match(hex, "^%x%x%x%x%x%x$") or string.match(hex, "^%x%x%x%x%x%x%x%x$")) then
		return nil
	end
	return tonumber(if #hex == 6 then hex .. "ff" else hex, 16)
end

-- length encodes a length as its wire case.
local function length(value: Length): Node
	if type(value) == "number" then
		return { pixels = value }
	elseif value == "fit" then
		return { fitChildren = true }
	elseif value == "fill" then
		return { fill = 1 }
	end
	return { percent = tonumber(string.match(value, "^%s*([-+]?[%d.]+)")) or 0 / 0 }
end

-- edges encodes edges.
local function edges(value: Edges): Node
	if type(value) == "number" then
		return { top = value, right = value, bottom = value, left = value }
	elseif #value == 2 then
		return { top = value[1], right = value[2], bottom = value[1], left = value[2] }
	end
	return { top = value[1], right = value[2], bottom = value[3], left = value[4] }
end

-- motion returns a transition, which a number gives as its seconds alone.
local function motion(value: number | Transition): Transition
	return if type(value) == "number" then { seconds = value } else value
end

-- each encodes every item of list.
local function each<T>(list: { T }, encode: (item: T) -> Node): { Node }
	local encoded: { Node } = table.create(#list) :: { Node }
	for i, item in list do
		encoded[i] = encode(item)
	end
	return encoded
end

-- gradient encodes a gradient, spacing colors without places evenly.
local function gradient(value: Gradient): Node
	local at: { number } = value.at or {}
	local last = math.max(1, #value.colors - 1)
	local stops = {}
	for i, each in value.colors do
		stops[i] = { at = at[i] or (i - 1) / last, color = color(each) }
	end
	return { shape = value.shape, stops = stops }
end

-- transform encodes a style's move, scale, turn and origin, or nil for none.
local function transform(style: Style): Node?
	local translate, scale, rotate, origin = style.translate, style.scale, style.rotate, style.origin
	if translate == nil and scale == nil and rotate == nil and origin == nil then
		return nil
	end
	local moved: { number } = translate or {}
	local turned: { number } = origin or {}
	local scales: { number } = if type(scale) == "number" then { scale, scale } else scale or {}
	return {
		translateX = moved[1],
		translateY = moved[2],
		scaleX = scales[1],
		scaleY = scales[2],
		rotate = rotate,
		originX = turned[1],
		originY = turned[2],
	}
end

-- classes splits an element's class into its names, or nil for none.
local function classes(names: string): { string }?
	local list = {}
	for name in string.gmatch(names, "[^ ]+") do
		table.insert(list, name)
	end
	return if #list == 0 then nil else list
end

-- entries encodes a map, such as a localized label's variables, as entries of
-- text in name order, so the same map always encodes the same.
local function entries(map: { [string]: string | number }): { Node }
	local list: { Node } = {}
	for name, value in map do
		table.insert(list, { key = name, value = tostring(value) } :: Node)
	end
	table.sort(list, function(a: Node, b: Node): boolean
		return a.key < b.key
	end)
	return list
end

-- text joins a label's text children.
local function text(child: any): string
	if type(child) == "string" then
		return child
	elseif type(child) == "number" then
		return tostring(child)
	elseif type(child) ~= "table" or isElement(child) then
		return ""
	end
	local parts = {}
	for i = 1, table.maxn(child) do
		table.insert(parts, text(child[i]))
	end
	return table.concat(parts)
end

-- hold returns the handler of the holds on range, or nil when the mod follows
-- none. A move's values go to onMove, each other phase to onHold, and a
-- release's values to onChange too.
local function hold(range: RangeProps): ((player: Player, event: RangeEvent) -> ())?
	-- A disabled range's hold runs nothing, whoever sends it.
	local onChange, onHold, onMove = range.onChange, range.onHold, range.onMove
	if range.disabled or not (onChange or onHold or onMove) then
		return nil
	end

	-- Pass each phase on with a copy of the values, which the mod may keep.
	return function(player: Player, event: RangeEvent)
		local phase = event.phase
		if phase == "moved" then
			if onMove then
				onMove(player, table.clone(event.values))
			end
		elseif phase ~= nil then
			if onHold then
				onHold(player, event.handle, phase)
			end
			if onChange and phase == "released" then
				onChange(player, table.clone(event.values))
			end
		end
	end
end
