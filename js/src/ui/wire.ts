import {
  Align,
  type Clip as WireClip,
  type Clock as WireClock,
  ClockFormat,
  type Cycle as WireCycle,
  Decoration,
  Easing,
  Face,
  Flow,
  GameAction as WireGameAction,
  GradientShape,
  HeroLook,
  HudPart as WireHudPart,
  Overflow as WireOverflow,
  Scaling as WireScaling,
  TextOverflow,
  type Edges as WireEdges,
  type Node,
  type Gradient as WireGradient,
  type Length as WireLength,
  type Shadow as WireShadow,
  type Style as WireStyle,
  type Transform as WireTransform,
  type Transition as WireTransition,
  Weight,
} from '../../../src/wasm/ui/ui.pb.js'
import type { GameAction } from '../host.gen.js'
import type {
  Child,
  Clock,
  Cycle,
  Props,
  Scaling,
  UiElement,
} from './element-types.js'
import type {
  Clip,
  Edges,
  Gradient,
  Length,
  Overflow,
  Shadow,
  Style,
  Transition,
} from './style-types.js'

/** clock encodes a label's clock. */
export function clock(value: Clock | undefined): WireClock | undefined {
  if (!value) {
    return undefined
  }
  return {
    seconds: value.seconds,
    up: value.up,
    paused: value.paused,
    format: value.format === undefined ? undefined : clockFormats[value.format],
    run: value.run,
  }
}

/** clockFormats maps each clock format to its wire value. */
const clockFormats = {
  minutes: ClockFormat.MINUTES,
  seconds: ClockFormat.SECONDS,
  tenths: ClockFormat.TENTHS,
}

