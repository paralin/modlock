// How a mod styles its interface: the lengths, paints, motion and clips of a
// Style.

/**
 * Length is a size: pixels, a percentage of the parent, 'fit' to size to the
 * children, or 'fill' to share the space left in the parent's flow.
 */
export type Length = number | `${number}%` | 'fit' | 'fill'

/**
 * Edges are distances in pixels: one for every side, [vertical, horizontal],
 * or [top, right, bottom, left]. They are an array rather than a union of
 * tuples, which scriptc does not compile.
 */
export type Edges = number | readonly number[]

/**
 * Overflow decides what happens to children that do not fit: 'squish' shrinks
 * them, 'clip' cuts them off, 'scroll' lets the player scroll to them, and
 * 'show' draws them outside the element.
 */
export type Overflow = 'squish' | 'clip' | 'scroll' | 'show'

/**
 * Gradient blends colors across an element in place of its background. The
 * colors run down by default; at places each color from 0 to 1, spaced evenly
 * when unset.
 */
export interface Gradient {
  shape?: 'down' | 'right' | 'up' | 'left' | 'radial'
  colors: readonly string[]
  at?: readonly number[]
}

/**
 * Shadow is a soft shadow, offset by x and y and softened by blur, in pixels.
 * Spread grows a box's shadow in pixels, or strengthens a text shadow, where 0
 * draws it at full strength; inset draws a box's shadow inside its edge.
 */
export interface Shadow {
  x?: number
  y?: number
  blur?: number
  spread?: number
  color: string
  inset?: boolean
}

/**
 * Transition animates each change of an element's style, and the move to its
 * hover style and back, over seconds after delay. Easing is 'out' unless set.
 * Curve shapes the change in place of easing as a cubic Bezier curve's two
 * control points, [x1, y1, x2, y2], as CSS's cubic-bezier: each x is a share
 * of the time from 0 to 1, and a y outside 0 to 1 overshoots, such as
 * [0.75, 1.5, 0.95, 1.4] for a pop that springs past its end.
 */
export interface Transition {
  seconds: number
  delay?: number
  easing?: 'out' | 'in' | 'inOut' | 'linear'
  curve?: readonly number[]
}

/**
 * Clip draws only part of an element and its children. Rect is a box,
 * [top, right, bottom, left], each side a percent of the element's size from
 * its top or left edge, so [0, 50, 100, 0] is its left half. Without rect, the
 * clip is a slice of a circle about center, [x, y] percents of the element's
 * size and its middle unless set, through sweep degrees from start, as the
 * game draws a cooldown ring. A transition does not ease a clip; draw it
 * again to fill a ring over time.
 */
export interface Clip {
  rect?: readonly number[]
  center?: readonly number[]
  start?: number
  sweep?: number
}

/**
 * Style lays out and paints an element. Colors are '#rrggbb' or '#rrggbbaa'.
 * Options that take one or two numbers are an array rather than a union of
 * tuples, which scriptc does not compile.
 */
export interface Style {
  width?: Length
  height?: Length
  /** minWidth, maxWidth, minHeight and maxHeight bound the element's size. */
  minWidth?: Length
  maxWidth?: Length
  minHeight?: Length
  maxHeight?: Length
  /**
   * flow places the children in a column or a row, or in columns or rows that
   * wrap where one is full; unset stacks them.
   */
  flow?: 'down' | 'right' | 'downWrap' | 'rightWrap'
  /**
   * x and y place the element at an offset from its parent's top left corner,
   * in pixels or a percent of the parent, outside the parent's flow.
   */
  x?: number | `${number}%`
  y?: number | `${number}%`
  /** zIndex draws the element above its siblings with a lower index. */
  zIndex?: number
  /** overflow decides what children that do not fit do, across and down. */
  overflow?: Overflow
  /** overflowX and overflowY set overflow for one direction. */
  overflowX?: Overflow
  overflowY?: Overflow
  horizontalAlign?: 'left' | 'center' | 'right'
  verticalAlign?: 'top' | 'center' | 'bottom'
  margin?: Edges
  padding?: Edges
  background?: string
  color?: string
  fontSize?: number
  bold?: boolean
  textAlign?: 'left' | 'center' | 'right'
  borderRadius?: number
  /** opacity fades the element and its children, from 0 to 1. */
  opacity?: number
  /**
   * face is one of the game's typefaces: 'body' its text, 'block' the
   * capitals of its clock and titles, 'serif' its menus.
   */
  face?: 'body' | 'block' | 'serif'
  /** uppercase sets the text in capitals. */
  uppercase?: boolean
  /** letterSpacing widens the space between letters, in pixels. */
  letterSpacing?: number
  /** shadow draws a soft drop shadow under the text, to read over the world. */
  shadow?: boolean
  /** textShadow draws this shadow under the text in place of shadow's. */
  textShadow?: Shadow
  /**
   * borderWidth and borderColor draw a line around the element's edge; it
   * shows only when both are set.
   */
  borderWidth?: number
  borderColor?: string
  /** gradient fills the element in place of its background. */
  gradient?: Gradient
  /** boxShadow draws a shadow around or inside the element's box. */
  boxShadow?: Shadow
  /** tint washes the element and its children with a color, recoloring a white icon. */
  tint?: string
  /** saturation, brightness and contrast scale the colors; 1 leaves them. */
  saturation?: number
  brightness?: number
  contrast?: number
  /** blur blurs the element and its children by a radius in pixels. */
  blur?: number
  italic?: boolean
  /** weight sets the text's weight in place of bold. */
  weight?:
    | 'thin'
    | 'light'
    | 'normal'
    | 'medium'
    | 'semiBold'
    | 'bold'
    | 'black'
  /** lineHeight is the height of each line of text, in pixels. */
  lineHeight?: number
  /** noWrap keeps the text on one line. */
  noWrap?: boolean
  /**
   * textOverflow ends text that does not fit with an 'ellipsis', 'shrink's it
   * until it fits, or 'clip's it at the edge.
   */
  textOverflow?: 'ellipsis' | 'shrink' | 'clip'
  /** decoration draws a line under or through the text. */
  decoration?: 'underline' | 'strike'
  /** translate moves the element as drawn by [x, y] pixels. */
  translate?: readonly number[]
  /** scale scales the element as drawn: one factor, or [x, y]. */
  scale?: number | readonly number[]
  /** rotate turns the element clockwise, in degrees. */
  rotate?: number
  /**
   * turn turns the element clockwise, in degrees, before its other
   * transforms. A transition eases the angle itself, so a turn from 0 to 720
   * spins twice, where rotate eases the shortest way round.
   */
  turn?: number
  /** clip draws only part of the element and its children. */
  clip?: Clip
  /**
   * origin is the point the element scales and turns about, as [x, y]
   * percents of its size; unset is its center.
   */
  origin?: readonly number[]
  /**
   * transition animates each change of the style: seconds, or a Transition.
   * Animate transform, opacity and colors; size and placement animate too, but
   * move the element's neighbors each frame.
   */
  transition?: number | Transition
}
