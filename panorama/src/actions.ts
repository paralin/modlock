// A game action's press belongs to the player's game: the renderer reports
// each phase of it to the mods whose roots follow it, and ends the press
// itself when the player's input moves to a stock overlay.

import { ActionPhase, type GameAction } from '../../src/wasm/ui/ui.pb.js'
import { Agenda, type Schedule } from './agenda.js'
import type { MenuHost } from './menu.js'

/** Send reports one phase of action to mod. */
export type Send = (mod: string, action: GameAction, phase: ActionPhase) => void

/** Following lists the mods that follow each action. */
type Following = ReadonlyMap<GameAction, ReadonlySet<string>>

/** pressTick is how often a held press is checked, in seconds. */
const pressTick = 0.05

/** GameActions reports the phases of the game's bound actions. */
export class GameActions {
  private following: Following = new Map()
  /**
   * presses holds, for each action that is down, the mods that heard it go
   * down and will hear it end. None are left once the press was cancelled.
   */
  private readonly presses = new Map<GameAction, Set<string>>()
  private readonly agenda: Agenda

  constructor(
    private readonly send: Send,
    private readonly host: Pick<MenuHost, 'allowed' | 'stock'>,
    schedule?: Schedule,
  ) {
    this.agenda = new Agenda(schedule)
  }

  /** follow sets which mods follow each action, as the screen's roots ask. */
  follow(following: Following): void {
    // A mod that stops following during a press hears nothing more of it.
    this.following = following
    for (const [action, mods] of this.presses) {
      for (const mod of mods) {
        if (!following.get(action)?.has(mod)) mods.delete(mod)
      }
    }
  }

  /** change takes the game's report that action went down or up. */
  change(action: GameAction, down: boolean): void {
    // The mods that heard the press hear its release.
    const held = this.presses.get(action)
    if (!down) {
      this.presses.delete(action)
      this.tell(action, held, ActionPhase.RELEASED)
      return
    }

    // A repeat while down, or a press a stock overlay takes, reports nothing.
    if (held) return
    const mods = new Set(this.available() ? this.following.get(action) : [])
    this.presses.set(action, mods)
    this.tell(action, mods, ActionPhase.PRESSED)
    if (mods.size === 0) return

    // Read the stock overlays only while a press is held.
    this.agenda.repeat('press', pressTick, () => {
      const heard = [...this.presses.values()].some(({ size }) => size !== 0)
      if (heard && !this.available()) this.cancel()
      return heard && this.available()
    })
  }

  /** cancel ends every held press, as the player's input leaves the HUD. */
  cancel(): void {
    for (const [action, mods] of this.presses) {
      this.presses.set(action, new Set())
      this.tell(action, mods, ActionPhase.CANCELLED)
    }
  }

  private available(): boolean {
    return this.host.allowed() && !this.host.stock()
  }

  private tell(
    action: GameAction,
    mods: ReadonlySet<string> | undefined,
    phase: ActionPhase,
  ): void {
    for (const mod of mods ?? []) this.send(mod, action, phase)
  }
}

/**
 * ClassAction reports a game action that the game shows only as a class on
 * its HUD, such as Extra Info's gDetailView. Panorama has no event for a
 * class change, so while some mod follows the action it reads the class
 * every twentieth of a second and hands each change to the game actions.
 */
export class ClassAction {
  private following = false
  private down = false
  private readonly agenda: Agenda

  constructor(
    private readonly action: GameAction,
    private readonly read: () => boolean,
    private readonly actions: Pick<GameActions, 'change'>,
    schedule: Schedule,
  ) {
    this.agenda = new Agenda(schedule)
  }

  /** follow starts or stops reading as the screen's roots follow the action. */
  follow(following: Following): void {
    // Read at once when a mod starts to follow, then on each tick. With no mod
    // following, a held press ends unreported.
    this.following = (following.get(this.action)?.size ?? 0) > 0
    this.sample()
    if (!this.following) return
    this.agenda.repeat('class', pressTick, () => {
      if (this.following) this.sample()
      return this.following
    })
  }

  private sample(): void {
    const down = this.following && this.read()
    if (down === this.down) return
    this.down = down
    this.actions.change(this.action, down)
  }
}
