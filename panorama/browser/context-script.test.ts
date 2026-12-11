import { expect, test } from 'bun:test'

import type { DomPanel } from './dom.js'
import { installTestDocument } from './test-document.js'

// DomPanel builds on the page's document, which this test stands in for.
installTestDocument()

const { DomPanel: Panel, domPanorama } = await import('./dom.js')

// page puts an anchor on the screen beside a ContextMenuManager. Placement
// reads the anchor's box from the styles set here.
function page() {
  while (document.body.children.length > 0) document.body.children[0]?.remove()
  innerWidth = 1920
  innerHeight = 1080
  const manager = new Panel('Panel', 'ContextMenuManager')
  const anchor = new Panel('Panel', 'anchor')
  document.body.append(manager.element, anchor.element)
  anchor.style.x = '100px'
  anchor.style.y = '40px'
  anchor.style.width = '50px'
  anchor.style.height = '20px'
  return { manager, anchor }
}

function rightClick(panel: DomPanel): MouseEvent {
  const event = new MouseEvent('contextmenu', {
    bubbles: true,
    cancelable: true,
  })
  panel.element.dispatchEvent(event)
  return event
}

test('a ContextMenuScript is the shell beside its anchor', async () => {
  const { manager, anchor } = page()
  const log: string[] = []
  anchor.SetPanelEvent('oncontextmenu', () => {
    log.push('anchor')
  })

  // A right click runs the handler and does not build a menu. The two
  // mechanisms are separate.
  rightClick(anchor)
  expect(log).toEqual(['anchor'])
  expect(manager.FindChild('menu')).toBeNull()

  // The script asks for a menu. It leaves the anchor for the manager,
  // and Contents, id Contents, is where rows go. Sheets select that id.
  anchor.style.contextMenuPosition = 'right'
  const menu = domPanorama.CreatePanel('ContextMenuScript', anchor, 'menu')
  const contentsPanel = menu.GetContentsPanel()
  expect(menu.GetParent()?.id).toBe('ContextMenuManager')
  expect(anchor.FindChild('menu')).toBeNull()
  expect(
    menu.FindChild('SimpleContextMenu')?.BHasClass('SimpleContextMenu'),
  ).toBe(true)
  expect(contentsPanel?.id).toBe('Contents')
  expect(contentsPanel?.GetParent()?.id).toBe('SimpleContextMenu')
  // Stock context menu contents flow down, so the rows do not overlap.
  expect(contentsPanel?.BHasClass('flow-down')).toBe(true)
  expect(contentsPanel?.BHasClass('flow-none')).toBe(false)
  expect(new Panel('Panel', 'plain').GetContentsPanel()).toBeNull()

  // A row added to Contents still activates. The outside layer does not
  // take that click.
  if (!contentsPanel) throw new Error('menu has no contents')
  const row = new Panel('Button', 'row')
  row.SetParent(contentsPanel)
  row.SetPanelEvent('onactivate', () => {
    log.push('row')
  })
  row.element.dispatchEvent(
    new MouseEvent('click', { bubbles: true, cancelable: true }),
  )
  expect(log).toEqual(['anchor', 'row'])
  expect(menu.IsValid()).toBe(true)

  // Once the menu has a size, it sits on the anchor's right: 100 + 50.
  menu.style.width = '80px'
  menu.style.height = '30px'
  await Promise.resolve()
  expect(menu.style.x).toBe('150px')
  expect(menu.style.y).toBe('40px')

  // right does not fit, so the menu flips to the left.
  innerWidth = 200
  anchor.style.contextMenuPosition = 'right'
  const flipped = domPanorama.CreatePanel(
    'ContextMenuScript',
    anchor,
    'flipped',
  )
  flipped.style.width = '80px'
  flipped.style.height = '30px'
  await Promise.resolve()
  expect(flipped.style.x).toBe('20px')
  expect(flipped.style.y).toBe('40px')

  // bottom is the side the anchor asked for, and it fits.
  innerWidth = 1920
  anchor.style.x = '10px'
  anchor.style.y = '10px'
  anchor.style.contextMenuPosition = 'bottom'
  const below = domPanorama.CreatePanel('ContextMenuScript', anchor, 'below')
  below.style.width = '30px'
  below.style.height = '30px'
  await Promise.resolve()
  expect(below.style.x).toBe('10px')
  expect(below.style.y).toBe('30px')
})

