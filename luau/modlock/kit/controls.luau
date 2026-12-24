--!strict
-- controls draws the parts of the HUD kit a player uses: actions, tabs, chips,
-- a stepper and a switch, and the meter that shows what they changed.
-- @modlock/hud exports each of them.

local modlock = require("@modlock")
local parts = require("@modlock/kit/parts")
local theme = require("@modlock/theme")
local ui = require("@modlock/ui")

type Player = modlock.Player
type Child = ui.Child
type Element = ui.Element
type Style = ui.Style
type Tone = theme.Tone

local component = parts.component
local element = parts.element
local merge = parts.merge
local tones = parts.tones

local controls = {}

-- ActionProps make a button in the game's menu look; the list part holds its
-- text.
export type ActionProps = {
	-- key keeps the action's place in a list.
	key: (string | number)?,
	-- kind is "primary" for the one action a screen leads with, "secondary"
	-- for the rest, "quiet" for an action that should not draw the eye, and
	-- "danger" for one that ends or leaves something.
	kind: ("primary" | "secondary" | "quiet" | "danger")?,
	-- disabled dims the action and takes no presses.
	disabled: boolean?,
	-- onPress takes the press.
	onPress: ((player: Player) -> ())?,
	-- style overrides the button's style.
	style: Style?,
	[number]: Child?,
}

-- ActionLook is one kind of action's fill, edge and text, idle and hovered.
type ActionLook = {
	-- idle is the look at rest.
	idle: Style,
	-- hover is the look under the pointer.
	hover: Style,
	-- text colors the label.
	text: string,
}

-- actionLooks are each kind of action's look.
local actionLooks: { [string]: ActionLook } = {
	primary = {
		idle = { background = theme.tones.text },
		hover = { background = theme.shades.white },
		text = theme.shades.ink,
	},
	secondary = {
		idle = { background = theme.shades.raised, borderWidth = 1, borderColor = theme.shades.faint },
		hover = { background = theme.shades.lit, borderColor = theme.tones.text },
		text = theme.tones.text,
	},
	quiet = {
		idle = { background = theme.shades.clear },
		hover = { background = theme.shades.raised },
		text = theme.shades.quiet,
	},
	danger = {
		idle = { background = theme.shades.raised, borderWidth = 1, borderColor = theme.shades.dangerEdge },
		hover = { background = theme.shades.dangerWash, borderColor = theme.tones.danger },
		text = theme.tones.danger,
	},
}

-- Action is a button in the game's menu look: capitals on a fill that
-- lights as the pointer enters, with the main menu's hover and press sounds.
function controls.Action(props: ActionProps): Element
	local look = actionLooks[props.kind or "secondary"]
	local label = element("label", {
		face = "block",
		fontSize = 16,
		uppercase = true,
		letterSpacing = 1,
		color = look.text,
		horizontalAlign = "center",
		verticalAlign = "center",
		noWrap = true,
	}, ui.children(props))
	return component(
		ui.button {
			style = merge(
				{ height = theme.sizes.control, padding = { 0, 14 }, borderRadius = theme.sizes.radius, transition = theme.motion.hover },
				look.idle,
				if props.disabled then { opacity = 0.4 } else nil,
				props.style
			),
			hover = if props.disabled then nil else look.hover,
			hoverSound = if props.disabled then nil else theme.sounds.hover,
			sound = theme.sounds.press,
			disabled = props.disabled,
			onPress = props.onPress,
			label,
		},
		props.key
	)
end

-- control is the button every choice control draws: the kit's hover and
-- press sounds, and a transition to its hover look. Its box stays the same
-- size in every state, so neighbors never move under the pointer.
local function control(style: Style, hover: Style?, onPress: ((player: Player) -> ())?, children: any): Element
	return ui.button {
		style = merge({ transition = theme.motion.hover }, style),
		hover = hover,
		hoverSound = theme.sounds.hover,
		sound = theme.sounds.press,
		onPress = onPress,
		children,
	}
end

