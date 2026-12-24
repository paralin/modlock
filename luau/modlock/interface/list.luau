--!strict
-- list orders the rows of a list and picks the window of them that a player's
-- screen shows, since a list may hold far more rows than an interface may hold
-- nodes.

local types = require("@modlock/interface/types")
local wire = require("@modlock/interface/wire")

type ListRow = types.ListRow
type Node = wire.Node

local list = {}

-- Rows is a list's rows in order, with each key's place in that order.
export type Rows = {
	-- order lists the rows by rank, then sort, then key.
	order: { ListRow },
	-- at maps each key to its row's place in order, from 1.
	at: { [string]: number },
}

-- ListWindow is the rows of a list one player's screen shows: the place of
-- the first, from 0, how many, and the key of the row with the focus.
export type ListWindow = { first: number, count: number, focus: string }

-- defaultWindow is what a list shows before the screen asks for a window.
list.defaultWindow = { first = 0, count = 50, focus = "" } :: ListWindow

-- maxWindow is the most rows a window holds.
list.maxWindow = 256

-- ordered holds the Rows of each rows table a mod drew, so drawing that
-- table again, even after a draw without it, costs nothing however long it
-- is.
local ordered: { [{ ListRow }]: Rows } = setmetatable({}, { __mode = "k" }) :: any

-- before reports whether row a orders before row b: by rank, then sort, then
-- key.
local function before(a: ListRow, b: ListRow): boolean
	local rank, other = a.rank or 0, b.rank or 0
	if rank ~= other then
		return rank < other
	end
	local sort, otherSort = a.sort or "", b.sort or ""
	if sort ~= otherSort then
		return sort < otherSort
	end
	return a.key < b.key
end

-- rows orders a list's rows by rank, then sort, then key, keeping the
-- last row of each key, and indexes each key's place. Rows already in order
-- with no key twice are kept as they are, so ordering them costs one pass.
function list.rows(source: { ListRow }): Rows
	-- Reuse the order of a table drawn before.
	local held = ordered[source]
	if held then
		return held
	end

	-- Index the keys, noting whether the rows are in order with no key twice.
	local at: { [string]: number } = {}
	local sorted = true
	for i, row in source do
		if at[row.key] ~= nil or (i > 1 and before(row, source[i - 1])) then
			sorted = false
		end
		at[row.key] = i
	end

	-- Otherwise keep each key's last row, in order.
	local order = source
	if not sorted then
		order = {}
		for i, row in source do
			if at[row.key] == i then
				table.insert(order, row)
			end
		end
		table.sort(order, before)
		table.clear(at)
		for i, row in order do
			at[row.key] = i
		end
	end
	local rows: Rows = { order = order, at = at }
	ordered[source] = rows
	return rows
end

-- fill fills a list's node with the window of its rows: the window moved
-- back to end at the last row, the list's total, the focused key with its
-- place while the list holds it, and the selected key only while the list
-- holds it.
function list.fill(node: Node, rows: Rows, window: ListWindow)
	local total = #rows.order
	local count = math.min(window.count, list.maxWindow, total)
	local first = math.min(window.first, total - count)
	local shown: { Node } = table.create(count) :: { Node }
	for i = first + 1, first + count do
		local row = rows.order[i]
		local fields: { Node } = {}
		for name, value in row.fields or {} do
			table.insert(fields, { key = name, value = value } :: Node)
		end
		table.sort(fields, function(x: Node, y: Node): boolean
			return x.key < y.key
		end)
		table.insert(shown, { key = row.key, fields = fields } :: Node)
	end
	node.first, node.total, node.rows = first, total, shown
	if window.focus ~= "" then
		node.focus = window.focus
		local place = rows.at[window.focus]
		node.focusAt = if place then place - 1 else nil
	end
	if node.selected ~= nil and rows.at[node.selected] == nil then
		node.selected = nil
	end
end

return list
