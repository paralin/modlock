// Controls manages native Panorama input controls: binding events, gathering
// rapid edits, suppressing round-trip echoes, reading and writing control
// values, and encoding input commands.

import {
  ActionPhase,
  type Node,
  type Slider,
} from '../../../../src/wasm/ui/ui.pb.js'
import { base64Url, utf8 } from '../../wire/data.js'
import type { Change, InputValue, Panel, Panorama } from '../../draw.js'
import { clamp, finite, trackFraction, trackValue } from '../number.js'
import { type Control, entryLook } from '../style.js'

/** maxKey is the most bytes a list row's key holds. */
export const maxKey = 64

/** maxInput is the most text the host takes from an entry, in bytes. */
const maxInput = 240

/**
 * maxUnanswered is how many sent values an input remembers until the mod
 * draws them back: a second of typing at the pace edits send.
 */
const maxUnanswered = 10

/** Pending is a gathered edit waiting to be sent. */
interface Pending {
  readonly epoch: number | undefined
}

/** InputState tracks one panel's pending gathered edit and sent-value echoes. */
interface InputState {
  pending: Pending | null
  unanswered: string[]
}

/** InputTarget is the live drawn context InputControls needs for one panel. */
export interface InputTarget {
  readonly control: Control | null
  readonly slider: Slider | undefined
  readonly disabled: boolean
  readonly sound: string
  readonly menuEpoch: number | undefined
  readonly menuAccepts: boolean
}

/** InputHost connects InputControls to the owning Drawing's panel registry. */
export interface InputHost {
  readonly panorama: Panorama
  readonly change?: Change
  attempt<T>(what: string, fn: () => T): T | undefined
  write(panel: Panel, name: string, value: string): void
  current(mod: string, id: string, panel: Panel): InputTarget | undefined
  onFocus(mod: string, id: string, panel: Panel, focused: boolean): void
  onSubmit(mod: string, id: string, panel: Panel): void
}

/** encodeInput writes an input's value as inputCommand sends it. */
export function encodeInput(value: InputValue): string {
  switch (value.case) {
    case 'text':
      return base64Url(utf8(value.value, maxInput))
    case 'number':
      return String(finite(value.value))
    case 'on':
      return value.value ? '1' : '0'
    case 'choice':
      return String(Math.trunc(finite(value.value)))
    case 'wheel':
      return `wheel:${finite(value.value.delta)}:${clamp(finite(value.value.fraction), 0, 1)}`
    case 'row':
      return `row:${base64Url(utf8(value.value, maxKey))}`
    case 'range': {
      const { phase, handle, values } = value.value
      const held = `range:${phase ?? 0}:${handle ?? ''}`
      return phase === ActionPhase.RELEASED || phase === ActionPhase.MOVED
        ? `${held}:${(values ?? []).map(finite).join(',')}`
        : held
    }
  }
}

/**
 * InputControls owns the edit batching, echo suppression, native reading and
 * writing, and event wiring for stock Panorama input panels.
 */
export class InputControls {
  /** state keeps each live input panel's gathered edit and unanswered sends. */
  private readonly state = new WeakMap<Panel, InputState>()

  /** writing is true while the drawing writes an input's value. */
  private writing = false

  constructor(private readonly host: InputHost) {}

  /** listen sends each edit to an input's new panel, with its options. */
  listen(mod: string, id: string, panel: Panel, node: Node): void {
    const edited = () => this.edit(mod, id, panel)
    switch (node.input?.case) {
      case 'textEntry':
        panel.SetPanelEvent('ontextentrychange', () => {
          showPlaceholder(panel)
          edited()
        })
        panel.SetPanelEvent('oninputsubmit', () =>
          this.host.onSubmit(mod, id, panel),
        )
        panel.SetPanelEvent('onfocus', () =>
          this.host.onFocus(mod, id, panel, true),
        )
        panel.SetPanelEvent('onblur', () =>
          this.host.onFocus(mod, id, panel, false),
        )
        break
      case 'slider':
        panel.SetPanelEvent('onvaluechanged', edited)
        this.host.panorama.RegisterEventHandler?.('ScrollUp', panel, () =>
          this.wheel(mod, id, panel, 1),
        )
        this.host.panorama.RegisterEventHandler?.('ScrollDown', panel, () =>
          this.wheel(mod, id, panel, -1),
        )
        break
      case 'toggle':
        panel.SetPanelEvent('onactivate', edited)
        break
      case 'dropdown':
        // A dropdown holds a label for each option, named by its index.
        for (const [index, option] of (
          node.input.value.options ?? []
        ).entries()) {
          const label = this.host.panorama.CreatePanel(
            'Label',
            panel,
            `option${index}`,
            {
              text: option,
            },
          )
          this.host.attempt('add an option', () => panel.AddOption(label))
        }
        panel.SetPanelEvent('oninputsubmit', edited)
    }
  }

