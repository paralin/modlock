// Panorama resolves a percentage in margin-top or margin-bottom against the
// parent's height, where CSS resolves every percentage margin against the
// parent's width. Horizontal margins already agree. So the stand-in keeps
// each panel's authored vertical percentages and writes them as pixels of
// the parent's content height, again whenever the parent resizes.

import { kebab } from './names.js'

/** VerticalMargins holds a panel's authored vertical percentage margins. */
type VerticalMargins = Partial<Record<'top' | 'bottom', string>>

const verticalMargins = new WeakMap<HTMLElement, VerticalMargins>()

/** marginScratch expands a margin declaration with the browser's own parser. */
const marginScratch = document.createElement('div').style

/**
 * marginBasis watches each panel with vertical percentage margins, to see
 * it laid out under a parent, and that parent, to see the basis change.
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

/**
 * applyMargin writes margin or one of its sides, named in camel case, and
 * keeps its vertical percentages to resolve against the parent's height.
 */
export function applyMargin(
  element: HTMLElement,
  name: string,
  value: string,
): void {
  // Expand the value into the sides it sets.
  const property = kebab(name)
  marginScratch.cssText = ''
  marginScratch.setProperty(property, value)
  const sides = (['top', 'right', 'bottom', 'left'] as const).filter(
    (side) => property === 'margin' || property === `margin-${side}`,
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
    keepRoom(element)
    return
  }
  verticalMargins.set(element, vertical)
  marginBasis.observe(element)
  writeVerticalMargins(element)
}

/**
 * keepRoom gives panels.css the room a panel's margins take of its parent on
 * each axis, which the panel itself must leave.
 */
function keepRoom(element: HTMLElement): void {
  // Add up the sides of each axis that have a margin.
  const { marginLeft, marginRight, marginTop, marginBottom } = element.style
  const sum = (a: string, b: string) =>
    a || b ? `calc(${a || '0px'} + ${b || '0px'})` : ''
  element.style.setProperty('--margin-x', sum(marginLeft, marginRight))
  element.style.setProperty('--margin-y', sum(marginTop, marginBottom))
  element.style.setProperty('--margin-bottom', marginBottom)
}

/**
 * writeVerticalMargins writes a panel's vertical percentage margins as
 * pixels of its parent's content height. Under a parent whose height
 * follows its children, a margin of the parent's height would change that
 * height and resize it again without end, so the browser's resolution
 * stays there.
 */
function writeVerticalMargins(element: HTMLElement): void {
  // Leave a panel with no vertical percentage margin.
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
  keepRoom(element)
}

/**
 * verticalMarginBasis returns the content height of a panel's parent, or
 * null when the panel has no parent or the parent's height is not definite:
 * neither the stage nor set by a height or fill-parent-flow.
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
