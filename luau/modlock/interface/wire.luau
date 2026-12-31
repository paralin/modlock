--!strict
-- wire encodes what a mod gives an element, its style, its data and the names
-- in it, as the fields of the nodes a player's game draws.

local types = require("@modlock/interface/types")

type Cycle = types.Cycle
type Edges = types.Edges
type Gradient = types.Gradient
type Length = types.Length
type Shadow = types.Shadow
type Style = types.Style
type Transition = types.Transition

local wire = {}

-- Node is a part of the interface tree as the wire carries it.
export type Node = { [string]: any }

-- aligns maps each alignment to its wire name.
local aligns: { [string]: string } = {
	left = "start",
	top = "start",
	center = "center",
	right = "end",
	bottom = "end",
}

-- easings maps each easing to its wire name.
local easings: { [string]: string } = {
	out = "easeOut",
	["in"] = "easeIn",
	inOut = "easeInOut",
	linear = "linear",
}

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
function wire.itemId(name: string): number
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

-- jsonString returns text as a JSON string.
local function jsonString(text: string): string
	return '"'
		.. string.gsub(text, '[%c"\\]', function(c: string): string
			local named = ({ ['"'] = '\\"', ["\\"] = "\\\\", ["\n"] = "\\n", ["\r"] = "\\r", ["\t"] = "\\t" })[c]
			return named or string.format("\\u%04x", string.byte(c))
		end)
		.. '"'
end

-- json returns value as JSON, or nil when JSON cannot hold it, such as a
-- function. A table with a first element is an array; any other table is an
-- object with string keys in sorted order.
function wire.json(value: any): string?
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
			local item = wire.json(value[i])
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
		local member = wire.json(value[name])
		if member == nil then
			return nil
		end
		table.insert(parts, `{jsonString(name)}:{member}`)
	end
	return `\{{table.concat(parts, ",")}}`
end

