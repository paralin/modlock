import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { afterAll, describe, expect, spyOn, test } from 'bun:test'

import { Screen } from '../../src/wasm/ui/ui.pb.js'
import { createDrawing } from '../src/draw.js'
import { kebab } from '../src/props.js'
import type { DomPanel } from './dom.js'

// DomPanel builds on the page's document, so the test gives it one. dom.ts
// keeps state for the page, such as its Escape listener, so this is the one
// test file that registers a page and imports it. happy-dom has no
// FontFaceSet; its fonts are always ready.
GlobalRegistrator.register({ url: 'http://localhost/' })
afterAll(() => GlobalRegistrator.unregister())
Object.defineProperty(document, 'fonts', {
  value: { ready: Promise.resolve(), load: () => Promise.resolve([]) },
})

const {
  DomPanel: Panel,
  domPanorama,
  layoutFile,
  layoutPath,
  sheetPath,
} = await import('./dom.js')
const { ownedProperties, writeStyle } = await import('./css.js')
const { control } = await import('./controls.js')
const { inputOf } = await import('./inputs.js')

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

test('one row writes each CSS property', () => {
  const owned = ownedProperties().flat()
  expect(owned.filter((name, at) => owned.indexOf(name) !== at)).toEqual([])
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

/** styled returns a new panel's element with each Panorama style written. */
function styled(type: string, styles: Record<string, string>) {
  const panel = new Panel(type, 'panel')
  panel.applyStyle(styles)
  return { panel, css: panel.element.style }
}

test('a radial clip and a tint both cut an image, whichever comes last', () => {
  // A cooldown sweeps over a tinted icon.
  const clip = 'radial( 50% 50%, 0deg, 90deg )'
  const { panel, css } = styled('Image', { clip, washColor: '#6dffc0' })
  panel.SetImage('/images/star.png')
  expect(css.maskImage).toContain('star.png')
  expect(css.maskImage).toContain('conic-gradient')
  expect(css.getPropertyValue('mask-composite')).toBe('intersect')

  // Another icon keeps the sweep, and so does an icon without its tint.
  panel.SetImage('/images/moon.png')
  expect(css.maskImage).toContain('moon.png')
  expect(css.maskImage).toContain('conic-gradient')
  panel.style.washColor = 'none'
  expect(css.maskImage).toStartWith('conic-gradient')
  expect(css.getPropertyValue('mask-composite')).toBe('')
})

test('a transition names the CSS property that moves', () => {
  const { css } = styled('Panel', {
    transitionProperty:
      'x, y, wash-color, brightness, blur, pre-transform-rotate2d, opacity',
  })
  expect(css.transitionProperty).toBe(
    'left, top, background-color, filter, filter, rotate, opacity',
  )
})

test('an image shows over its color or gradient, whichever comes last', () => {
  // A color set after the image leaves the image there.
  const { panel, css } = styled('Image', {})
  panel.SetImage('/images/star.png')
  panel.style.backgroundColor = '#112233'
  expect(css.backgroundImage).toContain('star.png')
  expect(css.backgroundColor).toBe('#112233')

  // A gradient lies behind it.
  panel.style.backgroundColor =
    'gradient( linear, 0% 0%, 0% 100%, from( #000000 ), to( #ffffff ) )'
  expect(css.backgroundImage).toMatch(/^url\(.*star\.png.*\), linear-gradient/)
  expect(css.backgroundColor).toBe('')
})

test('a panel at rest takes its place in the flow again', () => {
  // The renderer gives a dropped offset its resting value, 0px.
  const { panel, css } = styled('Panel', { x: '40px', y: '0px' })
  expect(css.position).toBe('absolute')
  panel.style.x = '0px'
  expect(css.position).toBe('')

  // The offset stays written, so the panel eases from one place to the other.
  expect([css.left, css.top]).toEqual(['0px', '0px'])
})

test("a binding reaches a layout's panels once its scripts have run", async () => {
  // Serve a layout whose script builds the panel that the binding names.
  const files: Record<string, string> = {
    '/layout/arena/board.xml':
      '<root><scripts>' +
      '<include src="s2r://panorama/scripts/arena/board.vjs" />' +
      '</scripts><Panel /></root>',
    '/scripts/arena/board.js':
      "$.CreatePanel('Label', $.GetContextPanel(), 'title').text = 'Board'",
  }
  const { fetch } = globalThis
  const asked: string[] = []
  globalThis.fetch = ((path: string) => {
    asked.push(path)
    return Promise.resolve(new Response(files[path] ?? ''))
  }) as unknown as typeof fetch
  const logged: string[] = []
  const panorama = { ...domPanorama, Msg: (line: string) => logged.push(line) }

  // Draw once. The layout has no panels yet, and nothing says one is missing.
  const root = new Panel('Panel', 'root')
  document.body.append(root.element)
  const layouts = { url: () => '/layout/arena/board.xml', addon: () => null }
  const drawing = createDrawing(panorama, root, () => {}, {
    ...layouts,
    unloaded() {},
  })
  drawing.draw(
    Screen.fromJson({
      trees: [
        {
          mod: 'arena',
          nodes: [
            { id: '', children: ['board'] },
            {
              id: 'board',
              kind: 'KIND_LAYOUT',
              layout: 'board.xml',
              bindings: [{ panel: 'title', text: 'Round 2' }],
            },
          ],
        },
      ],
    }),
  )
  try {
    // The page fetches the layout, then its script, and binds without a draw.
    for (let turn = 0; turn < 20; turn++) await Promise.resolve()
    await new Promise((done) => setTimeout(done, 0))
    const title = root.FindChildTraverse('title')
    expect(asked).toHaveLength(2)
    expect(title?.text).toBe('Round 2')
    expect(logged).toEqual([])
  } finally {
    globalThis.fetch = fetch
  }
})

test("a bound press sends its action, and a list's window its focus", () => {
  const press = { mod: 'arena', node: 'board', action: 'buy', payload: '' }
  expect(inputOf({ case: 'action', value: press })).toEqual({
    body: { case: 'press', value: press },
  })
  const rows = { node: 'rows', first: 3, count: 20, focus: 'ada' }
  expect(inputOf({ case: 'window', value: { mod: 'arena', ...rows } })).toEqual(
    {
      body: {
        case: 'window',
        value: { mod: 'arena', event: { player: 0, ...rows } },
      },
    },
  )
})

test('a label that shrinks to fit keeps its line height', async () => {
  // The page fits the label a frame after it is drawn.
  const { css } = styled('Label', {
    fontSize: '20px',
    lineHeight: '30px',
    textOverflow: 'shrink',
  })
  await new Promise(requestAnimationFrame)
  await new Promise(requestAnimationFrame)
  expect([css.fontSize, css.lineHeight]).toEqual(['20px', '30px'])
})

test('a panel gets its color back when its tint goes', () => {
  // The tint stands in for the color while there is one.
  const { panel, css } = styled('Image', { backgroundColor: '#112233' })
  panel.SetImage('/images/star.png')
  panel.style.washColor = '#6dffc0'
  expect(css.backgroundColor).toBe('#6dffc0')

  // Taking the tint away shows the color again.
  panel.style.washColor = 'none'
  expect(css.backgroundColor).toBe('#112233')
  expect(css.backgroundBlendMode).toBe('')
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

describe('controls', () => {
  // entry makes a number entry and returns what a player uses of it.
  function entry(properties: Record<string, string> = {}) {
    const element = control('NumberEntry', properties)!
    const field = element.querySelector<HTMLInputElement>(
      'input.p-NumberEntryField',
    )!
    const [plus, minus] = element.querySelectorAll('button')
    const typed: string[] = []
    element.addEventListener('input', () => typed.push(field.value))
    const clicks: Event[] = []
    element.addEventListener('click', (event) => clicks.push(event))
    return { field, plus: plus!, minus: minus!, typed, clicks }
  }

  test('a number entry steps by its increment within its bounds', () => {
    const { field, plus, minus, typed, clicks } = entry({
      min: '1',
      max: '6',
      increment: '2',
      value: '3',
    })
    plus.click()
    plus.click()
    minus.click()
    minus.click()
    minus.click()
    expect(typed).toEqual(['5', '6', '4', '2', '1'])
    expect(clicks).toEqual([])
    expect(field.value).toBe('1')
  })

  test('a blank number entry steps from its minimum, or zero', () => {
    const bounded = entry({ min: '10', max: '20' })
    expect(bounded.field.value).toBe('')
    bounded.plus.click()
    expect(bounded.field.value).toBe('11')

    const free = entry()
    free.minus.click()
    expect(free.field.value).toBe('-1')

    // What is not a number counts as zero.
    free.field.value = 'abc'
    free.plus.click()
    expect(free.field.value).toBe('1')
  })

  test('a number entry steps by one when its increment is no step', () => {
    for (const step of ['0', '-3', 'x']) {
      const { field, plus } = entry({ increment: step, value: '4' })
      plus.click()
      expect([step, field.value]).toEqual([step, '5'])
    }
  })

  test('bounds and steps read alike on a slider and a number entry', () => {
    const slider = new Panel('Slider', 's', control('Slider', { max: '5' }))
    const num = new Panel(
      'NumberEntry',
      'n',
      control('NumberEntry', { max: '5' }),
    )
    for (const each of [slider, num]) {
      expect([each.min, each.max]).toEqual([0, 5])
      each.min = -2
      each.increment = 0.5
      expect([each.min, each.increment]).toEqual([-2, 0.5])
    }

    // Zero makes a slider smooth, and a number entry step by one.
    slider.increment = 0
    num.increment = 0
    expect([slider.increment, num.increment]).toEqual([0, 1])
    expect((slider.element as HTMLInputElement).step).toBe('any')
  })

  test('each type of panel gets its own form element', () => {
    const text = control('TextEntry', { maxchars: '12', placeholder: 'Name' })
    expect(text).toMatchObject({ maxLength: 12, placeholder: 'Name' })
    expect(control('TextEntry', {})).toMatchObject({ maxLength: 100 })
    expect(control('Slider', {})).toMatchObject({ min: '0', max: '1' })
    expect(control('ToggleButton', { text: 'On' })?.textContent).toBe('On')
    expect(control('Label', { text: 'On' })).toBeUndefined()
  })
})

describe('style', () => {
  // drawn returns the element of a panel whose style was set to each value in
  // turn.
  const drawn = (...patches: Record<string, string>[]) => {
    const panel = new Panel('Panel', '')
    for (const patch of patches) panel.applyStyle(patch)
    return panel.element
  }

  test("a share of the parent's flow grows, and a plain size does not", () => {
    const element = drawn({ width: 'fill-parent-flow( 1.5 )' })
    expect(element.classList.contains('grow-width')).toBe(true)
    expect(element.style.getPropertyValue('--grow')).toBe('1.5')
    expect(element.style.width).toBe('')

    const plain = drawn({ width: 'fill-parent-flow(1)' }, { width: '40px' })
    expect(plain.classList.contains('grow-width')).toBe(false)
    expect(plain.style.width).toBe('40px')
    const grown = drawn({ width: '40px' }, { width: 'fill-parent-flow(1)' })
    expect(grown.style.width).toBe('')
    expect(drawn({ height: 'fit-children' }).style.height).toBe('')
  })

  test('an offset takes a panel out of the flow until it is cleared', () => {
    const offset = { x: '5px', y: '7px' }
    expect(drawn(offset).style).toMatchObject({
      position: 'absolute',
      left: '5px',
      top: '7px',
    })
    expect(drawn(offset, { x: '' }).style.position).toBe('absolute')
    expect(drawn(offset, { x: '', y: '' }).style.position).toBe('')

    // One that ignores its parent's flow stays out of it.
    const ignoring = drawn({ ignoreParentFlow: 'true', x: '5px' }, { x: '' })
    expect(ignoring.style.position).toBe('absolute')
  })

  test('each axis has its own overflow', () => {
    const axes = (value: string) => {
      const { overflowX, overflowY } = drawn({ overflow: value }).style
      return [overflowX, overflowY]
    }
    expect(axes('squish scroll')).toEqual(['hidden', 'auto'])
    expect(axes('noclip')).toEqual(['visible', 'visible'])
    expect(axes('')).toEqual(['', ''])
  })

  test("Panorama's own values become the browser's", () => {
    const { style, dataset, classList } = drawn({
      flowChildren: 'right-wrap',
      horizontalAlign: 'center',
      'font-weight': 'semi-bold',
      textShadow: '1px 2px 3px 4.0 #000000',
      transitionProperty: 'opacity, pre-transform-rotate2d',
      visibility: 'collapse',
      soundOut: 'Click',
    })
    expect(classList.contains('flow-right-wrap')).toBe(true)
    expect(classList.contains('flow-none')).toBe(false)
    expect(dataset.ha).toBe('center')
    expect(style.fontWeight).toBe('600')
    expect(style.textShadow).toBe('1px 2px 3px #000000')
    expect(style.transitionProperty).toBe('opacity, rotate')
    expect(style.display).toBe('none')
    expect(style.cssText).not.toContain('sound')
  })

  test('a gradient keeps its direction, center and stops', () => {
    const bg = (value: string) => drawn({ backgroundColor: value }).style
    const linear = (ends: string) =>
      bg(
        `gradient( linear, ${ends}, from( #ff0000 ), color-stop( 0.4, rgba(0,255,0,0.5) ), to( #0000ff ) )`,
      ).backgroundImage
    const stops = '#ff0000 0%, rgba(0,255,0,0.5) 40%, #0000ff 100%'
    expect(linear('0% 0%, 0% 100%')).toBe(`linear-gradient(180deg, ${stops})`)
    expect(linear('0% 100%, 0% 0%')).toBe(`linear-gradient(0deg, ${stops})`)
    expect(linear('0% 0%, 100% 0%')).toBe(`linear-gradient(90deg, ${stops})`)
    expect(linear('100% 0%, 0% 0%')).toBe(`linear-gradient(270deg, ${stops})`)

    expect(
      bg(
        'gradient( radial, 50% 40%, 0% 0%, 80% 70%, from( #ff0000 ), to( #0000ff ) )',
      ).backgroundImage,
    ).toBe(
      'radial-gradient(ellipse 80% 70% at 50% 40%, #ff0000 0%, #0000ff 100%)',
    )
  })

  test('filters add up, and one at rest drops out', () => {
    const panel = new Panel('Panel', '')
    const { style } = panel.element
    panel.applyStyle({
      brightness: '0.5',
      blur: 'gaussian( 3px )',
      saturation: '0',
    })
    expect(style.filter).toBe('brightness(0.5) blur(3px) saturate(0)')

    panel.applyStyle({ brightness: '1', blur: 'none' })
    expect(style.filter).toBe('saturate(0)')
    panel.applyStyle({ saturation: '' })
    expect(style.filter).toBe('')
  })

  test("a vertical percentage margin is of the parent's height", () => {
    // The parent is 200 tall inside 10 of padding at its top.
    document.body.replaceChildren()
    const [parent, child] = [new Panel('Panel', ''), new Panel('Panel', '')]
    parent.applyStyle({ height: '210px', padding: '10px 0px 0px 0px' })
    const height = (value: number) =>
      Object.defineProperty(parent.element, 'clientHeight', {
        value,
        configurable: true,
      })
    height(210)
    child.SetParent(parent)
    document.body.append(parent.element)
    child.style.margin = '10% 5% 25% 0px'
    const { style } = child.element
    const sides = () => [
      style.marginTop,
      style.marginRight,
      style.marginBottom,
      style.marginLeft,
    ]
    expect(sides()).toEqual(['20px', '5%', '50px', '0px'])

    // Setting one side keeps the other's percentage, of the height by then.
    height(110)
    child.style.marginTop = '3px'
    expect(sides()).toEqual(['3px', '5%', '25px', '0px'])

    // Under a height that follows its children the browser resolves it.
    parent.style.height = 'fit-children'
    child.style.marginBottom = '25%'
    expect(style.marginBottom).toBe('25%')
  })
})

test('a label fills its places from the nearest panel that has them', async () => {
  const [root, card, label] = [
    new Panel('Panel', 'root'),
    new Panel('Panel', 'card'),
    new Panel('Label', 'label'),
  ]
  card.SetParent(root)
  label.SetParent(card)
  label.text = '{s:name} has {d:souls}{s:unset}'
  root.SetDialogVariable('name', 'Ana')
  root.SetDialogVariableInt('souls', 12.9)

  // The label waits for the task to set all of its variables.
  expect(label.element.textContent).toBe('{s:name} has {d:souls}{s:unset}')
  await new Promise((resolve) => setTimeout(resolve, 0))
  expect(label.element.textContent).toBe('Ana has 12{s:unset}')

  card.SetDialogVariable('name', '<b>Bo</b>')
  await new Promise((resolve) => setTimeout(resolve, 0))
  expect(label.element.textContent).toBe('<b>Bo</b> has 12{s:unset}')
  label.html = true
  expect(label.element.querySelector('b')?.textContent).toBe('Bo')

  // A panel that was never given text keeps its children.
  card.html = true
  expect(card.Children()).toEqual([label])
})

describe('layouts', () => {
  const serve = async (
    files: Record<string, string>,
    run: (asked: string[]) => Promise<void>,
  ) => {
    const asked: string[] = []
    const answer = (path: unknown) => {
      asked.push(String(path))
      const text = files[String(path)]
      return Promise.resolve(
        new Response(text ?? 'missing', { status: text ? 200 : 404 }),
      )
    }
    const fetching = spyOn(globalThis, 'fetch').mockImplementation(
      answer as typeof fetch,
    )
    try {
      await run(asked)
    } finally {
      fetching.mockRestore()
    }
  }

  const loaded = async () => {
    for (let turn = 0; turn < 5; turn++) {
      await new Promise((resolve) => setTimeout(resolve, 0))
    }
  }

  const host = () => {
    document.body.replaceChildren()
    const panel = new Panel('Panel', 'host')
    document.body.append(panel.element)
    return panel
  }

  test('a layout describes its panel and builds the ones inside', async () => {
    const board = `<root><Panel class="Board  Wide" style="width: 10px; opacity: 0.5;" hittest="false">
      <Label id="title" text="Hi {s:name}"/>
      <Panel id="inner"><Image id="face" heroid="6"/></Panel>
    </Panel></root>`
    await serve({ '/layout/a/board.xml': board }, async (asked) => {
      const panel = host()
      panel.style.width = '99px'
      panel.SetDialogVariable('name', 'Ana')
      const path = 'file://{resources}/layout/a/board.xml'
      expect(panel.BLoadLayout(path)).toBe(true)
      await loaded()
      expect(panel.layoutfile).toBe(path)
      expect(panel.BHasClass('Board') && panel.BHasClass('Wide')).toBe(true)
      expect([panel.style.width, panel.style.opacity]).toEqual(['99px', '0.5'])
      expect(panel.hittest).toBe(false)
      expect(panel.Children().map(({ id }) => id)).toEqual(['title', 'inner'])
      expect(panel.FindChildTraverse('title')?.text).toBe('Hi Ana')
      expect(panel.FindChildTraverse('face')?.heroid).toBe(6)

      // A second panel shares the first one's fetch.
      expect(host().BLoadLayout('/layout/a/board.xml')).toBe(true)
      await loaded()
      expect(asked).toEqual(['/layout/a/board.xml'])

      // The page cannot read a path outside its layouts.
      expect(host().BLoadLayout('file:///etc/board.xml')).toBe(false)
    })
  })

  test("a layout's events run in its own scripts' scope", async () => {
    const files = {
      '/layout/b/votes.xml': `<root>
        <scripts><include src="file://{resources}/scripts/b/votes.js"/></scripts>
        <snippets><snippet name="row"><Panel class="Row" onactivate="vote('row')"/></snippet></snippets>
        <Panel><Button id="yes" onactivate="vote('yes')"/></Panel>
      </root>`,
      '/scripts/b/votes.js': `
        const cast = []
        function vote(name) {
          cast.push(name)
          $.GetContextPanel().SetAttributeString('cast', cast.join())
        }`,
    }
    await serve(files, async () => {
      const panel = host()
      panel.BLoadLayout('/layout/b/votes.xml')
      await loaded()
      click(panel.FindChildTraverse('yes')!)

      const row = domPanorama.CreatePanel('Panel', panel, 'row')
      expect(row.BLoadLayoutSnippet('row')).toBe(true)
      expect(row.BLoadLayoutSnippet('none')).toBe(false)
      expect(row.BHasClass('Row')).toBe(true)
      click(row)
      expect(panel.GetAttributeString('cast', '')).toBe('yes,row')
    })
  })

  test('a sheet styles what its layout holds, under what code writes', async () => {
    const files = {
      '/layout/c/card.xml': `<root>
        <styles><include src="file://{resources}/styles/c/card.css"/></styles>
        <Panel><Label id="name" class="Name"/></Panel>
      </root>`,
      '/styles/c/card.css': `
        #name { color: blue; }
        .Name.Lit { opacity: 1; }
        .Name { color: red; opacity: 0.4; }
        .Name { opacity: 0.5; }
        .Name:nonsense( { color: green; }`,
    }
    await serve(files, async () => {
      const panel = host()
      panel.BLoadLayout('/layout/c/card.xml')
      await loaded()
      const name = panel.FindChildTraverse('name')!
      const { style } = name.element
      expect([style.color, style.opacity]).toEqual(['blue', '0.5'])

      name.AddClass('Lit')
      await loaded()
      expect(style.opacity).toBe('1')
      name.RemoveClass('Lit')
      await loaded()
      expect(style.opacity).toBe('0.5')

      name.style.opacity = '0.7'
      name.AddClass('Lit')
      await loaded()
      expect(style.opacity).toBe('0.7')
      name.ClearPropertyFromCode('opacity')
      expect(style.opacity).toBe('1')
    })
  })
})

test('one text tooltip moves to the panel that asks for it', async () => {
  document.body.replaceChildren()
  const top = new Panel('Panel', 'top')
  const [first, second] = [new Panel('Panel', 'a'), new Panel('Panel', 'b')]
  first.SetParent(top)
  second.SetParent(top)
  document.body.append(top.element)
  const tooltips = () =>
    top.Children().filter(({ paneltype }) => paneltype === 'TooltipBase')
  const shown = () =>
    tooltips()
      .filter((each) => each.BHasClass('TooltipVisible'))
      .map((each) => each.FindChildTraverse('TextLabel')?.text)

  first.SetDialogVariable('gold', '5')
  domPanorama.DispatchEvent('UIShowTextTooltip', first, '#Costs {s:gold}')
  expect(shown()).toEqual(['#Costs 5'])

  domPanorama.DispatchEvent('UIShowTextTooltipStyled', 'b', 'Hi', 'Warn')
  expect(tooltips()).toHaveLength(1)
  expect(shown()).toEqual(['Hi'])
  expect(tooltips()[0]?.BHasClass('Warn')).toBe(true)
  domPanorama.DispatchEvent('UIShowTextTooltip', second, 7)
  expect(tooltips()[0]?.BHasClass('Warn')).toBe(false)
  expect(shown()).toEqual(['7'])

  domPanorama.DispatchEvent('UIShowTitleTextTooltip', first, 'Title', 'Body')
  expect(shown()).toEqual(['7', 'Body'])
  domPanorama.DispatchEvent('UIHideTitleTextTooltip', first)
  expect(shown()).toEqual(['7'])
  domPanorama.DispatchEvent('UIHideTextTooltip', second)
  expect(shown()).toEqual([])

  const frames = () => new Promise((resolve) => setTimeout(resolve, 50))
  domPanorama.DispatchEvent('UIShowTextTooltip', second, 'Bye')
  first.DeleteAsync()
  await frames()
  expect(shown()).toEqual(['Bye'])
  second.DeleteAsync()
  await frames()
  expect(shown()).toEqual([])
})

test('a drag follows the pointer that pressed, and is not also a click', async () => {
  document.body.replaceChildren()
  const top = new Panel('Panel', 'top')
  const [slot, target] = [new Panel('Panel', 'slot'), new Panel('Panel', 'to')]
  slot.SetParent(top)
  target.SetParent(top)
  document.body.append(top.element)
  const size = { value: 1920 }
  Object.defineProperty(top.element, 'offsetWidth', size)
  top.element.getBoundingClientRect = () => new DOMRect(0, 0, 960, 540)
  slot.element.getBoundingClientRect = () => new DOMRect(50, 20, 40, 40)

  const ghost = new Panel('Panel', 'ghost')
  ghost.SetParent(slot)
  const log: string[] = []
  slot.SetDraggable(true)
  slot.SetPanelEvent('DragStart', (_, settings) => {
    Object.assign(settings as object, { displayPanel: ghost })
  })
  slot.SetPanelEvent('DragEnd', () => void log.push('end'))
  slot.SetPanelEvent('onactivate', () => void log.push('click'))
  target.SetPanelEvent('DragDrop', () => void log.push('drop'))
  const point = (kind: string, on: DomPanel, x: number, y: number, id = 1) => {
    document.elementFromPoint = () => on.element
    const init = { bubbles: true, cancelable: true, button: 0, pointerId: id }
    on.element.dispatchEvent(
      new PointerEvent(kind, { ...init, clientX: x, clientY: y }),
    )
  }

  point('pointerdown', slot, 60, 30)
  point('pointerup', slot, 60, 30)
  click(slot)
  expect(log.splice(0)).toEqual(['click'])

  point('pointerdown', slot, 60, 30)
  point('pointermove', slot, 100, 80)
  point('pointermove', slot, 300, 300, 2)
  expect(ghost.GetParent()?.id).toBe('top')
  expect([ghost.style.x, ghost.style.y]).toEqual(['180px', '140px'])
  expect(domPanorama.MousePosition()).toEqual({ x: 300, y: 300 })
  point('pointerup', target, 200, 80)
  click(slot)
  expect(log.splice(0)).toEqual(['drop', 'end'])

  await new Promise((resolve) => setTimeout(resolve, 0))
  point('pointerdown', slot, 60, 30)
  point('pointermove', target, 200, 80)
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  point('pointerup', target, 200, 80)
  click(slot)
  expect(log).toEqual(['end', 'click'])
})

test('an image that names no scaling fits its panel whole', () => {
  const scaled = (value: string) => {
    const panel = new Panel('Image', 'image')
    writeStyle(panel.element, 'scaling', value)
    return panel.element.style.backgroundSize
  }
  expect(scaled('stretch')).toBe('100% 100%')
  expect(scaled('stretch-to-fit-x-preserve-aspect')).toBe('100% auto')
  expect(scaled('stretch-to-cover-preserve-aspect')).toBe('cover')
  expect(scaled('none')).toBe('auto')
  expect(scaled('stretch-to-fit-preserve-aspect')).toBe('contain')
  expect(scaled('')).toBe('')
})

test('a clip replaces the one before it', () => {
  // Panorama measures each side of a rect from the top or left edge, and CSS
  // measures an inset from the side it is on.
  const panel = new Panel('Panel', 'clipped')
  const { style } = panel.element
  panel.style.clip = 'rect( 10%, 75%, 80%, 5% )'
  expect(style.clipPath).toBe('inset(10% 25% 20% 5%)')

  panel.style.clip = 'radial( 50% 40%, -90deg, 120.5deg )'
  expect(style.clipPath).toBe('')
  expect(style.maskImage).toBe(
    'conic-gradient(from -90deg at 50% 40%, #000 120.5deg, transparent 0)',
  )

  // A shape with a number missing is no clip.
  for (const none of ['radial( 50% 50%, 0deg )', 'rect( 1% )', 'none', '']) {
    panel.style.clip = 'rect( 0%, 50%, 100%, 0% )'
    panel.style.clip = none
    expect([style.clipPath, style.maskImage]).toEqual(['', ''])
  }
})

test('a wash takes the background only where there is an image', () => {
  // A color with no image leaves the panel's own background alone.
  const plain = new Panel('Panel', 'plain')
  plain.applyStyle({ backgroundColor: 'black', washColor: '#ff0000' })
  expect(plain.element.style.backgroundColor).toBe('black')
  expect(plain.element.style.maskImage).toBe('')

  // An image is multiplied by the color inside its own shape.
  const image = new Panel('Image', 'tinted')
  image.SetImage('a.png')
  image.style.washColor = '#ff0000'
  expect(image.element.style.backgroundColor).toBe('#ff0000')
  expect(image.element.style.backgroundBlendMode).toBe('multiply')
  expect(image.element.style.maskImage).toBe('url("a.png")')
  expect(image.element.style.maskSize).toBe('100% 100%')

  // Taking the image away takes the tint with it.
  image.SetImage('')
  expect([
    image.element.style.backgroundBlendMode,
    image.element.style.maskImage,
  ]).toEqual(['', ''])
})

test('a layout and its sheets load from the paths the page serves', () => {
  // A page path stays as it is, and either game path form maps to one, with
  // its query kept for the fetch and left out of the layout's reported file.
  const page = '/layout/arena/board.xml?build=4'
  expect(layoutPath(page)).toBe(page)
  expect(layoutPath(`file://{resources}${page}`)).toBe(page)
  expect(layoutPath('s2r://panorama/layout/arena/board.xml')).toBe(
    '/layout/arena/board.xml',
  )
  expect(layoutFile(page)).toBe('file://{resources}/layout/arena/board.xml')

  // A sheet goes by its addon and path, under the name it is served by.
  expect(sheetPath('file://{resources}/styles/arena/ui/board.css')).toBe(
    'arena/ui/board.css',
  )
  expect(sheetPath('s2r://panorama/styles/arena/board.vcss')).toBe(
    'arena/board.css',
  )

  // The page serves nothing else.
  expect(layoutPath('https://example.com/board.xml')).toBe('')
  expect(sheetPath('file://{resources}/scripts/arena/board.js')).toBe('')
})