-- controlText is a control's centered one-line text.
local function controlText(text: string, color: string, block: boolean): Element
	return element("label", {
		face = if block then "block" else "body",
		fontSize = if block then 15 else 16,
		uppercase = block,
		letterSpacing = if block then 1 else 0,
		color = color,
		horizontalAlign = "center",
		verticalAlign = "center",
		noWrap = true,
	}, text)
end

-- pick is a press that selects index, or nil without onSelect.
local function pick(onSelect: ((player: Player, index: number) -> ())?, index: number): ((player: Player) -> ())?
	if onSelect == nil then
		return nil
	end
	return function(player: Player)
		onSelect(player, index)
	end
end

-- stepBy is a press that steps by step, or nil without onStep.
local function stepBy(onStep: ((player: Player, step: number) -> ())?, step: number): ((player: Player) -> ())?
	if onStep == nil then
		return nil
	end
	return function(player: Player)
		onStep(player, step)
	end
end

-- TabsProps choose one page of a screen.
export type TabsProps = {
	-- key keeps the tabs' place in a list.
	key: (string | number)?,
	-- tabs are the pages' names, in order.
	tabs: { string },
	-- selected is the index of the page the screen shows, from 1.
	selected: number,
	-- onSelect takes the index of the tab pressed, from 1.
	onSelect: ((player: Player, index: number) -> ())?,
	-- style overrides the row's style.
	style: Style?,
	[number]: never,
}

-- Tabs is a row of equal tabs across its width, each a page's name over a
-- rule: the selected tab's name lit over an accent rule, the rest quiet over
-- a hairline.
function controls.Tabs(props: TabsProps): Element
	local tabs = {}
	for index, name in props.tabs do
		local on = index == props.selected
		tabs[index] = control(
			{ flow = "down", width = "fill", height = theme.sizes.control + 8 },
			if on then nil else { background = theme.shades.raised },
			pick(props.onSelect, index),
			{
				element(
					"panel",
					{ width = "fill", height = theme.sizes.control + 5 },
					controlText(name, if on then theme.tones.text else theme.shades.quiet, true)
				),
				element("panel", {
					width = "fill",
					height = 3,
					background = if on then theme.tones.accent else theme.shades.hairline,
				}),
			}
		)
	end
	return component(element("panel", merge({ flow = "right", width = "fill" }, props.style), tabs), props.key)
end

-- ChipsProps choose one of a few options.
export type ChipsProps = {
	-- key keeps the chips' place in a list.
	key: (string | number)?,
	-- options are the choices' names, in order.
	options: { string },
	-- selected is the index of the chosen option, from 1, or 0 for none.
	selected: number,
	-- onSelect takes the index of the chip pressed, from 1.
	onSelect: ((player: Player, index: number) -> ())?,
	-- style overrides the row's style.
	style: Style?,
	[number]: never,
}