test('an outside click or DismissAllContextMenus closes the menu', async () => {
  const { manager, anchor } = page()
  const open = () => {
    const menu = domPanorama.CreatePanel('ContextMenuScript', anchor, 'menu')
    menu.style.width = '40px'
    menu.style.height = '20px'
    return menu
  }

  // The layer behind the menu is the outside click.
  let menu = open()
  await Promise.resolve()
  const layer = manager.FindChild('ContextMenuDismiss')
  layer?.element.dispatchEvent(
    new MouseEvent('click', { bubbles: true, cancelable: true }),
  )
  expect(menu.IsValid()).toBe(false)
  expect(manager.FindChild('ContextMenuDismiss')).toBeNull()

  // The event closes every menu that is still open.
  menu = open()
  const other = open()
  domPanorama.DispatchEvent('DismissAllContextMenus')
  expect(menu.IsValid()).toBe(false)
  expect(other.IsValid()).toBe(false)

  // Escape alone leaves the menu up. Focusing a child is enough: oncancel
  // on the menu still hears it, without SetAcceptsFocus.
  menu = open()
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  expect(menu.IsValid()).toBe(true)
  const row = new Panel('Button', 'row')
  const contents = menu.GetContentsPanel()
  if (!contents) throw new Error('menu has no contents')
  row.SetParent(contents)
  menu.SetPanelEvent('oncancel', () => menu.DeleteAsync(0))
  expect(row.SetFocus()).toBe(true)
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  expect(menu.IsValid()).toBe(false)
})

test('a second right click closes the menu and does not open another', () => {
  const { manager, anchor } = page()
  const opened: string[] = []
  anchor.SetPanelEvent('oncontextmenu', () => {
    opened.push('open')
    domPanorama.CreatePanel('ContextMenuScript', anchor, 'menu')
  })

  // The first right click opens it and hides the browser menu.
  const first = rightClick(anchor)
  expect(first.defaultPrevented).toBe(true)
  expect(opened).toEqual(['open'])
  expect(manager.FindChild('menu')?.IsValid()).toBe(true)

  // The next one, on the anchor or on the layer over the page, only closes.
  const second = rightClick(anchor)
  expect(second.defaultPrevented).toBe(true)
  expect(opened).toEqual(['open'])
  expect(manager.FindChild('menu')).toBeNull()

  anchor.SetPanelEvent('oncontextmenu', () => {
    opened.push('again')
    domPanorama.CreatePanel('ContextMenuScript', anchor, 'menu')
  })
  rightClick(anchor)
  const layer = manager.FindChild('ContextMenuDismiss')
  const onLayer = new MouseEvent('contextmenu', {
    bubbles: true,
    cancelable: true,
  })
  layer?.element.dispatchEvent(onLayer)
  expect(onLayer.defaultPrevented).toBe(true)
  expect(opened).toEqual(['open', 'again'])
  expect(manager.FindChild('menu')).toBeNull()
})

test('a created ContextMenuManager is inside the stage', async () => {
  while (document.body.children.length > 0) document.body.children[0]?.remove()
  const stage = document.createElement('div')
  stage.id = 'stage'
  document.body.append(stage)
  const anchor = new Panel('Panel', 'anchor')
  stage.append(anchor.element)
  anchor.style.x = '10px'
  anchor.style.y = '10px'
  anchor.style.width = '40px'
  anchor.style.height = '20px'

  // No manager was on the page, so the preview adds one in the stage,
  // where the screen's scale applies.
  const menu = domPanorama.CreatePanel('ContextMenuScript', anchor, 'menu')
  expect(menu.GetParent()?.id).toBe('ContextMenuManager')
  expect(menu.GetParent()?.element.parentElement).toBe(stage)

  menu.style.width = '20px'
  menu.style.height = '10px'
  await Promise.resolve()
  expect(menu.style.x).toBe('50px')
  expect(menu.style.y).toBe('10px')
})
