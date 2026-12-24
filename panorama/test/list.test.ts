// Virtual lists: the rows drawn, their measure and the keyboard's focus.

import type { JsonObject } from '@aptre/protobuf-es-lite'
import { beforeEach, expect, test } from 'bun:test'

import { Screen } from '../../src/wasm/ui/ui.pb.js'
import { Drawing } from '../src/draw.js'
import { FakePanel } from './fake/panel.js'
import {
  handlers,
  installPanorama,
  runScheduled,
  screen,
} from './fake/panorama.js'

beforeEach(installPanorama)

/**
 * listScreen draws a list of total rows, holding the rows from first, keyed
 * by keys or else by place, with extra list fields.
 */
function listScreen(
  total: number,
  first: number,
  count: number,
  extra: JsonObject = {},
  keys?: string[],
): Screen {
  const rows = Array.from(
    { length: Math.min(count, total - first) },
    (_, i) => ({
      key: keys?.[i] ?? `k${first + i}`,
      fields: {
        name: `row ${first + i}`,
        icon: `file://{images}/i${first + i}.png`,
      },
    }),
  )
  return screen(
    { id: '', children: ['scores'] },
    {
      id: 'scores',
      kind: 'KIND_LIST',
      style: { height: { pixels: 200 } },
      list: {
        rowHeight: 20,
        first,
        total,
        rows,
        row: [
          { id: '', children: ['name', 'icon'], style: { flow: 'FLOW_RIGHT' } },
          { id: 'name', kind: 'KIND_LABEL', text: '{name}!' },
          { id: 'icon', kind: 'KIND_IMAGE', image: '{icon}' },
        ],
        ...extra,
      },
    },
  )
}

/** descendants returns every panel under panel. */
function descendants(panel: FakePanel): FakePanel[] {
  return panel.children.flatMap((child) => [child, ...descendants(child)])
}

test('draws only the rows a list shows, however long the list', () => {
  const drawnFor = (total: number) => {
    // Draw the list with the window the host starts it with.
    const root = new FakePanel('Panel', 'ModlockUi')
    const windows: string[] = []
    const drawing = new Drawing(
      $,
      root,
      () => {},
      undefined,
      undefined,
      undefined,
      (mod, node, first, count) =>
        windows.push(`${mod} ${node} ${first} ${count}`),
    )
    drawing.draw(listScreen(total, 0, 50))
    const list = root.children[0]!.children[0]!
    const panels = descendants(root).length
    const texts = descendants(root)
      .filter((each) => each.paneltype === 'Label')
      .map((each) => each.text)
    const image = descendants(list).find((each) => each.paneltype === 'Image')
    const icon = image?.image || image?.properties?.src

    // Scroll near the end of the rows held, which asks for the next ones.
    for (let i = 0; i < 15; i++) handlers.get(list)!.get('ScrollDown')!()
    const blank = descendants(root).filter((each) => each.paneltype === 'Label')
    drawing.draw(listScreen(total, 32, 30))
    const scrolled = descendants(root)
      .filter((each) => each.paneltype === 'Label')
      .map((each) => each.text)
      .sort()
    return {
      panels,
      texts,
      icon,
      blank: blank.length,
      windows,
      scrolled,
      after: descendants(root).length,
      overflow: list.style.overflow,
    }
  }

  // A list of 10,000 rows builds the same panels as one of 100.
  const small = drawnFor(100)
  const large = drawnFor(10000)
  expect(large).toEqual(small)
  expect(small.texts).toEqual(Array.from({ length: 10 }, (_, i) => `row ${i}!`))
  expect(small.icon).toBe('file://{images}/i0.png')
  expect(small.overflow).toBe('clip clip')
  expect(small.windows).toEqual(['arena scores 26 30', 'arena scores 32 30'])
  expect(small.scrolled).toEqual(
    Array.from({ length: 10 }, (_, i) => `row ${45 + i}!`).sort(),
  )
  expect(small.after).toBe(small.panels)
})

