// Clock runs countdown and count-up label clocks and resolves localized label
// tokens with dialog variables.

import {
  type Clock,
  ClockFormat,
  type Node,
} from '../../../src/wasm/ui/ui.pb.js'
import type { Panel, Panorama } from './panel.js'
import { finite } from './number.js'

/**
 * Ticking is a label's clock as the drawing runs it: key names the clock the
 * mod sent, since is when it started counting from its seconds, in seconds
 * of wall time, and node is the label it fills.
 */
export interface Ticking {
  key: string
  clock: Clock
  since: number
  node: Node
}

/** ClockEntry is one drawn label panel carrying a live clock. */
export interface ClockEntry {
  readonly panel: Panel
  readonly clock: Ticking | null
}

/** clockTick is how often a running clock writes its label, in seconds. */
const clockTick = 0.1

/** now returns the wall time in seconds. */
export function now(): number {
  return Date.now() / 1000
}

/** clockTime returns the seconds a clock shows at time at. */
function clockTime(ticking: Ticking, at: number): number {
  const { seconds, up, paused } = ticking.clock
  const start = Math.max(0, finite(seconds))
  const passed = paused ? 0 : Math.max(0, at - ticking.since)
  return up ? start + passed : Math.max(0, start - passed)
}

/** clockRunning reports whether a clock's time still changes at time at. */
function clockRunning(ticking: Ticking, at: number): boolean {
  return (
    !ticking.clock.paused && (!!ticking.clock.up || clockTime(ticking, at) > 0)
  )
}

/**
 * clockText writes a clock's time in its format. A countdown rounds up and a
 * count up rounds down, so a countdown shows zero only once it ends.
 */
export function clockText(clock: Clock, time: number): string {
  const round = clock.up ? Math.floor : Math.ceil
  const pad = (value: number) => String(value).padStart(2, '0')
  switch (clock.format) {
    case ClockFormat.SECONDS:
      return String(round(time))
    case ClockFormat.TENTHS: {
      const tenths = round(Math.round(time * 1000) / 100)
      const whole = Math.floor(tenths / 10)
      const tail = `.${tenths % 10}`
      return whole < 60
        ? `${whole}${tail}`
        : `${Math.floor(whole / 60)}:${pad(whole % 60)}${tail}`
    }
    default: {
      const whole = round(time)
      return `${Math.floor(whole / 60)}:${pad(whole % 60)}`
    }
  }
}

/**
 * LabelClocks formats localized label text, winds label clocks across redraws,
 * and schedules periodic updates while any clock is running.
 */
export class LabelClocks {
  /** ticking is true while a clock's next tick is scheduled. */
  private ticking = false

  constructor(
    private readonly panorama: Panorama,
    private readonly attempt: <T>(what: string, fn: () => T) => T | undefined,
    private readonly entries: () => Iterable<ClockEntry>,
  ) {}

  /**
   * wind returns the clock a label runs: the one it ran before while the mod
   * sends the same clock, or one started now.
   */
  wind(node: Node, before: Ticking | null | undefined): Ticking {
    const clock = node.clock!
    const key = JSON.stringify(clock)
    return {
      key,
      clock,
      since: before?.key === key ? before.since : now(),
      node,
    }
  }

  /**
   * render writes a label's text from its token, variables and clock, and
   * ensures ticks are scheduled while the clock is running.
   */
  render(panel: Panel, node: Node, clock: Ticking | null): void {
    panel.text = this.labelText(panel, node, clock)
    if (clock && clockRunning(clock, now())) {
      this.tick()
    }
  }

  /**
   * localize returns token in the player's language with its places filled
   * from variables, or null when token is not one or the host has no text.
   */
  localize(
    panel: Panel,
    token: string,
    variables: Record<string, string>,
  ): string | null {
    // Fill the token's places, then look it up.
    if (!/^#[\w.-]{1,127}$/.test(token) || !this.panorama.Localize) {
      return null
    }
    for (const [name, value] of Object.entries(variables)) {
      this.attempt('fill a token', () => panel.SetDialogVariable(name, value))
    }
    return this.panorama.Localize(token, panel)
  }

  /**
   * labelText returns a label's text: its token's in the player's language,
   * or its own. A clock's time stands in for the label's own text, or fills
   * its token's {s:clock} place.
   */
  private labelText(panel: Panel, node: Node, clock: Ticking | null): string {
    // A label without a token, or a host without the game's text, shows the
    // label's own text; a clock fills the token's place or stands in for it.
    const time = clock ? clockText(clock.clock, clockTime(clock, now())) : null
    const token = node.token ?? ''
    const variables =
      time === null ? { ...node.variables } : { ...node.variables, clock: time }
    return (
      this.localize(panel, token, variables) ?? time ?? (node.text || token)
    )
  }

  /**
   * tick schedules the next write of every running clock's label, unless one
   * is scheduled, and goes on while any clock runs.
   */
  private tick(): void {
    if (this.ticking || !this.panorama.Schedule) {
      return
    }
    this.ticking = true
    this.panorama.Schedule(clockTick, () => {
      // Rewrite each running clock's label, noting whether any still runs.
      this.ticking = false
      const at = now()
      let running = false
      for (const each of this.entries()) {
        if (!each.clock || !each.panel.IsValid()) {
          continue
        }
        const text = this.labelText(each.panel, each.clock.node, each.clock)
        if (each.panel.text !== text) {
          each.panel.text = text
        }
        running ||= clockRunning(each.clock, at)
      }
      if (running) {
        this.tick()
      }
    })
  }
}