-- Chips is a row of outlined options. The chosen chip fills with the accent's
-- wash under an accent edge, and the rest light as the pointer enters.
function controls.Chips(props: ChipsProps): Element
	local chips = {}
	for index, name in props.options do
		local on = index == props.selected
		chips[index] = control(
			{
				height = theme.sizes.control,
				padding = { 0, 12 },
				margin = { 0, if index == #props.options then 0 else 8, 0, 0 },
				borderRadius = theme.sizes.radius,
				borderWidth = 1,
				borderColor = if on then theme.tones.accent else theme.shades.hairline,
				background = if on then theme.shades.chosen else theme.shades.clear,
			},
			if on then nil else { background = theme.shades.raised, borderColor = theme.shades.faint },
			pick(props.onSelect, index),
			controlText(name, theme.tones.text, false)
		)
	end
	return component(element("panel", merge({ flow = "right" }, props.style), chips), props.key)
end

-- StepperProps step through a list of values.
export type StepperProps = {
	-- key keeps the stepper's place in a list.
	key: (string | number)?,
	-- value is the current value's name.
	value: string,
	-- onStep takes -1 for the left arrow and 1 for the right.
	onStep: ((player: Player, step: number) -> ())?,
	-- style overrides the row's style.
	style: Style?,
	[number]: never,
}

-- Stepper is a value between two arrows, each a full control square, so a
-- player steps through a list without a menu. It fills its width unless its
-- style says otherwise.
function controls.Stepper(props: StepperProps): Element
	local onStep = props.onStep
	local function arrow(glyph: string, step: number): Element
		return control(
			{
				width = theme.sizes.control,
				height = theme.sizes.control,
				background = theme.shades.raised,
				borderRadius = theme.sizes.radius,
			},
			{ background = theme.shades.lit },
			stepBy(onStep, step),
			element("label", {
				fontSize = 30,
				bold = true,
				color = theme.tones.text,
				horizontalAlign = "center",
				verticalAlign = "center",
				margin = { 0, 0, 3, 0 },
			}, glyph)
		)
	end
	return component(
		element("panel", merge({ flow = "right", width = "fill" }, props.style), {
			arrow("‹", -1),
			element("panel", {
				width = "fill",
				height = theme.sizes.control,
				margin = { 0, 4 },
				background = theme.shades.plate,
				borderRadius = theme.sizes.radius,
				borderWidth = 1,
				borderColor = theme.shades.hairline,
			}, controlText(props.value, theme.tones.text, false)),
			arrow("›", 1),
		}),
		props.key
	)
end

-- SwitchProps turn one setting on or off; the list part names the setting.
export type SwitchProps = {
	-- key keeps the switch's place in a list.
	key: (string | number)?,
	-- on is whether the setting is on.
	on: boolean,
	-- onToggle takes the state a press asks for.
	onToggle: ((player: Player, on: boolean) -> ())?,
	-- style overrides the switch's style.
	style: Style?,
	[number]: Child?,
}

-- Switch is a track whose knob sits right on an accent fill when on and left
-- on a lit fill when off, beside the setting's name.
function controls.Switch(props: SwitchProps): Element
	local on, onToggle = props.on, props.onToggle
	local name = ui.children(props)
	return component(
		control(
			merge({ flow = "right", height = theme.sizes.rowControl }, props.style),
			nil,
			if onToggle
				then function(player: Player)
					onToggle(player, not on)
				end
				else nil,
			{
				element(
					"panel",
					{
						width = 36,
						height = 20,
						verticalAlign = "center",
						borderRadius = 10,
						background = if on then theme.tones.accent else theme.shades.lit,
						transition = theme.motion.hover,
					},
					element("panel", {
						width = 14,
						height = 14,
						margin = 3,
						borderRadius = 7,
						horizontalAlign = if on then "right" else "left",
						background = if on then theme.tones.onAccent else theme.shades.quiet,
					})
				),
				if name == nil
					then nil
					else element(
						"panel",
						{ verticalAlign = "center", margin = { 0, 0, 0, 8 } },
						element("label", { fontSize = 16, color = if on then theme.tones.text else theme.shades.quiet }, name)
					),
			}
		),
		props.key
	)
end

-- MeterProps show how full something is.
export type MeterProps = {
	-- key keeps the meter's place in a list.
	key: (string | number)?,
	-- value is how full the meter is, from 0 to 1.
	value: number,
	-- tone colors the fill.
	tone: Tone?,
	-- width and height size the meter, in pixels; 160 by 8 unless set.
	width: number?,
	height: number?,
	-- style overrides the meter's style.
	style: Style?,
	-- A key of another name is a mistake, which the indexer makes the checker
	-- report.
	[number]: never,
}

-- Meter is a bar that fills from the left toward its value, easing to each
-- new value: a charge, a capture or a timer.
function controls.Meter(props: MeterProps): Element
	local height = props.height or 8
	local value = math.clamp(props.value, 0, 1)
	return component(
		element(
			"panel",
			merge({
				width = props.width or 160,
				height = height,
				background = theme.shades.raised,
				borderRadius = height / 2,
				overflow = "clip",
			}, props.style),
			-- The fill scales rather than resizes, so it eases without layout
			-- work.
			element("panel", {
				width = "100%",
				height = "100%",
				background = tones[if props.tone then props.tone else "accent"],
				scale = { value, 1 },
				origin = { 0, 50 },
				transition = theme.motion.meter,
			})
		),
		props.key
	)
end

return controls
