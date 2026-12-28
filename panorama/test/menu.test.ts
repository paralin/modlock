// Local menus, and the queue of menus a mod asks to open.

import type { JsonObject } from '@aptre/protobuf-es-lite'
import { beforeEach, expect, test } from 'bun:test'

import { Screen } from '../../src/wasm/ui/ui.pb.js'
import { Drawing } from '../src/draw.js'
import { FakePanel } from './fake/panel.js'
import {
  dispatched,
  installPanorama,
  runScheduled,
  screen,
} from './fake/panorama.js'
import { menuScreen } from './fake/screens.js'

beforeEach(installPanorama)

test('local menus close and return focus without replaying a press or open request', () => {
  // Use the actual drawing and its local state, under a controlled stock HUD.
  const root = new FakePanel('Panel', 'ModlockUi')
  const cursor: boolean[] = []
  const presses: string[] = []
  let stock: 'escape' | 'other' | null = null
  let allowed = true
  let resumed = 0
  const drawing = new Drawing(
    $,
    root,
    (_, node) => presses.push(node),
    undefined,
    undefined,
    {
      allowed: () => allowed,
      stock: () => stock,
      capture: (open) => cursor.push(open),
      resume: () => {
        resumed++
      },
    },
  )
  const state = menuScreen('MENU_MODE_HOLD')
  drawing.draw(state)
  const content = root.FindChildTraverse('ModlockMenuContent')!
  const close = content.children[0]!
  const go = content.children[1]!
  expect(content.visible).toBe(false)
  drawing.scoreboard(true)
  expect(content.visible).toBe(true)
  go.events.get('onactivate')!()
  expect(presses).toEqual(['go'])
  drawing.scoreboard(false)
  go.events.get('onactivate')!()
  expect(presses).toEqual(['go'])
  expect(content.visible).toBe(false)
  expect(dispatched.some(([event]) => event === 'DropInputFocus')).toBe(true)

  // A locally dismissed held menu does not reopen until a fresh press.
  drawing.scoreboard(true)
  close.events.get('onactivate')!()
  drawing.scoreboard(true)
  drawing.draw(state)
  expect(content.visible).toBe(false)
  drawing.scoreboard(false)
  drawing.scoreboard(true)
  const draft = root.FindChildTraverse('ModlockDocumentDraft')!
  draft.SetFocus()
  content.events.get('oncancel')!()
  expect(content.visible).toBe(false)
  drawing.scoreboard(false)

  // Stock chat/shop wins over a menu and a held key cannot revive it.
  drawing.scoreboard(true)
  stock = 'other'
  runScheduled()
  expect(content.visible).toBe(false)
  stock = null
  drawing.scoreboard(true)
  expect(content.visible).toBe(false)
  drawing.scoreboard(false)
  drawing.draw(menuScreen('MENU_MODE_TOGGLE', 1))
  expect(content.visible).toBe(true)
  drawing.scoreboard(true)
  drawing.scoreboard(false)
  drawing.draw(menuScreen('MENU_MODE_TOGGLE', 1))
  expect(content.visible).toBe(false)
  drawing.draw(menuScreen('MENU_MODE_TOGGLE', 2))
  stock = 'escape'
  runScheduled()
  expect(content.visible).toBe(false)
  expect(resumed).toBe(1)
  stock = null
  drawing.draw(menuScreen('MENU_MODE_TOGGLE', 3))
  allowed = false
  runScheduled()
  expect(content.visible).toBe(false)
  allowed = true
  const replacement = menuScreen('MENU_MODE_TOGGLE', 3)
  replacement.trees![0]!.generation = 2n
  drawing.draw(replacement)
  expect(root.FindChildTraverse('ModlockMenuContent')!.visible).toBe(false)
  expect(cursor[cursor.length - 1]).toBe(false)
})

/** queueScreen draws arena's warning and alert menus and duel's one menu. */
function queueScreen(
  warn: number,
  alert: number,
  duel = 0,
  alertShown = true,
): Screen {
  const menu = (
    id: string,
    openRequest: number,
    priority: number,
  ): JsonObject[] => [
    {
      id,
      kind: 'KIND_MENU',
      menu: { openRequest, priority },
      children: [`${id}-name`],
    },
    { id: `${id}-name`, kind: 'KIND_LABEL', text: id },
  ]
  return Screen.fromJson({
    trees: [
      {
        mod: 'arena',
        nodes: [
          { id: '', children: alertShown ? ['warn', 'alert'] : ['warn'] },
          ...menu('warn', warn, 1),
          ...(alertShown ? menu('alert', alert, 2) : []),
        ],
      },
      {
        mod: 'duel',
        nodes: [{ id: '', children: ['other'] }, ...menu('other', duel, 0)],
      },
    ],
  })
}

