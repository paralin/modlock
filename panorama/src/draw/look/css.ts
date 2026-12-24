// A typed style becomes the properties Panorama's style objects take, each
// value written the way the game's own parser reads it. Every number is held
// to a range the parser accepts, since the screen comes from the game server.

import {
  Align,
  type Clip,
  Decoration,
  type Edges,
  Face,
  Flow,
  type Gradient,
  GradientShape,
  type Length,
  Overflow,
  type Shadow,
  type Style,
  TextOverflow,
  type Transform,
  Weight,
} from '../../../../src/wasm/ui/ui.pb.js'
import { clamp, finite } from '../number.js'

/** styleOf returns the style properties to write; a root fills the screen by default. */
export function styleOf(
  style: Style | undefined,
  root: boolean,
  parentFlow: Flow | undefined,
): Record<string, string> {
  const along = flowAxes(parentFlow)
  const css: Record<string, string | null> = {
    width: length(style?.width, along.width) ?? (root ? '100%' : null),
    height: length(style?.height, along.height) ?? (root ? '100%' : null),
    minWidth: length(style?.minWidth, false),
    maxWidth: length(style?.maxWidth, false),
    minHeight: length(style?.minHeight, false),
    maxHeight: length(style?.maxHeight, false),
    flowChildren: style?.flow ? (flows[style.flow] ?? null) : null,
    horizontalAlign: style?.horizontalAlign
      ? aligns[style.horizontalAlign][0]
      : null,
    verticalAlign: style?.verticalAlign ? aligns[style.verticalAlign][1] : null,
    x: length(style?.x, false),
    y: length(style?.y, false),
    zIndex: style?.zIndex ? String(Math.trunc(finite(style.zIndex))) : null,
    overflow:
      style?.overflowX || style?.overflowY
        ? `${overflows[style.overflowX ?? Overflow.DEFAULT]} ${overflows[style.overflowY ?? Overflow.DEFAULT]}`
        : null,
    margin: edges(style?.margin),
    padding: edges(style?.padding),
    backgroundColor: style?.gradient
      ? gradient(style.gradient)
      : style?.background
        ? color(style.background)
        : null,
    boxShadow: style?.boxShadow ? boxShadow(style.boxShadow) : null,
    color: style?.color ? color(style.color) : null,
    fontSize: style?.fontSize ? `${finite(style.fontSize)}px` : null,
    fontWeight: style?.weight
      ? (weights[style.weight] ?? null)
      : style?.bold
        ? 'bold'
        : null,
    fontStyle: style?.italic ? 'italic' : null,
    lineHeight: style?.lineHeight ? `${finite(style.lineHeight)}px` : null,
    whiteSpace: style?.noWrap ? 'nowrap' : null,
    textOverflow: style?.textOverflow
      ? (textOverflows[style.textOverflow] ?? null)
      : null,
    textDecoration: style?.decoration
      ? (decorations[style.decoration] ?? null)
      : null,
    textAlign: style?.textAlign ? aligns[style.textAlign][0] : null,
    borderRadius: style?.borderRadius
      ? `${finite(style.borderRadius)}px`
      : null,
    opacity:
      style?.opacity === undefined ? null : String(clamp(style.opacity, 0, 1)),
    fontFamily: style?.face ? (faces[style.face] ?? null) : null,
    textTransform: style?.uppercase ? 'uppercase' : null,
    letterSpacing: style?.letterSpacing
      ? `${finite(style.letterSpacing)}px`
      : null,
    textShadow: style?.textShadow
      ? textShadowOf(style.textShadow)
      : style?.shadow
        ? textShadow
        : null,
    border:
      style?.borderWidth && style.borderColor
        ? `${finite(style.borderWidth)}px solid ${color(style.borderColor)}`
        : null,
    washColor: style?.tint ? color(style.tint) : null,
    saturation:
      style?.saturation === undefined
        ? null
        : String(clamp(style.saturation, 0, 10)),
    brightness:
      style?.brightness === undefined
        ? null
        : String(clamp(style.brightness, 0, 10)),
    contrast:
      style?.contrast === undefined
        ? null
        : String(clamp(style.contrast, 0, 10)),
    blur: style?.blur ? `gaussian(${clamp(style.blur, 0, 100)}px)` : null,
    transform: style?.transform ? transform(style.transform) : null,
    transformOrigin:
      style?.transform?.originX !== undefined ||
      style?.transform?.originY !== undefined
        ? `${finite(style.transform.originX ?? 50)}% ${finite(style.transform.originY ?? 50)}%`
        : null,
    preTransformRotate2d:
      style?.turn === undefined ? null : `${finite(style.turn)}deg`,
    clip: style?.clip ? clipOf(style.clip) : null,
  }
  return Object.fromEntries(
    Object.entries(css).filter(
      (entry): entry is [string, string] => entry[1] !== null,
    ),
  )
}

