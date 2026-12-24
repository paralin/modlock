// What a part's panel shows changes between draws: the pointer enters, an
// entry takes the keyboard, a timeline steps, and a panel eases in, cycles or
// eases out. Motion holds that state for one panel, and layered is the one
// order in which the layers cover each other.

import type { Agenda } from './agenda.js'
import type { Styles } from './props.js'

/** Cycle is a style a panel swings to and back from. */
export interface Cycle {
  /** key names the cycle, so a redraw that sends the same one lets it swing. */
  readonly key: string
  readonly style: Styles
  /** seconds is the time each way. */
  readonly seconds: number
  /** count is the swings there and back, or zero to repeat. */
  readonly count: number
}

/** Layers are the styles a part can wear, each laid over own. */
export interface Layers {
  readonly own: Styles
  readonly hover?: Styles
  /** focus is what an entry wears while it holds the keyboard. */
  readonly focus?: Styles
  /** enter is what a new panel wears for its first frame. */
  readonly enter?: Styles
  /** exit is what a panel eases to as it leaves, for exitSeconds. */
  readonly exit?: Styles
  readonly exitSeconds?: number
  readonly cycle?: Cycle | null
}

/** Look is what the mod's timelines give a panel: a style and classes. */
export interface Look {
  readonly style: Styles
  readonly classes: readonly string[]
}

/** plain is the look of a panel no timeline changes. */
export const plain: Look = { style: {}, classes: [] }

/** Motion is one panel's state between draws. */
export interface Motion {
  /** over is whether the pointer is on the panel. */
  over: boolean
  /** focused is whether the panel holds the keyboard. */
  focused: boolean
  /** timed is what the mod's timelines give the panel. */
  timed: Look
  /** phase covers every other layer: entering, a cycle's far end or leaving. */
  phase: Styles
}

/** still returns the state of a panel nothing has happened to. */
export function still(): Motion {
  return { over: false, focused: false, timed: plain, phase: {} }
}

/** layered returns the style a panel should hold now. */
export function layered(layers: Layers, motion: Motion): Styles {
  return {
    ...layers.own,
    ...(motion.over ? layers.hover : undefined),
    ...(motion.focused ? layers.focus : undefined),
    ...motion.timed.style,
    ...motion.phase,
  }
}

/** Mover is a panel whose phase changes with time. */
export interface Mover {
  readonly layers: Layers
  readonly motion: Motion
}

/** Motions runs the phases of every panel: enter, cycle and back to rest. */
export class Motions<M extends Mover> {
  /** paint writes the style a mover should hold now, if its panel lives. */
  constructor(
    private readonly agenda: Agenda<unknown>,
    private readonly paint: (mover: M) => void,
  ) {}

  /**
   * draw sets mover's phase for a draw. A new panel starts from its enter
   * style for one frame, and a kept one keeps its phase while its cycle, which
   * before names, stays.
   */
  draw(mover: M, fresh: boolean, before: string | undefined): void {
    // Without timers a panel starts at rest, since nothing would lift enter.
    const { enter = {}, cycle } = mover.layers
    if (!fresh && before === cycle?.key) return
    mover.motion.phase = fresh && this.agenda.runs ? enter : {}

    // Start the new cycle, or lift the enter style, on the next frame.
    if (cycle) {
      this.agenda.set(mover, 0, () => this.swing(mover, cycle, 0))
    } else if (fresh && Object.keys(enter).length !== 0) {
      this.agenda.set(mover, 0, () => this.phase(mover, {}))
    }
  }

  /**
   * swing moves mover to the far end of its cycle on even steps and back on
   * odd ones, until it has swung count times.
   */
  private swing(mover: M, cycle: Cycle, step: number): void {
    // A draw may have ended this cycle since.
    if (mover.layers.cycle?.key !== cycle.key) return
    const done = cycle.count !== 0 && step >= cycle.count * 2
    this.phase(mover, done || step % 2 === 1 ? {} : mover.layers.cycle.style)
    if (!done) {
      this.agenda.set(mover, cycle.seconds, () =>
        this.swing(mover, cycle, step + 1),
      )
    }
  }

  private phase(mover: M, style: Styles): void {
    mover.motion.phase = style
    this.paint(mover)
  }
}
