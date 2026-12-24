// How the page draws Panorama's style properties, which CSS names, scales or
// lays out in another way.

/**
 * backgroundSize maps an image's Panorama scaling to a CSS background size.
 */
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

// filters holds each element's Panorama color filters by property, since CSS
// writes them all in one filter.
const filters = new WeakMap<HTMLElement, Map<string, string>>()

// filter sets one of an element's color filters and writes them all.
function filter(element: HTMLElement, name: string, value: string): void {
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

// weights maps Panorama's font weights to CSS's.
const weights: Record<string, string> = {
  thin: '100',
  light: '300',
  normal: '400',
  medium: '500',
  'semi-bold': '600',
  bold: '700',
  black: '900',
}

/** camel returns a style property's name as code writes it. */
export function camel(kebab: string): string {
  return kebab.replace(/-([a-z])/g, (_, letter: string) => letter.toUpperCase())
}

/** kebab returns a style property's name as a style sheet writes it. */
export function kebab(name: string): string {
  return name.replace(/[A-Z]/g, (letter) => `-${letter.toLowerCase()}`)
}

// Panorama resolves a percentage in margin-top or margin-bottom against the
// parent's height, where CSS resolves every percentage margin against the
// parent's width. Horizontal margins already agree. So the stand-in keeps
// each panel's authored vertical percentages and writes them as pixels of
// the parent's content height, again whenever the parent resizes.

/** VerticalMargins holds a panel's authored vertical percentage margins. */
type VerticalMargins = Partial<Record<'top' | 'bottom', string>>

const verticalMargins = new WeakMap<HTMLElement, VerticalMargins>()

/** marginScratch expands a margin declaration with the browser's own parser. */
const marginScratch = document.createElement('div').style

// marginBasis watches each panel with vertical percentage margins, to see
// it laid out under a parent, and that parent, to see the basis change.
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

// applyMargin writes margin or one of its sides, named in camel case, and
// keeps its vertical percentages to resolve against the parent's height.
function applyMargin(element: HTMLElement, name: string, value: string): void {
  // Expand the value into the sides it sets.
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

// writeVerticalMargins writes a panel's vertical percentage margins as
// pixels of its parent's content height. Under a parent whose height
// follows its children, a margin of the parent's height would change that
// height and resize it again without end, so the browser's resolution
// stays there.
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

// verticalMarginBasis returns the content height of a panel's parent, or
// null when the panel has no parent or the parent's height is not definite:
// neither the stage nor set by a height or fill-parent-flow.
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

/**
 * applyStyle translates one Panorama style property, named in either case
 * the engine accepts, into CSS.
 */
export function applyStyle(
  element: HTMLElement,
  property: string,
  value: string,
): void {
  const css = element.style
  const name = camel(property)
  switch (name) {
    case 'flowChildren': {
      element.classList.remove(
        'flow-none',
        'flow-down',
        'flow-up',
        'flow-right',
        'flow-left',
        'flow-right-wrap',
        'flow-down-wrap',
        'flow-up-wrap',
        'flow-left-wrap',
      )
      element.classList.add(`flow-${value || 'none'}`)
      return
    }
    case 'horizontalAlign':
    case 'verticalAlign': {
      const key = name === 'horizontalAlign' ? 'ha' : 'va'
      if (value) element.dataset[key] = value
      else delete element.dataset[key]
      return
    }
    case 'width':
    case 'height': {
      const grow = /^fill-parent-flow\(\s*([\d.]+)\s*\)$/.exec(value)
      element.classList.toggle(`grow-${name}`, !!grow)
      if (grow) {
        css.setProperty('--grow', grow[1] ?? '1')
        css.removeProperty(name)
      } else {
        css.setProperty(name, value === 'fit-children' ? '' : value)
      }
      return
    }
    case 'overflow': {
      const [x = '', y = x] = value.split(/\s+/)
      const map = (part: string) =>
        part === 'scroll' ? 'auto' : part === 'noclip' ? 'visible' : 'hidden'
      css.overflowX = value ? map(x) : ''
      css.overflowY = value ? map(y) : ''
      return
    }
    case 'x':
    case 'y': {
      // A panel outside its parent's flow sits at its offset.
      const side = name === 'x' ? 'left' : 'top'
      if (value) {
        css.position = 'absolute'
        css[side] = value
      } else {
        css.removeProperty(side)
        if (
          !element.classList.contains('ignore-parent-flow') &&
          !css.left &&
          !css.top
        ) {
          css.removeProperty('position')
        }
      }
      return
    }
    case 'textShadow': {
      // Panorama adds a strength term after the blur radius.
      css.textShadow = value.replace(/^(\S+ \S+ \S+) [\d.]+ (\S+)$/, '$1 $2')
      return
    }
    case 'textOverflow': {
      element.classList.toggle('ellipsis', value === 'ellipsis')
      element.classList.toggle('shrink', value === 'shrink')
      shrink(element)
      return
    }
    case 'fontFamily': {
      css.fontFamily = value
      lineRatio(element, value)
      return
    }
    case 'fontSize': {
      css.fontSize = value
      element.dataset.fontSize = value
      shrink(element)
      return
    }
    case 'brightness':
    case 'saturation':
    case 'contrast':
    case 'blur': {
      filter(element, name === 'saturation' ? 'saturate' : name, value)
      return
    }
    case 'fontWeight': {
      css.fontWeight = weights[value] ?? value
      return
    }
    case 'backgroundColor': {
      css.background = value === 'none' ? '' : gradient(value)
      return
    }
    case 'border': {
      css.border = value === '0px none' ? '' : value
      return
    }
    case 'preTransformRotate2d': {
      // CSS's rotate turns before the transform, as the game's does.
      css.rotate = value
      return
    }
    case 'transitionProperty': {
      css.transitionProperty = value.replace(
        /pre-transform-rotate2d/g,
        'rotate',
      )
      return
    }
    case 'clip': {
      clip(element, value)
      return
    }
    case 'visibility': {
      // Panorama's collapse hides the panel and every descendant, and
      // removes it from flow. CSS visibility is inherited and a child may
      // override it with visible, so the stand-in uses display:none.
      if (value === 'collapse') css.display = 'none'
      else css.removeProperty('display')
      css.removeProperty('visibility')
      return
    }
    case 'ignoreParentFlow': {
      // A panel that ignores its parent's flow is taken out of
      // flow-children and sits at its x/y offsets and margins.
      element.classList.toggle('ignore-parent-flow', value === 'true')
      return
    }
    case 'washColor':
      element.dataset.wash = value
      wash(element)
      return
    case 'soundOut':
      return
    case 'margin':
    case 'marginTop':
    case 'marginRight':
    case 'marginBottom':
    case 'marginLeft': {
      applyMargin(element, name, value)
      return
    }
    default:
      css.setProperty(kebab(name), value)
  }
}

// clip draws an element inside the game's clip shape: rect( top, right,
// bottom, left ), each a percent from the top or left edge, as a CSS inset,
// or radial( x y, start, sweep ) as a conic mask sweeping clockwise from
// start. Any other value clears both.
function clip(element: HTMLElement, value: string): void {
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

// lineRatio sets the line height ratio of an element's font family. Panorama
// sets a line to the face's ascent plus descent plus half its line gap, which
// matches the game for every Deadlock face, and panels.css floors the ratio
// times the font size to whole pixels, as the game does. Canvas gives the
// ascent and descent, and a line at normal height adds the whole gap. The
// face's metrics are read once it loads, and an element with no family of its
// own inherits the document's, set when the page's fonts are ready.
const ratios = new Map<string, Promise<number>>()
function lineRatio(element: HTMLElement, family: string): void {
  // An element without a family of its own inherits its parent's ratio.
  element.dataset.family = family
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
    if (element.dataset.family !== family) return
    element.style.setProperty('--line-ratio', String(value))
    shrink(element)
  })
}

// faceRatio returns a loaded family's ascent plus descent plus half its line
// gap, per unit of font size.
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

// shrink fits a label set to text-overflow: shrink, as Panorama does, by
// stepping its font size down from the declared one until the text fits its
// box, while its line box keeps the declared size's height. A label whose
// height fits its text grows with it, so only a fixed height is a bound;
// measuring a fitted one would compare a fractional line box rounded two ways
// and shrink a label that fits. It waits a frame so the label is laid out,
// and fits it again whenever its box resizes, so a label measured before its
// row had a width, or before the window changed size, does not stay shrunk. A
// label that leaves shrink gets its declared size back.
const shrinking = new WeakSet<HTMLElement>()
const fitted = new WeakSet<HTMLElement>()
const resized = new ResizeObserver((entries) => {
  for (const entry of entries) shrink(entry.target as HTMLElement)
})
export function shrink(element: HTMLElement): void {
  const wants = element.classList.contains('shrink')
  if ((!wants && !fitted.has(element)) || shrinking.has(element)) return
  shrinking.add(element)
  requestAnimationFrame(() => {
    // Start from the declared size; a label that left shrink stops there.
    shrinking.delete(element)
    element.style.fontSize = element.dataset.fontSize ?? ''
    element.style.lineHeight = ''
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

// gradient converts Panorama's linear and radial gradient() syntax; plain
// colors pass through.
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

// colorStops maps Panorama's from, color-stop and to stops to CSS color stops.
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
