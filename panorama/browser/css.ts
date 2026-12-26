// How the page draws Panorama's styles, which CSS names, scales or lays out in
// another way. Each row turns some Panorama properties into the CSS properties
// it owns. A write to a panel runs the rows that read the property, and no
// other code writes a CSS property that a row owns, so two writers cannot undo
// each other. The compiler checks that some row reads every property the
// renderer writes.
//
// Most rows compute their CSS from the values alone. The others also measure
// the panel or its font, or mark it for a rule of panels.css.

import { kebab, type Prop } from '../src/props.js'

/** Read returns a property's value on the panel being written, or ''. */
type Read<R extends string> = (name: R) => string

/** Row draws the Panorama properties it reads with the CSS it owns. */
interface Row<R extends string = string> {
  readonly reads: readonly R[]
  /** owns are the CSS properties only this row writes. */
  readonly owns: readonly string[]
  readonly write: (element: HTMLElement, read: Read<R>, changed: R) => void
}

/** computed makes a row whose CSS follows from the values alone. */
function computed<const R extends string>(
  reads: readonly R[],
  css: (read: Read<R>) => Readonly<Record<string, string>>,
): Row<R> {
  return {
    reads,
    owns: Object.keys(css(() => '')),
    write(element, read) {
      for (const [name, value] of Object.entries(css(read))) {
        element.style.setProperty(name, value)
      }
    },
  }
}

/** written makes a row that writes the CSS properties in owns itself. */
function written<const R extends string>(
  reads: readonly R[],
  owns: readonly string[],
  write: Row<R>['write'],
): Row<R> {
  return { reads, owns, write }
}

/** same makes a row for each property that CSS names and writes alike. */
function same<const R extends string>(names: readonly R[]): Row<R>[] {
  return names.map((name) =>
    computed([name], (read) => ({ [kebab(name)]: read(name) })),
  )
}

/** weights maps Panorama's font weights to CSS's. */
const weights: Record<string, string> = {
  thin: '100',
  light: '300',
  normal: '400',
  medium: '500',
  'semi-bold': '600',
  bold: '700',
  black: '900',
}

/** flowClasses are the classes of panels.css that lay out children. */
const flowClasses = ['none', 'down', 'up', 'right', 'left']
  .flatMap((flow) => [flow, `${flow}-wrap`])
  .map((flow) => `flow-${flow}`)

/** scalings maps an image's Panorama scaling to a CSS background size. */
const scalings: Record<string, string> = {
  'stretch-to-cover-preserve-aspect': 'cover',
  cover: 'cover',
  stretch: '100% 100%',
  'stretch-to-fit-x-preserve-aspect': '100% auto',
  'stretch-to-fit-y-preserve-aspect': 'auto 100%',
  none: 'auto',
}

/**
 * easings names the CSS property that moves as a Panorama property eases,
 * where the two names differ.
 */
const easings: Partial<Record<Prop, string>> = {
  x: 'left',
  y: 'top',
  washColor: 'background-color',
  brightness: 'filter',
  saturation: 'filter',
  contrast: 'filter',
  blur: 'filter',
  preTransformRotate2d: 'rotate',
  clip: 'clip-path',
}