  /**
   * answer shows the mod's new value of an input unless it only draws back a
   * value the panel sent: the player has typed on since, and the round trip
   * would erase what they typed while it ran.
   */
  answer(
    panel: Panel,
    node: Node,
    slider: Slider | undefined,
    previousSlider: Slider | undefined,
  ): void {
    // Drop an echo and the older sends it answers; anything else is the
    // mod's own value. A new range maps that value to a new thumb position,
    // so it must be written even when the value itself was sent earlier.
    const state = this.stateOf(panel)
    const value = nodeInput(node)
    const rangeChanged =
      slider &&
      (finite(slider.min) !== finite(previousSlider?.min) ||
        finite(slider.max) !== finite(previousSlider?.max) ||
        finite(slider.step) !== finite(previousSlider?.step))
    const sent =
      value && !rangeChanged ? state.unanswered.indexOf(encodeInput(value)) : -1
    if (sent >= 0) {
      state.unanswered.splice(0, sent + 1)
      return
    }
    state.unanswered.length = 0
    this.writeInput(panel, node)
  }

  /**
   * commit sends panel's gathered edit now, unless the menu it was made in
   * has closed since.
   */
  commit(mod: string, id: string, panel: Panel): void {
    // Clear the pending edit if one is waiting on this panel.
    const state = this.state.get(panel)
    const pending = state?.pending
    if (!pending) return
    state.pending = null

    // Send the edit only while the panel still belongs to the same menu opening.
    const target = this.host.current(mod, id, panel)
    if (target && pending.epoch === target.menuEpoch) {
      this.send(mod, id, panel, target)
    }
  }

  /**
   * dressPlaceholder draws an entry's placeholder in the entry's color and
   * size, faded, as the stock styles would.
   */
  dressPlaceholder(panel: Panel, style: Record<string, string>): void {
    // An entry the game made without a placeholder has nothing to dress.
    const placeholder = panel.FindChildTraverse('PlaceholderText')
    if (!placeholder) {
      return
    }

    // Fade it under the entry's own text, centered on its line.
    this.host.write(placeholder, 'color', style.color ?? entryLook.color!)
    this.host.write(
      placeholder,
      'fontSize',
      style.fontSize ?? entryLook.fontSize!,
    )
    this.host.write(placeholder, 'opacity', '0.5')
    this.host.write(placeholder, 'verticalAlign', 'center')
    this.host.write(placeholder, 'horizontalAlign', 'left')
  }

  /** stateOf returns panel's InputState, creating it on first use. */
  private stateOf(panel: Panel): InputState {
    let state = this.state.get(panel)
    if (!state) {
      state = { pending: null, unanswered: [] }
      this.state.set(panel, state)
    }
    return state
  }

  /**
   * edit answers the player editing an input: it sends the value at once, or
   * a tenth of a second after the first of a run of edits to a text entry or
   * slider. The drawing's own writes and a disabled input send nothing.
   */
  private edit(mod: string, id: string, panel: Panel): void {
    // Skip the drawing's own writes and an input that takes no changes.
    const target = this.host.current(mod, id, panel)
    if (
      this.writing ||
      !target ||
      target.disabled ||
      !this.host.change ||
      !target.menuAccepts
    ) {
      return
    }

    // Send a toggle or a choice at once, and gather a run of other edits.
    const gathers =
      target.control === 'textEntry' || target.control === 'slider'
    const state = this.stateOf(panel)
    if (!gathers || !this.host.panorama.Schedule) {
      this.send(mod, id, panel, target)
    } else if (!state.pending) {
      state.pending = { epoch: target.menuEpoch }
      this.host.panorama.Schedule(0.1, () => {
        this.commit(mod, id, panel)
      })
    }
  }

