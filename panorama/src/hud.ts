// The roots of a screen ask for parts of the game's HUD to be hidden and for
// the cursor; the stock guard (guard.ts) hides the parts, and Cursor frees the
// cursor.

import {
  type AbilityRow,
  type GameAction,
  type HudPart,
  type ItemOverride,
  type MinimapBounds,
  type MinimapMarker,
  type Screen,
  type TopBarPlayer,
} from '../../src/wasm/ui/ui.pb.js'
import { addonPlace } from './draw/layout/addon.js'
import type { HudTweaksState } from './stock/hud-tweaks.js'

/** Dispatch dispatches a Panorama event, as $.DispatchEvent does. */
export type Dispatch = (event: string, ...values: unknown[]) => void

/**
 * Cursor tells the game to free or capture the cursor when the mods' wish
 * changes, and to free it again when a mod asks again: the player can put the
 * cursor away with the game's own keys, which this page is not told, so a
 * screen that changes anything else leaves the player's choice be.
 *
 * Capturing the cursor also drops Panorama's input focus within the game's
 * HUD, which holds the mods' panels and the stock HUD they hide. A button or
 * entry the player clicked while the cursor was free keeps the keyboard
 * otherwise, so movement and the camera stay with it until the next click.
 */
export class Cursor {
  /** free is the cursor state last sent to the game. */
  private free = false

  /** asked is the count of asks for the cursor the last screen held. */
  private asked = 0

  constructor(
    private readonly dispatch: Dispatch,
    private readonly hud: object,
  ) {}

  /** set frees the cursor or captures it for a screen that holds asks asks. */
  set(free: boolean, asks: number): void {
    this.apply(free, asks, this.menu)
  }

  /** menuCapture holds the cursor on behalf of a local menu alongside root asks. */
  menuCapture(open: boolean): void {
    this.apply(this.requested, this.asked, open)
  }

  private requested = false
  private menu = false

  private apply(requested: boolean, asks: number, menu: boolean): void {
    // A menu can ask for the cursor without changing a root panel's request.
    const menuChanged = menu !== this.menu
    const free = requested || menu
    this.requested = requested
    this.menu = menu

    // A rise in the count is an ask, which counts even when the cursor is
    // already free here.
    const again = (requested && asks !== this.asked) || (menuChanged && menu)
    this.asked = asks
    if (free === this.free && !again) return

    // Hand the keyboard back to the game before it takes the cursor, then
    // tell the game.
    this.free = free
    if (!free && !menuChanged) {
      this.dispatch('DropInputFocus', this.hud)
    }
    this.dispatch('CitadelConCommand', `hud_free_cursor ${free ? 1 : 0}`)
  }
}

/**
 * ScreenHud holds the HUD, cursor, and host-report settings requested by a
 * screen's roots.
 */
export interface ScreenHud {
  /** hiddenParts lists the parts of the game's HUD that screen's roots hide. */
  hiddenParts: HudPart[]
  /** cursorFreed reports whether any of screen's roots frees the mouse cursor. */
  cursorFreed: boolean
  /**
   * cursorAsks counts the times the mods behind screen's roots asked for the
   * cursor; it rises when a mod asks again after the player put the cursor away.
   */
  cursorAsks: number
  /** gameActionMods lists, by action, the mods whose roots in screen follow it. */
  gameActionMods: Map<GameAction, Set<string>>
  /** overlayMods lists the mods whose roots in screen follow the stock overlays. */
  overlayMods: Set<string>
  /**
   * placementMods maps each mod whose root in screen follows placement to its
   * tree's generation.
   */
  placementMods: Map<string, bigint>
  /**
   * abilityBarMods lists the mods whose roots in screen ask for clicks on the
   * ability bar.
   */
  abilityBarMods: string[]
  /**
   * abilityRows lists the rows screen's roots show on Tab and the ability bar,
   * in the order of their trees.
   */
  abilityRows: AbilityRow[]
  /**
   * tweaks holds the minimap markers, top-bar customizations, unsecured-souls
   * readout, and item overrides requested by screen's roots.
   */
  tweaks: HudTweaksState
}

