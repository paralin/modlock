--!strict
-- run checks that every element, property and timeline step of the interface
-- module encodes to the bytes the schema gives it.
local wire = require("@modlock/wire")
local ui = require("@modlock/ui")
local cases = require("./conformance")
local host = require("./host")

-- schema reads the messages around a node, leaving what they hold encoded.
local schema: wire.Schema = {
	Call = { { number = 2, name = "inner", kind = "bytes", repeated = true, class = nil } },
	UiRequest = { { number = 2, name = "inner", kind = "bytes", repeated = true, class = nil } },
	Change = { { number = 2, name = "inner", kind = "bytes", repeated = true, class = nil } },
	Node = { { number = 56, name = "inner", kind = "bytes", repeated = true, class = nil } },
	Timeline = { { number = 5, name = "inner", kind = "bytes", repeated = true, class = nil } },
}

-- inner returns the encoded values a message holds.
local function inner(message: string, data: string): { string }
	return wire.decode(schema, message, data).inner
end

-- drawn returns the encoded nodes draw sends for a player with no screen.
local player = cases.player.new(3)
local function drawn(draw: () -> ()): { string }
	ui.hide(player)
	table.clear(host.calls)
	draw()
	assert(#host.calls == 1, "a draw makes one call")
	return inner("Change", inner("UiRequest", inner("Call", host.calls[1])[1])[1])
end

-- same reports whether two decoded messages hold the same values.
local function same(a: any, b: any): boolean
	-- Compare what is no table by its value.
	if type(a) ~= "table" or type(b) ~= "table" then
		return a == b
	end

	-- Compare each field one holds, then look for any only the other does.
	for name, value in a do
		if not same(value, b[name]) then
			return false
		end
	end
	for name in b do
		if a[name] == nil then
			return false
		end
	end
	return true
end

-- hex writes data as hex digits.
local function hex(data: string): string
	return (string.gsub(data, ".", function(c: string): string
		return string.format("%02x", string.byte(c))
	end))
end

-- check compares an encoded message with the hex digits of the schema's. It
-- compares what they hold rather than their bytes, since the codecs order a
-- message's fields each in their own way.
local wrong = 0
local function check(name: string, message: string, got: string, want: string)
	local wanted = string.gsub(want, "..", function(digits: string): string
		return string.char(tonumber(digits, 16) :: number)
	end)
	local held = wire.decode(host.schema, message, got)
	if #got ~= #wanted or not same(held, wire.decode(host.schema, message, wanted)) then
		wrong += 1
		print(`{name}\n got {hex(got)}\nwant {want}`)
	end
end

-- Draw each element, whose node comes before the root's.
for _, case in cases.elements do
	local nodes = drawn(function()
		ui.show(player, case.draw())
	end)
	check(case.name, "Node", nodes[#nodes - 1], case.want)
end

-- Play every step in one timeline.
local steps: { ui.TimelineStep } = {}
for i, case in cases.steps do
	steps[i] = case.step
end
local root = drawn(function()
	ui.playTimeline(player, "a", { steps = steps })
end)
for i, step in inner("Timeline", inner("Node", root[#root])[1]) do
	check(cases.steps[i].name, "TimelineStep", step, cases.steps[i].want)
end

-- Hide the whole HUD.
root = drawn(function()
	ui.hideHud(player, cases.parts)
end)
check("the HUD", "Node", root[#root], cases.hud)
assert(wrong == 0, `{wrong} cases encode wrong`)
print(`{#cases.elements} elements and {#steps} steps conform`)
