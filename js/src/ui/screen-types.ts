// What else a mod asks of a player's screen: the parts of the game's own HUD it
// hides, the handlers that follow the screen, the abilities it shows and its
// timed presentations.

import type { ActionPhase, Bounds, Overlay, Player } from '../host.gen.js'
import type { Style } from './style-types.js'

/**
 * HudPart is a part of the game's own HUD: 'levelUp' the notice for each boon,
 * ability point and power increase, 'ownHealth' the player's health bar with
 * its shields and regeneration, 'topBar' the bar of team scores, portraits and
 * clock across the top, 'ammo' the clip ring, count and ammo warnings at the
 * crosshair, 'souls' the souls and level readout, 'minimap' the minimap with
 * its hints and district name, 'abilities' the ability and active item bar,
 * 'status' the game's mark in the top-left corner, 'stats' the weapon, spirit
 * and vitality stats at the lower left, 'heroPicker' the screen a player
 * without a hero picks one on, 'brokerCountdown' the countdown in the Broker's
 * window, 'minimapPlayers' every player's icon on the minimap, the player's own
 * included, 'inventory' the purchased items beside the stats, 'crosshair' the
 * crosshair with its clip ring, ammo count and stamina pips, 'castFailed' the
 * notice of an ability the player could not cast, 'eventIndicators' the icons
 * and numbers the game floats at each event that affects the player,
 * 'statusIndicators' only those that name a crowd control status, such as a
 * stun, 'killFeed' the feed of kills and other match events, 'objectives' the
 * health of each team's objectives, 'hints' the game's tips beside the
 * crosshair, 'offscreenAttackers' the markers at the screen's edge that point
 * to an enemy out of view, 'damagedTarget' the badge and health bar of the
 * enemy the player last hurt, 'damageReport' the report of damage taken and
 * dealt after a death, 'testingTools' the sandbox's test tools panel,
 * 'playtestNotice' the notice over a playtest build's HUD, 'shopPrompt' the
 * shop's sign and prompt while the player stands at a shop, 'unitMarkers' the
 * markers with a distance over players and other units, 'flexSlotNotice' the
 * notice that a flex item slot unlocked, 'abilityReminders' the reminders under
 * the abilities to hold a key to unlock or upgrade one, 'quickbuy' the bar of
 * the next items the player marked to buy, beside the items, and 'all' the
 * whole HUD but the mods' own interfaces, the game's menus, tooltips and its
 * chat, for a screen that takes the player's whole view. Whatever a part does
 * not name stays.
 */
export type HudPart =
  | 'levelUp'
  | 'ownHealth'
  | 'topBar'
  | 'ammo'
  | 'souls'
  | 'minimap'
  | 'abilities'
  | 'status'
  | 'stats'
  | 'heroPicker'
  | 'brokerCountdown'
  | 'minimapPlayers'
  | 'inventory'
  | 'crosshair'
  | 'castFailed'
  | 'eventIndicators'
  | 'statusIndicators'
  | 'killFeed'
  | 'objectives'
  | 'hints'
  | 'offscreenAttackers'
  | 'damagedTarget'
  | 'damageReport'
  | 'testingTools'
  | 'playtestNotice'
  | 'shopPrompt'
  | 'unitMarkers'
  | 'flexSlotNotice'
  | 'abilityReminders'
  | 'quickbuy'
  | 'all'

/** AbilityBarHandler takes a click on the ability in slot, 0 to 3. */
export type AbilityBarHandler = (player: Player, slot: number) => void

/** ActionHandler takes one phase of a game action player used. */
export type ActionHandler = (player: Player, phase: ActionPhase) => void

/** OverlayHandler takes the stock overlay that now holds player's input. */
export type OverlayHandler = (player: Player, overlay: Overlay) => void

/**
 * Placement is where a player's screen places the interface, in layout
 * units from the screen's top left, where the screen is 1080 units tall:
 * the screen's size, the HUD's frame, and the box of each element whose
 * measure names it.
 */
export interface Placement {
  /** screen is the whole screen, at 0, 0. */
  readonly screen: Bounds
  /** hud is the HUD's frame, the middle 16:9 of a wider screen that keeps it there. */
  readonly hud: Bounds
  /** measured holds the box of each measured element, by its name. */
  readonly measured: ReadonlyMap<string, Bounds>
}

/** PlacementHandler takes where player's screen places the interface. */
export type PlacementHandler = (player: Player, placement: Placement) => void

