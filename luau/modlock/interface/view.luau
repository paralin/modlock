--!strict
-- view holds what the mod shows each player: the interface it drew, and what
-- else it asked of their screen.

local modlock = require("@modlock")
local list = require("@modlock/interface/list")
local types = require("@modlock/interface/types")
local wire = require("@modlock/interface/wire")

type GameAction = modlock.GameAction
type Player = modlock.Player
type AbilityBarHandler = types.AbilityBarHandler
type AbilityRow = types.AbilityRow
type ActionHandler = types.ActionHandler
type Child = types.Child
type HudPart = types.HudPart
type ItemDisplayOverride = types.ItemDisplayOverride
type MinimapBounds = types.MinimapBounds
type MinimapMarker = types.MinimapMarker
type OverlayHandler = types.OverlayHandler
type PlacementHandler = types.PlacementHandler
type TopBarRow = types.TopBarRow
type ListWindow = list.ListWindow
type Node = wire.Node

local view = {}

-- Notice is one toast, shown until the game clock passes expires.
export type Notice = {
	-- id numbers the notice, which keys it in the stack.
	id: number,
	-- text is what it says.
	text: string,
	-- expires is when it ends, on the game clock.
	expires: number,
}

-- Cue is one sound the renderer plays once.
export type Cue = {
	-- number orders the cue, so the renderer plays each once.
	number: number,
	-- sound is the game's sound event.
	sound: string,
	-- seconds cuts the sound after that long, or 0 to play it whole.
	seconds: number,
}

-- Route is one value the mod sends a player's layouts under a name.
export type Route = {
	-- name is the route's name.
	name: string,
	-- data is its value as JSON.
	data: string,
}

-- View is what the mod shows one player: its interface and its notices.
export type View = {
	-- player is whom the view is for.
	player: Player,
	-- root is the interface the mod shows.
	root: Child?,
	-- hud lists the parts of the game's HUD to hide.
	hud: { HudPart },
	-- cursor is true while the mod frees the player's mouse cursor.
	cursor: boolean,
	-- asks counts the mod's calls that freed the cursor.
	asks: number,
	-- routes are the routes in the order the mod first set them.
	routes: { Route },
	-- cues are the last sounds played, which the renderer plays once each.
	cues: { Cue },
	-- timelines are the timelines the mod plays, in the order first played.
	timelines: { Node },
	-- bar takes clicks on the game's ability bar, while the mod asks for them.
	bar: AbilityBarHandler?,
	-- actions takes each phase of the game actions the mod follows.
	actions: { [GameAction]: ActionHandler },
	-- overlay takes each stock overlay change, while the mod follows them.
	overlay: OverlayHandler?,
	-- placement takes each placement report, while the mod follows placement.
	placement: PlacementHandler?,
	-- hudFrame is true while the interface is drawn in the HUD's frame.
	hudFrame: boolean,
	-- overShop is true while the interface stays up over the stock shop.
	overShop: boolean,
	-- display is the abilities shown on Tab's rows and the ability bar.
	display: { AbilityRow },
	-- minimapMarkers are custom markers on the game's minimap.
	minimapMarkers: { MinimapMarker },
	-- minimapBounds overrides world bounds for minimap projection.
	minimapBounds: MinimapBounds?,
	-- topBarDisplay customizes top-bar portraits and badges.
	topBarDisplay: { TopBarRow },
	-- unsecuredSouls overrides the unsecured-souls readout when non-nil.
	unsecuredSouls: number?,
	-- itemDisplay overrides base items' icons, names and descriptions.
	itemDisplay: { ItemDisplayOverride },
	-- notices are the toasts showing, oldest first.
	notices: { Notice },
	-- windows holds the window the player's screen shows of each list, by
	-- the list's node id.
	windows: { [string]: ListWindow },
}

-- bySlot holds each player's view by slot.
view.bySlot = {} :: { [number]: View }

-- of returns what the mod shows player, made empty the first time.
function view.of(player: Player): View
	local found = view.bySlot[player.slot]
	if found then
		return found
	end
	local made: View = {
		player = player,
		hud = {},
		cursor = false,
		asks = 0,
		routes = {},
		cues = {},
		timelines = {},
		actions = {},
		hudFrame = false,
		overShop = false,
		display = {},
		minimapMarkers = {},
		topBarDisplay = {},
		itemDisplay = {},
		notices = {},
		windows = {},
	}
	view.bySlot[player.slot] = made
	return made
end

return view
