// Panorama gives a child room by rules a browser's flex boxes have no words for.
// A share of a row that lets its children out is as wide as if the row were cut
// to its parent's padding, in a place as wide as if it were not. A child of a
// row that wraps lies in all the room under its line's top. And a child wholly
// outside a parent that lets its children out is not drawn. So the stand-in
// measures these panels once they are laid out, and writes what they come to.

import { takePadding } from './padding.js'

/** Side names the lengths of a panel along one axis. */
interface Side {
  readonly axis: 'x' | 'y'
  readonly size: 'width' | 'height'
  readonly flows: readonly string[]
  readonly back: readonly string[]
}

/** sides are the two axes, with the flows that run along each. */
const sides: readonly Side[] = [
  { axis: 'x', size: 'width', flows: ['flow-right'], back: ['flow-left'] },
  { axis: 'y', size: 'height', flows: ['flow-down'], back: ['flow-up'] },
]

/** waiting holds the panels whose children the next frame measures. */
const waiting = new Set<HTMLElement>()

/** resized measures a panel's children again when it or one changes size. */
const resized = new ResizeObserver((entries) => {
  for (const { target } of entries) {
    arrange(target as HTMLElement)
    if (target.parentElement) arrange(target.parentElement)
  }
})

/** joined fits a panel to the parent it has come to lie in. */
export function joined(element: HTMLElement): void {
  // Take from the parent what the panel's own styles read, and leave what the
  // last one gave.
  takePadding(element)
  element.classList.remove('unseen')
  for (const given of ['--room', '--moved-x', '--moved-y'])
    element.style.removeProperty(given)

  // The parent's other children may have less room now.
  const parent = element.parentElement
  if (!parent) return
  arrange(parent)
  if (watchers.has(parent)) watchers.get(parent)?.observe(element)
}

/**
 * arrange measures a panel's children in the next frame, so every panel that
 * changed is measured at once.
 */
export function arrange(element: HTMLElement): void {
  if (!waiting.size) requestAnimationFrame(arrangeAll)
  waiting.add(element)
}

/** arrangeAll writes the room of every waiting panel's children. */
function arrangeAll(): void {
  // A panel's loss passes to those in it, so start from the outermost.
  const panels = [...waiting].filter((panel) => panel.isConnected)
  waiting.clear()
  for (const panel of panels) {
    const sharing = sides.map((side) => shareRoom(panel, side)).includes(true)
    if (!wrapRoom(panel) && !sharing) continue
    resized.observe(panel)
    for (const child of childrenOf(panel)) resized.observe(child)
  }
}

/** childrenOf returns the children of a panel that take a place in it. */
function childrenOf(panel: HTMLElement): HTMLElement[] {
  return [...panel.children].filter(
    (child): child is HTMLElement =>
      child instanceof HTMLElement &&
      child.classList.contains('p') &&
      !child.classList.contains('ignore-parent-flow') &&
      getComputedStyle(child).display !== 'none',
  )
}

/**
 * lostRoom returns how much of a panel's length lies past the room its parent
 * has for it: what its share of the parent takes of the parent's padding, and
 * what the parent itself has lost.
 */
function lostRoom(panel: HTMLElement, { axis, size }: Side): number {
  // Only a share of the parent that lets its children out reaches past it.
  const { parentElement: parent, classList } = panel
  if (!parent || !classList.contains(`out-${axis}`)) return 0
  if (!classList.contains(`part-${size}`)) return 0

  // Measure it against the room inside the parent's padding.
  const style = getComputedStyle(parent)
  const [start, end, whole, length] =
    axis === 'x'
      ? ([
          style.paddingLeft,
          style.paddingRight,
          parent.clientWidth,
          panel.offsetWidth,
        ] as const)
      : ([
          style.paddingTop,
          style.paddingBottom,
          parent.clientHeight,
          panel.offsetHeight,
        ] as const)
  const side = sides.find((each) => each.axis === axis)
  const around = parseFloat(start) + parseFloat(end)
  const lost = around + (side ? lostRoom(parent, side) : 0)
  return Math.min(lost, Math.max(0, length - (whole - lost)))
}

/**
 * shareRoom takes the room a panel has lost from the children that share its
 * flow, and leaves each where it was. It reports whether any does.
 */
