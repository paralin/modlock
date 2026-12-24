-- Screen is what one player's interface holds, as the host last accepted it.
type Screen = {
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
type Layout = {
	-- screen is the screen being laid out.
	screen: Screen,
	-- previous is the screen the player holds, or nil for a whole screen.
	previous: Screen?,
	-- windows holds the player's window of each list, by node id.
	windows: { [string]: ListWindow },
}

-- base36 writes n in base 36, as node ids are.
local function base36(n: number): string
	local digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	local out = ""
	repeat
		local digit = n % 36
		out = string.sub(digits, digit + 1, digit + 1) .. out
		n = n // 36
	until n == 0
	return out
end

-- wireCodec sends changes through the host's Ui call and encodes nodes to
-- compare them, as the library serves them; the handlers it takes are set
-- below.
local wireCodec: modlock.InterfaceWire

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

-- add records a node in layout's screen.
local function add(layout: Layout, node: Node)
	table.insert(layout.screen.nodes, node)
	layout.screen.encoded[node.id] = wireCodec.encode(node)
end

-- id returns the node id for the element at place, the one it had in the
-- previous screen or else a new one.
local function id(layout: Layout, place: string): string
	local previous = layout.previous
	local kept = if previous then previous.ids[place] else nil
	local found = kept or base36(layout.screen.next)
	if kept == nil then
		layout.screen.next += 1
	end
	layout.screen.ids[place] = found
	return found
end

-- place is declared ahead of placeChildren, which calls it.
local place: (layout: Layout, child: any, at: string, out: { string }) -> ()

-- placeList lays out the first count items of list at place at, each at its
-- index from 0 or at its key.
local function placeList(layout: Layout, list: { [number]: any }, count: number, at: string, out: { string })
	for i = 1, count do
		local item = list[i]
		local key = if isElement(item) then item.key else nil
		place(layout, item, if key ~= nil then `{at},={key}` else `{at},{i - 1}`, out)
	end
end

-- placeChildren lays out the children in the list part of props at place
-- at: one child at the place itself, more as a list.
local function placeChildren(layout: Layout, props: { [any]: any }, at: string, out: { string })
	local count = table.maxn(props)
	if count == 1 then
		place(layout, props[1], at, out)
	else
		placeList(layout, props, count, at, out)
	end
end

-- template lays row out as a list's row template: its own nodes, the root
-- named "".
local function template(row: Child): { Node }
	local own: Layout = { screen = newScreen(0), windows = {} }
	local top = {}
	place(own, row, "", top)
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

-- bindings encodes a layout's bindings in panel order, so the same bindings
-- always encode the same, and keeps each binding's press handler in screen
-- under the layout's id and its panel.
local function bindings(screen: Screen, node: string, bound: { [string]: Binding }): { Node }
	-- Order the panels.
	local panels: { string } = {}
	for panel in bound do
		table.insert(panels, panel)
	end
	table.sort(panels)

	-- Encode each panel's binding.
	local out: { Node } = {}
	for _, panel in panels do
		local binding = wireBinding(bound[panel])
		binding.panel = panel
		screen.presses[`{node} {panel}`] = bound[panel].onPress
		table.insert(out, binding)
	end
	return out
end

-- place lays out child at place at in layout and appends its nodes' ids to
-- out.
function place(layout: Layout, child: any, at: string, out: { string })
	-- Lay out empty values, text, lists, and the children of fragments.
	if child == nil or type(child) == "boolean" then
		return
	elseif type(child) ~= "table" then
		local node = { id = id(layout, at), kind = "label", text = tostring(child) }
		add(layout, node)
		table.insert(out, node.id)
		return
	elseif not isElement(child) then
		placeList(layout, child, table.maxn(child), at, out)
		return
	elseif child.type == "fragment" then
		placeChildren(layout, child.props, `{at}>`, out)
		return
	end

	-- Fill the fields every element takes, then its type's own.
	local props = child.props
	local node = sharedNode(id(layout, at), props)
	drawers[child.type](node, props, layout.screen)

	-- Add what the tree holds: the elements inside, a list's rows, and a
	-- layout's bindings.
	if holdsNodes[child.type] then
		node.children = {}
		placeChildren(layout, props, `{at}/`, node.children)
	elseif node.list then
		node.list.row = template(props.row)
		fillList(node.list, listRows(props.rows or {}), layout.windows[node.id] or defaultWindow)
		layout.screen.lists[node.id] = true
	elseif props.bindings then
		node.bindings = bindings(layout.screen, node.id, props.bindings)
	end

	-- Record it after its children.
	add(layout, node)
	table.insert(out, node.id)
end
