package ui

// Flow places an element's children: Down in a column, Right in a row, and
// DownWrap or RightWrap in columns or rows that wrap where one is full; unset
// stacks them.
type Flow string

// Align places an element in its parent, or text in its element: Left, Center
// or Right across, and Top, Center or Bottom down.
type Align string

// Overflow decides what happens to children that do not fit: Squish shrinks
// them, Clip cuts them off, Scroll lets the player scroll to them, and Visible
// draws them outside the element.
type Overflow string

// Face is one of the game's typefaces: Body its text, Block the capitals of
// its clock and titles, Serif its menus.
type Face string

// Weight sets text's weight in place of Bold: Thin, Light, Normal, Medium,
// SemiBold, Bold or Black.
type Weight string

// TextOverflow ends text that does not fit with an Ellipsis, Shrinks it until
// it fits, or Clips it at the edge.
type TextOverflow string

// Decoration draws a line Underline or through (Strike) the text.
type Decoration string

// Shape is the direction a gradient's colors run: Down, Right, Up, Left or
// Radial.
type Shape string

// Easing is a transition's pace: EaseOut, EaseIn, EaseInOut or Linear.
type Easing string

// Scaling fits a picture into its element's box: Fit shows it whole, Cover
// fills the box and crops, Stretch fills the box and stretches, FitWidth and
// FitHeight fit one side, and None draws it at its own size.
type Scaling string

// HeroLook is one of the game's pictures of a hero: Small the square portrait
// of the kill feed, Card the hero picker's tall card, Icon the round icon,
// Vertical the hero grid's narrow portrait, TopBar the top bar's portrait and
// Minimap the minimap icon.
type HeroLook string

// HudPart is a part of the game's own HUD: LevelUp the notice for each boon,
// ability point and power increase, OwnHealth the player's health bar, TopBar
// the bar of team scores, portraits and clock, Ammo the clip ring and count,
// Souls the souls and level readout, Minimap the minimap, Abilities the
// ability and active item bar, Status the game's mark in the top-left corner,
// Stats the weapon, spirit and vitality stats, HeroPicker the screen a player
// without a hero picks one on, BrokerCountdown the Broker's countdown,
// MinimapPlayers every player's icon on the minimap, Inventory the purchased
// items, Crosshair the crosshair with its clip ring, count and stamina pips,
// CastFailed the notice of an ability the player could not cast,
// EventIndicators the icons and numbers floated at each event that affects the
// player, StatusIndicators the event indicators of a crowd control status,
// KillFeed the feed of kills and other match events, Objectives the health of
// each team's objectives, Hints the game's tips beside the crosshair,
// OffscreenAttackers the markers at the screen's edge that point to an enemy
// out of view, DamagedTarget the badge and health bar of the enemy the player
// last hurt, DamageReport the report of damage taken and dealt after a death,
// TestingTools the sandbox's test tools panel, PlaytestNotice the notice over
// a playtest build's HUD, ShopPrompt the shop's sign and prompt while the
// player stands at a shop, UnitMarkers the markers with a distance over
// players and other units, FlexSlotNotice the notice that a flex item slot
// unlocked, AbilityReminders the reminders under the abilities to hold a key
// to unlock or upgrade one, Quickbuy the bar of the next items the player
// marked to buy, and All the whole HUD but the mods' own interfaces, the
// game's menus, tooltips and its chat.
type HudPart string

// ClockFormat writes a clock's time: ClockMinutes as "4:05", ClockSeconds as
// "245" or ClockTenths as "9.4".
type ClockFormat string

const (
	// ClockMinutes writes minutes and seconds, such as "4:05".
	ClockMinutes ClockFormat = "minutes"
	// ClockSeconds writes whole seconds, such as "245".
	ClockSeconds ClockFormat = "seconds"
	// ClockTenths writes seconds and tenths, such as "9.4".
	ClockTenths ClockFormat = "tenths"
)

