// Style translates typed UI proto nodes, styles, regions and transitions into
// Panorama CSS properties and panel creation attributes.

import {
  Align,
  type Clip,
  type Curve,
  Decoration,
  Easing,
  type Edges,
  Face,
  Flow,
  type Gradient,
  GradientShape,
  HeroLook,
  Kind,
  type Length,
  type Node,
  Overflow,
  type Region,
  Scaling,
  type Shadow,
  type Style,
  TextOverflow,
  type Transform,
  type Transition,
  Weight,
} from '../../../../src/wasm/ui/ui.pb.js'
import { buttonRest } from './button.js'
import { clamp, finite, trackRange } from '../number.js'
import { rangeHandles, rangeLook } from '../input/range.js'

/** Control is the control an input draws, as its node names it. */
export type Control = NonNullable<NonNullable<Node['input']>['case']>

/**
 * Cycling is a cycle as the drawing runs it: key names the cycle the node
 * holds, style is its far end, seconds each way and count the swings there
 * and back, or zero to repeat.
 */
export interface Cycling {
  key: string
  style: Record<string, string>
  seconds: number
  count: number
}

/**
 * PanelSpec describes the stock panel a node needs: its input control if any,
 * its Panorama panel type, creation properties, and a serialized key that
 * changes whenever the panel must be recreated.
 */
export interface PanelSpec {
  control: Control | null
  type: string
  properties: Record<string, string> | undefined
  made: string
}

/**
 * NodeLook holds a node's resolved base style, its interactive and lifecycle
 * overlay layers, its active cycle, and how long its exit transition runs.
 */
export interface NodeLook {
  style: Record<string, string>
  hover: Record<string, string>
  enter: Record<string, string>
  exit: Record<string, string>
  cycle: Cycling | null
  exitSeconds: number
}

/**
 * entryLook is the game's own text box, which a text entry wears under its
 * mod's style. The stock styles that draw the box, and hide the placeholder
 * under typed text, reach no panel the drawing makes, so a bare entry would
 * show only small unboxed text.
 */
export const entryLook: Record<string, string> = {
  width: '352px',
  height: '44px',
  padding: '8px 12px 8px 12px',
  backgroundColor: 'rgba(26, 26, 26, 0.900)',
  border: '2px solid rgba(198, 198, 198, 0.200)',
  borderRadius: '4px',
  color: 'rgba(255, 239, 215, 1.000)',
  fontSize: '18px',
  fontWeight: 'semi-bold',
  whiteSpace: 'nowrap',
  textOverflow: 'clip',
}

/** entryFocused brightens a text entry's border while it holds the keyboard. */
export const entryFocused: Record<string, string> = {
  border: '2px solid rgba(255, 239, 215, 0.700)',
}

/** entryDisabled dims a text entry that takes no edits. */
const entryDisabled: Record<string, string> = {
  backgroundColor: 'rgba(26, 26, 26, 0.500)',
  color: 'rgba(255, 239, 215, 0.500)',
}

/** panelTypes maps each kind of node to the stock panel that draws it. */
const panelTypes: Record<Kind, string> = {
  [Kind.PANEL]: 'Panel',
  [Kind.LABEL]: 'Label',
  [Kind.IMAGE]: 'Image',
  [Kind.BUTTON]: 'Button',
  [Kind.LAYOUT]: 'Panel',
  [Kind.ROUTE]: 'Panel',
  [Kind.HERO_IMAGE]: 'CitadelHeroImage',
  [Kind.INPUT]: 'Panel',
  [Kind.AVATAR]: 'CitadelAvatarImage',
  [Kind.MENU]: 'Panel',
  [Kind.MENU_CLOSE]: 'Button',
  [Kind.DOCUMENT_INPUT]: 'Panel',
  [Kind.DOCUMENT_OUTPUT]: 'Label',
  [Kind.LIST]: 'Panel',
}

