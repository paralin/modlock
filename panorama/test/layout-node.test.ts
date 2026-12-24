// Layout nodes: a mod's own layouts and sheets, their bindings, routes and unloading.

import type { JsonObject } from '@aptre/protobuf-es-lite'
import { beforeEach, expect, test } from 'bun:test'

import { Screen } from '../../src/wasm/ui/ui.pb.js'
import {
  AddonLayouts,
  Drawing,
  layoutDataChanged,
  layoutUnloadingAttribute,
} from '../src/draw.js'
import { FakePanel } from './fake/panel.js'
import {
  dispatched,
  handlers,
  installPanorama,
  messages,
  screen,
} from './fake/panorama.js'

beforeEach(installPanorama)

test('loads layouts and style sheets a host allows and hands them data', () => {
  // Draw with a host that loads only arena's layouts.
  const root = new FakePanel('Panel', 'ModlockUi')
  let unloaded = 0
  const drawing = new Drawing($, root, () => {}, {
    url: (mod, path) => (mod === 'arena' ? `file://arena/${path}` : null),
    addon: (mod) => (mod === 'arena' ? 'arena' : null),
    unloaded: () => unloaded++,
  })
  const layout = (path: string, data: string) =>
    screen(
      { id: '', children: ['a'] },
      { id: 'a', kind: 'KIND_LAYOUT', layout: path, data, children: ['b'] },
      { id: 'b', kind: 'KIND_LABEL' },
    )

  // The layout loads with its data, and its children come from its file.
  drawing.draw(layout('shop.xml', '{"gold":1}'))
  const panel = root.children[0]!.children[0]!
  expect(panel.layout).toBe('file://arena/shop.xml')
  expect(panel.attributes.get('modlock_data')).toBe('{"gold":1}')
  expect(panel.attributes.get('modlock_mod')).toBe('arena')
  expect(panel.attributes.get('modlock_node')).toBe('a')
  expect(panel.children).toEqual([])
  expect(dispatched).toEqual([])

  // New data reaches the loaded layout and announces itself.
  drawing.draw(layout('shop.xml', '{"gold":2}'))
  expect(root.children[0]!.children[0]).toBe(panel)
  expect(panel.attributes.get('modlock_data')).toBe('{"gold":2}')
  expect(dispatched).toEqual([['PlaySoundEffect', layoutDataChanged]])

  // A reload replaces the layout even when its nodes and URL match, then
  // ordinary draws retain only that replacement.
  const beforeReload = root.children[0]!
  const reloaded = layout('shop.xml', '{"gold":2}')
  reloaded.trees![0]!.generation = 2n
  drawing.draw(reloaded)
  expect(beforeReload.valid).toBe(false)
  const replacementRoot = root.children[0]!
  const replacement = root.children[0]!.children[0]!
  expect(replacement).not.toBe(panel)
  expect(replacement.layout).toBe('file://arena/shop.xml')
  expect(root.children).toHaveLength(1)
  drawing.draw(reloaded)
  expect(root.children[0]!.children[0]).toBe(replacement)
  expect(unloaded).toBe(1)

  // A layout that failed to load tries again on the next draw.
  drawing.draw(layout('missing.xml', ''))
  expect(replacementRoot.valid).toBe(false)
  expect(unloaded).toBe(2)
  const missing = root.children[0]!.children[0]!
  drawing.draw(layout('missing.xml', ''))
  expect(root.children[0]!.children[0]).toBe(missing)
  expect(missing.layout).toBe('file://arena/missing.xml')

  // A path leaving the addon and a host that refuses the mod both draw an
  // empty panel.
  drawing.draw(layout('../session.xml', ''))
  expect(root.children[0]!.children[0]!.layout).toBe('')
  messages.length = 0
  new Drawing($, root, () => {}).draw(layout('shop.xml', ''))
  expect(root.children[root.children.length - 1]!.children[0]!.layout).toBe('')
  expect(messages).toEqual([
    '[Modlock] arena layout shop.xml has no content to load',
  ])

  // Modlock's own layouts load a mod's layout from the addon its tree names
  // and log once for a mod whose tree names none.
  const own = new FakePanel('Panel', 'ModlockUi')
  const addons = new AddonLayouts()
  const named = (mod: string, addon: string) =>
    Screen.fromJson({
      trees: [
        {
          mod,
          addon,
          nodes: [
            { id: '', children: ['a'] },
            { id: 'a', kind: 'KIND_LAYOUT', layout: 'shop.xml' },
          ],
        },
      ],
    })
  const installed = new Drawing($, own, () => {}, addons)
  const arena = named('arena', 'arena-0123abcd')
  addons.follow(arena)
  installed.draw(arena)
  expect(own.children[0]!.children[0]!.layout).toBe(
    'file://{resources}/layout/arena-0123abcd/shop.xml',
  )
  const bare = named('bare', '')
  messages.length = 0
  for (let times = 0; times < 2; times++) {
    addons.follow(bare)
    installed.draw(bare)
  }
  expect(messages).toEqual([
    '[Modlock] bare layout shop.xml has no content to load',
  ])

  // Removing the tree deletes the layout's panel and lets the host rebind.
  drawing.draw(layout('shop.xml', ''))
  unloaded = 0
  drawing.draw(null)
  expect(unloaded).toBe(1)

  // Draw a tree with style sheets through a host that loads layouts.
  const sheeted = new FakePanel('Panel', 'ModlockUi')
  const styled = new Drawing($, sheeted, () => {}, {
    url: (mod, path) => `file://${mod}/${path}`,
    addon: (mod) => mod,
    unloaded: () => {},
  })
  const sheets = (list: string[], classes: string[], flow?: string) =>
    screen(
      { id: '', sheets: list, children: ['c'], style: flow ? { flow } : {} },
      { id: 'c', kind: 'KIND_LABEL', classes },
    )

  // The root loads its first sheet into itself and each later one into a
  // panel nested in the one before, where its children hang; a sheet that
  // fails to load and a path leaving the addon leave the tree drawn.
  styled.draw(
    sheets(['hud.css', 'missing.css', '../x.css'], ['Score', 'Score']),
  )
  const modRoot = sheeted.children[0]!
  const nested = modRoot.children[0]!
  const label = nested.children[0]!

  // The nested panel covers the root, lets presses through and holds the label.
  expect(modRoot.layout).toBe('file://arena/hud.css.xml')
  expect([nested.id, nested.layout, nested.hittest]).toEqual([
    'ModlockUiSheet',
    'file://arena/missing.css.xml',
    false,
  ])
  expect(nested.style.width).toBe('100%')
  expect(nested.children).toEqual([label])
  expect(label.classes).toEqual(['Score'])

  // A class change adds and removes only what changed, on the same panel, and
  // the nested panel lays children out as the root does.
  styled.draw(
    sheets(['hud.css', 'missing.css'], ['Score', 'Leading'], 'FLOW_DOWN'),
  )
  styled.draw(sheets(['hud.css', 'missing.css'], ['Leading'], 'FLOW_DOWN'))
  expect(sheeted.children[0]!.children[0]!.children[0]).toBe(label)
  expect(label.classChanges).toEqual(['+Score', '+Leading', '-Score'])
  expect(nested.style.flowChildren).toBe('down')

  // A new list of sheets makes the tree again, and a host that loads no
  // layouts loads no sheets.
  styled.draw(sheets(['hud.css'], ['Leading']))
  expect(sheeted.children[0]!.children[0]!.paneltype).toBe('Label')
  const bareRoot = new FakePanel('Panel', 'ModlockUi')
  new Drawing($, bareRoot, () => {}).draw(sheets(['hud.css'], []))
  expect(bareRoot.children[0]!.layout).toBe('')
})