/** clip encodes a clip: a box when rect is set, otherwise a slice. */
function clip(value: Clip | undefined): WireClip | undefined {
  if (!value) {
    return undefined
  }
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

/** variables encodes a localized label's variables as text. */
export function variables(
  value: Readonly<Record<string, string | number>> | undefined,
): Record<string, string> | undefined {
  if (!value) {
    return undefined
  }
  const encoded: Record<string, string> = {}
  for (const [name, filled] of Object.entries(value)) {
    encoded[name] = String(filled)
  }
  return encoded
}

/** cycle encodes a cycle. */
export function cycle(value: Cycle | undefined): WireCycle | undefined {
  if (!value) {
    return undefined
  }
  return {
    style: wireStyle(value.style),
    seconds: value.seconds,
    count: value.count,
  }
}

/** aligns maps each alignment to its wire value. */
const aligns = {
  left: Align.START,
  top: Align.START,
  center: Align.CENTER,
  right: Align.END,
  bottom: Align.END,
} as const

/** align encodes an alignment. */
function align(value: keyof typeof aligns | undefined): Align | undefined {
  return value === undefined ? undefined : aligns[value]
}

/** gameActions maps each game action to its wire value. */
export const gameActions: Record<GameAction, WireGameAction> = {
  scoreboard: WireGameAction.SCOREBOARD,
  extraInfo: WireGameAction.EXTRA_INFO,
}

/** hudParts maps each part of the game's HUD to its wire value. */
export const hudParts = {
  levelUp: WireHudPart.LEVEL_UP,
  ownHealth: WireHudPart.OWN_HEALTH,
  topBar: WireHudPart.TOP_BAR,
  ammo: WireHudPart.AMMO,
  souls: WireHudPart.SOULS,
  minimap: WireHudPart.MINIMAP,
  abilities: WireHudPart.ABILITIES,
  status: WireHudPart.STATUS,
  stats: WireHudPart.STATS,
  heroPicker: WireHudPart.HERO_PICKER,
  brokerCountdown: WireHudPart.BROKER_COUNTDOWN,
  minimapPlayers: WireHudPart.MINIMAP_PLAYERS,
  inventory: WireHudPart.INVENTORY,
  crosshair: WireHudPart.CROSSHAIR,
  castFailed: WireHudPart.CAST_FAILED,
  eventIndicators: WireHudPart.EVENT_INDICATORS,
  statusIndicators: WireHudPart.STATUS_INDICATORS,
  killFeed: WireHudPart.KILL_FEED,
  objectives: WireHudPart.OBJECTIVES,
  hints: WireHudPart.HINTS,
  offscreenAttackers: WireHudPart.OFFSCREEN_ATTACKERS,
  damagedTarget: WireHudPart.DAMAGED_TARGET,
  damageReport: WireHudPart.DAMAGE_REPORT,
  testingTools: WireHudPart.TESTING_TOOLS,
  playtestNotice: WireHudPart.PLAYTEST_NOTICE,
  shopPrompt: WireHudPart.SHOP_PROMPT,
  unitMarkers: WireHudPart.UNIT_MARKERS,
  flexSlotNotice: WireHudPart.FLEX_SLOT_NOTICE,
  abilityReminders: WireHudPart.ABILITY_REMINDERS,
  quickbuy: WireHudPart.QUICKBUY,
  all: WireHudPart.ALL,
} as const

/** faces maps each typeface to its wire value. */
const faces = {
  body: Face.BODY,
  block: Face.BLOCK,
  serif: Face.SERIF,
} as const

/** looks maps each picture of a hero to its wire value. */
export const looks = {
  small: HeroLook.SMALL,
  card: HeroLook.CARD,
  icon: HeroLook.ICON,
  vertical: HeroLook.VERTICAL,
  topBar: HeroLook.TOP_BAR,
  minimap: HeroLook.MINIMAP,
} as const

/** scalings maps each way to fit a picture to its wire value. */
const scalings = {
  fit: WireScaling.FIT,
  cover: WireScaling.COVER,
  stretch: WireScaling.STRETCH,
  fitWidth: WireScaling.FIT_WIDTH,
  fitHeight: WireScaling.FIT_HEIGHT,
  none: WireScaling.NONE,
} as const

/** scaling encodes a way to fit a picture. */
export function scaling(value: Scaling | undefined): WireScaling | undefined {
  return value === undefined ? undefined : scalings[value]
}

/** flows maps each flow to its wire value. */
const flows = {
  down: Flow.DOWN,
  right: Flow.RIGHT,
  downWrap: Flow.DOWN_WRAP,
  rightWrap: Flow.RIGHT_WRAP,
} as const

/** overflows maps each overflow to its wire value. */
const overflows = {
  squish: WireOverflow.SQUISH,
  clip: WireOverflow.CLIP,
  scroll: WireOverflow.SCROLL,
  show: WireOverflow.SHOW,
} as const

/** overflow encodes an overflow. */
function overflow(value: Overflow | undefined): WireOverflow | undefined {
  return value === undefined ? undefined : overflows[value]
}

/** shapes maps each gradient shape to its wire value. */
const shapes = {
  down: GradientShape.DOWN,
  right: GradientShape.RIGHT,
  up: GradientShape.UP,
  left: GradientShape.LEFT,
  radial: GradientShape.RADIAL,
} as const

/** weights maps each text weight to its wire value. */
const weights = {
  thin: Weight.THIN,
  light: Weight.LIGHT,
  normal: Weight.NORMAL,
  medium: Weight.MEDIUM,
  semiBold: Weight.SEMI_BOLD,
  bold: Weight.BOLD,
  black: Weight.BLACK,
} as const

/** textOverflows maps each text overflow to its wire value. */
const textOverflows = {
  ellipsis: TextOverflow.ELLIPSIS,
  shrink: TextOverflow.SHRINK,
  clip: TextOverflow.CLIP,
} as const

/** decorations maps each text decoration to its wire value. */
const decorations = {
  underline: Decoration.UNDERLINE,
  strike: Decoration.STRIKE,
} as const

/** easings maps each easing to its wire value. */
const easings = {
  out: Easing.EASE_OUT,
  in: Easing.EASE_IN,
  inOut: Easing.EASE_IN_OUT,
  linear: Easing.LINEAR,
} as const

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

/**
 * wireStyle encodes style with only the fields style sets. Its records hold
 * them in another order than denseStyle's, which the bytes sent do not show:
 * protobuf writes fields in number order, and the encodings the diff compares
 * come from one builder at a time.
 */
export function wireStyle(style: Style | undefined): WireStyle | undefined {
  // No style, or the dense form, needs no sparse record.
  if (!style) {
    return undefined
  }
  if (denseRecords) {
    return denseStyle(style)
  }
  const out: WireStyle = {}

  // Size the box.
  if (style.width !== undefined) out.width = length(style.width)
  if (style.height !== undefined) out.height = length(style.height)
  if (style.minWidth !== undefined) out.minWidth = length(style.minWidth)
  if (style.maxWidth !== undefined) out.maxWidth = length(style.maxWidth)
  if (style.minHeight !== undefined) out.minHeight = length(style.minHeight)
  if (style.maxHeight !== undefined) out.maxHeight = length(style.maxHeight)

  // Place it and its children.
  if (style.x !== undefined) out.x = length(style.x)
  if (style.y !== undefined) out.y = length(style.y)
  if (style.zIndex !== undefined) out.zIndex = style.zIndex
  if (style.flow !== undefined) out.flow = flows[style.flow]
  if (style.horizontalAlign !== undefined) {
    out.horizontalAlign = align(style.horizontalAlign)
  }
  if (style.verticalAlign !== undefined) {
    out.verticalAlign = align(style.verticalAlign)
  }
  if (style.margin !== undefined) out.margin = edges(style.margin)
  if (style.padding !== undefined) out.padding = edges(style.padding)

  // Clip and turn it.
  const overflowX = style.overflowX ?? style.overflow
  if (overflowX !== undefined) out.overflowX = overflow(overflowX)
  const overflowY = style.overflowY ?? style.overflow
  if (overflowY !== undefined) out.overflowY = overflow(overflowY)
  if (style.clip !== undefined) out.clip = clip(style.clip)
  if (style.turn !== undefined) out.turn = style.turn

  // Paint the box.
  if (style.background !== undefined) out.background = color(style.background)
  if (style.borderRadius !== undefined) out.borderRadius = style.borderRadius
  if (style.borderWidth !== undefined) out.borderWidth = style.borderWidth
  if (style.borderColor !== undefined) {
    out.borderColor = color(style.borderColor)
  }
  if (style.opacity !== undefined) out.opacity = style.opacity
  if (style.gradient !== undefined) out.gradient = gradient(style.gradient)
  if (style.boxShadow !== undefined) out.boxShadow = shadow(style.boxShadow)
  if (style.tint !== undefined) out.tint = color(style.tint)

  // Filter what it draws.
  if (style.saturation !== undefined) out.saturation = style.saturation
  if (style.brightness !== undefined) out.brightness = style.brightness
  if (style.contrast !== undefined) out.contrast = style.contrast
  if (style.blur !== undefined) out.blur = style.blur

  // Set the text's color, size and face.
  if (style.color !== undefined) out.color = color(style.color)
  if (style.fontSize !== undefined) out.fontSize = style.fontSize
  if (style.bold !== undefined) out.bold = style.bold
  if (style.textAlign !== undefined) out.textAlign = align(style.textAlign)
  if (style.face !== undefined) out.face = faces[style.face]
  if (style.uppercase !== undefined) out.uppercase = style.uppercase
  if (style.letterSpacing !== undefined) {
    out.letterSpacing = style.letterSpacing
  }
  if (style.shadow !== undefined) out.shadow = style.shadow

  // Set the text's weight, lines and marks.
  if (style.italic !== undefined) out.italic = style.italic
  if (style.weight !== undefined) out.weight = weights[style.weight]
  if (style.lineHeight !== undefined) out.lineHeight = style.lineHeight
  if (style.noWrap !== undefined) out.noWrap = style.noWrap
  if (style.textOverflow !== undefined) {
    out.textOverflow = textOverflows[style.textOverflow]
  }
  if (style.decoration !== undefined) {
    out.decoration = decorations[style.decoration]
  }
  if (style.textShadow !== undefined) out.textShadow = shadow(style.textShadow)

  // Move and animate it.
  const moved = transform(style)
  if (moved !== undefined) out.transform = moved
  if (style.transition !== undefined) {
    out.transition = transition(style.transition)
  }
  return out
}

/** denseStyle encodes style with every field present (useDenseUiRecords). */
function denseStyle(style: Style): WireStyle {
  return {
    width: length(style.width),
    height: length(style.height),
    flow: style.flow === undefined ? undefined : flows[style.flow],
    horizontalAlign: align(style.horizontalAlign),
    verticalAlign: align(style.verticalAlign),
    margin: edges(style.margin),
    padding: edges(style.padding),
    background: color(style.background),
    color: color(style.color),
    fontSize: style.fontSize,
    bold: style.bold,
    textAlign: align(style.textAlign),
    borderRadius: style.borderRadius,
    opacity: style.opacity,
    face: style.face === undefined ? undefined : faces[style.face],
    uppercase: style.uppercase,
    letterSpacing: style.letterSpacing,
    shadow: style.shadow,
    borderWidth: style.borderWidth,
    borderColor: color(style.borderColor),
    x: length(style.x),
    y: length(style.y),
    minWidth: length(style.minWidth),
    maxWidth: length(style.maxWidth),
    minHeight: length(style.minHeight),
    maxHeight: length(style.maxHeight),
    zIndex: style.zIndex,
    overflowX: overflow(style.overflowX ?? style.overflow),
    overflowY: overflow(style.overflowY ?? style.overflow),
    gradient: gradient(style.gradient),
    boxShadow: shadow(style.boxShadow),
    textShadow: shadow(style.textShadow),
    tint: color(style.tint),
    saturation: style.saturation,
    brightness: style.brightness,
    contrast: style.contrast,
    blur: style.blur,
    italic: style.italic,
    weight: style.weight === undefined ? undefined : weights[style.weight],
    lineHeight: style.lineHeight,
    noWrap: style.noWrap,
    textOverflow:
      style.textOverflow === undefined
        ? undefined
        : textOverflows[style.textOverflow],
    decoration:
      style.decoration === undefined
        ? undefined
        : decorations[style.decoration],
    transform: transform(style),
    turn: style.turn,
    clip: clip(style.clip),
    transition: transition(style.transition),
  }
}

/** gradient encodes a gradient, spacing colors without places evenly. */
function gradient(value: Gradient | undefined): WireGradient | undefined {
  if (!value) {
    return undefined
  }
  const last = Math.max(1, value.colors.length - 1)
  return {
    shape: value.shape === undefined ? undefined : shapes[value.shape],
    stops: value.colors.map((each, index) => ({
      at: value.at?.[index] ?? index / last,
      color: color(each),
    })),
  }
}

/** shadow encodes a shadow. */
function shadow(value: Shadow | undefined): WireShadow | undefined {
  if (!value) {
    return undefined
  }
  return {
    x: value.x,
    y: value.y,
    blur: value.blur,
    spread: value.spread,
    color: color(value.color),
    inset: value.inset,
  }
}

/** transform encodes a style's move, scale, turn and origin, or none. */
function transform(style: Style): WireTransform | undefined {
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

/** transition encodes a transition: seconds, or a Transition. */
function transition(
  value: number | Transition | undefined,
): WireTransition | undefined {
  if (value === undefined) {
    return undefined
  }
  if (typeof value === 'number') {
    return { seconds: value }
  }
  return {
    seconds: value.seconds,
    delay: value.delay,
    easing: value.easing === undefined ? undefined : easings[value.easing],
    curve: value.curve
      ? {
          x1: value.curve[0],
          y1: value.curve[1],
          x2: value.curve[2],
          y2: value.curve[3],
        }
      : undefined,
  }
}

/** length encodes a length. */
function length(value: Length | undefined): WireLength | undefined {
  // Convert each length form to its wire case.
  if (value === undefined) {
    return undefined
  }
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
function edges(value: Edges | undefined): WireEdges | undefined {
  if (value === undefined) {
    return undefined
  }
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

/** classes splits an element's class into its names, or undefined for none. */
export function classes(names: string | undefined): string[] | undefined {
  const list = (names ?? '').split(' ').filter((name) => name !== '')
  return list.length === 0 ? undefined : list
}

/** focus sets a control's place in the navigation and its initial focus. */
export function focus(node: Node, props: Props): void {
  if (props.focusOrder)
    node.focusOrder = Math.max(0, Math.trunc(props.focusOrder))
  if (props.initialFocus) node.initialFocus = true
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
