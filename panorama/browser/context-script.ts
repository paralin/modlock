// A ContextMenuScript is the game's context menu panel. A script creates one
// from whatever event it likes; this is not the oncontextmenu dispatch.
// The menu leaves the anchor's layout and sits under ContextMenuManager.
// A click outside it dismisses it. Escape does not, unless a focused
// descendant's oncancel dismisses it.

import type { DomPanel } from './dom.js'

const sides = ['right', 'left', 'bottom', 'top'] as const
type Side = (typeof sides)[number]

const opposite: Record<Side, Side> = {
  right: 'left',
  left: 'right',
  bottom: 'top',
  top: 'bottom',
}

interface Box {
  readonly x: number
  readonly y: number
  readonly width: number
  readonly height: number
}

const contents = new WeakMap<DomPanel, DomPanel>()
const anchors = new WeakMap<DomPanel, DomPanel>()
const layers = new WeakMap<DomPanel, DomPanel>()
const open = new Set<DomPanel>()

function isSide(value: string): value is Side {
  return (sides as readonly string[]).includes(value)
}

// positionOrder is the sides a menu tries, from the anchor's
// contextMenuPosition. An empty value is the game's default, right then
// left then bottom then top. A shorter list tries each named side, then
// its opposite, then the rest of that default.
function positionOrder(specified: string | undefined): Side[] {
  const named = (specified ?? '').trim().split(/\s+/).filter(isSide)
  const order: Side[] = []
  const add = (side: Side) => {
    if (!order.includes(side)) order.push(side)
  }
  if (named.length === 0) return [...sides]
  for (const side of named) add(side)
  for (const side of named) add(opposite[side])
  for (const side of sides) add(side)
  return order
}

/** contextContents is the Contents panel a ContextMenuScript's script fills. */
export function contextContents(menu: DomPanel): DomPanel | null {
  return contents.get(menu) ?? null
}

/** contextMenusOpen reports whether a context menu is still on the page. */
export function contextMenusOpen(): boolean {
  for (const menu of open) if (menu.IsValid()) return true
  return false
}

/**
 * mountContextMenu builds the stock shell, reparents the menu under
 * ContextMenuManager, and places it beside the anchor. create makes a
 * child panel; findManager is the page's ContextMenuManager, if it has one.
 */
export function mountContextMenu(
  menu: DomPanel,
  anchor: DomPanel,
  create: (id: string) => DomPanel,
  findManager: () => DomPanel | null,
): void {
  // SimpleContextMenu wraps Contents. Scripts add rows to Contents, and
  // stock and mod sheets select that id, as in #Contents .TradeSendRow.
  // The contents flow down, which keeps the rows from overlapping. The
  // manager does not keep the anchor's sheets.
  const simple = create('SimpleContextMenu')
  simple.AddClass('SimpleContextMenu')
  simple.SetParent(menu)
  const contentsPanel = create('Contents')
  contentsPanel.AddClass('ContextMenuBody')
  contentsPanel.style.flowChildren = 'down'
  contentsPanel.SetParent(simple)
  contents.set(menu, contentsPanel)
  anchors.set(menu, anchor)

  // The menu is not part of the anchor's layout. It lives under the
  // page's ContextMenuManager, or one added over the stage.
  const manager = managerFor(create, findManager)
  const layer = create('ContextMenuDismiss')
  layer.AddClass('ContextMenuDismiss')
  layer.SetParent(manager)
  layer.style.width = '100%'
  layer.style.height = '100%'
  layer.style.x = '0px'
  layer.style.y = '0px'
  layer.element.addEventListener('click', (event) => {
    event.preventDefault()
    event.stopPropagation()
    dismiss(menu)
  })
  layers.set(menu, layer)
  menu.SetParent(manager)
  menu.element.style.zIndex = '1'
  open.add(menu)

  // Place it once the script has filled Contents, so the size it measures
  // includes those rows. A menu deleted before then stays dismissed.
  queueMicrotask(() => {
    const kept = anchors.get(menu)
    if (!menu.IsValid() || !kept) return
    place(menu, kept)
  })
}

