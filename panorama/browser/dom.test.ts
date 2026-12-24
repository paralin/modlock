import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { afterAll, expect, test } from 'bun:test'

import { kebab } from '../src/props.js'
import type { DomPanel } from './dom.js'

// DomPanel builds on the page's document, so the test gives it one. dom.ts
// keeps state for the page, such as its Escape listener, so this is the one
// test file that registers a page and imports it. happy-dom has no
// FontFaceSet; its fonts are always ready.
GlobalRegistrator.register()
afterAll(() => GlobalRegistrator.unregister())
Object.defineProperty(document, 'fonts', {
  value: { ready: Promise.resolve(), load: () => Promise.resolve([]) },
})

const { DomPanel: Panel, domPanorama } = await import('./dom.js')
const { ownedProperties } = await import('./css.js')

/** Handler is a panel's oncontextmenu. */
type Handler = (...args: unknown[]) => boolean | void

// tree builds a card holding a label, under a root, on the page, and logs
// each oncontextmenu the panels run and the arguments they receive.
function tree() {
  // Put a label in a card in a root on the page.
  const root = new Panel('Panel', 'root')
  const card = new Panel('Panel', 'card')
  const label = new Panel('Label', 'label')
  card.SetParent(root)
  label.SetParent(card)
  document.body.append(root.element)

  // Record each oncontextmenu that runs, and what it receives.
  const log: string[] = []
  const args: unknown[][] = []
  const on = (panel: DomPanel, handler?: Handler) =>
    panel.SetPanelEvent('oncontextmenu', (...received) => {
      log.push(panel.id)
      args.push(received)
      return handler?.(...received)
    })

  // Send the page a right click at a panel or an element.
  const rightClick = (panel: DomPanel | Element) => {
    const element = panel instanceof Panel ? panel.element : panel
    const event = new MouseEvent('contextmenu', {
      bubbles: true,
      cancelable: true,
    })
    element.dispatchEvent(event)
    return event
  }
  return { root, card, label, log, args, on, rightClick }
}

test('a right click runs the innermost oncontextmenu', () => {
  // Listen on the root and the card.
  const { root, card, label, log, args, on, rightClick } = tree()
  on(root)

  // A handler may refuse the click and still count as the one that ran.
  on(card, () => false)

  // The label has no handler, so the card's runs and the root's does not.
  // It is called with no arguments, as onactivate is, and the browser menu
  // stays hidden.
  let event = rightClick(label)
  expect(event.defaultPrevented).toBe(true)
  expect(log.splice(0)).toEqual(['card'])
  expect(args.splice(0)).toEqual([[]])

  // The panel under the pointer wins when a script registers its own
  // handler, the same slot a layout attribute uses.
  domPanorama.RegisterEventHandler('oncontextmenu', label, (...received) => {
    log.push(label.id)
    args.push(received)
  })
  event = rightClick(label)
  expect(event.defaultPrevented).toBe(true)
  expect(log.splice(0)).toEqual(['label'])
  expect(args.splice(0)).toEqual([[]])

  // A disabled panel is skipped, so the panel above it hears the click.
  label.enabled = false
  card.enabled = false
  event = rightClick(label)
  expect(event.defaultPrevented).toBe(true)
  expect(log.splice(0)).toEqual(['root'])
  expect(args.splice(0)).toEqual([[]])

  // With no enabled handler, nothing runs and the browser menu is left alone.
  root.enabled = false
  event = rightClick(label)
  expect(event.defaultPrevented).toBe(false)
  expect(log).toEqual([])
  expect(args).toEqual([])
})

test('a number entry text field keeps the browser menu', () => {
  // Build a number entry that would open a menu of its own.
  const { root, log, on, rightClick } = tree()
  const entry = domPanorama.CreatePanel('NumberEntry', root, 'count')
  on(entry)
  const field = entry.element.querySelector('input.p-NumberEntryField')
  const step = entry.element.querySelector('button.p-NumberEntryStep')

  // The text portion does not run the entry's oncontextmenu, and the
  // browser's own menu is left to show.
  const onField = rightClick(field!)
  expect(onField.defaultPrevented).toBe(false)
  expect(log.splice(0)).toEqual([])

  // The + and - buttons are the entry, so its handler runs.
  const onStep = rightClick(step!)
  expect(onStep.defaultPrevented).toBe(true)
  expect(log).toEqual(['count'])
})

