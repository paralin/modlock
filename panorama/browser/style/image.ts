// What the stand-in does to a panel's picture: where its file is, its scaling,
// its color filters and the shape it is clipped to.

import { type Color, parseColor, toLinear } from './color.js'

/** backgroundSize maps an image's Panorama scaling to a CSS background size. */
export function backgroundSize(scaling: string): string {
  switch (scaling) {
    case 'stretch-to-cover-preserve-aspect':
    case 'cover':
      return 'cover'
    case 'stretch-to-fit-preserve-aspect':
    case 'contain':
      return 'contain'
    case 'stretch-to-fit-x-preserve-aspect':
      return '100% auto'
    case 'stretch-to-fit-y-preserve-aspect':
      return 'auto 100%'
    case 'none':
      return 'auto'
    default:
      return '100% 100%'
  }
}

/**
 * imagePath returns the page path of an image from its game path, such as
 * s2r://panorama/images/hud/icon.vsvg or file://{images}/hud/icon.svg. Any
 * other path, such as a web address, stays as it is.
 */
export function imagePath(src: string): string {
  const match =
    /^(?:s2r:\/\/panorama\/images|file:\/\/\{images\}|file:\/\/\{resources\}\/images)\/+(.+)$/.exec(
      src.trim(),
    )
  return match ? `/images/${match[1]}` : src.trim()
}

/**
 * imageUrl writes an image's path, or the url() a sheet names it by, as CSS,
 * or returns an empty string for none.
 */