/** dismissAllContextMenus closes every open menu and its dismiss layer. */
export function dismissAllContextMenus(): void {
  for (const menu of Array.from(open)) dismiss(menu)
}

// managerFor is the ContextMenuManager the menu is reparented under. One
// the page already has wins; otherwise the preview adds one over the stage,
// so the menu scales with the screen instead of sitting on the raw page.
function managerFor(
  create: (id: string) => DomPanel,
  findManager: () => DomPanel | null,
): DomPanel {
  const found = findManager()
  if (found?.IsValid()) return found
  const manager = create('ContextMenuManager')
  manager.hittest = false
  manager.element.style.position = 'fixed'
  manager.element.style.left = '0px'
  manager.element.style.top = '0px'
  manager.element.style.width = '100%'
  manager.element.style.height = '100%'
  const stage = stageElement()
  ;(stage ?? document.body).append(manager.element)
  return manager
}

// place puts the menu on the first side of the anchor that fits on the
// stage. Positions are in the stage's units, which the page may scale.
function place(menu: DomPanel, anchor: DomPanel): void {
  // The anchor names the order. The menu's box is whatever it has grown to.
  const order = positionOrder(anchor.style.contextMenuPosition)
  const anchorBox = box(anchor)
  const menuBox = box(menu)
  const screen = screenOf()
  const chosen =
    order.find((side) => fits(at(side, anchorBox, menuBox), menuBox, screen)) ??
    order[0] ??
    'right'
  const spot = at(chosen, anchorBox, menuBox)
  menu.style.x = `${Math.round(spot.x)}px`
  menu.style.y = `${Math.round(spot.y)}px`
}

function box(panel: DomPanel): Box {
  return toStage(panel.element.getBoundingClientRect())
}

// stageElement is the preview's scaled screen, when this page has one.
function stageElement(): HTMLElement | null {
  const found = document.getElementById('stage')
  return found instanceof HTMLElement ? found : null
}

// toStage converts a window box into the stage's units. A stage with no
// laid-out width, such as a test, keeps the box as measured.
function toStage(rect: DOMRect): Box {
  const stage = stageElement()
  const width = stage?.offsetWidth ?? 0
  const bounds = stage?.getBoundingClientRect()
  const scale = bounds && width ? bounds.width / width : 0
  if (!stage || !bounds || !scale) {
    return { x: rect.left, y: rect.top, width: rect.width, height: rect.height }
  }
  return {
    x: (rect.left - bounds.left) / scale,
    y: (rect.top - bounds.top) / scale,
    width: rect.width / scale,
    height: rect.height / scale,
  }
}

function screenOf(): { width: number; height: number } {
  const stage = stageElement()
  if (stage && stage.offsetWidth > 0 && stage.offsetHeight > 0) {
    return { width: stage.offsetWidth, height: stage.offsetHeight }
  }
  return {
    width: globalThis.innerWidth ?? 1920,
    height: globalThis.innerHeight ?? 1080,
  }
}

function at(side: Side, anchor: Box, menu: Box): { x: number; y: number } {
  switch (side) {
    case 'right':
      return { x: anchor.x + anchor.width, y: anchor.y }
    case 'left':
      return { x: anchor.x - menu.width, y: anchor.y }
    case 'bottom':
      return { x: anchor.x, y: anchor.y + anchor.height }
    case 'top':
      return { x: anchor.x, y: anchor.y - menu.height }
  }
}

function fits(
  spot: { x: number; y: number },
  menu: Box,
  screen: { width: number; height: number },
): boolean {
  return (
    spot.x >= 0 &&
    spot.y >= 0 &&
    spot.x + menu.width <= screen.width &&
    spot.y + menu.height <= screen.height
  )
}

function dismiss(menu: DomPanel): void {
  if (!open.delete(menu)) return
  layers.get(menu)?.DeleteAsync(0)
  layers.delete(menu)
  anchors.delete(menu)
  contents.delete(menu)
  menu.DeleteAsync(0)
}