// page puts an anchor on the screen beside a ContextMenuManager.
function page() {
  // Start an empty page with a menu manager and an anchor.
  document.body.replaceChildren()
  const manager = new Panel('Panel', 'ContextMenuManager')
  const anchor = new Panel('Panel', 'anchor')
  document.body.append(manager.element, anchor.element)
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

function click(panel: DomPanel): void {
  panel.element.dispatchEvent(
    new MouseEvent('click', { bubbles: true, cancelable: true }),
  )
}

// settle lets the page's observers hear what the test just did.
const settle = () => Promise.resolve()

test('a ContextMenuScript is the shell beside its anchor', () => {
  // Listen on the anchor, which only its own handler may answer.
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

  // The script asks for a menu. It leaves the anchor for the manager, and
  // Contents, which flows down, is where rows go.
  const menu = domPanorama.CreatePanel('ContextMenuScript', anchor, 'menu')
  const contents = menu.GetContentsPanel()
  expect(menu.GetParent()).toBe(manager)
  expect(anchor.FindChild('menu')).toBeNull()

  // Rows go in Contents, which only a context menu has.
  expect(contents?.id).toBe('Contents')
  expect(contents?.GetParent()?.id).toBe('SimpleContextMenu')
  expect(contents?.GetParent()?.BHasClass('SimpleContextMenu')).toBe(true)
  expect(contents?.BHasClass('flow-down')).toBe(true)
  expect(new Panel('Panel', 'plain').GetContentsPanel()).toBeNull()

  // A row added to Contents still activates. The layer behind the menu
  // does not take that click.
  if (!contents) throw new Error('menu has no contents')
  const row = new Panel('Button', 'row')
  row.SetParent(contents)
  row.SetPanelEvent('onactivate', () => {
    log.push('row')
  })
  click(row)
  expect(log).toEqual(['anchor', 'row'])
  expect(menu.IsValid()).toBe(true)
})

test('a menu closes with its layer however it goes', async () => {
  // Open menus on the anchor, and find the layers under them.
  const { manager, anchor } = page()
  const open = () =>
    domPanorama.CreatePanel('ContextMenuScript', anchor, 'menu')
  const layers = () =>
    manager.Children().filter((child) => child.id === 'ContextMenuDismiss')

  // The layer behind the menu is the outside click.
  let menu = open()
  const layer = manager.FindChild('ContextMenuDismiss')
  if (!layer) throw new Error('menu has no layer')
  click(layer)
  expect(menu.IsValid()).toBe(false)
  expect(layers()).toEqual([])

  // The event closes every menu that is still open.
  menu = open()
  const other = open()
  expect(layers()).toHaveLength(2)
  domPanorama.DispatchEvent('DismissAllContextMenus')
  expect(menu.IsValid()).toBe(false)
  expect(other.IsValid()).toBe(false)
  expect(layers()).toEqual([])

  // Escape alone leaves the menu up. A focused row's Escape reaches the
  // menu's oncancel, without SetAcceptsFocus, and the menu deleting itself
  // takes its layer too, so the next click is not swallowed.
  menu = open()
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  expect(menu.IsValid()).toBe(true)

  // Focus a row inside the menu and press Escape again.
  const row = new Panel('Button', 'row')
  const contents = menu.GetContentsPanel()
  if (!contents) throw new Error('menu has no contents')
  row.SetParent(contents)
  menu.SetPanelEvent('oncancel', () => menu.DeleteAsync(0))
  expect(row.SetFocus()).toBe(true)
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  expect(menu.IsValid()).toBe(false)

  // The layer goes with the menu.
  await settle()
  expect(layers()).toEqual([])
  expect(menu.GetContentsPanel()).toBeNull()

  // A manager clearing its children ends the menus it held, so the next
  // right click opens a menu instead of closing one.
  open()
  manager.RemoveAndDeleteChildren()
  await settle()
  const opened: string[] = []
  anchor.SetPanelEvent('oncontextmenu', () => {
    opened.push('open')
  })
  rightClick(anchor)
  expect(opened).toEqual(['open'])
})

test('a second right click closes the menu and does not open another', () => {
  // Open a menu at each right click on the anchor.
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

  // Open another, then close it from the layer.
  rightClick(anchor)
  const layer = manager.FindChild('ContextMenuDismiss')
  if (!layer) throw new Error('menu has no layer')
  expect(rightClick(layer).defaultPrevented).toBe(true)
  expect(opened).toEqual(['open', 'open'])
  expect(manager.FindChild('menu')).toBeNull()
})

test('a menu is placed beside its anchor and again when it grows', () => {
  // The test sets each box the page measures, and reports each resize the
  // way the page's observer would.
  const resized: (() => void)[] = []
  const { ResizeObserver: Observer, innerWidth: width } = globalThis
  globalThis.ResizeObserver = class {
    constructor(callback: ResizeObserverCallback) {
      resized.push(() => callback([], this))
    }
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  const resize = () => {
    for (const callback of resized) callback()
  }
  const measure = (panel: DomPanel, box: [number, number, number, number]) => {
    panel.element.getBoundingClientRect = () => new DOMRect(...box)
  }
  try {
    // An 80 wide menu fits on the right of an anchor at 200 on a screen
    // 350 wide.
    const { anchor } = page()
    measure(anchor, [200, 40, 50, 20])
    innerWidth = 350
    const menu = domPanorama.CreatePanel('ContextMenuScript', anchor, 'menu')
    measure(menu, [0, 0, 80, 30])
    resize()
    expect([menu.style.x, menu.style.y]).toEqual(['250px', '40px'])

    // Rows that widen it past the screen's edge flip it to the left.
    measure(menu, [0, 0, 120, 30])
    resize()
    expect([menu.style.x, menu.style.y]).toEqual(['80px', '40px'])
  } finally {
    globalThis.ResizeObserver = Observer
    innerWidth = width
  }
})

test('a created ContextMenuManager is inside the stage', () => {
  // Put an anchor on a stage that has no menu manager.
  document.body.replaceChildren()
  const stage = document.createElement('div')
  stage.id = 'stage'
  document.body.append(stage)
  const anchor = new Panel('Panel', 'anchor')
  stage.append(anchor.element)

  // No manager was on the page, so the preview adds one in the stage,
  // where the screen's scale applies.
  const menu = domPanorama.CreatePanel('ContextMenuScript', anchor, 'menu')
  expect(menu.GetParent()?.id).toBe('ContextMenuManager')
  expect(menu.GetParent()?.element.parentElement).toBe(stage)
})

test('a child already in place is not moved', () => {
  // Put two children in a parent on the page.
  document.body.replaceChildren()
  const parent = new Panel('Panel', 'parent')
  const [first, second] = [new Panel('Panel', 'a'), new Panel('Panel', 'b')]
  first.SetParent(parent)
  second.SetParent(parent)
  document.body.append(parent.element)

  // Moving an element ends its transitions, so watch for the move itself.
  const observer = new MutationObserver(() => {})
  observer.observe(parent.element, { childList: true })
  parent.MoveChildAfter(second, first)
  parent.MoveChildBefore(first, second)
  expect(observer.takeRecords()).toHaveLength(0)

  // A real change of order still moves it.
  parent.MoveChildAfter(first, second)
  expect(parent.Children().map(({ id }) => id)).toEqual(['b', 'a'])
  observer.disconnect()
})

/**
 * twoWriters are the CSS properties that two rows still write, so the later
 * write undoes the earlier.
 */
const twoWriters = [
  'background-image',
  'background-size',
  'background-color',
  'mask-image',
]

test('one row writes each CSS property', () => {
  // The background shorthand resets the properties that spell it out.
  const parts = ['background-image', 'background-size', 'background-color']
  const owned = ownedProperties()
    .flat()
    .flatMap((name) => (name === 'background' ? parts : [name]))
  const twice = owned.filter((name, at) => owned.indexOf(name) !== at)
  expect(new Set(twice)).toEqual(new Set(twoWriters))
})

test("no code but css.ts writes a panel's CSS that a row owns", async () => {
  // A panel's element is the only one named element here. stage.ts scales the
  // page's own, which is not a panel.
  const owned = new Set(ownedProperties().flat())
  const writes =
    /\belement\.style\.(?:setProperty\(\s*'([^']+)'|(\w+)\s*=[^=])/g
  const found: string[] = []
  for (const file of new Bun.Glob('*.ts').scanSync(import.meta.dir)) {
    if (/^(css|stage)\.ts$|\.test\.ts$/.test(file)) continue
    const source = await Bun.file(`${import.meta.dir}/${file}`).text()
    for (const [, property, name] of source.matchAll(writes)) {
      const css = property ?? kebab(name!)
      if (owned.has(css)) found.push(`${file}: ${css}`)
    }
  }
  expect(found).toEqual([])
})

test('a wash color tints the image and keeps its shape', () => {
  // A tint alone leaves a panel without an image as it is.
  const image = new Panel('Image', 'image')
  image.style.washColor = '#6dffc0'
  expect(image.element.style.maskImage).toBe('')

  // The image may come after the color, and the tint covers only the image.
  image.SetImage('/images/star.png')
  const { style } = image.element
  expect(style.backgroundBlendMode).toBe('multiply')
  expect(style.maskImage).toContain('star.png')

  // The renderer clears a color by writing none, and the image stays.
  image.style.washColor = 'none'
  expect([style.maskImage, style.backgroundColor]).toEqual(['', ''])
  expect(style.backgroundImage).toContain('star.png')
})

test('a callback for the next frame waits for a paint', async () => {
  // Record the order: the frame that paints comes before the callback.
  const order: string[] = []
  await new Promise<void>((done) => {
    domPanorama.Schedule(0, () => {
      order.push('callback')
      done()
    })
    requestAnimationFrame(() => order.push('paint'))
  })
  expect(order).toEqual(['paint', 'callback'])
})