test("binds a layout's named panels and hears only their current presses", () => {
  // The layout's file builds a button and a label with the author's text.
  const author = (panel: FakePanel) => {
    for (const [type, id] of [
      ['Button', 'buy'],
      ['Label', 'price'],
    ]) {
      const child = new FakePanel(type!, id!)
      child.text = `author ${id}`
      child.parent = panel
      panel.children.push(child)
    }
  }
  FakePanel.built = author
  try {
    // Draw the layout with three bindings, one naming no panel.
    const root = new FakePanel('Panel', 'ModlockUi')
    const presses: string[] = []
    const drawing = new Drawing(
      $,
      root,
      (mod, node, action) => presses.push(`${mod}:${node}:${action}`),
      {
        url: (_, path) => `file://arena/${path}`,
        addon: () => 'arena',
        unloaded: () => {},
      },
    )
    let data = ''
    const draw = (...bindings: JsonObject[]) =>
      drawing.draw(
        screen(
          { id: '', children: ['a'] },
          { id: 'a', kind: 'KIND_LAYOUT', layout: 'shop.xml', data, bindings },
        ),
      )
    draw(
      { panel: 'buy', visible: false, press: true },
      { panel: 'price', text: '300' },
      { panel: 'ghost', text: 'gone' },
    )
    const layout = root.children[0]!.children[0]!
    let [buy, price] = layout.children
    expect(buy!.visible).toBe(false)
    expect(price!.text).toBe('300')
    expect(buy!.text).toBe('author buy')
    expect(messages).toEqual(['[Modlock] arena shop.xml has no panel ghost'])

    // A press on the bound button reaches the mod by the panel's name.
    handlers.get(buy!)!.get('Activated')!()
    expect(presses).toEqual(['arena:a:buy'])

    // A change applies; a press the draw no longer binds stays here, and a
    // missing panel logs only once.
    draw(
      { panel: 'buy', visible: true },
      { panel: 'price', text: '400' },
      { panel: 'ghost', text: 'gone' },
    )
    expect(buy!.visible).toBe(true)
    expect(price!.text).toBe('400')
    handlers.get(buy!)!.get('Activated')!()
    expect(presses).toEqual(['arena:a:buy'])
    expect(messages).toHaveLength(1)

    // A binding the mod drops gives the panel back the author's text.
    draw({ panel: 'buy', press: true })
    expect(price!.text).toBe('author price')
    expect(buy!.style.visibility).toBe('visible')

    // When the script builds its panels anew as it reads new data, every
    // binding applies again in the same draw.
    const dispatch = $.DispatchEvent.bind($)
    $.DispatchEvent = (...args: Parameters<typeof dispatch>) => {
      while (layout.children.length > 0) layout.children[0]!.DeleteAsync(0)
      author(layout)
      dispatch(...args)
    }
    data = '{"gold":1}'
    draw({ panel: 'buy', press: true }, { panel: 'price', text: '500' })
    $.DispatchEvent = dispatch
    ;[buy, price] = layout.children
    expect(price!.text).toBe('500')
    handlers.get(buy!)!.get('Activated')!()
    expect(presses).toEqual(['arena:a:buy', 'arena:a:buy'])
  } finally {
    FakePanel.built = null
  }
})