export function imageUrl(value: string): string {
  const quoted = /^url\(\s*(['"]?)(.*?)\1\s*\)$/.exec(value.trim())
  const path = imagePath(quoted ? (quoted[2] ?? '') : value)
  return path && path !== 'none' ? `url(${JSON.stringify(path)})` : ''
}

/**
 * filters holds each element's Panorama color filters by property, since CSS
 * writes them all in one filter.
 */
const filters = new WeakMap<HTMLElement, Map<string, string>>()

/**
 * filtered holds the elements given a filter since the last sweep, or kept by
 * it, on the page or not.
 */
let filtered = new Set<WeakRef<HTMLElement>>()

/** filterOrder is the order the game applies a panel's filters in. */
const filterOrder = [
  'blur',
  'brightness',
  'saturation',
  'contrast',
  'hueRotation',
  'washColor',
  'imgShadow',
]

/**
 * filter sets the filter Panorama calls name, in camel case, on an element,
 * and writes them all.
 */
export function filter(
  element: HTMLElement,
  value: string,
  name: string,
): void {
  // Keep the filter as CSS, dropping one that changes nothing.
  const each = filters.get(element) ?? new Map<string, string>()
  if (!filters.has(element)) filtered.add(new WeakRef(element))
  filters.set(element, each)
  const css = value && value !== 'none' ? filterCss(name, value) : ''
  if (css) each.set(name, css)
  else each.delete(name)
  element.style.filter = filterOrder
    .flatMap((key) => each.get(key) ?? [])
    .join(' ')
}

/** filterCss writes one filter as CSS, or nothing for one that rests. */
function filterCss(name: string, value: string): string {
  // Those CSS measures otherwise than the game does each need their own form.
  switch (name) {
    case 'blur': {
      // The game draws no blur from one argument alone.
      const [x, y] = [...value.matchAll(/[\d.]+/g)].map(Number)
      return x && y ? `blur(${(x + y) / 2}px)` : ''
    }
    case 'hueRotation':
      return parseFloat(value) ? `hue-rotate(${value})` : ''
    case 'washColor': {
      const color = parseColor(value)
      return color ? wash(color) : ''
    }
    case 'imgShadow': {
      const shadow = /^(\S+ \S+) ([\d.]+)(?:px)?(?: [\d.]+)? (\S.*)$/.exec(
        value,
      )
      return shadow
        ? `drop-shadow(${shadow[1]} ${Number(shadow[2]) / 2}px ${shadow[3]})`
        : ''
    }
  }

  // The others scale the picture's light by a number, and rest at one. CSS's
  // brightness scales the encoded value instead.
  const amount = parseFloat(value)
  if (Number.isNaN(amount) || amount === 1) return ''
  if (name === 'saturation') return saturation(amount)
  if (name === 'contrast') return contrast(amount)
  return `brightness(${+(amount ** (1 / 2.2)).toFixed(4)})`
}

/**
 * wash multiplies all a panel draws, its children included, by its wash color
 * in linear light, a translucent one by as much less.
 */
function wash([r, g, b, a]: Color): string {
  const parts = [r, g, b].map((part) => 1 - a + a * toLinear(part))
  if (parts.every((part) => part > 0.999)) return ''
  const rows = parts.map((part, i) =>
    [0, 1, 2, 3, 4].map((j) => (i === j ? +part.toFixed(4) : 0)).join(' '),
  )
  return vectorFilter(`<feColorMatrix values="${rows.join(' ')} 0 0 0 1 0"/>`)
}

/**
 * brightest are the SVG filter steps that give each point the gray of its
 * brightest part, which the game's filters measure a color by where CSS uses
 * its luminance.
 */
const brightest = brightestSteps()

/** brightestSteps writes brightest, whose result is named gray. */
function brightestSteps(): string {
  // Spread each part over all three, then keep the greatest.
  const spread = [0, 1, 2].map((i) => {
    const row = [0, 1, 2, 3, 4].map((j) => Number(i === j)).join(' ')
    return `<feColorMatrix in="SourceGraphic" values="${row} ${row} ${row} 0 0 0 1 0" result="part${i}"/>`
  })
  return `${spread.join('')}<feBlend in="part0" in2="part1" mode="lighten" result="two"/><feBlend in="two" in2="part2" mode="lighten" result="gray"/>`
}

/** within keeps a filter's result inside the picture's own shape. */
const within = '<feComposite in2="SourceAlpha" operator="in"/>'

/**
 * saturation moves each color away from the gray of its brightest part, or
 * toward it, in linear light.
 */
function saturation(amount: number): string {
  const mixed = `<feComposite in="SourceGraphic" in2="gray" operator="arithmetic" k2="${amount}" k3="${+(1 - amount).toFixed(4)}"/>`
  return vectorFilter(brightest + mixed + within)
}

/**
 * contrast moves the brightest part of each color away from the middle, or
 * toward it, and scales the others with it, in linear light.
 */
function contrast(amount: number): string {
  // Tabulate how much a color of each brightness scales, as a share of the
  // most the table can say, since a filter's values stop at one.
  const most = 8
  const table = Array.from({ length: 129 }, (_, i) => {
    const bright = Math.max(i, 0.5) / 128
    const moved = Math.max(0, (bright - 0.5) * amount + 0.5)
    return +Math.min(1, moved / bright / most).toFixed(4)
  }).join(' ')
  const scale = ['R', 'G', 'B']
    .map((part) => `<feFunc${part} type="table" tableValues="${table}"/>`)
    .join('')

  // Scale the picture by what the table says of its brightness.
  return vectorFilter(
    `${brightest}<feComponentTransfer in="gray" result="scale">${scale}</feComponentTransfer><feComposite in="SourceGraphic" in2="scale" operator="arithmetic" k1="${most}"/>${within}`,
  )
}

/** vectorFilters holds the ids of the SVG filters on the page, by content. */
const vectorFilters = new Map<string, string>()

/** room is how many filters the page may hold before a sweep. */
let room = 512

/** filterCount numbers the filters made so far, so each has its own id. */
let filterCount = 0

/**
 * vectorFilter returns the CSS that runs an SVG filter of steps in linear
 * light, adding it to the page once however many panels use it.
 */
function vectorFilter(steps: string): string {
  // Use the one on the page.
  const known = vectorFilters.get(steps)
  if (known) return `url("#${known}")`

  // A script that fades a wash makes a filter each frame.
  if (vectorFilters.size >= room) sweepFilters()

  // Add it, reaching past the panel for children that do.
  const id = `panorama-filter-${filterCount++}`
  const holder = document.createElement('div')
  holder.innerHTML = `<svg width="0" height="0"><filter id="${id}" color-interpolation-filters="linearRGB" x="-50%" y="-50%" width="200%" height="200%">${steps}</filter></svg>`
  holder.style.position = 'absolute'
  document.body.append(holder)
  vectorFilters.set(steps, id)
  return `url("#${id}")`
}

/**
 * sweepFilters removes the SVG filters no element uses, then leaves room for as
 * many again as are left, so sweeps stay rare however many are in use.
 */
function sweepFilters(): void {
  // Find the filters in use, forgetting elements that are gone.
  const used = new Set<string>()
  filtered = new Set(
    [...filtered].filter((each) => {
      const element = each.deref()
      for (const [, id = ''] of element?.style.filter.matchAll(
        /#(panorama-filter-\d+)/g,
      ) ?? [])
        used.add(id)
      return !!element
    }),
  )

  // Remove the others.
  for (const [steps, id] of vectorFilters) {
    if (used.has(id)) continue
    vectorFilters.delete(steps)
    document.getElementById(id)?.closest('div')?.remove()
  }
  room = Math.max(512, vectorFilters.size * 2)
}

/**
 * mask shows a panel through an image, more where the image is brighter, as
 * opacity-mask does: a url() and how much of the mask applies.
 */
export function mask(element: HTMLElement, value: string): void {
  // Take the image and its amount.
  const css = element.style
  const match = /^(url\([^)]*\))\s*([\d.]+)?/.exec(value.trim())
  const image = imageUrl(match?.[1] ?? '')
  const amount = Number(match?.[2] ?? 1)

  // A partial mask lets the rest of the panel through everywhere.
  const rest = `rgba(0, 0, 0, ${+(1 - amount).toFixed(3)})`
  css.maskImage =
    image && amount < 1 ? `${image}, linear-gradient(${rest}, ${rest})` : image
  css.maskSize = image ? '100% 100%' : ''
  css.maskMode = image ? 'luminance, alpha' : ''
}

/**
 * clip draws an element inside the game's clip shape: rect( top, right,
 * bottom, left ), each a percent from the top or left edge, or radial( x y,
 * start, sweep ), a slice sweeping clockwise from start, whose angles the game
 * stretches with the panel. Any other value clears it.
 */
export function clip(element: HTMLElement, value: string): void {
  // Read the shape's numbers in order, whatever their units.
  const css = element.style
  css.clipPath = ''
  const shape = /^\s*(rect|radial)\(/.exec(value)?.[1]
  const numbers = (value.match(/-?[\d.]+/g) ?? []).map(Number)
  if (!shape || numbers.length !== 4) return
  if (shape === 'rect') {
    const [top = 0, right = 100, bottom = 100, left = 0] = numbers
    css.clipPath = `inset(${top}% ${100 - right}% ${100 - bottom}% ${left}%)`
    return
  }

  // Draw the slice around its center, out past the corners.
  const [x = 50, y = 50, start = 0, sweep = 0] = numbers
  const points = [`${x}% ${y}%`]
  const sides = Math.max(1, Math.ceil(Math.abs(sweep) / 15))
  for (let i = 0; i <= sides; i++) {
    const angle = ((start + (sweep * i) / sides) * Math.PI) / 180
    const [across, down] = [Math.sin(angle), -Math.cos(angle)]
    points.push(
      `${(x + 300 * across).toFixed(2)}% ${(y + 300 * down).toFixed(2)}%`,
    )
  }
  css.clipPath = `polygon(${points.join(', ')})`
}
