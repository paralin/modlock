// An input keeps the player's edit until the mod draws a new value for it.
// A run of edits to a text entry or a slider is gathered and sent at most once
// each tenth of a second. Slider.tla gives a slider's states. An Input never
// touches a panel: its port reads and writes the control for it.

import type { Agenda } from './agenda.js'
import { type InputValue, writeInputValue } from './gen/reports.js'

/** editTick is the least time in seconds between a gathered input's reports. */
const editTick = 0.1

/**
 * maxUnanswered is how many sent values an input remembers until the mod
 * draws them back: a second of typing at the pace edits send.
 */
const maxUnanswered = 10

/** InputPort is how an Input reaches its control and its mod. */
export interface InputPort {
  /** open reports whether the player may use the input now. */
  open(): boolean
  /** epoch names the opening of the input's menu, if it is in one. */
  epoch(): number | undefined
  /** read returns the control's value, or undefined when it has none. */
  read(): InputValue | undefined
  /** show writes the mod's value to the control. */
  show(): void
  /** send reports the player's value to the mod. */
  send(value: InputValue): void
}

/** Input gathers one control's edits and tells an echo from a new value. */
export class Input {
  /** pending is the menu opening a gathered edit was made in, or null for none. */
  private pending: { epoch: number | undefined } | null = null
  /** unanswered holds the values sent that the mod has not drawn back. */
  private unanswered: string[] = []
  /** showing is true while the control changes by our own write. */
  private showing = false

  /** gathers is true for a control whose edits come in runs. */
  constructor(
    private readonly agenda: Agenda<unknown>,
    private readonly gathers: boolean,
    private readonly port: InputPort,
  ) {}

  /** edit takes the player's change, to send now or with the rest of its run. */
  edit(): void {
    if (this.showing || !this.port.open()) return
    if (!this.gathers || !this.agenda.runs) {
      this.send()
      return
    }
    this.pending ??= { epoch: this.port.epoch() }
    this.agenda.once(this, editTick, () => this.commit())
  }

  /**
   * commit sends the gathered edit now, unless the menu it was made in has
   * closed since.
   */
  commit(): void {
    const { pending } = this
    this.pending = null
    if (pending && pending.epoch === this.port.epoch()) this.send()
  }

  /**
   * answer shows the mod's value unless it only draws back one the player
   * sent: they have typed on since, and the round trip would erase it. New
   * bounds, as moved says, place the same value elsewhere, so it is shown.
   */
  answer(value: InputValue | undefined, moved: boolean): void {
    // An echo also answers every value sent before it.
    const sent =
      value && !moved ? this.unanswered.indexOf(writeInputValue(value)) : -1
    if (sent >= 0) {
      this.unanswered.splice(0, sent + 1)
      return
    }

    // Anything else is the mod's own value.
    this.unanswered = []
    this.showing = true
    this.port.show()
    this.showing = false
  }

  private send(): void {
    const value = this.port.read()
    if (!value) return
    this.unanswered = [...this.unanswered, writeInputValue(value)].slice(
      -maxUnanswered,
    )
    this.port.send(value)
  }
}
