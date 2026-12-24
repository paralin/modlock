import {
  type Clip as WireClip,
  type Curve,
  type Edges as WireEdges,
  type Gradient as WireGradient,
  type GradientShape,
  type Length as WireLength,
  type Transform as WireTransform,
} from '../../../src/wasm/ui/ui.pb.js'
import type { Player, RangeEvent } from '../host.gen.js'
import { itemId } from '../item-id.js'
import { connection } from '../players.js'
import type {
  ChangeHandler,
  Child,
  Clip,
  Edges,
  Gradient,
  Length,
  UiElement,
} from './element.js'
import type { Props, Style, Transition } from './types.gen.js'

// One function for each form a property's value takes. encode.gen.ts calls them
// for the values a mod set, so a new property of one of these forms needs no
// code here.

/**
 * denseRecords lays each node and style out with every field present, most of
 * them undefined, as the interface did before it built them sparse. The
 * encoding and the bytes sent are the same either way; useDenseUiRecords
 * selects it to compare.
 */
export let denseRecords = false

/**
 * useDenseUiRecords makes the interface build each node and style record with
 * every field present, as it once did, instead of only the fields set. The
 * screens and the bytes sent do not change; only the cost of building and
 * encoding them does, so this exists to compare the two and to step back.
 */
export function useDenseUiRecords(dense: boolean): void {
  denseRecords = dense
}

/** length encodes a length. */
export function length(value: Length): WireLength {
  if (typeof value === 'number') {
    return { value: { case: 'pixels', value } }
  }
  if (value === 'fit') {
    return { value: { case: 'fitChildren', value: true } }
  }
  if (value === 'fill') {
    return { value: { case: 'fill', value: 1 } }
  }
  return { value: { case: 'percent', value: Number.parseFloat(value) } }
}

/** edges encodes edges. */
export function edges(value: Edges): WireEdges {
  if (typeof value === 'number') {
    return { top: value, right: value, bottom: value, left: value }
  }
  if (value.length === 2) {
    return { top: value[0], right: value[1], bottom: value[0], left: value[1] }
  }
  return { top: value[0], right: value[1], bottom: value[2], left: value[3] }
}

/**
 * colors caches each color string's encoding, since a screen names the same few
 * colors on many nodes; it empties when it reaches maxColors, so a mod that
 * computes its colors cannot grow it without bound.
 */
const colors = new Map<string, number>()
const maxColors = 1024

/** color encodes '#rrggbb' or '#rrggbbaa' as 0xRRGGBBAA. */
export function color(value: string | undefined): number | undefined {
  // No color, or the dense form, skips the cache.
  if (value === undefined) return undefined
  if (denseRecords) return parseColor(value)

  // A string that is no color is cached as -1, which no color encodes to.
  let parsed = colors.get(value)
  if (parsed === undefined) {
    if (colors.size >= maxColors) colors.clear()
    parsed = parseColor(value) ?? -1
    colors.set(value, parsed)
  }
  return parsed < 0 ? undefined : parsed
}

/** parseColor parses '#rrggbb' or '#rrggbbaa', or returns undefined. */
function parseColor(value: string): number | undefined {
  const hex = value.replace(/^#/, '')
  if (!hex || !/^[0-9a-f]{6}([0-9a-f]{2})?$/i.test(hex)) {
    return undefined
  }
  return Number.parseInt(hex.length === 6 ? `${hex}ff` : hex, 16) >>> 0
}

/** gradient encodes a gradient, spacing colors without places evenly. */
export function gradient(
  value: Gradient,
  shapes: Record<string, GradientShape>,
): WireGradient {
  const last = Math.max(1, value.colors.length - 1)
  return {
    shape: value.shape === undefined ? undefined : shapes[value.shape],
    stops: value.colors.map((each, index) => ({
      at: value.at?.[index] ?? index / last,
      color: color(each),
    })),
  }
}

/** clip encodes a clip: a box when rect is set, otherwise a slice. */
export function clip(value: Clip): WireClip {
  if (value.rect) {
    const [top, right, bottom, left] = value.rect
    return { shape: { case: 'rect', value: { top, right, bottom, left } } }
  }
  return {
    shape: {
      case: 'radial',
      value: {
        centerX: value.center?.[0],
        centerY: value.center?.[1],
        start: value.start,
        sweep: value.sweep,
      },
    },
  }
}

/** transform encodes a style's move, scale, turn and origin, or none. */
export function transform(style: Style): WireTransform | undefined {
  const { translate, scale, rotate, origin } = style
  if (!translate && scale === undefined && rotate === undefined && !origin) {
    return undefined
  }
  const scales = typeof scale === 'number' ? [scale, scale] : scale
  return {
    translateX: translate?.[0],
    translateY: translate?.[1],
    scaleX: scales?.[0],
    scaleY: scales?.[1],
    rotate,
    originX: origin?.[0],
    originY: origin?.[1],
  }
}

/** motion returns a transition, which a number gives as its seconds alone. */
export function motion(value: number | Transition): Transition {
  return typeof value === 'number' ? { seconds: value } : value
}

/** curve encodes a cubic Bezier curve's two control points. */
export function curve(value: readonly number[]): Curve {
  return { x1: value[0], y1: value[1], x2: value[2], y2: value[3] }
}

/** ordinal encodes a whole number from zero. */
export function ordinal(value: number): number {
  return Math.max(0, Math.trunc(value))
}

/** tokenOf returns the game's id of an item or ability, or undefined for no name. */
export function tokenOf(name: string): number | undefined {
  return name ? itemId(name) : undefined
}

/** variables encodes a localized text's variables as text. */
export function variables(
  value: Readonly<Record<string, string | number>>,
): Record<string, string> {
  const encoded: Record<string, string> = {}
  for (const [name, filled] of Object.entries(value)) {
    encoded[name] = String(filled)
  }
  return encoded
}

/** classes splits an element's class into its names, or undefined for none. */
export function classes(names: string | undefined): string[] | undefined {
  const list = (names ?? '').split(' ').filter((name) => name !== '')
  return list.length === 0 ? undefined : list
}

/**
 * speakingName is the name the player's game knows a speaker by: their
 * name in its top bar, which is their connection's. A speaker with no name
 * yet gets one nobody holds, so the element stays hidden.
 */
export function speakingName(player: Player): string {
  return connection(player)?.name || `#${player.slot}`
}

/**
 * held returns a range's change handler: a move reaches onMove with every
 * handle's value, each other phase of a hold reaches onHold, and a release
 * also reaches onChange.
 */
export function held(props: Props): ChangeHandler {
  return (player: Player, event: RangeEvent) => {
    if (event.phase === 'moved') {
      props.onMove?.(player, event.values)
      return
    }
    if (event.phase) props.onHold?.(player, event.handle, event.phase)
    if (event.phase === 'released') props.onChange?.(player, event.values)
  }
}

/** isElement reports whether child is an element. */
export function isElement(child: Child): child is UiElement {
  return typeof child === 'object' && child !== null && !Array.isArray(child)
}

/**
 * isList reports whether a child is a list of children. Array.isArray does not
 * narrow a readonly array type, so the list case needs its own guard.
 */
export function isList(child: Child): child is readonly Child[] {
  return Array.isArray(child)
}

/** text joins a label's text children. */
export function text(children: Child): string {
  if (
    children === null ||
    children === undefined ||
    typeof children === 'boolean'
  ) {
    return ''
  }
  if (isList(children)) {
    return children.map(text).join('')
  }
  return isElement(children) ? '' : String(children)
}
