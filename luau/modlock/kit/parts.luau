--!strict
-- parts holds what every component of the HUD kit is made with: the theme's
-- tones, styles laid over each other, and the panels and labels it draws.

local theme = require("@modlock/theme")
local ui = require("@modlock/ui")

type Child = ui.Child
type Element = ui.Element
type Style = ui.Style

local parts = {}

-- tones reads the theme's tones by name.
parts.tones = theme.tones :: { [string]: string }

-- Fields is a table the kit merges and copies field by field.
export type Fields = { [any]: any }

-- merge returns a new style with the fields of each style in turn, so a later
-- style overrides an earlier one.
function parts.merge(...: Style?): Style
	local merged: Fields = {}
	for i = 1, select("#", ...) do
		local style: Fields? = select(i, ...) :: any
		for name, value in style or {} do
			merged[name] = value
		end
	end
	return merged :: any
end

-- element builds a panel or label for the kit's components, holding children
-- as one child, the way they were passed.
function parts.element(kind: "panel" | "label", style: Style, children: any, key: string?): Element
	local props: Fields = { style = style, key = key }
	props[1] = children
	return if kind == "panel" then ui.panel(props :: any) else ui.label(props :: any)
end

-- component wraps what a kit component draws as a component of its own, in
-- the place a TypeScript component takes, so both draw the same nodes.
function parts.component(drawn: Child?, key: (string | number)?): Element
	return ui.fragment { key = key, drawn }
end

return parts
