// One row for each Panorama style property a mod can set: the schema fields it
// reads, how to write it, the value it rests at and whether the game eases it.
// The compiler checks the table: a row sees only the fields it lists, and a
// field of Style that no row reads is a type error.

import {
  Align,
  type Clip,
  Decoration,
  Easing,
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
  type Transition,
  Weight,
} from '../../src/wasm/ui/ui.pb.js'

/** Styles holds the value of each Panorama style property, by its script name. */
export type Styles = Record<string, string>

/** Place is where a node sits, which decides what its size means. */
export interface Place {
  /** root is true for a mod's root, which fills the screen by default. */
  readonly root?: boolean
  /** flow is how the node's parent lays its children out. */
  readonly flow?: Flow
}

/** Row is how one property is read from the fields F of a Style. */
interface Row<F extends keyof Style> {
  readonly write: (
    style: Pick<Style, F>,
    place: Place,
  ) => string | null | undefined
  /**
   * rest is the value a stock panel holds before any style is written. A
   * property without one, such as a font, cannot be taken back, so a node
   * that drops it gets a new panel.
   */
  readonly rest?: string
  /** eases is true for a property the game animates in a transition. */
  readonly eases?: boolean
}

/** row makes a property's row, which sees only the fields it lists. */
function row<F extends keyof Style>(
  _fields: readonly F[],
  write: Row<F>['write'],
  facts: Pick<Row<F>, 'rest' | 'eases'> = {},
): Row<F> {
  return { write, ...facts }
}

/** finite returns value, or zero when it is unset or not a finite number. */
export function finite(value: number | undefined): number {
  return value !== undefined && Number.isFinite(value) ? value : 0
}

/** clamp keeps value within [low, high]. */
export function clamp(value: number, low: number, high: number): number {
  return Math.min(high, Math.max(low, finite(value)))
}

/** px writes a distance, or null for none. */
const px = (value: number | undefined) => (value ? `${finite(value)}px` : null)

/** ratio writes a number within [0, most], or null when it is unset. */
const ratio = (value: number | undefined, most: number) =>
  value === undefined ? null : String(clamp(value, 0, most))

