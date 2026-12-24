// HudParts hides the parts of the HUD that mods claim and gives them back.

import { HudPart } from '../../../src/wasm/ui/ui.pb.js'
import { hidePanel, restorePanel } from './hide.js'
import { Kept } from './kept.js'
import type { GuardPanel } from './panel.js'
import { finders, isNamedPart } from './parts.js'

/**
 * WALK_SECONDS is how long the whole HUD's panels are kept between walks: a
 * walk reaches thousands of panels, too many for each tick, so the tick
 * checks the kept ones with IsValid and walks again when one is gone or the
 * kept ones are this old.
 */
export const WALK_SECONDS = 1

/** hudParts are the parts the guard can hide. */
const hudParts = Object.keys(finders).map(Number) as HudPart[]

/**
 * ALL_MARK names the attribute on the game's HUD while a guard hides the
 * whole HUD, so a restore walks it only then: the walk reaches thousands of
 * panels, and a restore runs on every tick that hides nothing.
 */
export const ALL_MARK = 'modlock_hidden_all'

/**
 * HudParts hides and restores the game's HUD parts under one HUD, keeping the
 * whole HUD's panels between walks. Every guard of the stock HUD holds one, so
 * all find, mark and give back the same panels.
 */
export class HudParts {
  /** whole keeps the whole HUD's panels to hide between walks. */
  private readonly whole: Kept<GuardPanel[]>

  /**
   * HudParts writes on hud's panels; now is the clock in seconds; HUD_PART_ALL
   * leaves kept, such as the layout that runs the guard.
   */
  constructor(
    private readonly hud: GuardPanel,
    now: () => number,
    private readonly kept: readonly GuardPanel[] = [],
  ) {
    this.whole = new Kept(
      now,
      WALK_SECONDS,
      (panels) => panels.every((panel) => panel.IsValid()),
      (before) => this.walk(before ?? []),
    )
  }

  /** hide hides part's panels, the ones the game built since included. */
  hide(part: HudPart): void {
    // A named part's panels go back to their sheets.
    if (part !== HudPart.ALL) {
      for (const panel of this.find(part, false)) hidePanel(panel, true)
      return
    }

    // The whole HUD's go back to their sheets where a named part claims them.
    if (this.hud.GetAttributeString(ALL_MARK, '') === '') {
      this.hud.SetAttributeString(ALL_MARK, '1')
    }
    for (const panel of this.whole.get()) hidePanel(panel, isNamedPart(panel))
  }

  /**
   * restore gives back every panel a mark on part's panels records, an
   * earlier script's included.
   */
  restore(part: HudPart): void {
    // A named part's panels go back to their sheets.
    if (part !== HudPart.ALL) {
      for (const panel of this.find(part, true)) restorePanel(panel, true)
      return
    }

    // Walk the whole HUD only while a guard hides it, then drop the mark.
    // A named part's panel goes back to its sheets under any mark.
    this.whole.forget()
    if (this.hud.GetAttributeString(ALL_MARK, '') === '') return
    const named = new Set(
      hudParts
        .filter((each) => each !== HudPart.ALL)
        .flatMap((each) => this.find(each, true)),
    )
    for (const panel of this.find(HudPart.ALL, true)) {
      restorePanel(panel, named.has(panel))
    }
    this.hud.SetAttributeString(ALL_MARK, '')
  }

  /** restoreAll gives back every part's panels. */
  restoreAll(): void {
    for (const part of hudParts) this.restore(part)
  }

  /** find returns part's panels, to hide them or, when restoring, to give them back. */
  private find(part: HudPart, restoring: boolean): GuardPanel[] {
    return finders[part]?.(this.hud, { kept: this.kept, restoring }) ?? []
  }

  /**
   * walk returns the whole HUD's panels to hide. A panel of before, the last
   * walk's, that it no longer finds now holds a panel that stays, so walk
   * gives it back.
   */
  private walk(before: readonly GuardPanel[]): GuardPanel[] {
    const panels = this.find(HudPart.ALL, false)
    const found = new Set(panels)
    for (const panel of before) {
      if (!found.has(panel) && panel.IsValid()) {
        restorePanel(panel, isNamedPart(panel))
      }
    }
    return panels
  }
}