/** menuContents finds the contents of the menu whose label reads name. */
function menuContents(root: FakePanel, name: string): FakePanel | undefined {
  for (const child of root.children) {
    if (child.id === 'ModlockMenuContent' && child.children[0]?.text === name)
      return child
    const found = menuContents(child, name)
    if (found) return found
  }
}

/** shownMenus names the menus whose contents are visible. */
function shownMenus(root: FakePanel): string[] {
  return ['warn', 'alert', 'other'].filter(
    (name) => menuContents(root, name)?.visible,
  )
}

test('a blocked open request waits, by priority within its mod, until nothing blocks it', () => {
  const root = new FakePanel('Panel', 'ModlockUi')
  let stock: 'escape' | 'other' | null = 'other'
  const drawing = new Drawing($, root, () => {}, undefined, undefined, {
    allowed: () => true,
    stock: () => stock,
    capture: () => {},
    resume: () => {},
  })

  // The shop declines the warning; it opens once the shop closes.
  drawing.draw(queueScreen(1, 0))
  expect(shownMenus(root)).toEqual([])
  runScheduled()
  expect(shownMenus(root)).toEqual([])
  stock = null
  runScheduled()
  expect(shownMenus(root)).toEqual(['warn'])

  // The alert outranks the warning; a newer warning waits behind it and
  // opens when the player dismisses the alert.
  drawing.draw(queueScreen(1, 1))
  expect(shownMenus(root)).toEqual(['alert'])
  drawing.draw(queueScreen(2, 1))
  expect(shownMenus(root)).toEqual(['alert'])
  menuContents(root, 'alert')!.events.get('oncancel')!()
  expect(shownMenus(root)).toEqual(['warn'])

  // A request whose menu the mod withdraws before the shop closes is gone.
  stock = 'other'
  runScheduled()
  drawing.draw(queueScreen(2, 2))
  drawing.draw(queueScreen(2, 2, 0, false))
  stock = null
  runScheduled()
  expect(shownMenus(root)).toEqual([])

  // Another mod's request never takes an open menu; it waits for dismissal.
  drawing.draw(queueScreen(3, 2))
  drawing.draw(queueScreen(3, 2, 1))
  expect(shownMenus(root)).toEqual(['warn'])
  menuContents(root, 'warn')!.events.get('oncancel')!()
  expect(shownMenus(root)).toEqual(['other'])
})

test('a menu without a width fits its content, and one with a width gives it', () => {
  const root = new FakePanel('Panel', 'ModlockUi')
  const drawing = new Drawing($, root, () => {})
  const width = (style: JsonObject) => {
    drawing.draw(
      screen(
        { id: '', children: ['menu'] },
        { id: 'menu', kind: 'KIND_MENU', menu: {}, style, children: ['card'] },
        { id: 'card', kind: 'KIND_PANEL', style: { width: { pixels: 1240 } } },
      ),
    )
    return root.FindChildTraverse('ModlockMenuContent')!.style.width
  }

  // One menu keeps its panel through each width in turn.
  expect(width({})).toBe('fit-children')
  expect(width({ width: { percent: 100 } })).toBe('100%')
  expect(width({ width: { pixels: 600 } })).toBe('100%')
  expect(width({ width: { fitChildren: true } })).toBe('fit-children')
})

test('a mod that starts again opens its menu from its first request', () => {
  // The player has the menu of the mod's third request open.
  const root = new FakePanel('Panel', 'ModlockUi')
  const cursor: boolean[] = []
  const drawing = new Drawing($, root, () => {}, undefined, undefined, {
    allowed: () => true,
    stock: () => null,
    capture: (open) => cursor.push(open),
    resume: () => {},
  })
  const draw = (
    request: number,
    generation: bigint,
    run: bigint,
  ): FakePanel => {
    const state = menuScreen('MENU_MODE_MANUAL', request)
    Object.assign(state.trees![0]!, { generation, run })
    drawing.draw(state)
    return root.FindChildTraverse('ModlockMenuContent')!
  }
  expect(draw(3, 1n, 1n).visible).toBe(true)

  // Clearing the interface closes the menu, and the same request stays spent.
  expect(draw(3, 2n, 1n).visible).toBe(false)

  // A mod draws as it starts, before its start is reported, so its first
  // request arrives under the last run and stays shut until the new one.
  expect(draw(1, 3n, 1n).visible).toBe(false)

  // The next run counts from one again, whether or not the clear between the
  // runs was drawn, and a redraw of its request stays spent as well.
  const content = draw(1, 3n, 2n)
  expect(content.visible).toBe(true)
  content.events.get('oncancel')!()
  expect(draw(1, 3n, 2n).visible).toBe(false)
  expect(draw(1, 3n, 3n).visible).toBe(true)
  expect(cursor[cursor.length - 1]).toBe(true)

  // A run that starts without a request closes the last run's open menu.
  expect(draw(0, 3n, 4n).visible).toBe(false)
  expect(cursor[cursor.length - 1]).toBe(false)
})
