// A range is a track with several handles the player drags, such as a minimum,
// a favored value and a maximum. The game's slider has one thumb, so a range is
// drawn as a rail and one knob for each handle. RangeControl.tla gives the
// states. A RangeHold never touches a panel: the drawing shows its view and
// tells it where the pointer is.
//
// While the player drags a handle it follows the pointer past the track's ends
// and stops at its neighbors, and a redraw leaves it alone. The mod hears every
// value at most once each moveTick, and all of them as the handle is let go. A
// stock overlay or the menu's closing cancels the drag and puts the handles
// back. A control that goes mid-drag reports nothing.
//
// The track is one stop in the keyboard's and the controller's navigation, so
// up and down still move between controls. Left and right step the active
// handle, and confirm makes the next one active.

import {
  ActionPhase,
  type Range,
  type RangeEvent,
} from '../../src/wasm/ui/ui.pb.js'
import type { Agenda } from './agenda.js'
import type { RangeView } from './parts.js'
import { clamp, finite } from './props.js'

/** Track is the bounds a slider or a range shares, and its step. */
export interface Track {
  min?: number
  max?: number
  step?: number
}

/** trackRange returns the mod's finite bounds, or the default 0 to 1. */
export function trackRange(track: Track): [number, number] {
  const min = finite(track.min)
  const max = finite(track.max)
  return max > min ? [min, max] : [0, 1]
}

/** trackFraction maps a value to its share of the track, from 0 to 1. */
export function trackFraction(track: Track, value: number): number {
  const [min, max] = trackRange(track)
  return clamp((finite(value) - min) / (max - min), 0, 1)
}

/** trackValue maps a share of the track to a value, snapped to its step. */
export function trackValue(track: Track, fraction: number): number {
  const [min, max] = trackRange(track)
  const value = min + clamp(fraction, 0, 1) * (max - min)
  const step = finite(track.step)
  return step > 0
    ? clamp(min + Math.round((value - min) / step) * step, min, max)
    : value
}

/** sameTrack reports whether two tracks place every value alike. */
export function sameTrack(a: Track, b: Track): boolean {
  return (['min', 'max', 'step'] as const).every(
    (name) => finite(a[name]) === finite(b[name]),
  )
}

/** RangePort is how a range reaches its panel and its mod. */
export interface RangePort {
  /** live reports whether the range is still drawn. */
  live(): boolean
  /** open reports whether the player's input is the range's. */
  open(): boolean
  /** pointer returns the pointer's share of the track, or null unknown. */
  pointer(): number | null
  /** changed says that the view has something new to show. */
  changed(): void
  /** send reports a hold to the mod. */
  send(event: RangeEvent): void
}

/** Drag is the player's hold on one handle, with the values the mod heard. */
interface Drag {
  readonly handle: number
  heard: readonly number[]
}

/** moveTick is the least time in seconds between a drag's move reports. */
const moveTick = 0.1

/** RangeHold drives the player's hold on one range. */
export class RangeHold {
  /** drawn holds the values the mod last drew, and shown the ones on screen. */
  private drawn: number[]
  private shown: number[]
  private drag: Drag | null = null
  /** order lists the handles from the lowest to the last one moved. */
  private order: number[]
  /** active is the handle the keyboard and controller step. */
  private active = 0
  private focused = false

  constructor(
    private readonly agenda: Agenda<unknown>,
    private range: Range,
    private disabled: boolean,
    private readonly port: RangePort,
  ) {
    this.drawn = values(range)
    this.shown = [...this.drawn]
    this.order = this.drawn.map((_, handle) => handle)
  }

  /** view returns where the handles are now. */
  view(): RangeView {
    return {
      shares: this.shown.map((value) => trackFraction(this.range, value)),
      order: this.order,
      outlined: this.focused ? this.active : -1,
      dragging: this.drag !== null,
    }
  }

  /**
   * draw takes the mod's new range. New values or bounds show at once, or,
   * during a drag, only if it is cancelled.
   */
  draw(range: Range, disabled: boolean): void {
    // A drag keeps its own values until it ends.
    const next = values(range)
    const moved = !same(next, this.drawn) || !sameTrack(range, this.range)
    this.range = range
    this.drawn = next
    this.disabled = disabled
    if (disabled) this.cancel()
    if (moved && !this.drag) this.shown = [...next]
  }

  /**
   * step moves the active handle by steps of the track, or a twentieth of it
   * without one, and reports it as a hold let go at once. It returns whether
   * the handle moved.
   */
  step(steps: number): boolean {
    // Snap the step, then stop at the neighbors and the track's ends.
    if (!this.free()) return false
    const [min, max] = trackRange(this.range)
    const size = finite(this.range.step)
    const handle = this.active
    const before = this.shown[handle]!
    const wanted = before + steps * (size > 0 ? size : (max - min) / 20)
    this.move(handle, trackFraction(this.range, wanted), min, max)
    if (this.shown[handle] === before) return false

    // Show it over the others, and tell the mod.
    this.raise(handle)
    this.port.changed()
    this.report(ActionPhase.RELEASED, handle, this.shown)
    return true
  }

