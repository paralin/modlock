--!strict
-- element builds the elements a component returns, which a draw then lays
-- out. An element is a table of its kind, its props and its key.

local types = require("@modlock/interface/types")

type Child = types.Child
type Element = types.Element

local element = {}

-- meta marks the tables new builds, which tells an element from a list of
-- children.
local meta = {}

-- new builds an element of kind from props.
function element.new(kind: string, props: any): Element
	local key = props.key
	return setmetatable({ type = kind, props = props, key = if key ~= nil then tostring(key) else nil }, meta) :: any
end

-- is reports whether child is an element rather than a list.
function element.is(child: any): boolean
	return type(child) == "table" and getmetatable(child) == meta
end

-- children returns the children in the list part of props as an element's
-- children: nil for none, the child itself for one, and a list for more. A
-- component passes its own children on with it.
function element.children(props: { [any]: any }): Child?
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

return element