test('a binding sets the same text, classes, style and image as a typed node', () => {
  // The layout's file builds a styled label and an image.
  FakePanel.built = (panel: FakePanel) => {
    const price = new FakePanel('Label', 'price')
    price.text = 'author price'
    price.classes.push('author')
    price.style.color = '#abcdef'
    const icon = new FakePanel('Image', 'icon')
    for (const child of [price, icon]) {
      child.parent = panel
      panel.children.push(child)
    }
  }
  try {
    // Draw the same properties through bindings and through typed nodes.
    const look = {
      token: '#shop.price',
      variables: { gold: '300' },
      classes: ['sold-out', 'author'],
      style: { color: 0xff0000ff, fontSize: 30 },
    }
    const image = 'file://{images}/hud/gold.png'
    const root = new FakePanel('Panel', 'ModlockUi')
    const drawing = new Drawing($, root, () => {}, {
      url: (_, path) => `file://arena/${path}`,
      addon: () => 'arena',
      unloaded: () => {},
    })
    const draw = (...bindings: JsonObject[]) =>
      drawing.draw(
        screen(
          { id: '', children: ['a', 'l', 'i'] },
          { id: 'a', kind: 'KIND_LAYOUT', layout: 'shop.xml', bindings },
          { id: 'l', kind: 'KIND_LABEL', ...look },
          { id: 'i', kind: 'KIND_IMAGE', image },
        ),
      )
    draw({ panel: 'price', ...look }, { panel: 'icon', image })

    // The bound panels hold what the typed ones do.
    const [layout, label, typed] = root.children[0]!.children
    const [price, icon] = layout!.children
    expect(price!.text).toBe(label!.text)
    expect(price!.dialog).toEqual({ gold: '300' })
    expect(price!.classes).toEqual(['author', 'sold-out'])
    expect(price!.style.color).toBe(label!.style.color)
    expect(price!.style.fontSize).toBe(label!.style.fontSize)
    expect(icon!.image).toBe(typed!.image)

    // Dropping the properties gives back the author's text, class and inline
    // style, and the image stays.
    draw({ panel: 'price' }, { panel: 'icon' })
    expect(price!.text).toBe('author price')
    expect(price!.classes).toEqual(['author'])
    expect(price!.style.color).toBe('#abcdef')
    expect(price!.style.fontSize).toBeNull()
    expect(icon!.image).toBe(image)
  } finally {
    FakePanel.built = null
  }
})