/** controlTypes maps each input's control to the stock panel that draws it. */
const controlTypes: Record<Control, string> = {
  textEntry: 'TextEntry',
  slider: 'Slider',
  toggle: 'ToggleButton',
  dropdown: 'DropDown',
  range: 'Panel',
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

/**
 * resolveNode resolves a node's stock panel specification and its complete
 * style layers, transitions and cycle.
 */
export function resolveNode(
  kind: Kind,
  node: Node,
  id: string,
  region: Region | undefined,
  parentFlow: Flow | undefined,
): { spec: PanelSpec; look: NodeLook } {
  // Resolve the stock panel type and creation-only attributes.
  const control = kind === Kind.INPUT ? (node.input?.case ?? null) : null
  const type = control ? controlTypes[control] : (panelTypes[kind] ?? 'Panel')
  const properties = focusable(kind, node, madeWith(kind, node))
  const made = JSON.stringify([
    kind,
    properties,
    node.documentInput?.placeholder,
    node.input?.case === 'dropdown' ? node.input.value.options : null,
    node.input?.case === 'range' ? rangeHandles(node.input.value) : null,
  ])

  // Build the base style from control defaults, the node's own style and region.
  const style: Record<string, string> = {
    ...(type === 'Button' ? buttonRest : {}),
    ...(control === 'textEntry' ? entryLook : {}),
    ...(control === 'range' ? rangeLook : {}),
    ...(kind === Kind.DOCUMENT_INPUT
      ? { width: '360px', height: 'fit-children', flowChildren: 'down' }
      : {}),
    ...(kind === Kind.DOCUMENT_OUTPUT
      ? {
          ...entryLook,
          height: '130px',
          whiteSpace: 'normal',
          overflow: 'squish scroll',
        }
      : {}),
    ...(control === 'textEntry' && node.disabled ? entryDisabled : {}),
    ...styleOf(node.style, id === '', parentFlow),
    ...(region ? placed(region) : {}),
  }

  // Compute overlay layers, cycle and the transition covering them all.
  const hover = layerOf(node.hover, style, parentFlow)
  const enter = layerOf(node.enter, style, parentFlow)
  const exit = layerOf(node.exit, style, parentFlow)
  const cycle = cyclingOf(node, style, parentFlow)
  const transition = node.style?.transition ?? cycleTransition(cycle)
  Object.assign(
    style,
    transitionOf(transition, style, {
      ...hover,
      ...enter,
      ...exit,
      ...cycle?.style,
    }),
  )
  const exitSeconds = transition?.seconds
    ? clamp(transition.seconds + (transition.delay ?? 0), 0, 120)
    : 0

  return {
    spec: { control, type, properties, made },
    look: { style, hover, enter, exit, cycle, exitSeconds },
  }
}

/** placed returns the style properties that fill region, in screen percents. */
function placed(region: Region): Record<string, string> {
  const percent = (value: number | undefined) =>
    `${clamp((value ?? 0) * 100, 0, 100)}%`
  return {
    x: percent(region.left),
    y: percent(region.top),
    width: percent(region.width),
    height: percent(region.height),
  }
}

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
 * layerOf returns the properties of a style laid over style, such as the
 * hover's: those that differ from style and that style either sets or can
 * return from, since the layer lifts again without a new panel.
 */
export function layerOf(
  layer: Style | undefined,
  style: Record<string, string>,
  parentFlow: Flow | undefined,
): Record<string, string> {
  if (!layer) {
    return {}
  }
  return Object.fromEntries(
    Object.entries(styleOf(layer, false, parentFlow)).filter(
      ([name, value]) =>
        style[name] !== value && (name in style || name in rest),
    ),
  )
}

/**
 * cyclingOf returns the cycle a node runs, with its far end laid over style,
 * or null for none. A cycle swings at most twenty times a second.
 */
function cyclingOf(
  node: Node,
  style: Record<string, string>,
  parentFlow: Flow | undefined,
): Cycling | null {
  const cycle = node.cycle
  const far = layerOf(cycle?.style, style, parentFlow)
  if (!cycle || Object.keys(far).length === 0) {
    return null
  }
  return {
    key: JSON.stringify(cycle),
    style: far,
    seconds: clamp(cycle.seconds ?? 0, 0.05, 60),
    count: Math.trunc(clamp(cycle.count ?? 0, 0, 1000)),
  }
}

/** cycleTransition eases a cycle each way when its node sets no transition. */
function cycleTransition(cycle: Cycling | null): Transition | undefined {
  return cycle
    ? { seconds: cycle.seconds, easing: Easing.EASE_IN_OUT }
    : undefined
}

/**
 * transitionOf returns the properties that animate the changes between style
 * and the layers over it: every property any of them writes that the game
 * animates.
 */
function transitionOf(
  transition: Transition | undefined,
  style: Record<string, string>,
  layers: Record<string, string>,
): Record<string, string> {
  // An element without a duration does not animate.
  if (!transition?.seconds) {
    return {}
  }

  // Animate each property style or a layer writes that the game can animate.
  const names = [...new Set([...Object.keys(style), ...Object.keys(layers)])]
    .filter((name) => animated.has(name))
    .map((name) => name.replace(/[A-Z]/g, (cap) => `-${cap.toLowerCase()}`))
  if (names.length === 0) {
    return {}
  }
  return {
    transitionProperty: names.join(', '),
    transitionDuration: `${clamp(transition.seconds, 0, 60)}s`,
    transitionDelay: `${clamp(transition.delay ?? 0, 0, 60)}s`,
    transitionTimingFunction: transition.curve
      ? curveOf(transition.curve)
      : easings[transition.easing ?? Easing.EASE_OUT],
  }
}

/**
 * curveOf writes a cubic Bezier timing function. Its control points' times
 * stay within the transition, as the game requires; their progress may
 * overshoot it, to spring past the end and settle back.
 */
function curveOf(curve: Curve): string {
  const time = (value: number | undefined) => clamp(value ?? 0, 0, 1)
  const progress = (value: number | undefined) => clamp(value ?? 0, -10, 10)
  return `cubic-bezier( ${time(curve.x1)}, ${progress(curve.y1)}, ${time(curve.x2)}, ${progress(curve.y2)} )`
}

/** animated holds the style properties the game animates in a transition. */
const animated = new Set([
  'width',
  'height',
  'x',
  'y',
  'margin',
  'padding',
  'backgroundColor',
  'boxShadow',
  'color',
  'fontSize',
  'borderRadius',
  'opacity',
  'letterSpacing',
  'textShadow',
  'border',
  'washColor',
  'saturation',
  'brightness',
  'contrast',
  'blur',
  'transform',
  'transformOrigin',
  'preTransformRotate2d',
])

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

/** easings maps each easing to the game's timing function. */
const easings: Record<Easing, string> = {
  [Easing.EASE_OUT]: 'ease-out',
  [Easing.EASE_IN]: 'ease-in',
  [Easing.EASE_IN_OUT]: 'ease-in-out',
  [Easing.LINEAR]: 'linear',
}

/** scalings maps each way to fit a picture to the game's scaling value. */
const scalings: Partial<Record<Scaling, string>> = {
  [Scaling.FIT]: 'stretch-to-fit-preserve-aspect',
  [Scaling.COVER]: 'stretch-to-cover-preserve-aspect',
  [Scaling.STRETCH]: 'stretch',
  [Scaling.FIT_WIDTH]: 'stretch-to-fit-x-preserve-aspect',
  [Scaling.FIT_HEIGHT]: 'stretch-to-fit-y-preserve-aspect',
  [Scaling.NONE]: 'none',
}

/** looks maps each picture of a hero to the game's hero image style. */
const looks: Record<HeroLook, string> = {
  [HeroLook.SMALL]: 'small',
  [HeroLook.CARD]: 'hero_card',
  [HeroLook.ICON]: 'icon',
  [HeroLook.VERTICAL]: 'vertical',
  [HeroLook.TOP_BAR]: 'top_bar',
  [HeroLook.MINIMAP]: 'minimap_icon',
}

/**
 * madeWith returns the properties a node's panel is made with, which the game
 * reads only then: an image's scaling, a hero image's hero, picture and
 * scaling, an avatar's account, and an input's bounds and label. Other panels
 * take none.
 */
function madeWith(kind: Kind, node: Node): Record<string, string> | undefined {
  const scaling = node.scaling ? scalings[node.scaling] : undefined
  switch (kind) {
    case Kind.HERO_IMAGE:
      return {
        heroid: String(Math.trunc(finite(node.hero))),
        heroimagestyle: looks[node.heroLook ?? HeroLook.SMALL] ?? 'small',
        scaling: scaling ?? 'stretch-to-fit-preserve-aspect',
      }
    case Kind.AVATAR:
      // A Steam account's id is the low 32 bits of its Steam id.
      return { accountid: String((node.steamId ?? 0n) & 0xffffffffn) }
    case Kind.DOCUMENT_OUTPUT:
      return { allowtextselection: 'true', html: 'false' }
    case Kind.INPUT:
      return controlMadeWith(node)
    default:
      return kind === Kind.IMAGE && scaling ? { scaling } : undefined
  }
}

/**
 * focusable adds a control's place in the navigation order to the
 * properties its panel is made with, since the game reads it only then.
 */
function focusable(
  kind: Kind,
  node: Node,
  made: Record<string, string> | undefined,
): Record<string, string> | undefined {
  const control = kind === Kind.BUTTON || kind === Kind.INPUT
  if (!control || !node.focusOrder) return made
  return { ...made, acceptsfocus: 'true', tabindex: String(node.focusOrder) }
}

/**
 * controlMadeWith returns the properties an input's panel is made with: an
 * entry's limit and placeholder, a slider's range and step, and a toggle's
 * label.
 */
function controlMadeWith(node: Node): Record<string, string> | undefined {
  switch (node.input?.case) {
    case 'textEntry': {
      const entry = node.input.value
      const made: Record<string, string> = {
        maxchars: String(entry.maxLength || 100),
      }
      if (entry.placeholder) {
        made.placeholder = entry.placeholder
      }
      return made
    }
    case 'slider': {
      // Native sliders keep a normalized value. Convert both directions at
      // the renderer boundary rather than relying on creation attributes.
      const slider = node.input.value
      const [min, max] = trackRange(slider)
      return {
        class: 'HorizontalSlider',
        direction: 'horizontal',
        min: '0',
        max: '1',
        increment: String(Math.max(0, finite(slider.step)) / (max - min)),
      }
    }
    case 'toggle':
      return { text: node.text ?? '' }
    default:
      return undefined
  }
}

/** soundOf returns a sound event's name, or nothing for a name the game cannot hold. */
export function soundOf(sound: string | undefined): string {
  return sound && /^[\w.-]{1,128}$/.test(sound) ? sound : ''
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