/** ShownAbility is the ability abilityDisplay shows in one slot. */
export interface ShownAbility {
  /** name is the ability's class name, whose window the game shows over it. */
  readonly name: string
  /** image is its picture, a path in the game's content as an image's src. */
  readonly image: string
  /** upgrades holds its bought tiers as Ability.upgrades: bit 0 unlocks it. */
  readonly upgrades?: number
}

/** AbilityRow is the four abilities, in slot order, shown for one player. */
export interface AbilityRow {
  readonly player: Player
  /** abilities holds slots 0 to 3; an undefined slot shows the game's own. */
  readonly abilities: readonly (ShownAbility | undefined)[]
}

/** MinimapBounds gives the world-space X and Y bounds of a map's minimap. */
export interface MinimapBounds {
  readonly minX: number
  readonly minY: number
  readonly maxX: number
  readonly maxY: number
}

/** MinimapMarker draws one custom marker on the game's minimap at world (x, y). */
export interface MinimapMarker {
  /** id names the marker so updates move or recolor it in place. */
  readonly id: string
  /** x is the world X coordinate. */
  readonly x: number
  /** y is the world Y coordinate. */
  readonly y: number
  /** image is a content image path (supporting "{addon}"); omit for a colored dot. */
  readonly image?: string
  /** color tints the image or fills the dot, as '#rrggbb' or '#rrggbbaa'. */
  readonly color?: string
  /** size is the marker's width and height in layout pixels (4 to 128; default 24). */
  readonly size?: number
  /** zIndex is the stacking order on the minimap (default 25). */
  readonly zIndex?: number
}

/** TopBarBadge draws a small badge over a corner of a player's top-bar portrait. */
export interface TopBarBadge {
  /** image is a content image path (supporting "{addon}"); omit for a dot or pill. */
  readonly image?: string
  /** color tints the image or fills the badge background, as '#rrggbb' or '#rrggbbaa'. */
  readonly color?: string
  /** text is optional short text on the badge, at most 16 bytes. */
  readonly text?: string
  /** size is the badge's size in layout pixels (8 to 40; default 20). */
  readonly size?: number
}

/** TopBarRow customizes one player's portrait and badges on the game's top bar. */
export interface TopBarRow {
  /** player is whose top-bar portrait the row customizes. */
  readonly player: Player
  /** portrait replaces the player's hero portrait (supporting "{addon}"). */
  readonly portrait?: string
  /** badge draws a small badge over the player's portrait. */
  readonly badge?: TopBarBadge
  /** badges draws additional small badges side-by-side over the portrait (at most 4 total). */
  readonly badges?: readonly TopBarBadge[]
}

/** ItemDisplayOverride replaces a base item's icon, name and description on the HUD. */
export interface ItemDisplayOverride {
  /** item is the base item's class name, such as 'upgrade_magic_carpet'. */
  readonly item: string
  /** cssClass overrides the base item's Panorama CSS class when not in the stock item table. */
  readonly cssClass?: string
  /** image replaces the item's icon (supporting "{addon}"). */
  readonly image?: string
  /** name replaces the item's display name on the active bar and tooltip. */
  readonly name?: string
  /** description replaces the item's description body in its tooltip. */
  readonly description?: string
  /** hideTier hides the base item's tier badge, tier bonus and broker tier label in its tooltip. */
  readonly hideTier?: boolean
  /** hidePrice hides the base item's soul cost in its tooltip. */
  readonly hidePrice?: boolean
}

/**
 * TimelineStep is one moment of a timeline, at seconds from its start, 0 to
 * 60. From then on the elements whose measure the step names take its look:
 * class adds classes from the mod's sheets, separated by spaces, and style is
 * laid over each element's own, setting, as a hover does, only what the
 * element's style sets or what has a resting value. A step's look replaces
 * the look an earlier step gave the same measure. sound plays the game's
 * sound event, cut after seconds unless seconds is zero.
 */
export interface TimelineStep {
  readonly at: number
  readonly measure?: string
  readonly class?: string
  readonly style?: Style
  readonly sound?: string
  readonly seconds?: number
}

/**
 * Timeline is a timed presentation: its steps run on the player's own time,
 * or, with clock 'game', hold while the game is paused.
 */
export interface Timeline {
  readonly clock?: 'wall' | 'game'
  readonly steps: readonly TimelineStep[]
}