/** aligns maps each alignment to its horizontal and vertical value. */
const aligns: Record<Align, readonly [string, string]> = {
  [Align.START]: ['left', 'top'],
  [Align.CENTER]: ['center', 'center'],
  [Align.END]: ['right', 'bottom'],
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
 * softShadow is a soft drop under the glyphs rather than a halo that thickens
 * them, so text reads over a bright sky.
 */
const softShadow = '0px 1px 3px 1 #000000d0'

/** rows holds every property in the order the renderer writes them. */
const rows = {
  width: row(
    ['width'],
    ({ width }, { root, flow }) =>
      length(width, flow === Flow.RIGHT || flow === Flow.RIGHT_WRAP) ??
      (root ? '100%' : null),
    { rest: 'fit-children', eases: true },
  ),
  height: row(
    ['height'],
    ({ height }, { root, flow }) =>
      length(height, flow === Flow.DOWN || flow === Flow.DOWN_WRAP) ??
      (root ? '100%' : null),
    { rest: 'fit-children', eases: true },
  ),
  minWidth: row(['minWidth'], ({ minWidth }) => length(minWidth)),
  maxWidth: row(['maxWidth'], ({ maxWidth }) => length(maxWidth)),
  minHeight: row(['minHeight'], ({ minHeight }) => length(minHeight)),
  maxHeight: row(['maxHeight'], ({ maxHeight }) => length(maxHeight)),
  flowChildren: row(['flow'], ({ flow }) => (flow && flows[flow]) || null, {
    rest: 'none',
  }),
  horizontalAlign: row(
    ['horizontalAlign'],
    ({ horizontalAlign: to }) => (to ? aligns[to][0] : null),
    { rest: 'left' },
  ),
  verticalAlign: row(
    ['verticalAlign'],
    ({ verticalAlign: to }) => (to ? aligns[to][1] : null),
    { rest: 'top' },
  ),
  x: row(['x'], ({ x }) => length(x), { rest: '0px', eases: true }),
  y: row(['y'], ({ y }) => length(y), { rest: '0px', eases: true }),
  zIndex: row(
    ['zIndex'],
    ({ zIndex }) => (zIndex ? String(Math.trunc(finite(zIndex))) : null),
    { rest: '0' },
  ),
  overflow: row(
    ['overflowX', 'overflowY'],
    ({ overflowX: x, overflowY: y }) =>
      x || y
        ? `${overflows[x ?? Overflow.DEFAULT]} ${overflows[y ?? Overflow.DEFAULT]}`
        : null,
    { rest: 'squish squish' },
  ),
  margin: row(['margin'], ({ margin }) => edges(margin), {
    rest: '0px 0px 0px 0px',
    eases: true,
  }),
  padding: row(['padding'], ({ padding }) => edges(padding), {
    rest: '0px 0px 0px 0px',
    eases: true,
  }),
  backgroundColor: row(
    ['gradient', 'background'],
    ({ gradient: ramp, background }) =>
      ramp ? gradient(ramp) : background ? color(background) : null,
    { rest: 'none', eases: true },
  ),
  boxShadow: row(
    ['boxShadow'],
    ({ boxShadow }) => boxShadow && boxShadowOf(boxShadow),
    { rest: 'none', eases: true },
  ),
  color: row(['color'], ({ color: ink }) => (ink ? color(ink) : null), {
    eases: true,
  }),
  fontSize: row(['fontSize'], ({ fontSize }) => px(fontSize), { eases: true }),
  fontWeight: row(['weight', 'bold'], ({ weight, bold }) =>
    weight ? (weights[weight] ?? null) : bold ? 'bold' : null,
  ),
  fontStyle: row(['italic'], ({ italic }) => (italic ? 'italic' : null), {
    rest: 'normal',
  }),
  lineHeight: row(['lineHeight'], ({ lineHeight }) => px(lineHeight)),
  whiteSpace: row(['noWrap'], ({ noWrap }) => (noWrap ? 'nowrap' : null), {
    rest: 'normal',
  }),
  textOverflow: row(
    ['textOverflow'],
    ({ textOverflow }) => (textOverflow && textOverflows[textOverflow]) || null,
  ),
  textDecoration: row(
    ['decoration'],
    ({ decoration }) => (decoration && decorations[decoration]) || null,
    { rest: 'none' },
  ),
  textAlign: row(
    ['textAlign'],
    ({ textAlign: to }) => (to ? aligns[to][0] : null),
    { rest: 'left' },
  ),
  borderRadius: row(['borderRadius'], ({ borderRadius }) => px(borderRadius), {
    rest: '0px',
    eases: true,
  }),
  opacity: row(['opacity'], ({ opacity }) => ratio(opacity, 1), {
    rest: '1',
    eases: true,
  }),
  fontFamily: row(['face'], ({ face }) => (face && faces[face]) || null),
  textTransform: row(
    ['uppercase'],
    ({ uppercase }) => (uppercase ? 'uppercase' : null),
    { rest: 'none' },
  ),
  letterSpacing: row(
    ['letterSpacing'],
    ({ letterSpacing }) => px(letterSpacing),
    { rest: '0px', eases: true },
  ),
  textShadow: row(
    ['textShadow', 'shadow'],
    ({ textShadow, shadow }) =>
      textShadow ? textShadowOf(textShadow) : shadow ? softShadow : null,
    { rest: 'none', eases: true },
  ),
  border: row(
    ['borderWidth', 'borderColor'],
    ({ borderWidth, borderColor }) =>
      borderWidth && borderColor
        ? `${finite(borderWidth)}px solid ${color(borderColor)}`
        : null,
    { rest: '0px none', eases: true },
  ),
  washColor: row(['tint'], ({ tint }) => (tint ? color(tint) : null), {
    rest: 'none',
    eases: true,
  }),
  saturation: row(['saturation'], ({ saturation }) => ratio(saturation, 10), {
    rest: '1',
    eases: true,
  }),
  brightness: row(['brightness'], ({ brightness }) => ratio(brightness, 10), {
    rest: '1',
    eases: true,
  }),
  contrast: row(['contrast'], ({ contrast }) => ratio(contrast, 10), {
    rest: '1',
    eases: true,
  }),
  blur: row(
    ['blur'],
    ({ blur }) => (blur ? `gaussian(${clamp(blur, 0, 100)}px)` : null),
    { rest: 'gaussian(0px)', eases: true },
  ),
  // A transform rests at the identity in the form styles write, so the game
  // eases a transform back to rest as it eases between two.
  transform: row(
    ['transform'],
    ({ transform }) => transform && transformOf(transform),
    { rest: transformOf({}), eases: true },
  ),
  transformOrigin: row(
    ['transform'],
    ({ transform }) =>
      transform?.originX === undefined && transform?.originY === undefined
        ? null
        : `${finite(transform.originX ?? 50)}% ${finite(transform.originY ?? 50)}%`,
    { rest: '50% 50%', eases: true },
  ),
  preTransformRotate2d: row(
    ['turn'],
    ({ turn }) => (turn === undefined ? null : `${finite(turn)}deg`),
    { rest: '0deg', eases: true },
  ),
  clip: row(['clip'], ({ clip }) => (clip ? clipOf(clip) : null)),
}

/** timings rests the four properties a Transition writes. */
const timings = {
  transitionProperty: 'none',
  transitionDuration: '0s',
  transitionDelay: '0s',
  transitionTimingFunction: 'ease',
}

/** Prop is every Panorama style property a mod's style can write. */
export type Prop = keyof typeof rows | keyof typeof timings

/** Read is every field of Style that some row reads. */
type Read = {
  [P in keyof typeof rows]: (typeof rows)[P] extends Row<infer F> ? F : never
}[keyof typeof rows]

/**
 * Unread is every field no row reads. Style.transition is exempt: it is not a
 * property of its own, and transitionOf builds four from it.
 */
type Unread = Exclude<keyof Style, Read | 'transition'>

/** everyFieldRead fails to compile while Unread names a field. */
const everyFieldRead: [Unread] extends [never] ? true : Unread = true
void everyFieldRead

/** table is rows by any name, as a panel's written styles look them up. */
const table: Partial<Record<string, Row<keyof Style>>> = rows

/** resting is timings by any name. */
const resting: Partial<Styles> = timings

/** restOf returns the value name rests at, or undefined for one that has none. */
export function restOf(name: string): string | undefined {
  return table[name]?.rest ?? resting[name]
}

/** styleOf returns the properties style sets on a node at place. */
export function styleOf(style: Style | undefined, place: Place = {}): Styles {
  const styles: Styles = {}
  for (const [name, each] of Object.entries(table)) {
    const value = each?.write(style ?? {}, place)
    if (value) styles[name] = value
  }
  return styles
}

/**
 * overlayOf returns the properties of a style laid over base, such as the
 * hover's: those that differ from base and that base either sets or can
 * return from, since the layer lifts again without a new panel.
 */
export function overlayOf(
  style: Style | undefined,
  base: Styles,
  place: Place,
): Styles {
  if (!style) return {}
  return Object.fromEntries(
    Object.entries(styleOf(style, { flow: place.flow })).filter(
      ([name, value]) =>
        base[name] !== value && (name in base || restOf(name) !== undefined),
    ),
  )
}

/** easings maps each easing to the game's timing function. */
const easings: Record<Easing, string> = {
  [Easing.EASE_OUT]: 'ease-out',
  [Easing.EASE_IN]: 'ease-in',
  [Easing.EASE_IN_OUT]: 'ease-in-out',
  [Easing.LINEAR]: 'linear',
}

/** transitionOf returns the properties that ease each of names the game eases. */
export function transitionOf(
  transition: Transition | undefined,
  names: Iterable<string>,
): Styles {
  // Nothing eases without a duration or a property the game animates.
  const eased = [...new Set(names)].filter((name) => table[name]?.eases)
  if (!transition?.seconds || eased.length === 0) return {}

  // A curve's points stay within the transition's time, as the game requires.
  // Their progress may overshoot, to spring past the end and settle back.
  const { seconds, delay, easing, curve } = transition
  const time = (value: number | undefined) => clamp(value ?? 0, 0, 1)
  const progress = (value: number | undefined) => clamp(value ?? 0, -10, 10)
  return {
    transitionProperty: eased.map(kebab).join(', '),
    transitionDuration: `${clamp(seconds, 0, 60)}s`,
    transitionDelay: `${clamp(delay ?? 0, 0, 60)}s`,
    transitionTimingFunction: curve
      ? `cubic-bezier( ${time(curve.x1)}, ${progress(curve.y1)}, ${time(curve.x2)}, ${progress(curve.y2)} )`
      : easings[easing ?? Easing.EASE_OUT],
  }
}

/** kebab returns a style property's name as a style sheet writes it. */
export function kebab(name: string): string {
  return name.replace(/[A-Z]/g, (letter) => `-${letter.toLowerCase()}`)
}

/** color writes 0xRRGGBBAA as rgba(). */
function color(value: number): string {
  return `rgba(${(value >>> 24) & 255}, ${(value >>> 16) & 255}, ${(value >>> 8) & 255}, ${((value & 255) / 255).toFixed(3)})`
}

/**
 * length writes a length, or null for none. A fill takes its share of the
 * parent's flow when flowing is true, and the whole parent otherwise.
 */
function length(value: Length | undefined, flowing = false): string | null {
  const size = value?.value
  switch (size?.case) {
    case 'pixels':
      return `${finite(size.value)}px`
    case 'percent':
      return `${clamp(size.value, 0, 100)}%`
    case 'fitChildren':
      return 'fit-children'
    case 'fill':
      return flowing ? `fill-parent-flow(${clamp(size.value, 0, 100)})` : '100%'
    default:
      return null
  }
}

/** edges writes four distances, or null for none. */
function edges(value: Edges | undefined): string | null {
  return value
    ? [value.top, value.right, value.bottom, value.left]
        .map((side) => `${finite(side)}px`)
        .join(' ')
    : null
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
  if (stops.length < 2) return stops[0] ? color(stops[0].color ?? 0) : null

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

/** boxShadowOf writes a box's shadow. */
function boxShadowOf(value: Shadow): string {
  return `${value.inset ? 'inset ' : ''}${color(value.color ?? 0)} ${finite(value.x)}px ${finite(value.y)}px ${clamp(value.blur ?? 0, 0, 200)}px ${finite(value.spread)}px`
}

/** textShadowOf writes a text shadow, at full strength unless spread strengthens it. */
function textShadowOf(value: Shadow): string {
  const strength = value.spread ? clamp(value.spread, 0, 10) : 1
  return `${finite(value.x)}px ${finite(value.y)}px ${clamp(value.blur ?? 0, 0, 200)}px ${strength} ${color(value.color ?? 0)}`
}

/**
 * transformOf writes a move, a scale and a turn, always all three, so a
 * transition between two transforms matches each part with its own.
 */
function transformOf(value: Transform): string {
  const scaleX = value.scaleX ?? 1
  const scaleY = value.scaleY ?? scaleX
  return `translate3d( ${finite(value.translateX)}px, ${finite(value.translateY)}px, 0px ) scale3d( ${finite(scaleX)}, ${finite(scaleY)}, 1 ) rotateZ( ${finite(value.rotate)}deg )`
}

/**
 * clipOf writes the part of a panel that draws: a box whose sides lie at
 * percents of the panel's size from its top or left edge, or a slice of a
 * circle about a point, through sweep degrees from start.
 */
function clipOf({ shape }: Clip): string | null {
  switch (shape?.case) {
    case 'rect': {
      const { top, right, bottom, left } = shape.value
      const sides = [top, right, bottom, left]
      return `rect( ${sides.map((side) => `${clamp(side ?? 0, 0, 100)}%`).join(', ')} )`
    }
    case 'radial': {
      const { centerX, centerY, start, sweep } = shape.value
      return `radial( ${finite(centerX ?? 50)}% ${finite(centerY ?? 50)}%, ${finite(start)}deg, ${clamp(sweep ?? 0, 0, 360)}deg )`
    }
    default:
      return null
  }
}
