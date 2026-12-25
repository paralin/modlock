// Every style a mod's code, layouts and sheets set passes through applyStyle,
// which writes Panorama's properties as the CSS that draws them alike.

import { lineRatio, shrink } from './font.js'
import { gradient } from './gradient.js'
import { clip, filter, wash } from './image.js'
import { applyMargin } from './margin.js'
import { camel, kebab } from './names.js'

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
  ['overflow', overflow],
  ['x', offset('left')],
  ['y', offset('top')],
  // A panel that ignores its parent's flow is taken out of flow-children and
  // sits at its x/y offsets and margins.
  ['ignoreParentFlow', toggle('ignore-parent-flow', 'true')],
  ['margin', margin],
  ['marginTop', margin],
  ['marginRight', margin],
  ['marginBottom', margin],
  ['marginLeft', margin],
  ['textShadow', textShadow],
  ['textOverflow', textOverflow],
  ['fontFamily', fontFamily],
  ['fontSize', fontSize],
  ['fontWeight', fontWeight],
  ['brightness', filter],
  ['contrast', filter],
  ['blur', filter],
  ['saturation', (element, value) => filter(element, value, 'saturate')],
  ['backgroundColor', backgroundColor],
  ['border', border],
  ['washColor', washColor],
  ['clip', clip],
  ['visibility', visibility],
  ['preTransformRotate2d', turn],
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
  const name = camel(property)
  const write = writers.get(name)
  if (write) write(element, value, name)
  else element.style.setProperty(kebab(name), value)
}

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

/** align writes an alignment as the data attribute panels.css reads. */
function align(key: 'ha' | 'va'): Writer {
  return (element, value) => {
    if (value) element.dataset[key] = value
    else delete element.dataset[key]
  }
}

/** size writes a width or height, a share of the parent's flow by growing. */
function size(element: HTMLElement, value: string, name: string): void {
  // A share grows into the space the flow leaves.
  const grow = /^fill-parent-flow\(\s*([\d.]+)\s*\)$/.exec(value)
  element.classList.toggle(`grow-${name}`, !!grow)
  if (grow) {
    element.style.setProperty('--grow', grow[1] ?? '1')
    element.style.removeProperty(name)
    return
  }

  // Any other size is CSS's, and one that fits the children is its default.
  element.style.setProperty(name, value === 'fit-children' ? '' : value)
}

/** overflow writes what happens along each axis to children that do not fit. */
function overflow(element: HTMLElement, value: string): void {
  const [x = '', y = x] = value.split(/\s+/)
  const map = (part: string) =>
    part === 'scroll' ? 'auto' : part === 'noclip' ? 'visible' : 'hidden'
  element.style.overflowX = value ? map(x) : ''
  element.style.overflowY = value ? map(y) : ''
}

/** offset moves a panel from side, which takes it out of its parent's flow. */
function offset(side: 'left' | 'top'): Writer {
  return (element, value) => {
    // A panel outside its parent's flow sits at its offset.
    const css = element.style
    if (value) {
      css.position = 'absolute'
      css[side] = value
      return
    }

    // One with no offset left joins the flow again, unless it ignores it.
    css.removeProperty(side)
    if (
      !element.classList.contains('ignore-parent-flow') &&
      !css.left &&
      !css.top
    ) {
      css.removeProperty('position')
    }
  }
}

/** margin writes a margin or one of its sides. */
function margin(element: HTMLElement, value: string, name: string): void {
  applyMargin(element, name, value)
}

/** textShadow drops the strength Panorama adds after the blur radius. */
function textShadow(element: HTMLElement, value: string): void {
  element.style.textShadow = value.replace(
    /^(\S+ \S+ \S+) [\d.]+ (\S+)$/,
    '$1 $2',
  )
}

/** textOverflow cuts text that does not fit, or shrinks it until it does. */
function textOverflow(element: HTMLElement, value: string): void {
  element.classList.toggle('ellipsis', value === 'ellipsis')
  element.classList.toggle('shrink', value === 'shrink')
  shrink(element)
}

/** fontFamily writes a font with the line height its own metrics give. */
function fontFamily(element: HTMLElement, value: string): void {
  element.style.fontFamily = value
  lineRatio(element, value)
}

/** fontSize writes a font size, and keeps it for a label that shrinks. */
function fontSize(element: HTMLElement, value: string): void {
  element.style.fontSize = value
  element.dataset.fontSize = value
  shrink(element)
}

/** fontWeight writes one of Panorama's named weights as CSS's number. */
function fontWeight(element: HTMLElement, value: string): void {
  element.style.fontWeight = weights[value] ?? value
}

/** backgroundColor writes a color or a gradient. */
function backgroundColor(element: HTMLElement, value: string): void {
  element.style.background = value === 'none' ? '' : gradient(value)
}

/** border writes a border, and clears the one Panorama rests at. */
function border(element: HTMLElement, value: string): void {
  element.style.border = value === '0px none' ? '' : value
}

/** washColor tints the panel's image. */
function washColor(element: HTMLElement, value: string): void {
  element.dataset.wash = value
  wash(element)
}

/**
 * visibility hides a collapsed panel with every descendant and takes it out of
 * the flow, as Panorama does. CSS visibility is inherited and a child may
 * override it with visible, so the stand-in uses display: none.
 */
function visibility(element: HTMLElement, value: string): void {
  if (value === 'collapse') element.style.display = 'none'
  else element.style.removeProperty('display')
  element.style.removeProperty('visibility')
}

/** turn rotates before the transform, as CSS's rotate does. */
function turn(element: HTMLElement, value: string): void {
  element.style.rotate = value
}

/** transitionProperty names CSS's rotate where Panorama names its turn. */
function transitionProperty(element: HTMLElement, value: string): void {
  element.style.transitionProperty = value.replace(
    /pre-transform-rotate2d/g,
    'rotate',
  )
}
