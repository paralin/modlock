// Panorama measures a percentage width or height against the whole of the
// parent, its padding included, then cuts the panel to the room inside the
// padding. CSS measures it against that room. So the stand-in gives each panel
// the padding around it, which its percentages add their share of.

import { kebab } from './names.js'

/** padding writes a panel's padding or one of its sides. */
export function padding(
  element: HTMLElement,
  value: string,
  name: string,
): void {
  element.style.setProperty(kebab(name), value)
  if (element.classList.contains('p-Label')) keepInk(element)
  for (const child of element.children) takePadding(child)
}

/**
 * keepInk adds to a label's own padding the room that font.ts finds its letters
 * and pictures need.
 */
function keepInk({ style }: HTMLElement): void {
  const sides = [
    ['padding-top', '--lift, 1px'],
    ['padding-right', '--ink, 0px'],
    ['padding-bottom', '--foot, 0px'],
  ] as const
  for (const [side, room] of sides) {
    const own = style.getPropertyValue(side)
    if (own && !own.includes('var('))
      style.setProperty(side, `calc(${own} + var(${room}))`)
  }
}

/**
 * takePadding gives a panel its parent's padding on each axis, in the variables
 * share reads. A panel takes it again when it moves to another parent.
 */
export function takePadding(element: Element | null): void {
  // Leave an element that lies in no other.
  const parent = element?.parentElement
  if (!(element instanceof HTMLElement) || !(parent instanceof HTMLElement))
    return

  // Add up the sides of each axis, without a percentage, which measures the
  // parent's own parent.
  const sum = (a: string, b: string) => {
    const sides = [a, b].filter((side) => side && !side.includes('%'))
    return sides.length ? `calc(${sides.join(' + ')})` : ''
  }
  const { paddingLeft, paddingRight, paddingTop, paddingBottom } = parent.style
  element.style.setProperty('--around-x', sum(paddingLeft, paddingRight))
  element.style.setProperty('--around-y', sum(paddingTop, paddingBottom))
}

/**
 * share writes a percentage of the parent along an axis as CSS, cut to the
 * parent's room unless panels.css lets the panel out of it.
 */
export function share(percent: number, axis: 'x' | 'y'): string {
  const whole = `${percent}% + ${percent / 100} * var(--around-${axis})`
  const room = `max(${percent}%, 100% + var(--out-${axis}))`
  return `min(${whole}, ${room})`
}
