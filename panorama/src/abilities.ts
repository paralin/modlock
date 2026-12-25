// The game draws each ability icon on Tab and on the ability bar from the
// hero's own data, found by slot, so a hero holding an ability a mod gave it
// shows the hero's standard picture on Tab and no upgrades anywhere. The
// ability display draws what a root's ability_display names over those icons
// instead: on each Tab row it matches, the named picture over the game's, the
// ring and the read-only pips by the upgrades, and the game's own ability
// window on hover; on the player's own ability bar, the frame, ring, cooldown
// shade and pips by the upgrades. Every write is marked on the panel, or is
// a panel of its own, so a restore gives back what any guard drew. The
// pictures and shapes are the game's own, from its hud_ability_icon style
// sheet and layout.

import type { AbilityRow } from '../../src/wasm/ui/ui.pb.js'
import { Bar } from './stock/bar.js'
import type { GuardPanel } from './stock/panel.js'
import { type DisplayHost, Tab } from './stock/tab.js'

export { BAR_DEPTH, barIcons, barPipRows, pipsOf } from './stock/bar.js'
export { children, inOrder } from './stock/panel.js'
export { DRAWN_MARK } from './stock/pips.js'
export { DISPLAY_COVER, DISPLAY_IMAGE, type DisplayHost } from './stock/tab.js'

/** AbilityDisplay draws the rows of the live screen's ability_display. */
export class AbilityDisplay {
  private readonly tab: Tab
  private readonly bar: Bar

  /**
   * The display writes on hud's panels through host; now is the clock in
   * seconds; looks are kept for keep seconds; gate reports whether a hover
   * may open the game's ability window.
   */
  constructor(
    hud: GuardPanel,
    host: DisplayHost,
    now: () => number,
    keep: number,
    gate: () => boolean,
  ) {
    this.tab = new Tab(hud, host, now, keep, gate)
    this.bar = new Bar(hud, now, keep)
  }

  /** draw makes Tab show rows and the ability bar the player's own row. */
  draw(rows: readonly AbilityRow[]): void {
    this.tab.draw(rows)
    this.bar.draw(rows.find((row) => row.own))
  }

  /**
   * restore gives Tab's icons and the bar back to the game, whichever guard
   * drew them.
   */
  restore(): void {
    this.tab.restore()
    this.bar.restore()
  }
}
