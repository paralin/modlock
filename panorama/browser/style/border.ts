// A panel's border, and the picture the game may draw in its place. The game
// takes the picture's widths from the border's, whatever border-image-width
// and border-image-outset say, and measures a percent of the panel, which CSS
// refuses for a border's own width.

import { imageUrl } from './image.js'
import { kebab } from './names.js'

/** sides are the sides of a border, in the order CSS lists them. */
const sides = ['Top', 'Right', 'Bottom', 'Left'] as const

/** widths holds each panel's border widths by side, by its element. */
const widths = new WeakMap<Element, Partial<Record<string, string>>>()

/** pictures holds the picture each panel's border has, as CSS, by its element. */
const pictures = new WeakMap<Element, string>()

/** border writes a panel's whole border or that of one side. */
export function border(
  element: HTMLElement,
  value: string,
  name: string,
): void {
  // Take a percent out of the border, which then takes no room of its own.
  const width = /(?:^|\s)([\d.]+(?:px|%)?)(?=\s|$)/.exec(value)?.[1] ?? ''
  const css = width.endsWith('%') ? value.replace(width, '0px') : value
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
 * stretch, and any widths after a slash.
 */
export function borderImage(element: HTMLElement, value: string): void {
  // Write the picture.
  const [, url = value, rest = ''] =
    /^\s*(url\((?:"[^"]*"|'[^']*'|[^)]*)\))([^/]*)/.exec(value) ?? []
  pictures.set(element, imageUrl(url))
  showPicture(element)

  // Cut it if the value says how.
  const slice = rest.replace(/\b(?:stretch|repeat|round|space)\b/g, '').trim()
  if (slice) borderImageSlice(element, slice)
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
  style.setProperty('border-image-source', (!hidden && picture) || 'none')
}

/** opaque reports whether a color, as a style holds it, hides what is under it. */
function opaque(color: string): boolean {
  return !!color && !/^(?:transparent|rgba|#(?:\w{4}|\w{8})$)/.test(color)
}

/**
 * borderImageSlice cuts the picture, whose lengths in pixels CSS writes without
 * a unit. The game leaves the picture whole for a number without one.
 */
export function borderImageSlice(element: HTMLElement, value: string): void {
  const bare = /(?:^|\s)[\d.]+(?=\s|$)/.test(value)
  const slice = bare ? '' : value.replace(/([\d.]+)px/g, '$1')
  element.style.setProperty('border-image-slice', slice)
}
