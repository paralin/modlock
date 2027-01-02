// What the stand-in does to a panel's picture: where its file is, its scaling,
// its color filters and the shape it is clipped to.

import { type Color, formatColor, parseColor, toLinear } from './color.js'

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
  // Keep the filter as CSS, dropping one that changes nothing. An eased blur
  // takes CSS's own, since a browser moves between no others.
  const each = filters.get(element) ?? new Map<string, string>()
  if (!filters.has(element)) filtered.add(new WeakRef(element))
  filters.set(element, each)
  const eased = /\b(?:filter|all)\b/.test(element.style.transitionProperty)
  const css = value && value !== 'none' ? filterCss(name, value, eased) : ''
  if (css) each.set(name, css)
  else each.delete(name)

  // Write them all. A blur cuts the panel's children even when it draws none.
  element.style.filter = filterOrder
    .flatMap((key) => each.get(key) ?? [])
    .join(' ')
  const blurs = name === 'blur' && /\d/.test(value)
  if (name === 'blur') element.classList.toggle('cuts-blur', blurs)
  element.classList.toggle('cuts-filter', each.size > 0)
}

/** filterCss writes one filter as CSS, or nothing for one that rests. */
function filterCss(name: string, value: string, eased: boolean): string {
  // Those CSS measures otherwise than the game does each need their own form.
  switch (name) {
    case 'blur': {
      // The game draws no blur from one argument alone.
      const [x, y] = [...value.matchAll(/[\d.]+/g)].map(Number)
      if (!x || !y) return ''
      return eased ? `blur(${(x + y) / 2}px)` : blur(x, y)
    }
    case 'hueRotation':
      return parseFloat(value) % 360 ? turnHue(parseFloat(value)) : ''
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

/**
 * blur softens what a panel draws by x and y pixels. The game blurs the panel's
 * own box alone, so its edge stays sharp: each point is the average of those
 * around it in the box, and nothing is drawn past it.
 */
function blur(x: number, y: number): string {
  // Each point takes this much from the box, at least a quarter at a corner.
  const least = 4
  const shares = Array.from(
    { length: 129 },
    (_, i) => +Math.min(1, 128 / Math.max(i, 1) / least).toFixed(4),
  ).join(' ')
  const soft = `stdDeviation="${x} ${y}"`
  const taken = `<feFlood flood-color="#ffffff"/><feGaussianBlur ${soft}/><feComponentTransfer result="taken"><feFuncA type="table" tableValues="${shares}"/></feComponentTransfer>`

  // Scale the blurred picture up by what the edge has taken from it.
  return vectorFilter(
    `${taken}<feGaussianBlur in="SourceGraphic" ${soft} result="soft"/><feComposite in="soft" in2="taken" operator="arithmetic" k1="${least}"/>`,
    'x="0" y="0" width="100%" height="100%"',
  )
}

/**
 * turnHue turns the hue of each color by degrees, in linear light, and keeps its
 * brightest and its darkest part, as the game does. CSS's hue-rotate keeps the
 * luminance instead.
 *
 * As a hue turns, each part rises from the darkest to the brightest over a
 * sixth of the circle, stays for two, falls over one and stays for two. So a part
 * at a turn between two sixths is the sum of those at both, less a share of the
 * range, kept between the darkest and the brightest. The share is one for a part
 * that rises there and the rest of a whole for one that falls.
 */
function turnHue(degrees: number): string {
  // A turn by a third moves the parts around. One by half a circle flips them,
  // so the parts at the sixths on both sides are one moved by p, and one moved
  // by q and flipped.
  const turn = (((degrees / 60) % 6) + 6) % 6
  const sixth = Math.floor(turn)
  const even = sixth % 2 === 0
  const share = turn - sixth
  const moved = (by: number) =>
    [0, 1, 2].map((part) => (part + [0, 2, 1][(by % 6) / 2]!) % 3)
  const p = moved(even ? sixth : sixth + 1)
  const q = moved(even ? sixth + 4 : sixth + 3)

  // Steps add two results up, each times a number, or weigh the picture's own
  // parts. All are opaque, since a picture's opacity bounds its color.
  const add = (
    from: string,
    a: number,
    to: string,
    b: number,
    result: string,
    more = 0,
  ) =>
    `<feComposite in="${from}" in2="${to}" operator="arithmetic" k2="${a}" k3="${b}" k4="${more}" result="${result}"/>`
  const weigh = (
    weight: (row: number, part: number) => number,
    result: string,
  ) => {
    const rows = [0, 1, 2].map((row) =>
      [0, 1, 2].map((part) => weight(row, part)).join(' '),
    )
    return `<feColorMatrix in="SourceGraphic" values="${rows.join(' 0 0 ')} 0 0 0 0 0 0 1" result="${result}"/>`
  }
  const keep = (from: string, to: string, mode: string, result: string) =>
    `<feBlend in="${from}" in2="${to}" mode="${mode}" result="${result}"/>`

  // Find the brightest and the darkest part of each color.
  const steps = [0, 1, 2].map((i) =>
    weigh((_, part) => +(part === i), `part${i}`),
  )
  for (const [mode, result] of [
    ['lighten', 'most'],
    ['darken', 'least'],
  ] as const)
    steps.push(
      keep('part0', 'part1', mode, 'two'),
      keep('two', 'part2', mode, result),
    )
  steps.push(
    weigh((row, part) => +(part === p[row]), 'p'),
    weigh((row, part) => +(part === q[row]), 'q'),
  )

  // Take the lesser share of the range off, then the greater.
  const less = +Math.min(share, 1 - share).toFixed(4)
  for (const [off, result] of [
    [less, 'high'],
    [+(1 - less).toFixed(4), 'low'],
  ] as const)
    steps.push(
      add('most', 1 - off, 'least', off, 'range'),
      add('p', 0.5, 'range', 0.5, 'half'),
      add('half', 2, 'q', -1, result),
    )

  // The lesser counts for the parts that fall, or rise when it is the share of
  // the sixth still to come. Lift the other out of the way there.
  const lift = (even === share <= 0.5 ? 1 : -1) * 64
  steps.push(
    weigh(
      (row, part) => (+(part === p[row]) + +(part === q[row])) / 2,
      'sides',
    ),
    add('most', 0.5, 'least', 0.5, 'middle'),
    add('sides', -lift, 'middle', lift, 'stays', 1),
    add('low', 1, 'stays', -1, 'low', 1),
    keep('high', 'low', 'darken', 'turned'),
    keep('turned', 'least', 'lighten', 'turned'),
    keep('turned', 'most', 'darken', 'turned'),
  )
  return vectorFilter(steps.join('') + within)
}

/**
 * blendOver gives an element the filter that blends color over whatever it
 * covers in linear light, as the game does, or takes it away for null.
 */
export function blendOver(element: HTMLElement, color: Color | null): void {
  // The sheet draws it behind what the panel holds.
  element.classList.toggle('blends', !!color)
  if (!color) {
    element.style.removeProperty('--blend')
    return
  }
  filtered.add(new WeakRef(element))
  const [r, g, b, alpha] = color
  const rest = +(1 - alpha).toFixed(4)
  const rows = [r, g, b].map((part, i) =>
    [0, 1, 2]
      .map((j) => (i === j ? rest : 0))
      .concat(0, +(alpha * toLinear(part)).toFixed(5))
      .join(' '),
  )
  const filter = `<feColorMatrix values="${rows.join(' ')} 0 0 0 ${rest} ${+alpha.toFixed(4)}"/>`
  element.style.setProperty('--blend', vectorFilter(filter))
}

/**
 * fadePicture gives an element the filter that blends its background picture at
 * opacity over an opaque color in linear light, as the game does, or takes it
 * away for null.
 */
export function fadePicture(
  element: HTMLElement,
  opacity: number,
  color: Color | null,
): void {
  // The sheet draws the picture with it behind what the panel holds.
  element.classList.toggle('fades', !!color)
  if (!color) {
    element.style.removeProperty('--fade')
    return
  }
  filtered.add(new WeakRef(element))
  const under = `<feFlood flood-color="${formatColor(color)}" result="under"/>`
  const faint = `<feComponentTransfer in="SourceGraphic" result="faint"><feFuncA type="linear" slope="${opacity}"/></feComponentTransfer>`
  const filter = vectorFilter(
    `${under}${faint}<feComposite in="faint" in2="under" operator="over"/>`,
    'x="0" y="0" width="100%" height="100%"',
  )
  element.style.setProperty('--fade', filter)
}

/** vectorFilters holds the ids of the SVG filters on the page, by content. */
const vectorFilters = new Map<string, string>()

/** room is how many filters the page may hold before a sweep. */
let room = 512

/** filterCount numbers the filters made so far, so each has its own id. */
let filterCount = 0

/**
 * vectorFilter returns the CSS that runs an SVG filter of steps in linear
 * light, adding it to the page once however many panels use it. It reaches past
 * the panel for children that do, unless told where to end.
 */
function vectorFilter(
  steps: string,
  region = 'x="-50%" y="-50%" width="200%" height="200%"',
): string {
  // Use the one on the page.
  const known = vectorFilters.get(steps)
  if (known) return `url("#${known}")`

  // A script that fades a wash makes a filter each frame.
  if (vectorFilters.size >= room) sweepFilters()

  // Add it.
  const id = `panorama-filter-${filterCount++}`
  const holder = document.createElement('div')
  holder.innerHTML = `<svg width="0" height="0"><filter id="${id}" color-interpolation-filters="linearRGB" ${region}>${steps}</filter></svg>`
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
      for (const [, id = ''] of element?.style.cssText.matchAll(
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