test("hands a mod's routes to each of its layouts", () => {
  // Draw one layout, with routes built the way the controller sends them.
  const root = new FakePanel('Panel', 'ModlockUi')
  const drawing = new Drawing($, root, () => {}, {
    url: (mod, path) => `file://${mod}/${path}`,
    addon: (mod) => mod,
    unloaded: () => {},
  })
  const route = (name: string, data: string) => ({
    id: `route:${name}`,
    kind: 'KIND_ROUTE',
    route: name,
    data,
  })
  const shop = { id: 'a', kind: 'KIND_LAYOUT', layout: 'shop.xml' }

  // A layout loads with the routes the mod already sends, and a route draws
  // no panel.
  drawing.draw(
    screen({ id: '', children: ['a'] }, shop, route('scores', '{"red":3}')),
  )
  const panel = root.children[0]!.children[0]!
  expect(root.children[0]!.children).toEqual([panel])
  expect(panel.attributes.get('modlock_route_scores')).toBe('{"red":3}')
  expect(dispatched).toEqual([])

  // A changed route and a new one reach the loaded layout with one ping, an
  // unchanged draw sends none, and a route with a name no attribute holds
  // never arrives.
  const both = (red: number) =>
    screen(
      { id: '', children: ['a'] },
      shop,
      route('scores', `{"red":${red}}`),
      route('round', '2'),
      route('bad name', '1'),
    )
  drawing.draw(both(4))
  expect(panel.attributes.get('modlock_route_scores')).toBe('{"red":4}')
  expect(panel.attributes.get('modlock_route_round')).toBe('2')
  expect([...panel.attributes.keys()]).not.toContain('modlock_route_bad name')
  expect(dispatched).toEqual([['PlaySoundEffect', layoutDataChanged]])

  // Drawing the same routes again wakes no layout.
  dispatched.length = 0
  drawing.draw(both(4))
  expect(dispatched).toEqual([])

  // A route the mod stops sending empties, and a reset that drops the tree
  // forgets its routes, so the next layout starts without them.
  drawing.draw(screen({ id: '', children: ['a'] }, shop, route('round', '2')))
  expect(panel.attributes.get('modlock_route_scores')).toBe('')
  expect(dispatched).toEqual([['PlaySoundEffect', layoutDataChanged]])
  drawing.draw(null)
  drawing.draw(screen({ id: '', children: ['a'] }, shop))
  expect(
    root.children[0]!.children[0]!.attributes.has('modlock_route_round'),
  ).toBe(false)
})