  /** next makes the next handle active, after the last the first. */
  next(): void {
    this.active = (this.active + 1) % this.shown.length
    this.port.changed()
  }

  /** focus marks the active handle while the track has the keyboard. */
  focus(focused: boolean): void {
    this.focused = focused
    this.port.changed()
  }

  /**
   * grab starts a drag from handle's knob, and reports whether it could. Where
   * knobs overlap it takes the one that can move the way the pointer went.
   */
  grab(handle: number): boolean {
    // The mod hears the press before the first move.
    if (!this.free()) return false
    const taken = this.pick(handle)
    this.drag = { handle: taken, heard: [...this.shown] }
    this.raise(taken)
    this.report(ActionPhase.PRESSED, taken)
    this.follow()
    this.port.changed()
    return true
  }

  /** drop ends the drag where the player let go, and reports every value. */
  drop(): boolean {
    // The last report carries every handle.
    const { drag } = this
    if (!drag) return false
    this.end()
    this.report(ActionPhase.RELEASED, drag.handle, this.shown)
    return true
  }

  /** cancel puts the handles where the mod drew them, and tells the mod. */
  private cancel(): void {
    // Show the mod's values again.
    const { drag } = this
    if (!drag) return
    this.shown = [...this.drawn]
    this.end()
    this.report(ActionPhase.CANCELLED, drag.handle)
  }

  private end(): void {
    this.drag = null
    this.port.changed()
  }

  /** free reports whether the player can take a handle. */
  private free(): boolean {
    return !this.drag && !this.disabled && this.port.open()
  }

  /** report sends the mod a phase of the hold on handle. */
  private report(
    phase: ActionPhase,
    handle: number,
    held: readonly number[] = [],
  ): void {
    const name = this.range.handles?.[handle]?.name ?? ''
    this.port.send({ phase, handle: name, values: [...held] })
  }

  /** follow moves the dragged handle to the pointer, then again each frame. */
  private follow(): void {
    // A range that went mid-drag says nothing.
    const { drag } = this
    if (!drag) return
    if (!this.port.live()) {
      this.drag = null
      return
    }
    if (!this.port.open()) {
      this.cancel()
      return
    }

    // Place the handle, show it and report it, and look again next frame.
    const share = this.port.pointer()
    if (share !== null) {
      const before = this.shown[drag.handle]
      this.move(drag.handle, share)
      if (this.shown[drag.handle] !== before) this.port.changed()
      this.tell(drag)
    }
    this.agenda.set(this, 0, () => this.follow())
  }

  /**
   * tell reports the values the mod has not heard. A move within moveTick of
   * the last report waits for it to pass.
   */
  private tell(drag: Drag): void {
    // Report once now, then look again after the tick.
    if (same(drag.heard, this.shown)) return
    if (this.agenda.waits(drag)) return
    drag.heard = [...this.shown]
    this.report(ActionPhase.MOVED, drag.handle, this.shown)
    this.agenda.once(drag, moveTick, () => {
      if (this.drag === drag && this.port.live() && this.port.open()) {
        this.tell(drag)
      }
    })
  }

  /** move sets handle to a share of the track, between its neighbors. */
  private move(
    handle: number,
    share: number,
    low = -Infinity,
    high = Infinity,
  ): void {
    this.shown[handle] = clamp(
      trackValue(this.range, share),
      Math.max(low, this.shown[handle - 1] ?? -Infinity),
      Math.min(high, this.shown[handle + 1] ?? Infinity),
    )
  }

  /**
   * pick returns the end of the stack of knobs at handle's value that lies on
   * the pointer's side, so the player can always pull a stack apart.
   */
  private pick(handle: number): number {
    // Find the knobs that lie on this one.
    const { shown } = this
    const value = shown[handle]!
    let [low, high] = [handle, handle]
    while (shown[low - 1] === value) low--
    while (shown[high + 1] === value) high++

    // A knob that stands alone needs no pointer.
    const share = low === high ? null : this.port.pointer()
    if (share === null) return handle
    return share < trackFraction(this.range, value) ? low : high
  }

  /** raise draws handle above the others. */
  private raise(handle: number): void {
    this.order = [...this.order.filter((each) => each !== handle), handle]
  }
}

/** same reports whether a and b hold the same values in order. */
function same(a: readonly number[], b: readonly number[]): boolean {
  return a.length === b.length && a.every((value, index) => value === b[index])
}

/** values returns a range's handle values in order, each finite. */
function values(range: Range): number[] {
  return (range.handles ?? []).map((handle) => finite(handle.value))
}