-- color encodes "#rrggbb" or "#rrggbbaa" as 0xRRGGBBAA, or nil for another
-- value.
local function color(value: string?): number?
	if value == nil then
		return nil
	end
	local hex = string.gsub(value, "^#", "")
	if not (string.match(hex, "^%x%x%x%x%x%x$") or string.match(hex, "^%x%x%x%x%x%x%x%x$")) then
		return nil
	end
	return tonumber(if #hex == 6 then hex .. "ff" else hex, 16)
end

-- color exposes color parsing for other interface modules.
wire.color = color

-- length encodes a length as its wire case.
local function length(value: Length?): Node?
	if value == nil then
		return nil
	elseif type(value) == "number" then
		return { pixels = value }
	elseif value == "fit" then
		return { fitChildren = true }
	elseif value == "fill" then
		return { fill = 1 }
	end
	return { percent = tonumber(string.match(value, "^%s*([-+]?[%d.]+)")) or 0 / 0 }
end

-- edges encodes edges.
local function edges(value: Edges?): Node?
	if value == nil then
		return nil
	elseif type(value) == "number" then
		return { top = value, right = value, bottom = value, left = value }
	elseif #value == 2 then
		return { top = value[1], right = value[2], bottom = value[1], left = value[2] }
	end
	return { top = value[1], right = value[2], bottom = value[3], left = value[4] }
end

-- gradient encodes a gradient, spacing colors without places evenly.
local function gradient(value: Gradient?): Node?
	if value == nil then
		return nil
	end
	local last = math.max(1, #value.colors - 1)
	local stops = {}
	for i, each in value.colors do
		local at = if value.at then value.at[i] else nil
		table.insert(stops, { at = if at ~= nil then at else (i - 1) / last, color = color(each) })
	end
	return { shape = value.shape, stops = stops }
end

-- shadow encodes a shadow.
local function shadow(value: Shadow?): Node?
	if value == nil then
		return nil
	end
	return {
		x = value.x,
		y = value.y,
		blur = value.blur,
		spread = value.spread,
		color = color(value.color),
		inset = value.inset,
	}
end

-- transform encodes a style's move, scale, turn and origin, or nil for none.
local function transform(style: Style): Node?
	local translate, scale, rotate, origin = style.translate, style.scale, style.rotate, style.origin
	if translate == nil and scale == nil and rotate == nil and origin == nil then
		return nil
	end
	local scales: { number }? = if type(scale) == "number" then { scale, scale } else scale
	return {
		translateX = if translate then translate[1] else nil,
		translateY = if translate then translate[2] else nil,
		scaleX = if scales then scales[1] else nil,
		scaleY = if scales then scales[2] else nil,
		rotate = rotate,
		originX = if origin then origin[1] else nil,
		originY = if origin then origin[2] else nil,
	}
end

-- transition encodes a transition: seconds, or a Transition.
local function transition(value: (number | Transition)?): Node?
	if value == nil then
		return nil
	elseif type(value) == "number" then
		return { seconds = value }
	end
	return {
		seconds = value.seconds,
		delay = value.delay,
		easing = if value.easing then easings[value.easing] else nil,
	}
end

-- style encodes a style.
function wire.style(style: Style?): Node?
	if style == nil then
		return nil
	end
	return {
		width = length(style.width),
		height = length(style.height),
		flow = style.flow,
		horizontalAlign = if style.horizontalAlign then aligns[style.horizontalAlign] else nil,
		verticalAlign = if style.verticalAlign then aligns[style.verticalAlign] else nil,
		margin = edges(style.margin),
		padding = edges(style.padding),
		background = color(style.background),
		color = color(style.color),
		fontSize = style.fontSize,
		bold = style.bold,
		textAlign = if style.textAlign then aligns[style.textAlign] else nil,
		borderRadius = style.borderRadius,
		opacity = style.opacity,
		face = style.face,
		uppercase = style.uppercase,
		letterSpacing = style.letterSpacing,
		shadow = style.shadow,
		borderWidth = style.borderWidth,
		borderColor = color(style.borderColor),
		x = length(style.x),
		y = length(style.y),
		minWidth = length(style.minWidth),
		maxWidth = length(style.maxWidth),
		minHeight = length(style.minHeight),
		maxHeight = length(style.maxHeight),
		zIndex = style.zIndex,
		overflowX = style.overflowX or style.overflow,
		overflowY = style.overflowY or style.overflow,
		gradient = gradient(style.gradient),
		boxShadow = shadow(style.boxShadow),
		textShadow = shadow(style.textShadow),
		tint = color(style.tint),
		saturation = style.saturation,
		brightness = style.brightness,
		contrast = style.contrast,
		blur = style.blur,
		italic = style.italic,
		weight = style.weight,
		lineHeight = style.lineHeight,
		noWrap = style.noWrap,
		textOverflow = style.textOverflow,
		decoration = style.decoration,
		transform = transform(style),
		transition = transition(style.transition),
	}
end

-- cycle encodes a cycle.
function wire.cycle(value: Cycle?): Node?
	if value == nil then
		return nil
	end
	return { style = wire.style(value.style), seconds = value.seconds, count = value.count }
end

-- classes splits an element's class into its names, or nil for none.
function wire.classes(names: string?): { string }?
	local list = {}
	for name in string.gmatch(names or "", "[^ ]+") do
		table.insert(list, name)
	end
	return if #list == 0 then nil else list
end

-- variables encodes a localized label's variables as text, in name order.
function wire.variables(value: { [string]: string | number }?): { Node }?
	if value == nil then
		return nil
	end
	local entries: { Node } = {}
	for name, filled in value do
		table.insert(entries, { key = name, value = tostring(filled) } :: Node)
	end
	table.sort(entries, function(a: Node, b: Node): boolean
		return a.key < b.key
	end)
	return entries
end

-- base36 writes n in base 36, as node ids are.
function wire.base36(n: number): string
	local digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	local out = ""
	repeat
		local digit = n % 36
		out = string.sub(digits, digit + 1, digit + 1) .. out
		n = n // 36
	until n == 0
	return out
end

return wire