test('notifies layouts before deleting them or releasing the screen', () => {
  // Record every layout marked unloading when PlaySoundEffect fires, while
  // both the panel and its parent are still valid.
  const root = new FakePanel('Panel', 'ModlockUi')
  const notices: FakePanel[] = []
  const tracked = new Set<FakePanel>()
  const seen = new Set<FakePanel>()
  const drawing = new Drawing(
    {
      ...$,
      DispatchEvent(event: string, ...values: unknown[]) {
        dispatched.push([event, ...values.map(String)])
        if (event !== 'PlaySoundEffect' || values[0] !== layoutDataChanged) {
          return
        }
        for (const panel of tracked) {
          if (
            !seen.has(panel) &&
            panel.GetAttributeString(layoutUnloadingAttribute, '') === '1'
          ) {
            expect(panel.valid).toBe(true)
            expect(panel.parent?.valid).toBe(true)
            seen.add(panel)
            notices.push(panel)
          }
        }
      },
    },
    root,
    () => {},
    {
      url: (_mod, path) => `file://arena/${path}`,
      addon: () => 'arena',
      unloaded: () => {},
    },
  )
  const tree = (path = 'shop.xml', sheets: string[] = []) =>
    screen(
      { id: '', sheets, children: ['box', 'keep'] },
      { id: 'box', children: ['shop'] },
      { id: 'shop', kind: 'KIND_LAYOUT', layout: path },
      { id: 'keep', kind: 'KIND_LAYOUT', layout: 'keep.xml' },
    )
  const layoutPanels = () => {
    const modRoot = root.children[0]!
    const holder =
      modRoot.children[0]?.id === 'ModlockUiSheet'
        ? modRoot.children[0]
        : modRoot
    const shop = holder.children[0]!.children[0]!
    const keep = holder.children[1]!
    tracked.add(shop)
    tracked.add(keep)
    return { shop, keep }
  }

  const expectNotified = (...panels: FakePanel[]) => {
    expect(notices).toHaveLength(panels.length)
    expect(new Set(notices)).toEqual(new Set(panels))
    notices.length = 0
  }

  // Removing an ancestor notifies the nested layout before deleting the box,
  // and leaves a sibling layout alone.
  drawing.draw(tree())
  const first = layoutPanels()
  drawing.draw(
    screen(
      { id: '', children: ['keep'] },
      { id: 'keep', kind: 'KIND_LAYOUT', layout: 'keep.xml' },
    ),
  )
  expectNotified(first.shop)
  expect(first.shop.parent?.valid).toBe(false)
  expect(first.keep.attributes.has(layoutUnloadingAttribute)).toBe(false)

  // Replacing a layout in place notifies the old one before creating the new.
  drawing.draw(tree('shop.xml'))
  const second = layoutPanels()
  drawing.draw(tree('other.xml'))
  const third = layoutPanels()
  expectNotified(second.shop)
  expect(third.shop).not.toBe(second.shop)
  expect(third.shop.attributes.has(layoutUnloadingAttribute)).toBe(false)

  // Replacing the root through style sheets notifies layouts nested under its
  // sheet panels once before the old root goes.
  dispatched.length = 0
  drawing.draw(tree('other.xml', ['a.css', 'b.css']))
  const sheeted = layoutPanels()
  expectNotified(third.shop, third.keep)
  expect(dispatched).toEqual([['PlaySoundEffect', layoutDataChanged]])
  dispatched.length = 0
  drawing.draw(tree('other.xml', ['a.css']))
  const unnested = layoutPanels()
  expectNotified(sheeted.shop, sheeted.keep)
  expect(dispatched).toEqual([['PlaySoundEffect', layoutDataChanged]])

  // Reloading a tree's generation notifies every layout in the old tree.
  const reloaded = tree('other.xml', ['a.css'])
  reloaded.trees![0]!.generation = 2n
  drawing.draw(reloaded)
  const afterReload = layoutPanels()
  expectNotified(unnested.shop, unnested.keep)

  // Dropping the mod notifies its layouts before deleting its root.
  drawing.draw(null)
  expectNotified(afterReload.shop, afterReload.keep)

  // Releasing on disconnect notifies once; repeating release or drawing null
  // after sends no extra wake.
  drawing.draw(tree())
  const released = layoutPanels()
  dispatched.length = 0
  drawing.release()
  drawing.release()
  drawing.draw(null)
  expectNotified(released.shop, released.keep)
  expect(dispatched).toEqual([['PlaySoundEffect', layoutDataChanged]])

  // Drawing the same screen again after release replaces the unloaded layouts
  // with fresh panels without sending another wake, and dropping them notifies
  // the replacements.
  drawing.draw(tree())
  const stale = layoutPanels()
  drawing.release()
  expectNotified(stale.shop, stale.keep)
  dispatched.length = 0
  drawing.draw(tree())
  const fresh = layoutPanels()
  expect(fresh.shop).not.toBe(stale.shop)
  expect(fresh.keep).not.toBe(stale.keep)
  expect(fresh.shop.attributes.has(layoutUnloadingAttribute)).toBe(false)
  expect(fresh.keep.attributes.has(layoutUnloadingAttribute)).toBe(false)
  expect(dispatched).toEqual([])
  drawing.draw(null)
  expectNotified(fresh.shop, fresh.keep)

  // A layout that failed to load gets no unload notice when removed.
  dispatched.length = 0
  drawing.draw(
    screen(
      { id: '', children: ['bad'] },
      { id: 'bad', kind: 'KIND_LAYOUT', layout: 'missing.xml' },
    ),
  )
  drawing.draw(null)
  expect(dispatched).toEqual([])
})