/** rows holds every row. */
const rows = [
  ...same([
    'minWidth',
    'maxWidth',
    'minHeight',
    'maxHeight',
    'zIndex',
    'padding',
    'boxShadow',
    'color',
    'fontStyle',
    'whiteSpace',
    'textDecoration',
    'textAlign',
    'borderRadius',
    'opacity',
    'textTransform',
    'letterSpacing',
    'transform',
    'transformOrigin',
    'transitionDuration',
    'transitionDelay',
    'transitionTimingFunction',
  ]),
  computed(['fontWeight'], (read) => ({
    'font-weight': weights[read('fontWeight')] ?? read('fontWeight'),
  })),
  computed(['border'], (read) => ({
    border: read('border') === '0px none' ? '' : read('border'),
  })),
  // Panorama adds a strength term after the blur radius.
  computed(['textShadow'], (read) => ({
    'text-shadow': read('textShadow').replace(
      /^(\S+ \S+ \S+) [\d.]+ (\S+)$/,
      '$1 $2',
    ),
  })),
  computed(['overflow'], (read) => {
    const [x = '', y = x] = read('overflow').split(/\s+/)
    return { 'overflow-x': overflow(x), 'overflow-y': overflow(y) }
  }),
  // CSS's rotate turns before the transform, as the game's does.
  computed(['preTransformRotate2d'], (read) => ({
    rotate: read('preTransformRotate2d'),
  })),
  computed(['transitionProperty'], (read) => ({
    'transition-property': read('transitionProperty')
      .split(/,\s*/)
      .map((name) => easings[camel(name) as Prop] ?? name)
      .join(', '),
  })),
  written(['brightness', 'saturation', 'contrast', 'blur'], ['filter'], filter),

  // Panorama's collapse hides the panel and every descendant, and removes it
  // from flow. CSS visibility is inherited and a child may override it with
  // visible, so the stand-in uses display:none.
  computed(['visibility'], (read) => ({
    display: read('visibility') === 'collapse' ? 'none' : '',
    visibility: '',
  })),

  // The rules of panels.css lay out a panel's children, its place among them
  // and the share of the flow it fills.
  written(['flowChildren'], [], (element, read) => {
    element.classList.remove(...flowClasses)
    element.classList.add(`flow-${read('flowChildren') || 'none'}`)
  }),
  written(['horizontalAlign', 'verticalAlign'], [], (element, read, name) => {
    const key = name === 'horizontalAlign' ? 'ha' : 'va'
    if (read(name)) element.dataset[key] = read(name)
    else delete element.dataset[key]
  }),
  written(['width', 'height'], ['width', 'height', '--grow'], size),
  written(['x', 'y', 'ignoreParentFlow'], ['position', 'left', 'top'], offset),
  written(
    ['margin', 'marginTop', 'marginRight', 'marginBottom', 'marginLeft'],
    ['margin'],
    margin,
  ),

  // The image a panel shows, its tint, what is behind it and what cuts it. src
  // and scaling are the page's own, from SetImage and CreatePanel.
  computed(['src', 'scaling', 'washColor', 'backgroundColor'], background),
  computed(['src', 'washColor', 'clip'], mask),
  computed(['clip'], (read) => ({ 'clip-path': inset(read('clip')) })),

  // A line of text and the size it shrinks to.
  computed(['fontFamily'], (read) => ({ 'font-family': read('fontFamily') })),
  written(
    ['fontFamily', 'fontSize', 'lineHeight', 'textOverflow'],
    ['font-size', 'line-height', '--line-ratio'],
    text,
  ),

  // The page plays no sounds from styles.
  written(['soundOut'], [], () => {}),
]

/** Reads is every property some row reads. */
type Reads = (typeof rows)[number]['reads'][number]

/** everyPropRead fails to compile while no row reads a Prop. */
const everyPropRead: [Exclude<Prop, Reads>] extends [never]
  ? true
  : Exclude<Prop, Reads> = true
void everyPropRead

/** readers holds the rows that read each property. */
const readers = new Map<string, Row[]>()
for (const row of rows as unknown as readonly Row[]) {
  for (const name of row.reads) {
    readers.set(name, [...(readers.get(name) ?? []), row])
  }
}

/** ownedProperties returns the CSS properties each row owns, by row. */
export function ownedProperties(): (readonly string[])[] {
  return rows.map(({ owns }) => owns)
}

/** authored holds the Panorama values last written to each element. */
const authored = new WeakMap<HTMLElement, Map<string, string>>()

/** authoredOn returns name's value last written to element, or ''. */
function authoredOn(element: HTMLElement, name: string): string {
  return authored.get(element)?.get(name) ?? ''
}

/**
 * writeStyle draws one Panorama style property, named in either case the
 * engine accepts, on an element. An empty value clears it. A name that no row
 * reads is written as CSS.
 */
export function writeStyle(
  element: HTMLElement,
  property: string,
  value: string,
): void {
  // Hand a name of CSS's own to the browser.
  const name = camel(property)
  const list = readers.get(name)
  if (!list) {
    element.style.setProperty(kebab(name), value)
    return
  }

  // Keep the value, then run each row that reads it.
  const values = authored.get(element) ?? new Map<string, string>()
  authored.set(element, values)
  values.set(name, value)
  for (const row of list) {
    row.write(element, (each) => values.get(each) ?? '', name)
  }
}

/** camel returns a style property's name as code writes it. */
export function camel(name: string): string {
  return name.replace(/-([a-z])/g, (_, letter: string) => letter.toUpperCase())
}

