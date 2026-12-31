// The game's HUD panels persist from game to game, so a part a screen hides
// stays hidden in every later game, ranked matches included, unless something
// shows it again. The stock guard is the one writer of those panels. It
// reconciles on a level rather than on events: every tick it hides what the
// live screen claims while it is allowed to, and shows again everything its
// marks record otherwise, so a lost event, a reloaded script or a server that
// just goes away is undone by the next tick. Its states and the rules they
// keep are in ../StockGuard.tla.

import type { AbilityRow, HudPart } from '../../src/wasm/ui/ui.pb.js'
import { type AbilityHost, AbilityHud } from './stock/ability-hud.js'
import { HudParts, WALK_SECONDS } from './stock/hud-parts.js'
import {
  emptyHudTweaks,
  HudTweaks,
  type HudTweaksState,
} from './stock/hud-tweaks.js'
import type { GuardPanel } from './stock/panel.js'
import { finders } from './stock/parts.js'

export { BAR_GATE, BAR_MARK, SAME_CLICK_SECONDS } from './stock/ability-hud.js'
export { HIDDEN_MARK, hidePanel, restorePanel } from './stock/hide.js'
export { ALL_MARK, HudParts, WALK_SECONDS } from './stock/hud-parts.js'
export {
  emptyHudTweaks,
  hasHudTweaks,
  HudTweaks,
  type HudTweaksState,
} from './stock/hud-tweaks.js'
export {
  ITEM_IMAGE_ID,
  ITEM_NAME_ID,
  TOOLTIP_DESC_ID,
  TOOLTIP_IMAGE_ID,
  TOOLTIP_NAME_ID,
} from './stock/items.js'
export { MINIMAP_MARKER_MARK } from './stock/minimap.js'
export type { GuardPanel } from './stock/panel.js'
export { type Finder, finders } from './stock/parts.js'
export { SOULS_LABEL_ID, SOULS_MARK } from './stock/souls.js'
export {
  PORTRAIT_BADGE_ID,
  PORTRAIT_IMAGE_ID,
  TOPBAR_LAYOUT_MARK,
} from './stock/top-bar.js'
export type { Scope } from './stock/whole.js'

/** GuardHost is the guard's clock, and what its ability bar and display reach. */
export interface GuardHost extends AbilityHost {
  /** Schedule runs callback once after seconds, as $.Schedule does. */
  Schedule(seconds: number, callback: () => void): void
}

/** TICK_SECONDS is the tick while anything is hidden. */
const TICK_SECONDS = 0.1

/**
 * LEASE_SECONDS is how long the last title keeps the guard allowed: the relay
 * sends a status title every 5 s while the server lists the player, so a
 * longer silence means the stream or the server is gone.
 */
export const LEASE_SECONDS = 30

/**
 * CONNECTED_TO_HIDEOUT is the class the game keeps on its HUD while the
 * client's server is the hideout, which it adds and drops with no event.
 */
export const CONNECTED_TO_HIDEOUT = 'connectedToHideout'

/** StockGuard hides the game's HUD parts the live screen claims. */
export class StockGuard {
  /** claims are the parts the last screen's roots hide. */
  private claims = new Set<HudPart>()
  /** applied are the parts the last tick hid. */
  private applied = new Set<HudPart>()
  /** titleAt is when the last title arrived, or -Infinity before any. */
  private titleAt = -Infinity
  /** left records a disconnect or shutdown since the last screen. */
  private left = false
  /** ticking records that a tick is scheduled. */
  private ticking = false
  /** parts finds and writes the HUD's parts. */
  private readonly parts: HudParts
  /** abilities listens on the ability bar and draws the ability display. */
  private readonly abilities: AbilityHud
  /** tweaks draws minimap markers, top-bar overrides, unsecured souls and items. */
  private readonly tweaks: HudTweaks

  /**
   * The guard writes on hud's panels, on host's clock; HUD_PART_ALL leaves
   * kept, such as the layout that runs the guard.
   */
  constructor(
    private readonly hud: GuardPanel,
    private readonly host: GuardHost,
    kept: readonly GuardPanel[] = [],
  ) {
    // A guard before this one may have left its marks; nothing is allowed
    // yet, so they all go.
    this.parts = new HudParts(hud, () => host.now(), kept)
    this.parts.restoreAll()

    // Handlers an earlier guard left on the bar and Tab act no more, and
    // what it drew there goes too.
    this.abilities = new AbilityHud(hud, host, WALK_SECONDS, () =>
      this.allowed(),
    )
    this.tweaks = new HudTweaks(
      hud,
      host,
      () => host.now(),
      WALK_SECONDS,
      () => this.allowed(),
    )
  }

  /**
   * screen takes a screen's claims, the mods whose roots ask for clicks on
   * the ability bar, the rows their roots show on Tab and the bar, and the
   * stock-HUD tweaks; null is a relay that ended.
   */
  screen(
    parts: Iterable<HudPart> | null,
    presses: readonly string[] = [],
    rows: readonly AbilityRow[] = [],
    tweaks: HudTweaksState = emptyHudTweaks(),
  ): void {
    // Take the claims and renew the lease, then reconcile.
    this.claims = new Set([...(parts ?? [])].filter((part) => finders[part]))
    this.abilities.take(presses, rows)
    this.tweaks.take(tweaks)
    this.titleAt = this.host.now()
    this.left = false
    this.tick()
  }

  /** alive takes the relay's status title, which keeps the lease. */
  alive(): void {
    this.titleAt = this.host.now()
    this.tick()
  }

  /**
   * leave takes the game's word that the player is leaving: a disconnect or
   * shutdown. Nothing is allowed until the next screen.
   */
  leave(): void {
    this.left = true
    this.tick()
  }

  /**
   * allowed reports whether the screen may hold the game's HUD: a title
   * within the lease, no leave since the last screen, and no hideout.
   */
  allowed(): boolean {
    return (
      this.host.now() - this.titleAt < LEASE_SECONDS &&
      !this.left &&
      !this.hud.BHasClass(CONNECTED_TO_HIDEOUT)
    )
  }

  /**
   * tick makes the HUD match the claims: it shows each part no longer
   * wanted, hides each wanted part's panels, the ones the game built since
   * included, and ticks again while anything is hidden. Allowed comes back
   * only with a title, which ticks, so nothing needs a tick while nothing
   * is hidden.
   */
  private tick(): void {
    // Show what is no longer wanted, then hide what is.
    const want = this.allowed() ? this.claims : new Set<HudPart>()
    for (const part of this.applied) {
      if (!want.has(part)) this.parts.restore(part)
    }
    for (const part of want) this.parts.hide(part)
    this.applied = new Set(want)

    // Listen on the bar, draw the display's rows and tweaks, or give them back.
    const abilities = this.abilities.apply()
    const tweaked = this.tweaks.apply()

    // Tick while a part is hidden, to hide it again or give it back, and
    // while a mod asks for the bar, rows or tweaks, to reach panels the
    // game rebuilt.
    if ((this.applied.size !== 0 || abilities || tweaked) && !this.ticking) {
      this.ticking = true
      this.host.Schedule(TICK_SECONDS, () => {
        this.ticking = false
        this.tick()
      })
    }
  }
}
