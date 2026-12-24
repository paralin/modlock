// A label shows its own text, or its token's in the player's language. A clock
// stands in for the text, or fills the token's {s:clock} place, and the
// renderer counts it between draws.

import { type Clock, ClockFormat } from '../../src/wasm/ui/ui.pb.js'
import { type Agenda, wallTime } from './agenda.js'
import { isTextToken } from './gen/names.js'
import { attempt, type Panel, type Panorama } from './panel.js'
import { finite } from './props.js'
import type { Held } from './reconcile.js'

/** clockTick is how often a running clock writes its label, in seconds. */
const clockTick = 0.1

/** Count is a running or stopped clock on one label. */
interface Count {
  /** key names the clock, so a redraw that sends the same one keeps its time. */
  readonly key: string
  readonly clock: Clock
  /** since is when the clock started counting, in seconds of wall time. */
  readonly since: number
}

/**
 * clockText writes a clock's time in its format. A countdown rounds up and a
 * count up rounds down, so a countdown shows zero only once it ends.
 */
export function clockText(clock: Clock, time: number): string {
  // Write whole seconds as minutes and seconds.
  const round = clock.up ? Math.floor : Math.ceil
  const minutes = (seconds: number) =>
    `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`
  if (clock.format === ClockFormat.SECONDS) return String(round(time))
  if (clock.format !== ClockFormat.TENTHS) return minutes(round(time))

  // Leave the minutes out while there are none.
  const tenths = round(Math.round(time * 1000) / 100)
  const whole = Math.floor(tenths / 10)
  return `${whole < 60 ? whole : minutes(whole)}.${tenths % 10}`
}

/** timeOf returns the seconds count shows now. */
function timeOf({ clock, since }: Count): number {
  const start = Math.max(0, finite(clock.seconds))
  const passed = clock.paused ? 0 : Math.max(0, wallTime() - since)
  return clock.up ? start + passed : Math.max(0, start - passed)
}

/** runs reports whether count still changes. */
function runs(count: Count): boolean {
  return !count.clock.paused && (!!count.clock.up || timeOf(count) > 0)
}

/** Labels writes every label's text and keeps the running clocks counting. */
export class Labels {
  private readonly counts = new Map<Held, Count>()

  constructor(
    private readonly panorama: Panorama,
    private readonly agenda: Agenda<unknown>,
  ) {}

  /** draw writes held's label from its node. */
  draw(held: Held): void {
    // A clock the mod sends again keeps the time it started.
    const clock = held.node?.clock
    const key = clock ? JSON.stringify(clock) : ''
    if (!clock) this.counts.delete(held)
    else if (this.counts.get(held)?.key !== key) {
      this.counts.set(held, { key, clock, since: wallTime() })
    }

    // Write the label, and count while its clock runs.
    this.write(held)
    const count = this.counts.get(held)
    if (count && runs(count)) {
      this.agenda.repeat(this, clockTick, () => this.tick())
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
    if (!isTextToken(token) || !this.panorama.Localize) return null
    for (const [name, value] of Object.entries(variables)) {
      attempt(this.panorama, 'fill a token', () =>
        panel.SetDialogVariable(name, value),
      )
    }
    return this.panorama.Localize(token, panel)
  }

  /** prune forgets the clocks of labels that left. */
  prune(): void {
    for (const held of this.counts.keys()) {
      if (held.gone || !held.panel.IsValid()) this.counts.delete(held)
    }
  }

  /** tick writes each clock's label, and reports whether any still runs. */
  private tick(): boolean {
    this.prune()
    for (const held of this.counts.keys()) this.write(held)
    return [...this.counts.values()].some(runs)
  }

  private write(held: Held): void {
    // A clock fills the token's place, or stands in for the label's own text.
    const { panel, node } = held
    const count = this.counts.get(held)
    const time = count ? clockText(count.clock, timeOf(count)) : null
    const token = node?.token ?? ''
    const variables = { ...node?.variables }
    if (time !== null) variables.clock = time
    const text =
      this.localize(panel, token, variables) ?? time ?? (node?.text || token)
    if (panel.text !== text) panel.text = text
  }
}
