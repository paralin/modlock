// Every style a mod's code, layouts and sheets set passes through applyStyle,
// which writes Panorama's properties as the CSS that draws them alike.

import { border, borderColor, borderImage, borderImageSlice } from './border.js'
import { face, fit } from './font.js'
import { clip, filter } from './image.js'
import { applyMargin } from './margin.js'
import { mask } from './mask.js'
import { camel, kebab } from './names.js'
import { padding, share as shareOf } from './padding.js'
import { setPaint } from './paint.js'
import { arrange, hideOutside } from './room.js'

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

/** flows are the classes panels.css lays a panel's children out by. */
const flows = [
  'flow-none',
  'flow-down',
  'flow-up',
  'flow-right',
  'flow-left',
  'flow-right-wrap',
  'flow-down-wrap',
  'flow-up-wrap',
  'flow-left-wrap',
]

/** Writer writes one property's Panorama value onto an element as CSS. */
type Writer = (element: HTMLElement, value: string, name: string) => void

/**
 * writers hold each property the browser does not read as Panorama does, by
 * its name in camel case. Any other property is written as it is.
 */
const writers = new Map<string, Writer>([
  ['flowChildren', flowChildren],
  ['horizontalAlign', align('ha')],
  ['verticalAlign', align('va')],
  ['width', size],
  ['height', size],
  ['maxWidth', maximum],
  ['maxHeight', maximum],
  ['minHeight', minHeight],
  ['overflow', overflow],
  ['x', offset],
  ['y', offset],
  ['position', position],
  ['uiScale', uiScale],
  // A panel that ignores its parent's flow is taken out of flow-children and
  // sits at its x/y offsets and margins.
  ['ignoreParentFlow', toggle('ignore-parent-flow', 'true')],
  ['margin', margin],
  ['marginTop', margin],
  ['marginRight', margin],
  ['marginBottom', margin],
  ['marginLeft', margin],
  ['padding', padding],
  ['paddingTop', padding],
  ['paddingRight', padding],
  ['paddingBottom', padding],
  ['paddingLeft', padding],
  ['textOverflow', textOverflow],
  ['whiteSpace', whiteSpace],
  ['letterSpacing', letterSpacing],
  ['fontFamily', fontFamily],
  ['fontSize', fontSize],
  ['fontWeight', fontWeight],
  ['lineHeight', lineHeight],
  ['backgroundColor', paint],
  ['backgroundImage', paint],
  ['backgroundSize', backgroundSize],
  ['backgroundRepeat', paint],
  ['backgroundPosition', paint],
  ['backgroundImgOpacity', paint],
  ['opacity', paint],
  ['color', paint],
  ['boxShadow', paint],
  ['textShadow', paint],
  ['brightness', filter],
  ['contrast', filter],
  ['blur', filter],
  ['saturation', filter],
  ['hueRotation', filter],
  ['washColor', filter],
  ['imgShadow', filter],
  ['opacityMask', mask],
  ['opacityMaskThreshold', mask],
  ['opacityMaskScale', mask],
  ['opacityMaskPosition', mask],
  ['clip', clip],
  ['border', border],
  ['borderTop', border],
  ['borderRight', border],
  ['borderBottom', border],
  ['borderLeft', border],
  ['borderColor', borderColor],
  ['borderImage', borderImage],
  ['borderImageSource', borderImage],
  ['borderImageSlice', borderImageSlice],
  // The game draws the picture as wide as the border, and no wider.
  ['borderImageWidth', () => {}],
  ['borderImageOutset', () => {}],
  ['visibility', visibility],
  ['borderRadius', rounded],
  ['borderTopLeftRadius', rounded],
  ['borderTopRightRadius', rounded],
  ['borderBottomLeftRadius', rounded],
  ['borderBottomRightRadius', rounded],
  ['transform', turned('transform', moves)],
  ['preTransformRotate2d', turned('rotate', (value) => differs(value, 0))],
  ['preTransformScale2d', turned('scale', (value) => differs(value, 1))],
  [camel('-s2-mix-blend-mode'), blendMode],
  ['transitionProperty', transitionProperty],
  // A panel leaves without a sound here.
  ['soundOut', () => {}],
])