function shareRoom(panel: HTMLElement, side: Side): boolean {
  // Find the children that share the room the flow leaves.
  const back = side.back.some((flow) => panel.classList.contains(flow))
  const flows =
    back || side.flows.some((flow) => panel.classList.contains(flow))
  if (!flows) return false
  const children = childrenOf(panel)
  const shares = children.map((child) =>
    child.classList.contains(`grow-${side.size}`)
      ? Number(child.style.getPropertyValue('--grow')) || 0
      : 0,
  )
  const all = shares.reduce((sum, share) => sum + share, 0)
  const lost = all ? lostRoom(panel, side) : 0
  if (!lost && !panel.classList.contains('loses')) return all > 0

  // Take the room away after the last, and move each past what those before it
  // gave up.
  panel.classList.toggle('loses', lost > 0)
  panel.style.setProperty('--lost', `${lost}px`)
  let moved = 0
  children.forEach((child, i) => {
    const way = back ? -moved : moved
    child.style.setProperty(`--moved-${side.axis}`, `${way}px`)
    moved += all ? (lost * (shares[i] ?? 0)) / all : 0
  })
  return true
}

/**
 * wrapRoom aligns each child of a row that wraps in all the room under the top
 * of its line, and cuts it there. It reports whether the panel is such a row.
 */
function wrapRoom(panel: HTMLElement): boolean {
  // A row that fits its children has no more room than they take.
  const { classList } = panel
  const wraps = ['flow-right-wrap', 'flow-left-wrap'].some((flow) =>
    classList.contains(flow),
  )
  const fixed = ['sized-height', 'grow-height'].some((size) =>
    classList.contains(size),
  )
  if (!wraps || !fixed) return false

  // Measure the children as they would be alone.
  const children = childrenOf(panel)
  for (const child of children) child.style.removeProperty('--room')
  const boxes = children.map((child) => {
    const style = getComputedStyle(child)
    const margins = parseFloat(style.marginTop) + parseFloat(style.marginBottom)
    return { child, margins, left: child.offsetLeft, tall: child.offsetHeight }
  })
  const { paddingTop, paddingBottom } = getComputedStyle(panel)
  const room =
    panel.clientHeight - parseFloat(paddingTop) - parseFloat(paddingBottom)

  // A line starts where the next child is not past the one before.
  const back = classList.contains('flow-left-wrap')
  const lines: (typeof boxes)[] = []
  for (const box of boxes) {
    const before = lines.at(-1)?.at(-1)
    const past =
      before && (back ? box.left < before.left : box.left > before.left)
    if (past) lines.at(-1)?.push(box)
    else lines.push([box])
  }

  // Give each child the room under its line's top.
  let top = 0
  for (const line of lines) {
    const under = Math.max(0, room - top)
    const cut = classList.contains('free-y') ? Infinity : under
    const talls = line.map((box) => Math.min(box.tall + box.margins, cut))
    const height = Math.max(0, ...talls)
    line.forEach(({ child, margins }, i) => {
      // Its line already aligns it in the height of the tallest there.
      const spare = under - height
      const part = { center: 0.5, bottom: 1 }[child.dataset.va ?? ''] ?? 0
      child.style.setProperty('--moved-y', `${spare * part}px`)
      if (Number.isFinite(cut))
        child.style.setProperty(
          '--room',
          `${Math.max(0, (talls[i] ?? 0) - margins)}px`,
        )
    })
    top += height
  }
  return true
}

/** watchers hold what sees the children of each panel that lets them out. */
const watchers = new WeakMap<HTMLElement, IntersectionObserver>()

/**
 * hideOutside hides each child of a panel that lets its children out while it
 * lies wholly outside the panel, and shows them all once the panel does not.
 */
export function hideOutside(panel: HTMLElement, out: boolean): void {
  // Stop watching a panel that holds its children in.
  if (typeof IntersectionObserver !== 'function') return
  const watcher = watchers.get(panel)
  if (!out) {
    watcher?.disconnect()
    watchers.delete(panel)
    if (watcher)
      for (const child of panel.children) child.classList.remove('unseen')
    return
  }
  if (watcher) return

  // See any part of a child come in or the last of it leave.
  const seen = new IntersectionObserver(
    (entries) => {
      for (const { target, rootBounds, intersectionRatio } of entries) {
        if (target.parentElement !== panel) {
          seen.unobserve(target)
          continue
        }
        const empty = !rootBounds?.width || !rootBounds.height
        target.classList.toggle('unseen', !empty && intersectionRatio === 0)
      }
    },
    { root: panel, threshold: [0, 0.0001] },
  )
  watchers.set(panel, seen)
  for (const child of panel.children) seen.observe(child)
}