  /** send sends an input's value as its panel holds it, playing its sound. */
  private send(
    mod: string,
    id: string,
    panel: Panel,
    target: InputTarget,
  ): void {
    if (!target.menuAccepts) return
    const value = this.host.attempt('read an input', () =>
      readInput(target.control, panel, target.slider),
    )
    if (value) {
      const state = this.stateOf(panel)
      state.unanswered.push(encodeInput(value))
      state.unanswered.splice(0, state.unanswered.length - maxUnanswered)
      if (target.sound) {
        this.host.panorama.PlaySound?.(target.sound)
      }
      this.host.change?.(mod, id, value)
    }
  }

  /** writeInput shows the mod's value of an input in its panel. */
  private writeInput(panel: Panel, node: Node): void {
    this.writing = true
    this.host.attempt('write an input', () => {
      switch (node.input?.case) {
        case 'textEntry':
          panel.text = node.input.value.text ?? ''
          showPlaceholder(panel)
          break
        case 'slider':
          panel.value = trackFraction(
            node.input.value,
            node.input.value.value ?? 0,
          )
          break
        case 'toggle':
          panel.checked = !!node.input.value.on
          break
        case 'dropdown':
          panel.SetSelected(`option${node.input.value.selected ?? 0}`)
      }
    })
    this.writing = false
  }

  /** wheel sends a scoped step with the pointer anchor, without seeking. */
  private wheel(mod: string, id: string, panel: Panel, delta: number): boolean {
    // A removed, disabled or opted-out slider leaves the event unhandled.
    const target = this.host.current(mod, id, panel)
    if (
      !target?.slider?.wheel ||
      target.disabled ||
      !this.host.change ||
      !target.menuAccepts
    ) {
      return false
    }

    // The pointer, the origin and the width are all window pixels.
    const mouse = this.host.panorama.MousePosition?.()
    const origin = panel.GetPositionWithinWindow?.()
    const width = panel.actuallayoutwidth ?? 0
    if (!mouse || !origin || !(width > 0) || !Number.isFinite(mouse.x)) {
      return false
    }

    // Wheel input has its own typed payload and never joins value echoes.
    this.host.change(mod, id, {
      case: 'wheel',
      value: { delta, fraction: clamp((mouse.x - origin.x) / width, 0, 1) },
    })
    return true
  }
}

/** showPlaceholder shows an entry's placeholder only while the entry is empty. */
function showPlaceholder(panel: Panel): void {
  const placeholder = panel.FindChildTraverse('PlaceholderText')
  if (placeholder) {
    placeholder.visible = !panel.text
  }
}

/** nodeInput returns an input's value as the mod drew it. */
function nodeInput(node: Node): InputValue | undefined {
  switch (node.input?.case) {
    case 'textEntry':
      return { case: 'text', value: node.input.value.text ?? '' }
    case 'slider':
      return { case: 'number', value: finite(node.input.value.value) }
    case 'toggle':
      return { case: 'on', value: !!node.input.value.on }
    case 'dropdown':
      return { case: 'choice', value: node.input.value.selected ?? 0 }
    default:
      return undefined
  }
}

/** readInput returns an input's value as its panel holds it. */
function readInput(
  control: Control | null,
  panel: Panel,
  slider?: Slider,
): InputValue | undefined {
  switch (control) {
    case 'textEntry':
      return { case: 'text', value: panel.text }
    case 'slider':
      return {
        case: 'number',
        value: Math.fround(trackValue(slider ?? {}, panel.value)),
      }
    case 'toggle':
      return { case: 'on', value: panel.checked }
    case 'dropdown': {
      // A dropdown's options are named by their index.
      const index = /^option(\d+)$/.exec(panel.GetSelected()?.id ?? '')?.[1]
      return index === undefined
        ? undefined
        : { case: 'choice', value: Number(index) }
    }
    default:
      return undefined
  }
}