/**
 * applyStyle translates one Panorama style property, named in either case the
 * engine accepts, into CSS.
 */
export function applyStyle(
  element: HTMLElement,
  property: string,
  value: string,
): void {
  // Write it as its own writer does, or as it is.
  const name = camel(property)
  const write = writers.get(name)
  if (write) write(element, value, name)
  else element.style.setProperty(kebab(name), value)

  // Room that changes for the panel changes for what lies beside it.
  if (!arranged.test(name)) return
  arrange(element)
  if (element.parentElement) arrange(element.parentElement)
}

/** arranged matches the properties that change the room panels have. */
const arranged =
  /^(flowChildren|width|height|overflow|verticalAlign|visibility|padding.*|margin.*|ignoreParentFlow)$/

/** toggle writes a property as a class the element holds while it is on. */
function toggle(className: string, on: string): Writer {
  return (element, value) => {
    element.classList.toggle(className, value === on)
  }
}

/** flowChildren lays an element's children out in the direction value names. */
function flowChildren(element: HTMLElement, value: string): void {
  element.classList.remove(...flows)
  element.classList.add(`flow-${value || 'none'}`)
}

/**
 * align writes an alignment as the data attribute panels.css reads. Panorama
 * takes middle for center either way.
 */
function align(key: 'ha' | 'va'): Writer {
  return (element, value) => {
    if (value) element.dataset[key] = value === 'middle' ? 'center' : value
    else delete element.dataset[key]
  }
}

/** size writes a width or height, a share of the parent's flow by growing. */
function size(element: HTMLElement, value: string, name: string): void {
  // A share of the panel's own other side is a shape, until this side's size is
  // something else.
  const { style, dataset } = element
  const share = /^(?:width|height)-percentage\(\s*([\d.]+)%?\s*\)$/.exec(value)
  if (share) {
    const part = Number(share[1]) / 100
    style.aspectRatio = String(name === 'width' ? part : 1 / part)
    dataset.shaped = name
  } else if (dataset.shaped === name) {
    style.aspectRatio = ''
    delete dataset.shaped
  }

  // A share grows into the space the flow leaves.
  const grow = /^fill-parent-flow\(\s*([\d.]+)\s*\)$/.exec(value)
  element.classList.toggle(`grow-${name}`, !!grow)
  if (grow) {
    style.setProperty('--grow', grow[1] ?? '1')
    style.removeProperty(name)
    element.classList.remove(`sized-${name}`, `part-${name}`)
    return
  }

  // Any other size is CSS's, but for what a percentage measures, and one that
  // fits the children is its default.
  const own = share || value === 'fit-children' ? '' : value
  const part = /^([\d.]+)%$/.exec(own.trim())
  element.classList.toggle(`part-${name}`, !!part)
  style.setProperty(
    name,
    part ? shareOf(Number(part[1]), name === 'width' ? 'x' : 'y') : own,
  )
  element.classList.toggle(`sized-${name}`, own !== '')
  if (name === 'height') style.setProperty('--height', style.height)
}

/** maximum keeps a greatest size for panels.css, beside the parent's room. */
function maximum(element: HTMLElement, value: string, name: string): void {
  const axis = name === 'maxWidth' ? 'width' : 'height'
  element.style.setProperty(`--max-${axis}`, value)
  element.classList.toggle(`bounded-${axis}`, value !== '')
}

/**
 * overflow writes what happens along each axis to children that do not fit.
 * Panorama cuts each child to the room the ones before it leave, unless the
 * value names scroll, clip, noclip or render, which leave them their own size.
 */
