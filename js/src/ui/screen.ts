// The screen each player holds, and the one way it changes: draw composes the
// next screen from the player's view, sends the host the difference and keeps
// what the host accepted.

import {
  type AbilityRow as WireAbilityRow,
  type Change,
  Frame,
  type HudPart as WireHudPart,
  type ItemOverride as WireItemOverride,
  Kind,
  type MinimapMarker as WireMinimapMarker,
  type Node,
  type TopBarPlayer as WireTopBarPlayer,
  UiRequest,
} from '../../../src/wasm/ui/ui.pb.js'
import { chatLines } from '../chat.js'
import { heroes } from '../heroes.js'
import type { Player } from '../host.gen.js'
import { call } from '../host.js'
import { itemId } from '../item-id.js'
import { item } from '../items.js'
import { players } from '../players.js'
import { speakers } from '../speakers.js'
import type { Child } from './element-types.js'
import type {
  AbilityRow,
  HudPart,
  ItemDisplayOverride,
  MinimapMarker,
  TopBarBadge,
  TopBarRow,
} from './screen-types.js'
import {
  diff,
  type Handlers,
  type Layer,
  layers,
  type ListWindow,
  type Part,
  type Screen,
} from './diff.js'
import { entryOf } from './equal.js'
import { Layout } from './layout.js'
import { place } from './place.js'
import { everyone, notices, type View, view, views } from './view.js'
import { fillLists, keepWindow, trimWindows } from './window.js'
import { color, gameActions, hudParts, isElement } from './wire.js'

/** screens holds each player's interface by slot. */
const screens = new Map<number, Screen>()

/** handlersOf returns the handlers of the node with id on slot's screen, if any. */
export function handlersOf(slot: number, id: string): Handlers | undefined {
  for (const part of screens.get(slot)?.parts.values() ?? []) {
    if (part.nodes.has(id)) return part.handlers.get(id)
  }
  return undefined
}

/**
 * draw sends what changed in player's interface: the root, which holds the
 * hidden HUD parts, the cursor, the sheets and the sounds, and the changed
 * layers, laid out again while the others keep the nodes they hold. A player
 * with no screen yet gets every layer.
 */
export function draw(
  player: Player,
  changed: readonly Layer[] = layers,
): boolean {
  // Lay out the changed layers against the last screen sent.
  const previous = screens.get(player.slot)
  return commit(
    player,
    previous,
    compose(player, previous, previous ? changed : layers),
  )
}

/** redraw keeps next as what the mod shows player and draws the changed layers. */
export function redraw(
  player: Player,
  next: View,
  changed: readonly Layer[],
): boolean {
  views.set(player.slot, next)
  return draw(player, changed)
}

/** dropScreen forgets the screen of a player whose client lost it. */
export function dropScreen(slot: number): void {
  screens.delete(slot)
}

/** resetScreen forgets player's screen and has their client drop it too. */
export function resetScreen(player: Player): boolean {
  dropScreen(player.slot)
  return send(player.slot, { reset: true })
}

/**
 * commit sends player the change from previous to next and keeps next as
 * the screen they hold, then drops the windows of lists it no longer shows.
 */
function commit(
  player: Player,
  previous: Screen | undefined,
  next: Screen,
): boolean {
  // Diff the screen the player has against the next one.
  const change = diff(previous, next)

  // Send the change; a failed send means the player may have left, so send
  // the screen whole.
  if (change && !send(player.slot, change)) {
    const whole = compose(player, undefined, layers)
    if (!send(player.slot, diff(undefined, whole)!)) {
      screens.delete(player.slot)
      return false
    }
    screens.set(player.slot, whole)
    trimWindows(player.slot, whole)
    return true
  }

  // Keep the screen the player now holds.
  screens.set(player.slot, next)
  trimWindows(player.slot, next)
  return true
}

/**
 * drawWindow draws the window player's screen asks for of the list with id.
 * Only the list's node changes, so the window costs its rows, not the list's.
 */
export function drawWindow(
  player: Player,
  id: string,
  window: ListWindow,
): void {
  // Keep the window for the list the player's screen holds.
  const previous = screens.get(player.slot)
  let layer: Layer | undefined
  for (const [name, part] of previous?.parts ?? []) {
    if (part.lists.has(id)) layer = name
  }
  if (!previous || layer === undefined) return
  keepWindow(player.slot, id, window)

  // Fill that list again in a copy of its layer, and send the change.
  const part = previous.parts.get(layer)!
  const refilled: Part = {
    ...part,
    nodes: new Map(part.nodes),
    lists: new Map(part.lists),
  }
  fillLists(player.slot, refilled)
  const next: Screen = { ...previous, parts: new Map(previous.parts) }
  next.parts.set(layer, refilled)
  commit(player, previous, next)
}

/**
 * drawAll draws every player in the game, as after a change all of them see,
 * laying out only the changed layers.
 */
export function drawAll(changed: readonly Layer[] = layers): void {
  for (const { player, away } of players()) {
    if (!away) draw(player, changed)
  }
}

/**
 * compose builds player's screen from previous, laying out the changed
 * layers and keeping the rest as they were.
 */
