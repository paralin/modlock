--!strict
-- place lays the elements a mod draws out as the nodes a player's game draws.
-- A node keeps its id while its element keeps its place in the tree, and the
-- screen keeps the handlers the mod gave each node.

local modlock = require("@modlock")
local element = require("@modlock/interface/element")
local list = require("@modlock/interface/list")
local types = require("@modlock/interface/types")
local wire = require("@modlock/interface/wire")

type Player = modlock.Player
type RangeEvent = modlock.RangeEvent
type Wheel = modlock.Wheel
type AbilityTip = types.AbilityTip
type Binding = types.Binding
type Child = types.Child
type Element = types.Element
type RangeProps = types.RangeProps
type ListWindow = list.ListWindow
type Node = wire.Node

local place = {}

-- Screen is what one player's interface holds, as the host last accepted it.
export type Screen = {
	-- nodes lists the nodes in layout order, children before their parent.
	nodes: { Node },
	-- encoded maps each node's id to its wire encoding, to find what changed.
	encoded: { [string]: string },
	-- ids maps each element's place in the tree to its node's id. A place is
	-- its parent's place, then "/" for the children, ",index" or ",=key" in a
	-- list, and ">" for what a fragment holds.
	ids: { [string]: string },
	-- presses maps each button's id, and each layout binding's layout id and
	-- panel, to its handler.
	presses: { [string]: (player: Player) -> () },
	-- changes maps each input's id to its handler.
	changes: { [string]: (player: Player, value: any) -> () },
	-- wheels holds only the enabled sliders that opted in to wheel events.
	wheels: { [string]: (player: Player, wheel: Wheel) -> () },
	-- holds maps each enabled range's id to its handler of a hold.
	holds: { [string]: (player: Player, event: RangeEvent) -> () },
	-- lists holds the id of each list the screen holds.
	lists: { [string]: true },
	-- next numbers the next new node, so an id is never reused.
	next: number,
}

-- Layout holds one screen while place lays it out, with the screen before
-- it whose ids it keeps.
export type Layout = {
	-- screen is the screen being laid out.
	screen: Screen,
	-- previous is the screen the player holds, or nil for a whole screen.
	previous: Screen?,
	-- windows holds the player's window of each list, by node id.
	windows: { [string]: ListWindow },
	-- encode returns a node's wire encoding, to compare two nodes by.
	encode: (node: Node) -> string,
}

-- kinds maps each element that draws as itself to its node's kind; the
-- inputs are all "input".
local kinds: { [string]: string } = {
	panel = "panel",
	label = "label",
	image = "image",
	hero = "heroImage",
	button = "button",
	layout = "layout",
	avatar = "avatar",
	entry = "input",
	slider = "input",
	range = "input",
	list = "list",
	toggle = "input",
	dropdown = "input",
}

-- text joins a label's text children.
local function text(child: any): string
	if type(child) == "string" then
		return child
	elseif type(child) == "number" then
		return tostring(child)
	elseif type(child) ~= "table" or element.is(child) then
		return ""
	end
	local parts = {}
	for i = 1, table.maxn(child) do
		table.insert(parts, text(child[i]))
	end
	return table.concat(parts)
end

-- newScreen returns an empty screen whose new nodes number from next.
local function newScreen(next: number): Screen
	return {
		nodes = {},
		encoded = {},
		ids = {},
		presses = {},
		changes = {},
		wheels = {},
		holds = {},
		lists = {},
		next = next,
	}
end

-- new returns a layout of a whole screen, or of the one after previous, whose
-- nodes keep their ids. windows holds the player's window of each list.
function place.new(
	previous: Screen?,
	windows: { [string]: ListWindow },
	encode: (node: Node) -> string
): Layout
	return {
		screen = newScreen(if previous then previous.next else 0),
		previous = previous,
		windows = windows,
		encode = encode,
	}
end

-- add records a node in layout's screen.
function place.add(layout: Layout, node: Node)
	table.insert(layout.screen.nodes, node)
	layout.screen.encoded[node.id] = layout.encode(node)
end