/**
 * rest maps each style property a node may drop to the value it rests at, as
 * a stock panel holds it before any style is written. A property with no
 * resting value, such as a font, makes the node a new panel when dropped.
 */
export const rest: Record<string, string> = {
  width: 'fit-children',
  height: 'fit-children',
  flowChildren: 'none',
  horizontalAlign: 'left',
  verticalAlign: 'top',
  x: '0px',
  y: '0px',
  zIndex: '0',
  overflow: 'squish squish',
  margin: '0px 0px 0px 0px',
  padding: '0px 0px 0px 0px',
  backgroundColor: 'none',
  boxShadow: 'none',
  fontStyle: 'normal',
  whiteSpace: 'normal',
  textDecoration: 'none',
  textAlign: 'left',
  borderRadius: '0px',
  opacity: '1',
  textTransform: 'none',
  letterSpacing: '0px',
  textShadow: 'none',
  border: '0px none',
  washColor: 'none',
  saturation: '1',
  brightness: '1',
  contrast: '1',
  blur: 'gaussian(0px)',
  // A transform rests at the identity in the form styles write, so the game
  // eases a transform back to rest as it eases between two.
  transform: transform({}),
  transformOrigin: '50% 50%',
  preTransformRotate2d: '0deg',
  transitionProperty: 'none',
  transitionDuration: '0s',
  transitionDelay: '0s',
  transitionTimingFunction: 'ease',
}

/** aligns maps each alignment to its horizontal and vertical style values. */
const aligns: Record<Align, [string, string]> = {
  [Align.START]: ['left', 'top'],
  [Align.CENTER]: ['center', 'center'],
  [Align.END]: ['right', 'bottom'],
}

/**
 * faces maps each typeface to the game's font stack, as its base styles name
 * them: Retail Demo for text, VALVEPulp for the clock and titles, Reaver for
 * menus.
 */
const faces: Partial<Record<Face, string>> = {
  [Face.BODY]: '"Retail Demo", "Noto Sans", sans-serif',
  [Face.BLOCK]: 'VALVEPulp, "Noto Sans", sans-serif',
  [Face.SERIF]: 'Reaver, serif',
}

/**
 * textShadow is a soft drop under the glyphs rather than a halo that thickens
 * them, so text reads over a bright sky.
 */
const textShadow = '0px 1px 3px 1 #000000d0'

/** flows maps each flow to the game's flow-children value. */
const flows: Partial<Record<Flow, string>> = {
  [Flow.DOWN]: 'down',
  [Flow.RIGHT]: 'right',
  [Flow.DOWN_WRAP]: 'down-wrap',
  [Flow.RIGHT_WRAP]: 'right-wrap',
}

/** overflows maps each overflow to the game's value for one direction. */
const overflows: Record<Overflow, string> = {
  [Overflow.DEFAULT]: 'squish',
  [Overflow.SQUISH]: 'squish',
  [Overflow.CLIP]: 'clip',
  [Overflow.SCROLL]: 'scroll',
  [Overflow.SHOW]: 'noclip',
}

/** weights maps each text weight to the game's font-weight value. */
const weights: Partial<Record<Weight, string>> = {
  [Weight.THIN]: 'thin',
  [Weight.LIGHT]: 'light',
  [Weight.NORMAL]: 'normal',
  [Weight.MEDIUM]: 'medium',
  [Weight.SEMI_BOLD]: 'semi-bold',
  [Weight.BOLD]: 'bold',
  [Weight.BLACK]: 'black',
}

/** textOverflows maps each text overflow to the game's value. */
const textOverflows: Partial<Record<TextOverflow, string>> = {
  [TextOverflow.ELLIPSIS]: 'ellipsis',
  [TextOverflow.SHRINK]: 'shrink',
  [TextOverflow.CLIP]: 'clip',
}

/** decorations maps each text decoration to the game's value. */
const decorations: Partial<Record<Decoration, string>> = {
  [Decoration.UNDERLINE]: 'underline',
  [Decoration.STRIKE]: 'line-through',
}

/** ends maps each linear gradient's direction to its start and end points. */
const ends: Partial<Record<GradientShape, string>> = {
  [GradientShape.DOWN]: '0% 0%, 0% 100%',
  [GradientShape.RIGHT]: '0% 0%, 100% 0%',
  [GradientShape.UP]: '0% 100%, 0% 0%',
  [GradientShape.LEFT]: '100% 0%, 0% 0%',
}

