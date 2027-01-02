// A panel's border, and the picture the game may draw in its place. The game
// takes the picture's widths from the border's, whatever border-image-width
// and border-image-outset say, and measures a percent of the panel, which CSS
// refuses for a border's own width.

import { formatColor, matched, parseColor, unknown } from './color.js'
import { imageUrl } from './image.js'
import { kebab } from './names.js'

/** sides are the sides of a border, in the order CSS lists them. */
const sides = ['Top', 'Right', 'Bottom', 'Left'] as const

/** widths holds each panel's border widths by side, by its element. */
const widths = new WeakMap<Element, Partial<Record<string, string>>>()

/** pictures holds the picture each panel's border has, as CSS, by its element. */
const pictures = new WeakMap<Element, string>()

/** Slices is how each form of a border's picture cuts it, as CSS. */
interface Slices {
  /** short is what border-image says after the picture, and long the other. */
  short: string
  long: string
  /** last is the form written last, which wins if it says anything. */
  last: 'short' | 'long'
}

/** slices holds how each panel's border cuts its picture, by its element. */
const slices = new WeakMap<Element, Slices>()

/** border writes a panel's whole border or that of one side. */
export function border(
  element: HTMLElement,
  value: string,
  name: string,
): void {
  // Take a percent out of the border, which then takes no room of its own.
  const width = /(?:^|\s)([\d.]+(?:px|%)?)(?=\s|$)/.exec(value)?.[1] ?? ''
  let css = width.endsWith('%') ? value.replace(width, '0px') : value

  // A border that names no color has its room and shows nothing.
  if (/^\S+(?: solid| dashed)?$/.test(css) && width)
    css = `${css.split(' ')[0]} solid transparent`
  element.style.setProperty(kebab(name), value === '0px none' ? '' : css)

  // Give the picture the widths, a bare number in pixels.
  const own = widths.get(element) ?? {}
  widths.set(element, own)
  for (const side of sides)
    if (name === 'border' || name === `border${side}`)
      own[side] = width && !/[%x]$/.test(width) ? `${width}px` : width
  element.style.setProperty(
    'border-image-width',
    sides.map((side) => own[side] || '0px').join(' '),
  )
  showPicture(element)
}

/** borderColor writes the color of a panel's whole border. */
export function borderColor(element: HTMLElement, value: string): void {
  element.style.setProperty('border-color', value)
  showPicture(element)
}

/**
 * borderImage writes the picture a panel's border shows. After the picture the
 * value may cut it. The game ignores how it says the sides fill, which always
 * stretch, and takes the widths and the outset after a slash for the slice.
 */
export function borderImage(element: HTMLElement, value: string): void {
  // Write the picture.
  const [, url = value, rest = ''] =
    /^\s*(url\((?:"[^"]*"|'[^']*'|[^)]*)\))(.*)/s.exec(value) ?? []
  pictures.set(element, imageUrl(url))
  showPicture(element)

  // Cut it as the value says, or else as border-image-slice does.
  const parts = rest
    .replace(/\b(?:stretch|repeat|round|space)\b/g, '')
    .split('/')
    .map((part) => part.trim())
  const [first = ''] = parts
  const last = parts.filter((part) => part && !bare.test(part)).at(-1) ?? first
  cut(element, 'short', bare.test(first) ? first : last)
}

/**
 * showPicture shows a border's picture unless the border hides it. The game
 * paints the border's color over the picture, where CSS shows only the picture.
 */
function showPicture(element: HTMLElement): void {
  // Leave a border that never had a picture.
  const picture = pictures.get(element)
  if (picture === undefined) return

  // Hide the picture under a border that is opaque on every side.
  const { style } = element
  const hidden = [
    style.borderTopColor,
    style.borderRightColor,
    style.borderBottomColor,
    style.borderLeftColor,
  ].every(opaque)
  const source = (!hidden && picture) || 'none'
  style.setProperty('border-image-source', source)
  element.classList.toggle('pictured', source !== 'none')

  // Paint a border that lets the picture through over it, as an outline, which
  // has one width and one color all around.
  const own = widths.get(element) ?? {}
  const [width = ''] = sides.map((side) => own[side])
  const color = style.borderTopColor
  const over =
    source !== 'none' &&
    parseFloat(width) > 0 &&
    sides.every((side) => own[side] === width) &&
    color === style.borderLeftColor &&
    color === style.borderRightColor &&
    color === style.borderBottomColor &&
    !/^(?:|transparent)$/.test(color)
  const read = parseColor(color)
  const shown = read ? formatColor(matched(read, unknown)) : color
  style.outline = over ? `${width} solid ${shown}` : ''
  style.outlineOffset = over ? `-${width}` : ''
}

/** opaque reports whether a color, as a style holds it, hides what is under it. */
function opaque(color: string): boolean {
  return !!color && !/^(?:transparent|rgba|#(?:\w{4}|\w{8})$)/.test(color)
}

/** bare matches a slice with a number that has no unit. */
const bare = /(?:^|\s)[\d.]+(?=\s|$)/

/** borderImageSlice cuts the picture a panel's border shows. */
export function borderImageSlice(element: HTMLElement, value: string): void {
  cut(element, 'long', value)
}

/**
 * cut keeps how one form cuts a border's picture and writes the one that
 * counts. CSS writes a length in pixels without a unit, and the game leaves the
 * picture whole for a number without one.
 */
function cut(
  element: HTMLElement,
  form: 'short' | 'long',
  value: string,
): void {
  // Read the slice as CSS.
  const slice = bare.test(value) ? '' : value.replace(/([\d.]+)px/g, '$1')

  // Write it, or the other form's when this one says nothing.
  const own = slices.get(element) ?? { short: '', long: '', last: form }
  slices.set(element, own)
  own[form] = slice
  if (slice) own.last = form
  const other = own.last === 'short' ? own.long : own.short
  element.style.setProperty('border-image-slice', own[own.last] || other)
}