function overflow(element: HTMLElement, value: string): void {
  // Read one value for both axes, or one for each.
  const [x = '', y = x] = value.trim().split(/\s+/)
  const map = (part: string) =>
    part === 'scroll'
      ? 'auto'
      : part === 'noclip' || part === 'render'
        ? 'visible'
        : part === 'clip' || value.includes('scroll')
          ? 'clip'
          : ''

  // Cut or show what reaches past the panel.
  element.style.overflowX = map(x)
  element.style.overflowY = map(y)

  // Tell panels.css which axes leave the children their size, and let them out.
  const free = (part: string) => /scroll|clip|render/.test(part)
  element.classList.toggle('free-x', free(x))
  element.classList.toggle('free-y', free(y))
  element.classList.toggle('out-x', map(x) === 'visible')
  element.classList.toggle('out-y', map(y) === 'visible')
  hideOutside(element, map(x) === 'visible' || map(y) === 'visible')
}

/**
 * offset moves a panel from where its alignment puts it, by the variable
 * panels.css reads. A parent that flows its children ignores it.
 */
function offset(element: HTMLElement, value: string, name: string): void {
  element.style.setProperty(`--${name}`, value)
}

/** position writes both offsets, and a depth the stand-in does not draw. */
function position(element: HTMLElement, value: string): void {
  const [x = '', y = ''] = value.trim().split(/\s+/)
  offset(element, x, 'x')
  offset(element, y, 'y')
}

/** uiScale scales the panel's own lengths, but not its percentages. */
function uiScale(element: HTMLElement, value: string): void {
  const scale = parseFloat(value) / 100
  element.style.setProperty('zoom', scale > 0 ? String(scale) : '')
}

/** margin writes a margin or one of its sides. */
function margin(element: HTMLElement, value: string, name: string): void {
  applyMargin(element, name, value)
}

/** paint gives a value to the panel's paint, which blends as the game does. */
function paint(element: HTMLElement, value: string, name: string): void {
  setPaint(element, name as Parameters<typeof setPaint>[1], value)
}

/** backgroundSize writes an image's size, one length for both its sides. */
function backgroundSize(element: HTMLElement, value: string): void {
  const both = /^[\d.]+(px|%)$/.test(value.trim()) ? `${value} ${value}` : value
  setPaint(element, 'backgroundSize', both)
}

/**
 * rounded writes the radius of one or all of a panel's corners. A panel with
 * any radius written, even of nothing, cuts its children.
 */
function rounded(element: HTMLElement, value: string, name: string): void {
  element.style.setProperty(kebab(name), value)
  const { style } = element
  const corners = [
    style.borderTopLeftRadius,
    style.borderTopRightRadius,
    style.borderBottomLeftRadius,
    style.borderBottomRightRadius,
  ]
  element.classList.toggle(
    'cuts-round',
    corners.some((corner) => corner !== ''),
  )
}

/** differs reports whether any number in value is other than rest. */
function differs(value: string, rest: number): boolean {
  const numbers = value.match(/-?[\d.]+/g) ?? []
  return numbers.some((number) => Number(number) !== rest)
}

/** moves reports whether any function of a transform changes the panel. */
function moves(value: string): boolean {
  const steps = [...value.matchAll(/([\w-]+)\(([^)]*)\)/g)]
  return steps.some(([, name = '', numbers = '']) =>
    differs(numbers, name.startsWith('scale') ? 1 : 0),
  )
}

/**
 * turned writes a turn, move or scale as the CSS property called name. A value
 * that changes the panel has it cut its children and be cut by its parent.
 */
function turned(name: string, changes: (value: string) => boolean): Writer {
  return (element, value) => {
    element.style.setProperty(name, value)
    element.classList.toggle(`cuts-${name}`, changes(value))
  }
}

/**
 * blendMode writes how a panel blends with what is under it. The game adds
 * light for additive, which CSS adds as encoded values, and screen comes closer.
 */
