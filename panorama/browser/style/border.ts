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
}

/** borderImage writes the picture a panel's border shows. */
export function borderImage(element: HTMLElement, value: string): void {
  element.style.setProperty('border-image-source', imageUrl(value) || 'none')
}

/**
 * borderImageSlice cuts the picture, whose lengths in pixels CSS writes without
 * a unit.
 */
export function borderImageSlice(element: HTMLElement, value: string): void {
  const slice = value.replace(/([\d.]+)px/g, '$1')
  element.style.setProperty('border-image-slice', slice)
}