/**
 * expandAddon substitutes "{addon}" in an image path with the tree's content
 * addon name, or returns '' when the path names an addon that is unknown.
 */
function expandAddon(path: string | undefined, addon: string): string {
  if (!path) return ''
  if (!path.includes(addonPlace)) return path
  return addon ? path.split(addonPlace).join(addon) : ''
}

/**
 * readScreenHud collects the HUD hiding, cursor, and host-report settings from
 * every tree's root node in screen in a single pass.
 */
export function readScreenHud(
  screen: Screen | null,
  addonOf?: (mod: string) => string | null,
): ScreenHud {
  // Start with empty collections so a null screen clears every HUD request.
  const minimapMarkers: MinimapMarker[] = []
  let minimapBounds: MinimapBounds | undefined
  const topBarDisplay: TopBarPlayer[] = []
  let unsecuredSouls: number | undefined
  const itemDisplay: ItemOverride[] = []
  const hud: ScreenHud = {
    hiddenParts: [],
    cursorFreed: false,
    cursorAsks: 0,
    gameActionMods: new Map(),
    overlayMods: new Set(),
    placementMods: new Map(),
    abilityBarMods: [],
    abilityRows: [],
    tweaks: {
      minimapMarkers,
      topBarDisplay,
      itemDisplay,
    },
  }

  // Gather each tree's root settings into the combined screen HUD state.
  for (const tree of screen?.trees ?? []) {
    const root = tree.nodes?.find((node) => (node.id ?? '') === '')
    if (!root) continue
    const mod = tree.mod ?? ''
    const addon = tree.addon || addonOf?.(mod) || ''

    // Collect hidden HUD parts, cursor requests, and ability bar settings.
    hud.hiddenParts.push(...(root.hideHud ?? []))
    if (root.freeCursor) hud.cursorFreed = true
    hud.cursorAsks += root.freeCursorAsks ?? 0
    if (root.abilityBarPresses) hud.abilityBarMods.push(mod)
    hud.abilityRows.push(...(root.abilityDisplay ?? []))

    // Collect stock-HUD customizations with {addon} expanded in image paths.
    if (root.minimapBounds) minimapBounds = root.minimapBounds
    for (const marker of root.minimapMarkers ?? []) {
      minimapMarkers.push({
        ...marker,
        image: expandAddon(marker.image, addon),
      })
    }
    for (const entry of root.topBarDisplay ?? []) {
      topBarDisplay.push({
        ...entry,
        portrait: expandAddon(entry.portrait, addon),
        badge: entry.badge
          ? { ...entry.badge, image: expandAddon(entry.badge.image, addon) }
          : undefined,
        badges: entry.badges?.map((badge) => ({
          ...badge,
          image: expandAddon(badge.image, addon),
        })),
      })
    }
    if (root.unsecuredSouls !== undefined) {
      unsecuredSouls = root.unsecuredSouls
    }
    for (const item of root.itemDisplay ?? []) {
      itemDisplay.push({
        ...item,
        image: expandAddon(item.image, addon),
      })
    }

    // Record which mods follow game actions, stock overlays, and placement.
    for (const action of root.gameActions ?? []) {
      let mods = hud.gameActionMods.get(action)
      if (!mods) {
        mods = new Set()
        hud.gameActionMods.set(action, mods)
      }
      mods.add(mod)
    }
    if (root.followsOverlay) hud.overlayMods.add(mod)
    if (root.followsPlacement) hud.placementMods.set(mod, tree.generation ?? 0n)
  }

  // Attach all collected stock-HUD overrides onto the returned ScreenHud.
  hud.tweaks = {
    minimapMarkers,
    minimapBounds,
    topBarDisplay,
    unsecuredSouls,
    itemDisplay,
  }
  return hud
}