function blendMode(element: HTMLElement, value: string): void {
  element.style.setProperty(
    'mix-blend-mode',
    value === 'additive' ? 'screen' : value,
  )
  element.classList.toggle('cuts-blend', !/^(normal)?$/.test(value))
}

/**
 * textOverflow cuts text that does not fit, or shrinks it until it does. Text
 * ends in an ellipsis unless the value says otherwise.
 */
function textOverflow(element: HTMLElement, value: string): void {
  element.classList.toggle('shrink', value === 'shrink')
  element.classList.toggle('cut', value === 'clip')
  element.classList.toggle('spill', value === 'noclip')
  fit(element)
}

/** whiteSpace keeps text on one line, as panels.css does for its class. */
function whiteSpace(element: HTMLElement, value: string): void {
  element.classList.toggle('one-line', value === 'nowrap')
}

/** letterSpacing keeps the spacing font.ts adds to the game's own. */
function letterSpacing(element: HTMLElement, value: string): void {
  element.style.setProperty('--spacing', value)
}

/** fontFamily writes a font with the line height its own metrics give. */
function fontFamily(element: HTMLElement, value: string): void {
  element.style.fontFamily = value
  face(element, value)
}

/** pixels reads a bare number as pixels, as Panorama does for text. */
function pixels(value: string): string {
  return /^[\d.]+$/.test(value) ? `${value}px` : value
}

/**
 * fontSize writes a font size, and keeps it for a label that shrinks. The game
 * draws text one pixel smaller than its size, which a label takes off.
 */
function fontSize(element: HTMLElement, value: string): void {
  // A panel that is no text passes its whole size on to the labels in it.
  const drawn = element.matches('.p-Label, .words')
  const size = value && drawn ? `calc(${pixels(value)} - 1px)` : pixels(value)
  element.style.fontSize = size
  element.dataset.fontSize = size
  fit(element)
}

/** lineHeight writes a least height for each line, which panels.css reads. */
function lineHeight(element: HTMLElement, value: string): void {
  element.style.setProperty('--line-height', pixels(value))
}

/** minHeight writes a least height, and keeps it for a label that is cut. */
function minHeight(element: HTMLElement, value: string): void {
  element.style.minHeight = value
  element.dataset.minHeight = value
  element.style.setProperty('--min-height', value)
  element.classList.toggle('floored', value !== '')
}

/** fontWeight writes one of Panorama's named weights as CSS's number. */
function fontWeight(element: HTMLElement, value: string): void {
  element.style.fontWeight = weights[value] ?? value
}

/**
 * visibility hides a collapsed panel with every descendant and takes it out of
 * the flow, as Panorama does. CSS visibility is inherited and a child may
 * override it with visible, so the stand-in uses display: none. It marks the
 * panel by an attribute, since its classes are the mod's.
 */
function visibility(element: HTMLElement, value: string): void {
  if (value === 'collapse') element.style.display = 'none'
  else element.style.removeProperty('display')
  element.toggleAttribute('data-collapsed', value === 'collapse')
  element.style.removeProperty('visibility')
}

/**
 * transitions names the CSS property that draws each Panorama one. Each is a
 * single property, since a duration goes with a property by its place in the
 * list.
 */
const transitions: Record<string, string> = {
  'pre-transform-rotate2d': 'rotate',
  'pre-transform-scale2d': 'scale',
  x: 'left',
  y: 'top',
  position: 'inset',
  brightness: 'filter',
  saturation: 'filter',
  contrast: 'filter',
  blur: 'filter',
  'wash-color': 'filter',
}

/** transitionProperty names the CSS property that eases for each named one. */
function transitionProperty(element: HTMLElement, value: string): void {
  element.style.transitionProperty = value
    .split(',')
    .map((each) => transitions[each.trim()] ?? each.trim())
    .join(', ')
}