// The names of each option. They are untyped so one name serves every option
// that takes it, as Right does a flow, an alignment and a gradient.
const (
	// Down runs children or colors down.
	Down = "down"
	// Right runs children or colors right, or aligns right.
	Right = "right"
	// DownWrap places children in columns that wrap.
	DownWrap = "downWrap"
	// RightWrap places children in rows that wrap.
	RightWrap = "rightWrap"
	// Up runs a gradient's colors up.
	Up = "up"
	// Left runs a gradient's colors left, or aligns left.
	Left = "left"
	// Radial runs a gradient's colors out from the center.
	Radial = "radial"
	// Top aligns to the top.
	Top = "top"
	// Center aligns to the middle.
	Center = "center"
	// Bottom aligns to the bottom.
	Bottom = "bottom"
	// Squish shrinks children that do not fit.
	Squish = "squish"
	// Clip cuts off children or text that do not fit.
	Clip = "clip"
	// Scroll lets the player scroll to children that do not fit.
	Scroll = "scroll"
	// Visible draws children that do not fit outside the element.
	Visible = "show"
	// Body is the game's text face.
	Body = "body"
	// Block is the face of the game's clock and titles.
	Block = "block"
	// Serif is the face of the game's menus.
	Serif = "serif"
	// Thin is the thinnest weight.
	Thin = "thin"
	// Light is a light weight.
	Light = "light"
	// Normal is the regular weight.
	Normal = "normal"
	// Medium is a medium weight.
	Medium = "medium"
	// SemiBold is a semibold weight.
	SemiBold = "semiBold"
	// Bold is a bold weight.
	Bold = "bold"
	// Black is the heaviest weight.
	Black = "black"
	// Ellipsis ends text that does not fit with an ellipsis.
	Ellipsis = "ellipsis"
	// Shrink shrinks text until it fits.
	Shrink = "shrink"
	// Underline draws a line under the text.
	Underline = "underline"
	// Strike draws a line through the text.
	Strike = "strike"
	// EaseOut starts fast and slows to the end.
	EaseOut = "out"
	// EaseIn starts slow and speeds to the end.
	EaseIn = "in"
	// EaseInOut starts and ends slow.
	EaseInOut = "inOut"
	// Linear keeps one pace.
	Linear = "linear"
	// Fit shows a picture whole.
	Fit = "fit"
	// Cover fills the box and crops.
	Cover = "cover"
	// Stretch fills the box and stretches.
	Stretch = "stretch"
	// FitWidth fits a picture's width.
	FitWidth = "fitWidth"
	// FitHeight fits a picture's height.
	FitHeight = "fitHeight"
	// None draws a picture at its own size.
	None = "none"
	// Small is the kill feed's square portrait.
	Small = "small"
	// Card is the hero picker's tall card.
	Card = "card"
	// Icon is the round icon.
	Icon = "icon"
	// Vertical is the hero grid's narrow portrait.
	Vertical = "vertical"
	// TopBar is the top bar, or its portrait.
	TopBar = "topBar"
	// Minimap is the minimap, or its icon.
	Minimap = "minimap"
	// LevelUp is the notice for each boon and ability point.
	LevelUp = "levelUp"
	// OwnHealth is the player's health bar.
	OwnHealth = "ownHealth"
	// Ammo is the clip ring and count at the crosshair.
	Ammo = "ammo"
	// Souls is the souls and level readout.
	Souls = "souls"
	// Abilities is the ability and active item bar.
	Abilities = "abilities"
	// Status is the game's mark in the top-left corner.
	Status = "status"
	// Stats is the weapon, spirit and vitality stats.
	Stats = "stats"
	// HeroPicker is the screen a player without a hero picks one on.
	HeroPicker = "heroPicker"
	// BrokerCountdown is the countdown in the Broker's window.
	BrokerCountdown = "brokerCountdown"
	// MinimapPlayers is every player's icon on the minimap, the player's own
	// included.
	MinimapPlayers = "minimapPlayers"
	// Inventory is the purchased items beside the stats.
	Inventory = "inventory"
	// Crosshair is the crosshair with its clip ring, count and stamina pips.
	Crosshair = "crosshair"
	// CastFailed is the notice of an ability the player could not cast.
	CastFailed = "castFailed"
	// EventIndicators is the icons and numbers floated at each event that
	// affects the player, such as a status or an item used.
	EventIndicators = "eventIndicators"
	// StatusIndicators is the event indicators that name a crowd control
	// status applied to the player, such as a stun.
	StatusIndicators = "statusIndicators"
	// KillFeed is the feed of kills and other match events.
	KillFeed = "killFeed"
	// Objectives is the health of each team's objectives.
	Objectives = "objectives"
	// Hints is the game's tips beside the crosshair.
	Hints = "hints"
	// OffscreenAttackers is the markers at the screen's edge that point to an enemy out of view.
	OffscreenAttackers = "offscreenAttackers"
	// DamagedTarget is the badge and health bar of the enemy the player last hurt.
	DamagedTarget = "damagedTarget"
	// DamageReport is the report of damage taken and dealt after a death.
	DamageReport = "damageReport"
	// TestingTools is the sandbox's test tools panel.
	TestingTools = "testingTools"
	// PlaytestNotice is the notice over a playtest build's HUD.
	PlaytestNotice = "playtestNotice"
	// ShopPrompt is the shop's sign and prompt while the player stands at a shop.
	ShopPrompt = "shopPrompt"
	// UnitMarkers is the markers with a distance over players and other units.
	UnitMarkers = "unitMarkers"
	// FlexSlotNotice is the notice that a flex item slot unlocked.
	FlexSlotNotice = "flexSlotNotice"
	// AbilityReminders is the reminders under the abilities to hold a key to
	// unlock or upgrade an ability.
	AbilityReminders = "abilityReminders"
	// Quickbuy is the bar of the next items the player marked to buy.
	Quickbuy = "quickbuy"
	// All is the whole HUD but the mods' own interfaces, the game's menus,
	// tooltips and chat.
	All = "all"
)