/** gradient writes a gradient, or its one color, or null for no colors. */
function gradient(value: Gradient): string | null {
  // Fewer than two stops make no gradient.
  const stops = value.stops ?? []
  if (stops.length < 2) {
    return stops[0] ? color(stops[0].color ?? 0) : null
  }

  // Write the shape's ends, then each stop.
  const shape = value.shape ?? GradientShape.DOWN
  const head =
    shape === GradientShape.RADIAL
      ? 'radial, 50% 50%, 0% 0%, 50% 50%'
      : `linear, ${ends[shape] ?? ends[GradientShape.DOWN]}`
  const colors = stops.map(
    (stop) =>
      `color-stop( ${clamp(stop.at ?? 0, 0, 1)}, ${color(stop.color ?? 0)} )`,
  )
  return `gradient( ${head}, ${colors.join(', ')} )`
}

/** boxShadow writes a box's shadow. */
function boxShadow(value: Shadow): string {
  const inset = value.inset ? 'inset ' : ''
  return `${inset}${color(value.color ?? 0)} ${finite(value.x)}px ${finite(value.y)}px ${clamp(value.blur ?? 0, 0, 200)}px ${finite(value.spread)}px`
}

/** textShadowOf writes a text shadow, at full strength unless spread strengthens it. */
function textShadowOf(value: Shadow): string {
  const strength = value.spread ? clamp(value.spread, 0, 10) : 1
  return `${finite(value.x)}px ${finite(value.y)}px ${clamp(value.blur ?? 0, 0, 200)}px ${strength} ${color(value.color ?? 0)}`
}

/**
 * transform writes a move, a scale and a turn, always all three, so a
 * transition between two transforms matches each part with its own.
 */
function transform(value: Transform): string {
  const scaleX = value.scaleX ?? 1
  const scaleY = value.scaleY ?? scaleX
  return `translate3d( ${finite(value.translateX)}px, ${finite(value.translateY)}px, 0px ) scale3d( ${finite(scaleX)}, ${finite(scaleY)}, 1 ) rotateZ( ${finite(value.rotate)}deg )`
}

/**
 * clipOf writes the part of a panel that draws: a box whose sides lie at
 * percents of the panel's size from its top or left edge, or a slice of a
 * circle about a point, through sweep degrees from start.
 */
function clipOf(value: Clip): string | null {
  switch (value.shape?.case) {
    case 'rect': {
      const edge = (inset: number | undefined) =>
        `${clamp(inset ?? 0, 0, 100)}%`
      const box = value.shape.value
      return `rect( ${edge(box.top)}, ${edge(box.right)}, ${edge(box.bottom)}, ${edge(box.left)} )`
    }
    case 'radial': {
      const slice = value.shape.value
      return `radial( ${finite(slice.centerX ?? 50)}% ${finite(slice.centerY ?? 50)}%, ${finite(slice.start)}deg, ${clamp(slice.sweep ?? 0, 0, 360)}deg )`
    }
    default:
      return null
  }
}

/**
 * flowAxes returns the axes a parent's flow lays its children along: the game
 * honours fill-parent-flow only along them.
 */
function flowAxes(flow: Flow | undefined): { width: boolean; height: boolean } {
  return {
    width: flow === Flow.RIGHT || flow === Flow.RIGHT_WRAP,
    height: flow === Flow.DOWN || flow === Flow.DOWN_WRAP,
  }
}

/**
 * length writes a length, or null for none. A fill takes its share of the
 * parent's flow when flowing is true, and the whole parent otherwise.
 */
function length(value: Length | undefined, flowing: boolean): string | null {
  switch (value?.value?.case) {
    case 'pixels':
      return `${finite(value.value.value)}px`
    case 'percent':
      return `${clamp(value.value.value, 0, 100)}%`
    case 'fitChildren':
      return 'fit-children'
    case 'fill':
      return flowing
        ? `fill-parent-flow(${clamp(value.value.value, 0, 100)})`
        : '100%'
    default:
      return null
  }
}

/** edges writes four distances, or null for none. */
function edges(value: Edges | undefined): string | null {
  if (!value) {
    return null
  }
  return `${finite(value.top)}px ${finite(value.right)}px ${finite(value.bottom)}px ${finite(value.left)}px`
}

/** color writes 0xRRGGBBAA as rgba(). */
function color(value: number): string {
  return `rgba(${(value >>> 24) & 255}, ${(value >>> 16) & 255}, ${(value >>> 8) & 255}, ${((value & 255) / 255).toFixed(3)})`
}
