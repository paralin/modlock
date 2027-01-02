import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { afterAll, beforeAll, describe, expect, spyOn, test } from 'bun:test'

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

const { DomPanel: Panel, domPanorama } = await import('./dom.js')

/** Handler is a panel's oncontextmenu. */
type Handler = (...args: unknown[]) => boolean | void

// tree builds a card holding a label, under a root, on the page, and logs
// each oncontextmenu the panels run and the arguments they receive.
function tree() {
  const root = new Panel('Panel', 'root')
  const card = new Panel('Panel', 'card')
  const label = new Panel('Label', 'label')
  card.SetParent(root)
  label.SetParent(card)
  document.body.append(root.element)
  const log: string[] = []
  const args: unknown[][] = []
  const on = (panel: DomPanel, handler?: Handler) =>
    panel.SetPanelEvent('oncontextmenu', (...received) => {
      log.push(panel.id)
      args.push(received)
      return handler?.(...received)
    })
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
  const row = new Panel('Button', 'row')
  const contents = menu.GetContentsPanel()
  if (!contents) throw new Error('menu has no contents')
  row.SetParent(contents)
  menu.SetPanelEvent('oncancel', () => menu.DeleteAsync(0))
  expect(row.SetFocus()).toBe(true)
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  expect(menu.IsValid()).toBe(false)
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

test('a wash color tints all a panel draws', () => {
  // The tint is a filter over the panel, so it takes in an image that comes
  // after it, in the image's own shape.
  const image = new Panel('Image', 'image')
  const { style } = image.element
  image.style.washColor = '#6dffc0'
  image.SetImage('file://{images}/star.png')
  expect(style.backgroundImage).toContain('/images/star.png')
  const id = /#(panorama-filter-\d+)/.exec(style.filter)?.[1]
  expect(document.getElementById(id ?? '')).not.toBeNull()

  // Two panels washed alike share one filter.
  const other = new Panel('Panel', 'other')
  other.style.washColor = '#6dffc0'
  expect(other.element.style.filter).toBe(style.filter)

  // The renderer clears a color by writing none, and the image stays.
  image.style.washColor = 'none'
  expect(style.filter).toBe('')
  expect(style.backgroundImage).toContain('star.png')
})

test('a filter stays on the page while a panel uses it', () => {
  // A panel off the page keeps its filter too, since a script may add it later.
  const kept = new Panel('Panel', 'kept')
  kept.style.washColor = '#123456'
  const id = /#(panorama-filter-\d+)/.exec(kept.element.style.filter)?.[1]

  // A fading wash makes more filters than the page keeps.
  const fading = new Panel('Panel', 'fading')
  for (let i = 0; i < 600; i++) {
    fading.style.washColor = `rgba( 255, 0, 0, ${i / 1000} )`
  }
  expect(document.getElementById(id ?? '')).not.toBeNull()
  expect(document.querySelectorAll('filter').length).toBeLessThan(512)
})

describe('a picture', () => {
  // Stand in for the browser's images, which load when the test says so.
  const images: (EventTarget & { src: string })[] = []
  const load = (width: number, height: number) => {
    const image = images.at(-1)!
    Object.assign(image, { naturalWidth: width, naturalHeight: height })
    image.dispatchEvent(new Event('load'))
  }
  const real = globalThis.Image
  beforeAll(() => {
    globalThis.Image = class extends EventTarget {
      src = ''
      constructor() {
        super()
        images.push(this)
      }
    } as unknown as typeof Image
  })
  afterAll(() => {
    globalThis.Image = real
  })

  test('keeps the place of the name that stood in for it', () => {
    // The name shows until the portrait loads.
    const panel = new Panel('CitadelHeroImage', 'hero')
    const { dataset } = panel.element
    panel.SetHeroID(13)
    expect(dataset.hero).toBe('hero 13')
    load(64, 64)
    expect(dataset.hero).toBeUndefined()

    // The same hero, and its name, leave the portrait showing.
    panel.SetHeroID(13)
    panel.heroname = 'Haze'
    expect(dataset.hero).toBeUndefined()

    // Another hero has no picture yet.
    panel.SetHeroID(14)
    expect(dataset.hero).toBe('Haze')
  })

  test('gives its panel its own shape', () => {
    // The next picture's shape replaces the first's, and no picture has none.
    const panel = new Panel('Image', 'image')
    const shape = () => panel.element.style.getPropertyValue('--picture-ratio')
    panel.SetImage('file://{images}/wide.png')
    load(200, 100)
    expect(shape()).toBe('200 / 100')
    panel.SetImage('file://{images}/tall.png')
    load(50, 100)
    expect(shape()).toBe('50 / 100')
    panel.SetImage('')
    expect(shape()).toBe('')
  })
})

test('text that leaves a gradient for a plain color has no box', () => {
  const label = new Panel('Label', 'label')
  const { style } = label.element
  label.style.color =
    'gradient( linear, 0% 0%, 100% 0%, from( #ff0000 ), to( #0000ff ) )'
  expect(style.backgroundImage).toContain('gradient')
  label.style.color = '#ffffff'
  expect(style.backgroundImage).toBe('')
  expect(style.color).toBe('#ffffff')
})

test('a translucent panel is painted for what is behind it', async () => {
  // The panel is styled before the one behind it, as sheets may style them.
  document.body.replaceChildren()
  const [back, front] = [new Panel('Panel', 'a'), new Panel('Panel', 'b')]
  front.SetParent(back)
  document.body.append(back.element)
  front.style.backgroundColor = '#ffffff80'
  const { style } = front.element
  const unknown = style.backgroundColor
  back.style.backgroundColor = '#000000'
  await Promise.resolve()
  expect(style.backgroundColor).not.toBe(unknown)

  // An image and a color share the panel, each in its own place.
  front.style.backgroundImage = 'url("file://{images}/a.png")'
  front.style.backgroundSize = '32px'
  expect(style.backgroundImage).toBe('url("/images/a.png")')
  expect(style.backgroundSize).toBe('32px 32px')
  expect(style.backgroundColor).toStartWith('rgba(')
})

test("a label with no text is still a line, and shows the game's text", async () => {
  // Only text that was set and is empty leaves a line.
  const label = new Panel('Label', '')
  expect(label.BHasClass('blank')).toBe(false)
  label.text = ''
  expect(label.BHasClass('blank')).toBe(true)

  // A token of the game's shows as its text once the page answers, its places
  // filled, and one the game lacks stays.
  const answer = () =>
    Promise.resolve(Response.json({ game_souls: 'Souls: {s:count}' }))
  const fetching = spyOn(globalThis, 'fetch').mockImplementation(
    answer as unknown as typeof fetch,
  )
  const mine = new Panel('Label', '')
  label.SetDialogVariable('count', '12')
  label.text = '#Game_Souls'
  mine.text = '#my_token'
  expect(label.text).toBe('#Game_Souls')
  await new Promise((resolve) => setTimeout(resolve, 0))
  expect([label.text, mine.text]).toEqual(['Souls: 12', '#my_token'])
  expect(label.element.textContent).toBe('Souls: 12')

  // The two tokens went in one request.
  expect(fetching.mock.calls.map(([path]) => path)).toEqual([
    '/text.json?token=game_souls&token=my_token',
  ])
  fetching.mockRestore()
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

  test('an offset moves a panel from its alignment', () => {
    // panels.css reads the offsets, and only where the parent does not flow.
    const offsets = (...patches: Record<string, string>[]) => {
      const { style } = drawn(...patches)
      return [style.getPropertyValue('--x'), style.getPropertyValue('--y')]
    }
    const offset = { x: '5px', y: '7px' }
    expect(offsets(offset)).toEqual(['5px', '7px'])
    expect(offsets(offset, { x: '' })).toEqual(['', '7px'])
    expect(offsets({ position: '3px 4% 0px' })).toEqual(['3px', '4%'])

    const ignoring = drawn({ ignoreParentFlow: 'true' })
    expect(ignoring.classList.contains('ignore-parent-flow')).toBe(true)
  })

  test('each axis has its own overflow', () => {
    // An axis that names nothing else cuts its children to the room left.
    const axes = (value: string) => {
      const { style, classList } = drawn({ overflow: value })
      const free = ['free-x', 'free-y'].map((each) => classList.contains(each))
      return [style.overflowX, style.overflowY, ...free]
    }
    expect(axes('squish scroll')).toEqual(['clip', 'auto', false, true])
    expect(axes('noclip')).toEqual(['visible', 'visible', true, true])
    expect(axes('clip squish')).toEqual(['clip', '', true, false])
    expect(axes('')).toEqual(['', '', false, false])
  })

  test('a panel cuts its children when a style of its own changes it', () => {
    const cuts = (...styles: Record<string, string>[]) =>
      [...drawn(...styles).classList].filter((name) => name.startsWith('cuts-'))

    // Values that change nothing leave the panel as it was.
    expect(cuts({ preTransformScale2d: '1.0' })).toEqual([])
    expect(cuts({ preTransformScale2d: '1, 1.00' })).toEqual([])
    expect(cuts({ preTransformRotate2d: '0deg' })).toEqual([])
    expect(cuts({ transform: 'translate3d( 0px, 0px, 0px )' })).toEqual([])
    expect(cuts({ transform: 'scale3d( 1, 1, 1 ) rotateZ( 0deg )' })).toEqual(
      [],
    )
    expect(cuts({ preTransformScale2d: '10' })).toEqual(['cuts-scale'])
    expect(cuts({ preTransformScale2d: '0' })).toEqual(['cuts-scale'])
    expect(cuts({ preTransformRotate2d: '-0.5deg' })).toEqual(['cuts-rotate'])
    expect(cuts({ transform: 'translateX( 0.5px )' })).toEqual([
      'cuts-transform',
    ])

    // Any corner written cuts, whichever comes last, until all are cleared.
    const [round, flat] = [
      { borderTopLeftRadius: '8px' },
      { borderTopRightRadius: '0px' },
    ]
    expect(cuts(round, flat)).toEqual(['cuts-round'])
    expect(cuts(flat, round)).toEqual(['cuts-round'])
    expect(cuts({ borderRadius: '0px' })).toEqual(['cuts-round'])
    expect(cuts({ borderRadius: '8px' }, { borderRadius: '' })).toEqual([])
  })

  test('a border picture may name its slice with it, and always stretches', () => {
    const { style } = drawn({
      borderImage: 'url("s2r://panorama/images/edge.png") 25px fill repeat',
    })
    const written = (name: string) => style.getPropertyValue(name)
    expect(written('border-image-source')).toBe('url("/images/edge.png")')
    expect(written('border-image-slice')).toBe('25 fill')
    expect(written('border-image-repeat')).toBe('')

    // A bare picture sets no slice.
    const wide = drawn({
      borderImageSlice: '5px',
      borderImage: "url('s2r://panorama/images/a.png')",
    })
    const own = (name: string) => wide.style.getPropertyValue(name)
    expect(own('border-image-source')).toBe('url("/images/a.png")')
    expect(own('border-image-slice')).toBe('5')

    // The form written last counts, and one that says nothing leaves the other.
    const image = 'url("/images/a.png")'
    const slice = (...styles: Record<string, string>[]) =>
      drawn(...styles).style.getPropertyValue('border-image-slice')
    const [short, long] = [
      { borderImage: `${image} 25px` },
      { borderImageSlice: '5px' },
    ]
    const bareImage = { borderImage: image }
    expect(slice(long, short)).toBe('25')
    expect(slice(short, long)).toBe('5')
    expect(slice(short, bareImage)).toBe('')
    expect(slice(short, { borderImage: '' })).toBe('')
    expect(slice(long, short, bareImage)).toBe('5')
    expect(slice(short, long, { borderImageSlice: '' })).toBe('25')

    // The game cuts by what comes after the last slash.
    expect(slice({ borderImage: `${image} 5px / 4px stretch` })).toBe('4')
    expect(slice({ borderImage: `${image} 5px / 4px / 2px` })).toBe('2')
    expect(slice({ borderImage: `${image} 12 / 12px` })).toBe('')

    // It cuts nothing by a number without a unit.
    const bare = drawn({ borderImage: 'url("/images/a.png") 25 repeat' }).style
    expect(bare.getPropertyValue('border-image-slice')).toBe('')
  })

  test("a border's color hides its picture unless it lets some through", () => {
    const shown = (...styles: Record<string, string>[]) =>
      drawn(...styles).style.getPropertyValue('border-image-source')
    const borderImage = 'url("s2r://panorama/images/a.png")'
    const picture = 'url("/images/a.png")'
    expect(shown({ border: '4px solid #ff0000', borderImage })).toBe('none')
    expect(shown({ border: '4px solid transparent', borderImage })).toBe(
      picture,
    )
    expect(shown({ border: '4px solid #ff000080', borderImage })).toBe(picture)

    // The game paints that color over the picture.
    const outline = (border: string) => drawn({ border, borderImage }).style
    expect(outline('4px solid #ff000080').outlineOffset).toBe('-4px')
    expect(outline('4px solid transparent').outlineOffset).toBe('')

    // The color may come after the picture, and go again.
    const clear = { border: '4px solid transparent', borderImage }
    expect(shown(clear, { borderColor: '#ff0000' })).toBe('none')
    const back = { borderColor: 'transparent' }
    expect(shown(clear, { borderColor: '#ff0000' }, back)).toBe(picture)
  })

  test("hiding a panel leaves the mod's own classes alone", () => {
    const panel = new Panel('Panel', '')
    const own = () => [
      panel.BHasClass('collapsed'),
      panel.BHasClass('hidden'),
      panel.visible,
    ]
    panel.applyStyle({ visibility: 'collapse' })
    panel.visible = false
    expect(own()).toEqual([false, false, false])

    // A panel in sight may have classes by those names.
    panel.AddClass('collapsed')
    panel.AddClass('hidden')
    panel.applyStyle({ visibility: 'visible' })
    panel.visible = true
    expect(own()).toEqual([true, true, true])
    expect(panel.element.style.display).toBe('')
  })

  test('a panel that adds its light blends', () => {
    const { style, classList } = drawn({ '-s2-mix-blend-mode': 'additive' })
    expect(style.getPropertyValue('mix-blend-mode')).toBe('screen')
    expect(classList.contains('cuts-blend')).toBe(true)
  })

  test('a border with no color has its room and shows nothing', () => {
    const { style } = drawn({ border: '6px solid' })
    expect([style.borderTopWidth, style.borderTopColor]).toEqual([
      '6px',
      'transparent',
    ])
  })

  test('text sizes take a bare number, and one side may shape the other', () => {
    expect(drawn({ fontSize: '30' }).style.fontSize).toBe('30px')
    const shaped = drawn({ height: 'width-percentage( 50% )' })
    expect(shaped.style.aspectRatio).toStartWith('2')
    expect(shaped.classList.contains('sized-height')).toBe(false)

    // The shape goes with the size that gave it, and not with the other side's.
    const share = { height: 'width-percentage( 50% )' }
    expect(drawn(share, { height: '40px' }).style.aspectRatio).toBe('')
    expect(drawn(share, { height: '' }).style.aspectRatio).toBe('')
    const wide = drawn(share, { width: '40px' })
    expect(wide.style.aspectRatio).toStartWith('2')
  })

  test("Panorama's own values become the browser's", () => {
    const { style, dataset, classList } = drawn({
      flowChildren: 'right-wrap',
      horizontalAlign: 'center',
      'font-weight': 'semi-bold',
      textShadow: '1px 2px 3px 2.0 #000000',
      transitionProperty:
        'position, background-color, opacity, pre-transform-rotate2d',
      visibility: 'collapse',
      soundOut: 'Click',
    })
    expect(classList.contains('flow-right-wrap')).toBe(true)
    expect(classList.contains('flow-none')).toBe(false)
    expect(dataset.ha).toBe('center')
    expect(style.fontWeight).toBe('600')
    expect(style.textShadow).toBe('1px 2px 3px #000000, 1px 2px 3px #000000')
    // Each stays one property, so the durations keep their places.
    expect(style.transitionProperty).toBe(
      'inset, background-color, opacity, rotate',
    )
    expect(style.display).toBe('none')
    expect(style.cssText).not.toContain('sound')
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
  expect(label.element.textContent).toBe(' has ')
  await settle()
  expect(label.element.textContent).toBe('Ana has 12')

  card.SetDialogVariable('name', '<b>Bo</b>')
  await settle()
  expect(label.element.textContent).toBe('<b>Bo</b> has 12')
  label.html = true
  expect(label.element.querySelector('b')?.textContent).toBe('Bo')

  // A panel that was never given text keeps its children.
  card.html = true
  expect(card.Children()).toEqual([label])
})

test("a hero's place shows the name the game has for the hero", async () => {
  // The page answers for one hero, and has no name for the other.
  const answer = () => Promise.resolve(Response.json({ 'hero/13': 'Tester' }))
  const fetching = spyOn(globalThis, 'fetch').mockImplementation(
    answer as unknown as typeof fetch,
  )
  const label = new Panel('Label', 'label')
  label.text = '[{g:citadel_hero_name:hero}] [{g:citadel_hero_name:other}]'
  label.SetDialogVariableInt('hero', 13)
  label.SetDialogVariableInt('other', 99)
  await new Promise((resolve) => setTimeout(resolve, 0))
  expect(label.element.textContent).toBe('[Tester] [hero 99]')
  expect(fetching.mock.calls.map(([path]) => path)).toEqual([
    '/text.json?hero=13&hero=99',
  ])
  fetching.mockRestore()

  // The game reads a number alone, and names no hero 0.
  label.SetDialogVariable('hero', '13')
  label.SetDialogVariableInt('other', 0)
  await settle()
  expect(label.element.textContent).toBe('[] []')
})

test("a label's markup shows its pictures as panels", () => {
  // The picture takes the page's path for its source and the sheets' classes,
  // but not a style written in the markup.
  const label = new Panel('Label', 'label')
  label.html = true
  const source = 's2r://panorama/images/hud/icon.vsvg'
  label.text = `Bid <img class="coin" style="width: 9px" src="${source}"> 10`
  const picture = label.element.querySelector<HTMLElement>('.p-InlineImage')
  expect(label.element.querySelector('img')).toBeNull()
  expect(picture?.classList.contains('coin')).toBe(true)
  expect(picture?.style.width).toBe('')
  expect(picture?.style.backgroundImage).toContain('/images/hud/icon.vsvg')
  expect(picture?.style.backgroundSize).toBe('contain')

  // It stays on the line of the word before it.
  expect(picture?.parentElement?.className).toBe('unbroken')
  expect(picture?.parentElement?.textContent).toBe('Bid ')
  expect(label.element.textContent).toBe('Bid  10')

  // And on that of a word joined to it.
  label.text = `Bid <b><img src="${source}">\u206010 now</b>`
  const run = label.element.querySelector('.p-InlineImage')?.parentElement
  expect(run?.className).toBe('unbroken')
  expect(run?.textContent).toBe('\u206010')
})

test("a label's markup keeps the tags the game reads and runs nothing", () => {
  // Show a tag the game does not know as its text, and a script as nothing.
  const label = new Panel('Label', 'label')
  label.html = true
  const shown = (markup: string) => {
    label.text = markup
    return label.element.innerHTML
  }
  expect(shown('a <video src="x" onerror="run()">b</video> c')).toBe('a b c')
  expect(shown('a <details open ontoggle="run()">b</details>')).toBe('a b')
  expect(shown('<iframe srcdoc="<script>run()</script>"></iframe>a')).toBe('a')
  expect(shown('a<script>run()</script><style>b</style>')).toBe('a')
  expect(shown('<svg><a onclick="run()">b</a></svg>')).toBe('b')

  // Keep a class and a color of the tags it knows, and no other attribute.
  expect(shown('<font color="#ff0000" onclick="run()">a</font>')).toBe(
    '<font color="#ff0000">a</font>',
  )
  expect(shown('<a href="javascript:run()" onmouseover="run()">b</a>')).toBe(
    '<a>b</a>',
  )
})

describe('layouts', () => {
  // serve answers the page's fetches from files for the length of a test, and
  // counts them. A path the page asked for stays fetched, so each test serves
  // its own.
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

  // loaded lets the page fetch, build, run and style a layout.
  const loaded = async () => {
    for (let turn = 0; turn < 5; turn++) {
      await new Promise((resolve) => setTimeout(resolve, 0))
    }
  }

  // host puts a panel for a layout on the page.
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
      // A width the drawing already gave the panel stays.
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

      // A snippet loaded below the layout votes through the same script.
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
        .Name.Lit { z-index: 3; }
        .Name { color: red; z-index: 1; }
        .Name { z-index: 2; }
        .Name:nonsense( { color: green; }`,
    }
    await serve(files, async () => {
      const panel = host()
      panel.BLoadLayout('/layout/c/card.xml')
      await loaded()
      const name = panel.FindChildTraverse('name')!
      const { style } = name.element
      expect([style.color, style.zIndex]).toEqual(['blue', '2'])

      // A class that comes and goes runs the cascade again.
      name.AddClass('Lit')
      await loaded()
      expect(style.zIndex).toBe('3')
      name.RemoveClass('Lit')
      await loaded()
      expect(style.zIndex).toBe('2')

      // What code writes wins over the sheet's next value too, and clearing it
      // gives that value back.
      name.style.zIndex = '7'
      name.AddClass('Lit')
      await loaded()
      expect(style.zIndex).toBe('7')
      name.ClearPropertyFromCode('zIndex')
      expect(style.zIndex).toBe('3')
    })
  })

  test("an inline style's broken line reads as a sheet's does", async () => {
    const board = `<root><Panel style="color: #ff0000 width: 9px; flow-children: right and; font-family: 'x; z-index: 1; y'; z-index: 2"/></root>`
    await serve({ '/layout/d/board.xml': board }, async () => {
      const panel = host()
      panel.BLoadLayout('/layout/d/board.xml')
      await loaded()
      const { style, classList } = panel.element
      expect([style.color, style.width, style.zIndex]).toEqual([
        '#ff0000',
        '',
        '2',
      ])
      expect(classList.contains('flow-none')).toBe(true)
    })
  })

  test("a sheet's rule for images styles the pictures in a label", async () => {
    const files = {
      '/layout/e/bid.xml': `<root>
        <styles><include src="file://{resources}/styles/e/bid.css"/></styles>
        <Panel class="Bid"><Label id="text" html="true" text="&lt;img src='s2r://panorama/images/a.png'&gt; 10"/></Panel>
      </root>`,
      '/styles/e/bid.css': `
        .Bid Image { z-index: 3; }
        .Bid Label { z-index: 2; }`,
    }
    await serve(files, async () => {
      const panel = host()
      panel.BLoadLayout('/layout/e/bid.xml')
      await loaded()
      const label = panel.FindChildTraverse('text')!.element
      const picture = label.querySelector<HTMLElement>('.p-InlineImage')
      expect([label.style.zIndex, picture?.style.zIndex]).toEqual(['2', '3'])
    })
  })

  test('a panel lifted out of its layout keeps its look', async () => {
    const files = {
      '/layout/d/bag.xml': `<root>
        <styles><include src="file://{resources}/styles/d/bag.css"/></styles>
        <Panel class="Bag"><Panel id="item" class="Item"/></Panel>
      </root>`,
      '/styles/d/bag.css': `
        .Bag .Item { width: 40px; z-index: 1; }
        .Item.Held { z-index: 2; }`,
    }
    await serve(files, async () => {
      // The page's top panel holds the layout, and the item rides on it.
      const top = host()
      const panel = new Panel('Panel', 'bag')
      panel.SetParent(top)
      panel.BLoadLayout('/layout/d/bag.xml')
      await loaded()
      const item = panel.FindChildTraverse('item')!
      const { style } = item.element
      expect([style.width, style.zIndex]).toEqual(['40px', '1'])

      // A rule that names the bag still holds, under those that match now.
      item.lift()
      item.AddClass('Held')
      await loaded()
      expect([style.width, style.zIndex]).toEqual(['40px', '2'])

      // Once it moves on, only the rules that match it count.
      const other = new Panel('Panel', 'other')
      other.SetParent(top)
      item.SetParent(other)
      await loaded()
      expect([style.width, style.zIndex]).toEqual(['', '2'])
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

  // A token shows with the values of the panel it is about.
  first.SetDialogVariable('gold', '5')
  domPanorama.DispatchEvent('UIShowTextTooltip', first, '#Costs {s:gold}')
  expect(shown()).toEqual(['#Costs 5'])

  // The next one, by its panel's id, takes the same tooltip over, and its
  // style class goes with it.
  domPanorama.DispatchEvent('UIShowTextTooltipStyled', 'b', 'Hi', 'Warn')
  expect(tooltips()).toHaveLength(1)
  expect(shown()).toEqual(['Hi'])
  expect(tooltips()[0]?.BHasClass('Warn')).toBe(true)
  domPanorama.DispatchEvent('UIShowTextTooltip', second, 7)
  expect(tooltips()[0]?.BHasClass('Warn')).toBe(false)
  expect(shown()).toEqual(['7'])

  // A title tooltip is another one, and hiding it leaves the first up.
  domPanorama.DispatchEvent('UIShowTitleTextTooltip', first, 'Title', 'Body')
  expect(shown()).toEqual(['7', 'Body'])
  domPanorama.DispatchEvent('UIHideTitleTextTooltip', first)
  expect(shown()).toEqual(['7'])
  domPanorama.DispatchEvent('UIHideTextTooltip', second)
  expect(shown()).toEqual([])

  // A tooltip leaves with the panel it is on now, not one it was on before.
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
  // A slot and a target on a page drawn at half the screen's size.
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

  // The slot drags a panel of its own, and logs what it hears.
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

  // A press that stays put is a click.
  point('pointerdown', slot, 60, 30)
  point('pointerup', slot, 60, 30)
  click(slot)
  expect(log.splice(0)).toEqual(['click'])

  // One that moves lifts the display panel to the top, held where the press
  // took hold of the slot, in the screen's own units. Another pointer does
  // not move it.
  point('pointerdown', slot, 60, 30)
  point('pointermove', slot, 100, 80)
  point('pointermove', slot, 300, 300, 2)
  expect(ghost.GetParent()?.id).toBe('top')
  expect([ghost.style.x, ghost.style.y]).toEqual(['180px', '140px'])
  expect(domPanorama.MousePosition()).toEqual({ x: 300, y: 300 })
  point('pointerup', target, 200, 80)
  click(slot)
  expect(log.splice(0)).toEqual(['drop', 'end'])

  // Escape ends a drag with no drop, and the next click is a click again.
  await new Promise((resolve) => setTimeout(resolve, 0))
  point('pointerdown', slot, 60, 30)
  point('pointermove', target, 200, 80)
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  point('pointerup', target, 200, 80)
  click(slot)
  expect(log).toEqual(['end', 'click'])
})