/** overflow returns how CSS clips one direction, or '' for none given. */
function overflow(value: string): string {
  if (value === '') return ''
  if (value === 'scroll') return 'auto'
  return value === 'noclip' ? 'visible' : 'hidden'
}

/** filters holds each element's color filters as CSS, in the order set. */
const filters = new WeakMap<HTMLElement, Map<string, string>>()

/** filter writes the four color filters, which CSS holds in one property. */
function filter(
  element: HTMLElement,
  read: Read<'brightness' | 'saturation' | 'contrast' | 'blur'>,
  name: 'brightness' | 'saturation' | 'contrast' | 'blur',
): void {
  // Write the filter as CSS, dropping one at its identity value.
  const each = filters.get(element) ?? new Map<string, string>()
  filters.set(element, each)
  const value = read(name)
  const blur = /gaussian\(\s*([\d.]+)/.exec(value)?.[1]
  const css =
    name === 'blur'
      ? blur && `blur(${blur}px)`
      : value &&
        value !== '1' &&
        `${name === 'saturation' ? 'saturate' : name}(${value})`
  if (css) each.set(name, css)
  else each.delete(name)
  element.style.filter = [...each.values()].join(' ')
}

/** size writes a width or a height, or the share of its parent's flow. */
function size(
  element: HTMLElement,
  read: Read<'width' | 'height'>,
  name: 'width' | 'height',
): void {
  // A share of the flow grows, and a fit to the children is CSS's own size.
  const value = read(name)
  const share = /^fill-parent-flow\(\s*([\d.]+)\s*\)$/.exec(value)?.[1]
  element.classList.toggle(`grow-${name}`, share !== undefined)
  if (share !== undefined) element.style.setProperty('--grow', share)
  element.style.setProperty(
    name,
    share !== undefined || value === 'fit-children' ? '' : value,
  )
}

/** offset places a panel at its x and y, out of its parent's flow. */
function offset(
  element: HTMLElement,
  read: Read<'x' | 'y' | 'ignoreParentFlow'>,
  name: 'x' | 'y' | 'ignoreParentFlow',
): void {
  // panels.css takes a panel that ignores its parent's flow out of it, and
  // an offset takes the panel out of the flow too. One of zero moves nothing,
  // but stays written, so the panel can ease away from it.
  const css = element.style
  if (name === 'ignoreParentFlow') {
    element.classList.toggle('ignore-parent-flow', read(name) === 'true')
  } else {
    css[name === 'x' ? 'left' : 'top'] = read(name)
  }
  const moved =
    read('ignoreParentFlow') === 'true' ||
    [read('x'), read('y')].some(
      (value) => value !== '' && parseFloat(value) !== 0,
    )
  css.position = moved ? 'absolute' : ''
}

// Panorama resolves a percentage in margin-top or margin-bottom against the
// parent's height, where CSS resolves every percentage margin against the
// parent's width. Horizontal margins already agree. So the stand-in keeps
// each panel's authored vertical percentages and writes them as pixels of
// the parent's content height, again whenever the parent resizes.

/** VerticalMargins holds a panel's authored vertical percentage margins. */
type VerticalMargins = Partial<Record<'top' | 'bottom', string>>

/** verticalMargins holds the margins of each panel that has some. */
const verticalMargins = new WeakMap<HTMLElement, VerticalMargins>()

/** marginScratch expands a margin declaration with the browser's own parser. */
const marginScratch = document.createElement('div').style

/**
 * marginBasis watches each panel with vertical percentage margins, to see it
 * laid out under a parent, and that parent, to see the basis change.
 */
const marginBasis = new ResizeObserver((entries) => {
  for (const { target } of entries) {
    const element = target as HTMLElement
    if (verticalMargins.has(element)) {
      if (element.parentElement) marginBasis.observe(element.parentElement)
      writeVerticalMargins(element)
    }
    for (const child of element.children) {
      if (verticalMargins.has(child as HTMLElement)) {
        writeVerticalMargins(child as HTMLElement)
      }
    }
  }
})

/** MarginName is margin or one of its sides. */
type MarginName = 'margin' | `margin${'Top' | 'Right' | 'Bottom' | 'Left'}`

/**
 * margin writes margin or one of its sides, and keeps its vertical percentages
 * to resolve against the parent's height.
 */
function margin(
  element: HTMLElement,
  read: Read<MarginName>,
  name: MarginName,
): void {
  // Expand the value into the sides it sets.
  const value = read(name)
  const property = kebab(name)
  marginScratch.cssText = ''
  marginScratch.setProperty(property, value)
  const sides = (['top', 'right', 'bottom', 'left'] as const).filter(
    (side) => name === 'margin' || property === `margin-${side}`,
  )
  const values = sides.map((side) =>
    marginScratch.getPropertyValue(`margin-${side}`),
  )

  // Write each side as authored. Hand a value the parser cannot split, or
  // rejects, to the browser whole.
  const split = !value || values.some((side) => side)
  if (split) {
    sides.forEach((side, i) =>
      element.style.setProperty(`margin-${side}`, values[i] ?? ''),
    )
  } else {
    element.style.setProperty(property, value)
  }

  // Keep the vertical percentages the value set.
  const vertical: VerticalMargins = { ...verticalMargins.get(element) }
  sides.forEach((side, i) => {
    if (side !== 'top' && side !== 'bottom') return
    const authored = split ? (values[i] ?? '') : ''
    if (authored.includes('%')) vertical[side] = authored
    else delete vertical[side]
  })
  if (!vertical.top && !vertical.bottom) {
    verticalMargins.delete(element)
    marginBasis.unobserve(element)
    return
  }
  verticalMargins.set(element, vertical)
  marginBasis.observe(element)
  writeVerticalMargins(element)
}

/**
 * writeVerticalMargins writes a panel's vertical percentage margins as pixels
 * of its parent's content height. Under a parent whose height follows its
 * children, a margin of the parent's height would change that height and
 * resize it again without end, so the browser's resolution stays there.
 */
function writeVerticalMargins(element: HTMLElement): void {
  const vertical = verticalMargins.get(element)
  if (!vertical) return
  const basis = verticalMarginBasis(element)
  for (const side of ['top', 'bottom'] as const) {
    const authored = vertical[side]
    if (!authored) continue
    element.style.setProperty(
      `margin-${side}`,
      basis === null
        ? authored
        : authored.replace(
            /(-?[\d.]+)%/g,
            (_, percent: string) => `${(Number(percent) / 100) * basis}px`,
          ),
    )
  }
}

/**
 * verticalMarginBasis returns the content height of a panel's parent, or null
 * when the panel has no parent or the parent's height is not definite: neither
 * the stage nor set by a height or fill-parent-flow.
 */
function verticalMarginBasis(element: HTMLElement): number | null {
  // Find the parent, and whether its height is definite.
  const parent = element.parentElement
  if (!parent) return null
  const definite =
    parent.id === 'stage' ||
    parent.style.height !== '' ||
    parent.classList.contains('grow-height')
  if (!definite) return null

  // Measure the height inside its padding, where its children lay out.
  const padding = getComputedStyle(parent)
  return (
    parent.clientHeight -
    parseFloat(padding.paddingTop) -
    parseFloat(padding.paddingBottom)
  )
}

/** tint returns the color an image is tinted, or '' for none to tint. */
function tint(read: Read<'src' | 'washColor'>): string {
  const color = read('washColor')
  return read('src') && color !== 'none' ? color : ''
}

/**
 * background returns the CSS that draws a panel's image over its color or
 * gradient. A tint multiplies the image, as Panorama's does, and stands in for
 * the panel's color while it does.
 */
function background(
  read: Read<'src' | 'scaling' | 'washColor' | 'backgroundColor'>,
): Record<
  | 'background-image'
  | 'background-size'
  | 'background-color'
  | 'background-blend-mode',
  string
> {
  // Without a tint the panel's color or gradient lies behind the image.
  const src = read('src')
  const scaling = read('scaling')
  const behind =
    read('backgroundColor') === 'none' ? '' : gradient(read('backgroundColor'))
  const drawn = behind.includes('-gradient(')
  const tinted = tint(read)
  return {
    'background-image': [
      src && `url(${JSON.stringify(src)})`,
      drawn && !tinted ? behind : '',
    ]
      .filter(Boolean)
      .join(', '),
    'background-size': scaling && (scalings[scaling] ?? 'contain'),
    'background-color': tinted || (drawn ? '' : behind),
    'background-blend-mode': tinted && 'multiply',
  }
}

/**
 * mask returns the CSS that cuts a panel to its shape: a tinted image to the
 * image's own transparency, a radial clip to its slice, and one with both to
 * where they meet.
 */
function mask(
  read: Read<'src' | 'washColor' | 'clip'>,
): Record<'mask-image' | 'mask-size' | 'mask-composite', string> {
  const shape = tint(read) && `url(${JSON.stringify(read('src'))})`
  const cut = slice(read('clip'))
  return {
    'mask-image': [shape, cut].filter(Boolean).join(', '),
    'mask-size': shape && '100% 100%',
    'mask-composite': shape && cut && 'intersect',
  }
}

/** clipOf reads a clip's four numbers, whatever their units, or none. */
function clipOf(value: string, shape: 'rect' | 'radial'): number[] {
  if (!new RegExp(`^\\s*${shape}\\(`).test(value)) return []
  const numbers = (value.match(/-?[\d.]+/g) ?? []).map(Number)
  return numbers.length === 4 ? numbers : []
}

/**
 * inset returns the CSS clip-path of the game's rect( top, right, bottom,
 * left ), each a percent from the top or left edge, or '' for another clip.
 */
function inset(value: string): string {
  const [top, right = 100, bottom = 100, left] = clipOf(value, 'rect')
  if (top === undefined) return ''
  return `inset(${top}% ${100 - right}% ${100 - bottom}% ${left}%)`
}

/**
 * slice returns the CSS mask of the game's radial( x y, start, sweep ), which
 * shows the slice that sweeps clockwise from start, or '' for another clip.
 */
function slice(value: string): string {
  const [x, y, start, sweep] = clipOf(value, 'radial')
  if (x === undefined) return ''
  return `conic-gradient(from ${start}deg at ${x}% ${y}%, #000 ${sweep}deg, transparent 0)`
}

/** TextName is a property that sets a line of text's size. */
type TextName = 'fontFamily' | 'fontSize' | 'lineHeight' | 'textOverflow'

/** text writes the size of a panel's text, and fits it when it shrinks. */
function text(
  element: HTMLElement,
  read: Read<TextName>,
  name: TextName,
): void {
  switch (name) {
    case 'fontFamily':
      lineRatio(element, read(name))
      return
    case 'lineHeight':
      element.style.lineHeight = read(name)
      return
    case 'fontSize':
      element.style.fontSize = read(name)
      break
    case 'textOverflow':
      element.classList.toggle('ellipsis', read(name) === 'ellipsis')
      element.classList.toggle('shrink', read(name) === 'shrink')
  }
  shrink(element)
}

/** ratios holds the line height ratio of each font family, once measured. */
const ratios = new Map<string, Promise<number>>()

/** families holds the family each element's ratio is for. */
const families = new WeakMap<HTMLElement, string>()

/**
 * lineRatio sets the line height ratio of an element's font family. Panorama
 * sets a line to the face's ascent plus descent plus half its line gap, which
 * matches the game for every Deadlock face, and panels.css floors the ratio
 * times the font size to whole pixels, as the game does. Canvas gives the
 * ascent and descent, and a line at normal height adds the whole gap. The
 * face's metrics are read once it loads, and an element with no family of its
 * own inherits the document's, set when the page's fonts are ready.
 */
function lineRatio(element: HTMLElement, family: string): void {
  // An element without a family of its own inherits its parent's ratio.
  families.set(element, family)
  if (!family) {
    element.style.removeProperty('--line-ratio')
    return
  }

  // Measure each family once, and give the element its ratio unless its
  // family changed while the face loaded.
  let ratio = ratios.get(family)
  if (!ratio) {
    ratio = document.fonts.load(`100px ${family}`).then(() => faceRatio(family))
    ratios.set(family, ratio)
  }
  void ratio.then((value) => {
    if (families.get(element) !== family) return
    element.style.setProperty('--line-ratio', String(value))
    shrink(element)
  })
}

/**
 * faceRatio returns a loaded family's ascent plus descent plus half its line
 * gap, per unit of font size.
 */
function faceRatio(family: string): number {
  // Canvas gives the face's ascent and descent.
  const context = document.createElement('canvas').getContext('2d')
  if (!context) return 1.2
  context.font = `1000px ${family}`
  const metrics = context.measureText('Hg')
  const face = metrics.fontBoundingBoxAscent + metrics.fontBoundingBoxDescent

  // A line at normal height adds the whole gap.
  const line = document.createElement('div')
  line.style.cssText = `position: absolute; visibility: hidden; font: 1000px/normal ${family}`
  line.textContent = 'Hg'
  document.body.append(line)
  const normal = line.offsetHeight
  line.remove()
  return (face + Math.max(0, normal - face) / 2) / 1000
}
void document.fonts.ready.then(() =>
  lineRatio(
    document.documentElement,
    getComputedStyle(document.body ?? document.documentElement).fontFamily,
  ),
)

/** shrinking holds the labels that wait for a frame to be fitted. */
const shrinking = new WeakSet<HTMLElement>()

/** fitted holds the labels that shrink, which resized watches. */
const fitted = new WeakSet<HTMLElement>()
const resized = new ResizeObserver((entries) => {
  for (const entry of entries) shrink(entry.target as HTMLElement)
})

/**
 * shrink fits a label set to text-overflow: shrink, as Panorama does, by
 * stepping its font size down from the declared one until the text fits its
 * box, while its line box keeps the declared size's height. A label whose
 * height fits its text grows with it, so only a fixed height is a bound;
 * measuring a fitted one would compare a fractional line box rounded two ways
 * and shrink a label that fits. It waits a frame so the label is laid out,
 * and fits it again whenever its box resizes, so a label measured before its
 * row had a width, or before the window changed size, does not stay shrunk. A
 * label that leaves shrink gets its declared size back.
 */
export function shrink(element: HTMLElement): void {
  const wants = element.classList.contains('shrink')
  if ((!wants && !fitted.has(element)) || shrinking.has(element)) return
  shrinking.add(element)
  requestAnimationFrame(() => {
    // Start from the declared size; a label that left shrink stops there.
    shrinking.delete(element)
    element.style.fontSize = authoredOn(element, 'fontSize')
    element.style.lineHeight = authoredOn(element, 'lineHeight')
    if (!element.classList.contains('shrink')) {
      fitted.delete(element)
      resized.unobserve(element)
      return
    }
    if (!fitted.has(element)) {
      fitted.add(element)
      resized.observe(element)
    }

    // A label with no box yet keeps its size until the observer sees one.
    if (!element.clientWidth) return
    const fixed =
      element.style.height !== '' || element.classList.contains('grow-height')
    const fits = () =>
      element.scrollWidth <= element.clientWidth &&
      (!fixed || element.scrollHeight <= element.clientHeight)
    if (fits()) return
    const declared = getComputedStyle(element)
    element.style.lineHeight = declared.lineHeight
    let size = parseFloat(declared.fontSize)
    while (!fits() && size > 6) element.style.fontSize = `${--size}px`
  })
}

/**
 * gradient converts Panorama's linear and radial gradient() syntax; plain
 * colors pass through.
 */
function gradient(value: string): string {
  // Parse a Panorama linear gradient: two endpoints, then the stops.
  const linear =
    /^gradient\(\s*linear,\s*(\S+)\s+(\S+),\s*(\S+)\s+(\S+),\s*(.*)\)$/.exec(
      value,
    )
  if (linear) {
    // Map its endpoints to a CSS angle.
    const [, x1 = '', y1 = '', x2 = '', y2 = '', stops = ''] = linear
    const angle =
      x1 === x2 ? (y1 < y2 ? '180deg' : '0deg') : x1 < x2 ? '90deg' : '270deg'
    return `linear-gradient(${angle}, ${colorStops(stops)})`
  }

  // Parse a Panorama radial gradient: its center, an offset the preview
  // ignores, its radii, then the stops.
  const radial =
    /^gradient\(\s*radial,\s*(\S+)\s+(\S+),\s*\S+\s+\S+,\s*(\S+)\s+(\S+),\s*(.*)\)$/.exec(
      value,
    )
  if (!radial) return value
  const [, x, y, rx, ry, stops = ''] = radial
  return `radial-gradient(ellipse ${rx} ${ry} at ${x} ${y}, ${colorStops(stops)})`
}

/** colorStops maps Panorama's from, color-stop and to stops to CSS's. */
function colorStops(stops: string): string {
  return [
    ...stops.matchAll(
      /(from|to|color-stop)\(\s*(?:([\d.]+)\s*,\s*)?((?:[^()]|\([^)]*\))+)\)/g,
    ),
  ]
    .map(([, kind, at, color = '']) =>
      kind === 'from'
        ? `${color.trim()} 0%`
        : kind === 'to'
          ? `${color.trim()} 100%`
          : `${color.trim()} ${Number(at) * 100}%`,
    )
    .join(', ')
}
