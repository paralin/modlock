// What the stand-in does to a panel's picture: its scaling, its color filters,
// the shape it is clipped to and the color it is washed with.

/** backgroundSize maps an image's Panorama scaling to a CSS background size. */
export function backgroundSize(scaling: string): string {
  switch (scaling) {
    case 'stretch-to-cover-preserve-aspect':
    case 'cover':
      return 'cover'
    case 'stretch':
      return '100% 100%'
    case 'stretch-to-fit-x-preserve-aspect':
      return '100% auto'
    case 'stretch-to-fit-y-preserve-aspect':
      return 'auto 100%'
    case 'none':
      return 'auto'
    default:
      return 'contain'
  }
}

/**
 * filters holds each element's Panorama color filters by property, since CSS
 * writes them all in one filter.
 */
const filters = new WeakMap<HTMLElement, Map<string, string>>()

/**
 * filter sets the color filter CSS calls name on an element, and writes them
 * all.
 */
export function filter(
  element: HTMLElement,
  value: string,
  name: string,
): void {
  // Write the filter as CSS, dropping one at its identity value.
  const each = filters.get(element) ?? new Map<string, string>()
  filters.set(element, each)
  const blur = /gaussian\(\s*([\d.]+)/.exec(value)?.[1]
  const css =
    name === 'blur'
      ? blur && `blur(${blur}px)`
      : value && value !== '1' && `${name}(${value})`
  if (css) each.set(name, css)
  else each.delete(name)
  element.style.filter = [...each.values()].join(' ')
}

/**
 * clip draws an element inside the game's clip shape: rect( top, right,
 * bottom, left ), each a percent from the top or left edge, as a CSS inset,
 * or radial( x y, start, sweep ) as a conic mask sweeping clockwise from
 * start. Any other value clears both.
 */
export function clip(element: HTMLElement, value: string): void {
  // Read the shape's numbers in order, whatever their units.
  const css = element.style
  css.clipPath = ''
  css.maskImage = ''
  const shape = /^\s*(rect|radial)\(/.exec(value)?.[1]
  const numbers = (value.match(/-?[\d.]+/g) ?? []).map(Number)
  if (shape === 'rect' && numbers.length === 4) {
    const [top = 0, right = 100, bottom = 100, left = 0] = numbers
    css.clipPath = `inset(${top}% ${100 - right}% ${100 - bottom}% ${left}%)`
    return
  }
  if (shape !== 'radial' || numbers.length !== 4) return

  // Show the slice from start through sweep, clockwise from the top.
  const [x = 50, y = 50, start = 0, sweep = 0] = numbers
  css.maskImage = `conic-gradient(from ${start}deg at ${x}% ${y}%, #000 ${sweep}deg, transparent 0)`
}

/**
 * wash multiplies an image by its panel's wash color, as Panorama tints one,
 * and keeps the image's own transparency. A panel with no image, or whose
 * color is none, draws as it is.
 */
export function wash(element: HTMLElement): void {
  // Take the tint only where there is an image to tint.
  const { style, dataset } = element
  const color = dataset.wash === 'none' ? '' : (dataset.wash ?? '')
  const image = color ? style.backgroundImage : ''

  // The color stands in for the background, so take it away with the tint.
  if (image || style.backgroundBlendMode) style.backgroundColor = color
  style.backgroundBlendMode = image ? 'multiply' : ''
  style.maskImage = image
  style.maskSize = image ? '100% 100%' : ''
}