test('measures a list in layout units at any UI scale', () => {
  // At 1024x768 the UI scale is 0.711, so a list 200 units tall lays out 142
  // window pixels tall and still shows all ten of its rows of 20.
  const root = new FakePanel('Panel', 'ModlockUi')
  const drawing = new Drawing($, root, () => {})
  drawing.draw(listScreen(100, 0, 50))
  const list = root.children[0]!.children[0]!
  Object.assign(list, { actuallayoutheight: 142.2, actualuiscale_y: 0.711 })
  drawing.draw(listScreen(100, 0, 50))
  runScheduled()
  const texts = descendants(list)
    .filter((each) => each.paneltype === 'Label')
    .map((each) => each.text)
  expect(texts).toEqual(Array.from({ length: 10 }, (_, i) => `row ${i}!`))
})

test("keeps a list's focus on its row as rows come and go", () => {
  // Draw a list of 100 rows that paints its focused and selected rows.
  const root = new FakePanel('Panel', 'ModlockUi')
  const windows: string[] = []
  const chosen: string[] = []
  const drawing = new Drawing(
    $,
    root,
    () => {},
    undefined,
    (_mod, _node, value) => {
      if (value.case === 'row') chosen.push(value.value)
    },
    undefined,
    (_mod, _node, first, count, focus) =>
      windows.push(`${first} ${count} ${focus}`),
  )
  const looks = {
    focusStyle: { color: 0xff0000ff },
    selectedStyle: { bold: true },
  }
  const keys = (...each: string[]) => [
    ...each,
    ...Array.from({ length: 50 }, (_, i) => `k${i}`),
  ]
  drawing.draw(listScreen(100, 0, 50, looks))
  const list = root.children[0]!.children[0]!
  const slot = (place: number) =>
    descendants(list).find(
      (each) => each.paneltype === 'Label' && each.text === `row ${place}!`,
    )?.parent
  const sent = () => windows[windows.length - 1]!.split(' ')[2]

  // The first step focuses the first row shown, and each step after moves
  // it; the host hears each new focus with the window it holds.
  list.events.get('onmovedown')!()
  list.events.get('onmovedown')!()
  list.events.get('onmovedown')!()
  expect(windows[windows.length - 1]).toBe('0 50 k2')
  expect(slot(2)!.style.color).toBeTruthy()
  expect(slot(1)!.style.color).toBeFalsy()

  // A row ranked above the focus keeps the focus on its row, one place down,
  // so the next step focuses the row after it.
  drawing.draw(
    listScreen(101, 0, 50, { ...looks, focus: 'k2', focusAt: 3 }, keys('new')),
  )
  list.events.get('onmovedown')!()
  expect(sent()).toBe('k3')

  // When the focused row leaves, the focus takes the row now at its place;
  // an echo of an earlier focus moves nothing.
  const gone = keys('new').filter((key) => key !== 'k3')
  drawing.draw(listScreen(100, 0, 50, { ...looks, focus: 'k3' }, gone))
  expect(sent()).toBe('k4')
  drawing.draw(listScreen(100, 0, 50, { ...looks, focus: 'k3' }, gone))
  expect(sent()).toBe('k4')

  // Enter chooses the focused row, and a press chooses the pressed row and
  // focuses it; the mod draws the chosen row back as selected.
  list.events.get('onactivate')!()
  slot(0)!.events.get('onactivate')!()
  expect(chosen).toEqual(['k4', 'new'])
  expect(sent()).toBe('new')
  drawing.draw(
    listScreen(
      100,
      0,
      50,
      { ...looks, selected: 'new', focus: 'new', focusAt: 0 },
      gone,
    ),
  )
  expect(slot(0)!.style.fontWeight).toBeTruthy()
  expect(slot(1)!.style.fontWeight).toBeFalsy()

  // A list emptied clears the focus.
  drawing.draw(listScreen(0, 0, 0, { ...looks, focus: 'new' }))
  expect(windows[windows.length - 1]).toBe('0 1 ')
})