function compose(
  player: Player,
  previous: Screen | undefined,
  changed: readonly Layer[],
): Screen {
  // Each changed layer continues the screen's id counter.
  const current = view(player)
  const screen: Screen = {
    parts: new Map(previous?.parts),
    root: { node: {} },
    next: previous?.next ?? 0,
  }
  for (const layer of changed) {
    const layout = new Layout(previous?.parts.get(layer), screen)
    if (layer === 'routes') {
      screen.parts.set(layer, layout.finishRoutes(current.routes))
      continue
    }

    // A layer that draws what it did last time keeps its part, which diff
    // then skips.
    const root = content(layer, current)
    if (isElement(root) && layout.holds(root, '/')) continue
    const top = place(layout, root, '/')
    screen.parts.set(layer, layout.finishLayer(player.slot, top))
  }

  // The root is the full-screen panel the layers hang from, and it lists the
  // parts of the game's HUD to hide, whether the cursor is free, the mod's
  // sheets and its last sounds.
  const children: string[] = []
  for (const layer of layers) {
    children.push(...(screen.parts.get(layer)?.top ?? []))
  }
  const root: Node = {
    id: '',
    kind: Kind.PANEL,
    children,
    hideHud: hiddenParts(current.hud),
    freeCursor: current.cursor,
    freeCursorAsks: current.asks,
    sheets: [...everyone.sheets],
    cues: [...current.cues],
    timelines: [...current.timelines.values()],
    abilityBarPresses: current.bar !== undefined,
    gameActions: [...current.actions.keys()].map(
      (action) => gameActions[action],
    ),
    followsOverlay: current.overlay !== undefined,
    followsPlacement: current.placement !== undefined,
    frame: current.hudFrame ? Frame.HUD : Frame.SCREEN,
    overShop: current.overShop,
    abilityDisplay: displayRows(player, current.display),
    minimapMarkers: wireMinimapMarkers(current.minimapMarkers),
    minimapBounds: current.minimapBounds,
    topBarDisplay: wireTopBarRows(current.topBarDisplay),
    unsecuredSouls: current.unsecuredSouls,
    itemDisplay: wireItemOverrides(current.itemDisplay),
  }
  screen.root = entryOf(root)
  return screen
}

/** content is what a layer of current draws. */
function content(layer: Layer, current: View): Child {
  switch (layer) {
    case 'view':
      return current.root
    case 'chat':
      return chatLines(current.player)
    case 'voice':
      return speakers(current.player)
    case 'notices':
      return current.notices.length !== 0 && notices(current.notices)
    default:
      return undefined
  }
}

/** hiddenParts is the wire list of the parts hidden from every player and in own. */
function hiddenParts(own: readonly HudPart[]): WireHudPart[] {
  const parts: WireHudPart[] = []
  for (const part of everyone.hud) parts.push(hudParts[part])
  for (const part of own) {
    const wire = hudParts[part]
    if (!parts.includes(wire)) parts.push(wire)
  }
  return parts
}

/**
 * displayRows puts rows on the wire for viewer, with each player's name and
 * hero as the Tab screen shows them now.
 */
function displayRows(
  viewer: Player,
  rows: readonly AbilityRow[],
): WireAbilityRow[] {
  // Read the names once, and each hero's class from its id.
  if (rows.length === 0) return []
  const names = new Map(players().map((c) => [c.player.slot, c.name]))
  return rows.map((row) => {
    const hero = row.player.pawn()?.hero
    return {
      player: row.player.slot,
      // A Steam name is at most 32 characters, within the host's 128 bytes.
      name: (names.get(row.player.slot) ?? '').slice(0, 32),
      hero: heroes.find((each) => each.id === hero)?.name ?? '',
      own: row.player.slot === viewer.slot,
      abilities: row.abilities.slice(0, 4).map((shown) => ({
        ability: shown?.name ? itemId(shown.name) : 0,
        image: shown?.image ?? '',
        upgrades: shown?.upgrades ?? 0,
      })),
    }
  })
}

/** wireMinimapMarkers encodes custom minimap markers for the wire. */
function wireMinimapMarkers(
  markers: readonly MinimapMarker[],
): WireMinimapMarker[] {
  return markers.map((marker) => ({
    id: marker.id,
    x: marker.x,
    y: marker.y,
    image: marker.image ?? '',
    color: color(marker.color) ?? 0,
    size: marker.size ?? 0,
    zIndex: marker.zIndex ?? 0,
  }))
}

/** wireTopBarBadge encodes one top-bar portrait badge for the wire. */
function wireTopBarBadge(badge: TopBarBadge) {
  return {
    image: badge.image ?? '',
    color: color(badge.color) ?? 0,
    text: badge.text ?? '',
    size: badge.size ?? 0,
  }
}

/** wireTopBarRows encodes top-bar portrait and badge overrides with live names. */
function wireTopBarRows(rows: readonly TopBarRow[]): WireTopBarPlayer[] {
  if (rows.length === 0) return []
  const names = new Map(players().map((c) => [c.player.slot, c.name]))
  return rows.map((row) => {
    const hero = row.player.pawn()?.hero
    return {
      player: row.player.slot,
      name: (names.get(row.player.slot) ?? '').slice(0, 32),
      hero: heroes.find((each) => each.id === hero)?.name ?? '',
      portrait: row.portrait ?? '',
      badge: row.badge ? wireTopBarBadge(row.badge) : undefined,
      badges: row.badges?.map(wireTopBarBadge),
    }
  })
}

/** wireItemOverrides encodes item overrides, auto-filling cssClass from items. */
function wireItemOverrides(
  overrides: readonly ItemDisplayOverride[],
): WireItemOverride[] {
  return overrides.map((entry) => ({
    item: entry.item,
    cssClass: entry.cssClass ?? item(entry.item)?.cssClass ?? '',
    image: entry.image ?? '',
    name: entry.name ?? '',
    description: entry.description ?? '',
    hideTier: entry.hideTier ?? false,
    hidePrice: entry.hidePrice ?? false,
  }))
}

/** send asks the host to apply change to the player in slot. */
function send(slot: number, change: Change): boolean {
  return call('Ui', UiRequest.toBinary({ player: slot, change })) !== undefined
}
