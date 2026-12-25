// A ContextMenuScript is the game's context menu panel. A script creates one
// from whatever event it likes; this is not the oncontextmenu dispatch. The
// menu leaves the anchor's layout and sits under ContextMenuManager, above a
// layer that takes the click outside it. Escape closes it only when a focused
// descendant's oncancel deletes it.

import { DomPanel } from '../panel/panel.js'
import { type Box, placeMenu, type Size } from './placement.js'

/**
 * Mounted is an open menu: the panel its script fills, the layer behind it,
 * and the observers that end with it.
 */
interface Mounted {
  readonly contents: DomPanel
  readonly layer: DomPanel
  readonly observers: readonly { disconnect(): void }[]
}

/**
 * open holds each menu still on the page. A menu leaves it, with its layer
 * and observers, however the menu is deleted.
 */
const open = new Map<DomPanel, Mounted>()

/** contextContents is the Contents panel an open menu's script fills. */
export function contextContents(menu: DomPanel): DomPanel | null {
  return open.get(menu)?.contents ?? null
}

/**
 * dismissAllContextMenus closes every open menu and its layer, and reports
 * whether one was still on the page.
 */
export function dismissAllContextMenus(): boolean {
  const menus = [...open.keys()]
  const shown = menus.some(onPage)
  menus.forEach(dismiss)
  return shown
}

/**
 * mountContextMenu builds the stock shell, reparents the menu under
 * ContextMenuManager, and places it beside the anchor whenever its size
 * changes.
 */
export function mountContextMenu(menu: DomPanel, anchor: DomPanel): void {
  // SimpleContextMenu wraps Contents, where scripts add rows. Stock and mod
  // sheets select that id, as in #Contents .TradeSendRow; the preview's own
  // look selects the ContextMenuBody class. The rows flow down, so they do
  // not overlap.
  const simple = new DomPanel('Panel', 'SimpleContextMenu')
  simple.AddClass('SimpleContextMenu')
  simple.SetParent(menu)
  const contents = new DomPanel('Panel', 'Contents')
  contents.AddClass('ContextMenuBody')
  contents.style.flowChildren = 'down'
  contents.SetParent(simple)

  // The layer behind the menu covers the screen and takes the outside
  // click. The menu leaves the anchor's layout for the manager, which does
  // not keep the anchor's sheets.
  const manager = menuManager()
  const layer = new DomPanel('Panel', 'ContextMenuDismiss')
  layer.AddClass('ContextMenuDismiss')
  layer.element.addEventListener('click', (event) => {
    event.preventDefault()
    event.stopPropagation()
    dismiss(menu)
  })
  layer.SetParent(manager)
  menu.SetParent(manager)

  // Deleting the menu by any path, such as an oncancel that calls
  // DeleteAsync, takes it out of the manager, which ends the menu. A
  // resize, such as rows the script adds later, places it again.
  const removed = new MutationObserver(() => {
    if (!onPage(menu)) dismiss(menu)
  })
  removed.observe(manager.element, { childList: true })
  const observers: { disconnect(): void }[] = [removed]
  const place = () => {
    if (onPage(menu)) placeBeside(menu, anchor)
  }
  if (typeof ResizeObserver === 'function') {
    const resized = new ResizeObserver(place)
    resized.observe(menu.element)
    observers.push(resized)
  }
  open.set(menu, { contents, layer, observers })

  // Place it once the script has filled Contents, so the size it measures
  // includes those rows.
  queueMicrotask(place)
}

function onPage(menu: DomPanel): boolean {
  return menu.IsValid() && menu.element.isConnected
}

/**
 * dismiss closes a menu that is still on record, once: it stops watching the
 * menu and deletes the menu with its layer.
 */
function dismiss(menu: DomPanel): void {
  // Take the menu off the record first, so a removal the deletes below cause
  // finds nothing left to dismiss.
  const mounted = open.get(menu)
  if (!mounted) return
  open.delete(menu)
  for (const observer of mounted.observers) observer.disconnect()
  mounted.layer.DeleteAsync(0)
  menu.DeleteAsync(0)
}

/**
 * menuManager is the ContextMenuManager the menu is reparented under. One
 * the page already has wins; otherwise the preview adds one over the stage,
 * so the menu scales with the screen instead of sitting on the raw page.
 */
function menuManager(): DomPanel {
  // Use the page's manager, or add one over the stage.
  const found = DomPanel.of(
    document.querySelector('[data-id="ContextMenuManager"]'),
  )
  if (found?.IsValid()) return found
  const manager = new DomPanel('Panel', 'ContextMenuManager')
  manager.hittest = false
  ;(stageElement() ?? document.body).append(manager.element)
  return manager
}

/**
 * placeBeside moves the menu to placeMenu's spot, in the stage's units,
 * which the page may scale.
 */
function placeBeside(menu: DomPanel, anchor: DomPanel): void {
  const spot = placeMenu(
    anchor.style.contextMenuPosition,
    box(anchor),
    box(menu),
    screenSize(),
  )
  menu.style.x = `${Math.round(spot.x)}px`
  menu.style.y = `${Math.round(spot.y)}px`
}

/** stageElement is the preview's scaled screen, when this page has one. */
function stageElement(): HTMLElement | null {
  const found = document.getElementById('stage')
  return found instanceof HTMLElement ? found : null
}

/**
 * box is a panel's measured box in the stage's units. A page with no laid
 * out stage keeps the box as measured.
 */
function box(panel: DomPanel): Box {
  // Measure the panel and the stage, and the scale the page draws it at.
  const rect = panel.element.getBoundingClientRect()
  const stage = stageElement()
  const bounds = stage?.getBoundingClientRect()
  const scale =
    stage?.offsetWidth && bounds ? bounds.width / stage.offsetWidth : 0
  if (!bounds || !scale) {
    return { x: rect.left, y: rect.top, width: rect.width, height: rect.height }
  }
  return {
    x: (rect.left - bounds.left) / scale,
    y: (rect.top - bounds.top) / scale,
    width: rect.width / scale,
    height: rect.height / scale,
  }
}

/** screenSize is the stage's size, or the window's on a page without one. */
function screenSize(): Size {
  const stage = stageElement()
  if (stage?.offsetWidth && stage.offsetHeight) {
    return { width: stage.offsetWidth, height: stage.offsetHeight }
  }
  return { width: innerWidth, height: innerHeight }
}