-- id returns the node id for the element at place at, the one it had in the
-- previous screen or else a new one.
local function id(layout: Layout, at: string): string
	local previous = layout.previous
	local kept = if previous then previous.ids[at] else nil
	local found = kept or wire.base36(layout.screen.next)
	if kept == nil then
		layout.screen.next += 1
	end
	layout.screen.ids[at] = found
	return found
end

-- placeChild is declared ahead of placeChildren, which calls it.
local placeChild: (layout: Layout, child: any, at: string, out: { string }) -> ()

-- list lays out the first count of items at place at, each at its
-- index from 0 or at its key.
function place.list(layout: Layout, items: { [number]: any }, count: number, at: string, out: { string })
	for i = 1, count do
		local item = items[i]
		local key = if element.is(item) then item.key else nil
		placeChild(layout, item, if key ~= nil then `{at},={key}` else `{at},{i - 1}`, out)
	end
end

-- placeChildren lays out the children in the list part of props at place
-- at: one child at the place itself, more as a list.
local function placeChildren(layout: Layout, props: { [any]: any }, at: string, out: { string })
	local count = table.maxn(props)
	if count == 1 then
		placeChild(layout, props[1], at, out)
	else
		place.list(layout, props, count, at, out)
	end
end

-- template lays row out as a list's row template: its own nodes, the root
-- named "".
local function template(row: Child, encode: (node: Node) -> string): { Node }
	local own = place.new(nil, {}, encode)
	local top = {}
	placeChild(own, row, "", top)
	if #top ~= 1 then
		return {}
	end
	for _, node in own.screen.nodes do
		if node.id == top[1] then
			node.id = ""
		end
	end
	return own.screen.nodes
end

-- hold passes a move's values to range's onMove, each other phase of a hold to
-- its onHold, and a release's values to its onChange.
local function hold(range: RangeProps): (player: Player, event: RangeEvent) -> ()
	local onChange, onHold, onMove = range.onChange, range.onHold, range.onMove
	return function(player: Player, event: RangeEvent)
		local phase = event.phase
		if phase == nil then
			return
		end
		if phase == "moved" then
			if onMove then
				onMove(player, table.clone(event.values))
			end
			return
		end
		if onHold then
			onHold(player, event.handle, phase)
		end
		if onChange and phase == "released" then
			onChange(player, table.clone(event.values))
		end
	end
end

-- input lays out an input of kind from props in node.
local function input(layout: Layout, node: Node, kind: string, props: { [any]: any })
	-- A disabled input's change runs nothing, whoever sends it.
	node.disabled = props.disabled
	if props.onChange and not props.disabled then
		layout.screen.changes[node.id] = props.onChange
	end

	-- Each control carries its value and its bounds.
	if kind == "entry" then
		node.textEntry = {
			text = if props.value ~= nil then tostring(props.value) else "",
			placeholder = props.placeholder,
			maxLength = props.maxLength,
		}
	elseif kind == "slider" then
		local wheel = props.onWheel ~= nil and not props.disabled
		if wheel then
			layout.screen.wheels[node.id] = props.onWheel
		end
		node.slider = {
			value = tonumber(props.value) or 0,
			min = props.min,
			max = props.max,
			step = props.step,
			wheel = wheel,
		}
	elseif kind == "range" then
		local range = props :: RangeProps
		if (range.onChange or range.onHold or range.onMove) and not range.disabled then
			layout.screen.holds[node.id] = hold(range)
		end
		local handles = {}
		for _, handle in range.handles or {} do
			table.insert(handles, { name = handle.name, value = tonumber(handle.value) or 0 })
		end
		node.range = { handles = handles, min = range.min, max = range.max, step = range.step }
	elseif kind == "toggle" then
		node.text = text(element.children(props))
		node.toggle = { on = props.on }
	else
		node.dropdown = { options = table.clone(props.options or {}), selected = props.selected }
	end
end

