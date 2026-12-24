// The game's stock input panels hold the player's values in their own way. These
// functions read and write them for the drawing, so that Input and its rules
// never touch a panel.

import type { Node, Slider } from '../../src/wasm/ui/ui.pb.js'
import type { InputValue } from './gen/reports.js'
import type { Panel } from './panel.js'
import { entryLook } from './parts.js'
import { finite, type Styles } from './props.js'
import { type Track, trackFraction, trackValue } from './range.js'

/** valueOf returns an input's value as the mod drew it. */
export function valueOf({ input }: Node): InputValue | undefined {
  switch (input?.case) {
    case 'textEntry':
      return { case: 'text', value: input.value.text ?? '' }
    case 'slider':
      return { case: 'number', value: finite(input.value.value) }
    case 'toggle':
      return { case: 'on', value: !!input.value.on }
    case 'dropdown':
      return { case: 'choice', value: input.value.selected ?? 0 }
    default:
      return undefined
  }
}

/** readControl returns an input's value as its panel holds it. */
export function readControl(
  panel: Panel,
  { input }: Node,
): InputValue | undefined {
  switch (input?.case) {
    case 'textEntry':
      return { case: 'text', value: panel.text }
    case 'slider': {
      const slider: Slider & Track = input.value
      const value = Math.fround(trackValue(slider, panel.value))
      return { case: 'number', value }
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

/** showControl shows the mod's value of an input on its panel. */
export function showControl(panel: Panel, { input }: Node): void {
  switch (input?.case) {
    case 'textEntry':
      panel.text = input.value.text ?? ''
      showPlaceholder(panel)
      break
    case 'slider':
      panel.value = trackFraction(input.value, input.value.value ?? 0)
      break
    case 'toggle':
      panel.checked = !!input.value.on
      break
    case 'dropdown':
      panel.SetSelected(`option${input.value.selected ?? 0}`)
  }
}

/** showPlaceholder shows an entry's placeholder only while the entry is empty. */
export function showPlaceholder(panel: Panel): void {
  const placeholder = panel.FindChildTraverse('PlaceholderText')
  if (placeholder) placeholder.visible = !panel.text
}

/**
 * placeholderStyle fades an entry's placeholder under the entry's own text, in
 * its color and size and centered on its line, as the stock styles would.
 */
export function placeholderStyle({ color, fontSize }: Styles): Styles {
  return {
    color: color ?? entryLook.color,
    fontSize: fontSize ?? entryLook.fontSize,
    opacity: '0.5',
    verticalAlign: 'center',
    horizontalAlign: 'left',
  }
}
