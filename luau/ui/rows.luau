-- Rows is a list's rows in order, with each key's place in that order.
type Rows = {
	-- order lists the rows by rank, then sort, then key.
	order: { ListRow },
	-- at maps each key to its row's place in order, from 1.
	at: { [string]: number },
}

-- ListWindow is the rows of a list one player's screen shows: the place of
-- the first, from 0, how many, and the key of the row with the focus.
type ListWindow = { first: number, count: number, focus: string }

-- defaultWindow is what a list shows before the screen asks for a window.
local defaultWindow: ListWindow = { first = 0, count = 50, focus = "" }

-- maxWindow is the most rows a window holds.
local maxWindow = 256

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

-- listRows orders a list's rows by rank, then sort, then key, keeping the
-- last row of each key, and indexes each key's place. Rows already in order
-- with no key twice are kept as they are, so ordering them costs one pass.
local function listRows(source: { ListRow }): Rows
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

-- fillList fills a list's node with the window of its rows: the window moved
-- back to end at the last row, the list's total, the focused key with its
-- place while the list holds it, and the selected key only while the list
-- holds it.
local function fillList(list: Node, rows: Rows, window: ListWindow)
	-- Copy the rows in the window.
	local total = #rows.order
	local count = math.min(window.count, maxWindow, total)
	local first = math.min(window.first, total - count)
	local wire: { Node } = table.create(count) :: { Node }
	for i = first + 1, first + count do
		local row = rows.order[i]
		table.insert(wire, { key = row.key, fields = if row.fields then entries(row.fields :: any) else nil } :: Node)
	end
	list.first, list.total, list.rows = first, total, wire

	-- Keep the focus and the selection the list still holds.
	if window.focus ~= "" then
		list.focus = window.focus
		local place = rows.at[window.focus]
		list.focusAt = if place then place - 1 else nil
	end
	if list.selected ~= nil and rows.at[list.selected] == nil then
		list.selected = nil
	end
end