-- bindings encodes a layout's bindings in panel order, and keeps each
-- binding's press handler under the layout's id and its panel.
local function bindings(layout: Layout, node: string, bound: { [string]: Binding }?): { Node }?
	if bound == nil or next(bound) == nil then
		return nil
	end
	local panels: { string } = {}
	for panel in bound do
		table.insert(panels, panel)
	end
	table.sort(panels)
	local out: { Node } = {}
	for _, panel in panels do
		local binding = bound[panel]
		if binding.onPress then
			layout.screen.presses[`{node} {panel}`] = binding.onPress
		end
		local entry: Node = {
			panel = panel,
			text = binding.text,
			token = binding.token,
			variables = wire.variables(binding.variables),
			visible = binding.visible,
			classes = wire.classes(binding.class),
			style = wire.style(binding.style),
			image = binding.src,
			press = binding.onPress ~= nil,
		}
		table.insert(out, entry)
	end
	return out
end

-- common encodes the props every element takes, in a new node of kind.
local function common(id: string, kind: string, props: any): Node
	local ability: AbilityTip? = props.ability
	local named = ability ~= nil and ability.name ~= ""
	return {
		id = id,
		kind = kinds[kind],
		style = wire.style(props.style),
		hover = wire.style(props.hover),
		tooltip = props.tooltip,
		item = if props.item and props.item ~= "" then wire.itemId(props.item) else nil,
		ability = if named and ability then wire.itemId(ability.name) else nil,
		abilityPlayer = if named and ability then ability.player.slot else nil,
		hoverSound = props.hoverSound,
		measure = props.measure,
		enter = wire.style(props.enter),
		exit = wire.style(props.exit),
		cycle = wire.cycle(props.cycle),
		classes = wire.classes(props.class),
	}
end

-- draw fills node with the props of its own kind that child, at place at,
-- gives it, and lays out what it holds.
local function draw(layout: Layout, node: Node, child: Element, at: string)
	local kind, props = child.type, child.props
	if kind == "label" then
		node.text = text(element.children(props))
		node.token = props.token
		node.variables = wire.variables(props.variables)
	elseif kind == "avatar" then
		node.steamId = props.steamId
	elseif node.kind == "input" then
		input(layout, node, kind, props)
	elseif kind == "image" then
		node.image = props.src or ""
		node.scaling = props.scaling
	elseif kind == "hero" then
		node.hero = props.hero
		node.heroLook = props.look
		node.scaling = props.scaling
	elseif kind == "button" then
		-- A disabled button's press runs nothing, whoever sends it.
		node.sound = props.sound
		node.disabled = props.disabled
		if props.onPress and not props.disabled then
			layout.screen.presses[node.id] = props.onPress
		end
		node.children = {}
		placeChildren(layout, props, `{at}/`, node.children)
	elseif kind == "list" then
		node.list = {
			rowHeight = props.rowHeight,
			row = template(props.row, layout.encode),
			selected = props.selected,
			focusStyle = wire.style(props.focusStyle),
			selectedStyle = wire.style(props.selectedStyle),
		}
		if props.onChange then
			layout.screen.changes[node.id] = props.onChange
		end
		layout.screen.lists[node.id] = true
		list.fill(node.list, list.rows(props.rows or {}), layout.windows[node.id] or list.defaultWindow)
	elseif kind == "layout" then
		node.layout = props.src or ""
		node.data = if props.data == nil then "" else wire.json(props.data) or ""
		node.bindings = bindings(layout, node.id, props.bindings)
	else
		node.kind = "panel"
		node.children = {}
		placeChildren(layout, props, `{at}/`, node.children)
	end
end

-- placeChild lays out child at place at in layout and appends its nodes' ids to
-- out.
function placeChild(layout: Layout, child: any, at: string, out: { string })
	-- Lay out empty values, lists, text, and the children of fragments.
	if child == nil or type(child) == "boolean" then
		return
	elseif type(child) == "table" and not element.is(child) then
		place.list(layout, child, table.maxn(child), at, out)
		return
	elseif type(child) ~= "table" then
		local node = { id = id(layout, at), kind = "label", text = tostring(child) }
		place.add(layout, node)
		table.insert(out, node.id)
		return
	elseif child.type == "fragment" then
		placeChildren(layout, child.props, `{at}>`, out)
		return
	end

	-- Draw an element: the props every element takes, then its kind's own.
	local node = common(id(layout, at), child.type, child.props)
	draw(layout, node, child, at)
	place.add(layout, node)
	table.insert(out, node.id)
end

return place
