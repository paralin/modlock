// The parts every host shares: the layer, the cursor, the overlay and one command sink.

import { beforeEach, expect, test } from 'bun:test'

import { Overlay, Screen } from '../../src/wasm/ui/ui.pb.js'
import { CHAT_OPEN } from '../src/draw.js'
import { Cursor, readScreenHud } from '../src/hud.js'
import { Interfaces } from '../src/interfaces.js'
import { mountInterfaceLayer } from '../src/mount.js'
import {
  overlayCommand,
  OverlayFollow,
  OverlayReader,
  stockOf,
} from '../src/overlay.js'
import { gameHud } from './fake/hud.js'
import { FakePanel } from './fake/panel.js'
import {
  installPanorama,
  runScheduled,
  scheduled,
  screen,
} from './fake/panorama.js'

beforeEach(installPanorama)

test('frees the cursor a root asks for and hands the keyboard back when it captures it', () => {
  expect(readScreenHud(null).cursorFreed).toBe(false)
  expect(readScreenHud(null).cursorAsks).toBe(0)
  const asking = readScreenHud(
    screen({ id: '', freeCursor: true, freeCursorAsks: 2 }),
  )
  expect(asking.cursorFreed).toBe(true)
  expect(asking.cursorAsks).toBe(2)
  expect(readScreenHud(screen({ id: '' })).cursorAsks).toBe(0)

  // The cursor starts captured, so a screen that frees nothing sends nothing.
  const sent: unknown[][] = []
  const hud = new FakePanel('CitadelHud', 'Hud')
  const cursor = new Cursor((...event) => sent.push(event), hud)
  cursor.set(false, 0)
  expect(sent).toEqual([])

  // A root that frees the cursor frees it once, and again when its mod asks
  // again after the player put it away.
  cursor.set(true, 1)
  cursor.set(true, 1)
  cursor.set(true, 2)
  expect(sent).toEqual([
    ['CitadelConCommand', 'hud_free_cursor 1'],
    ['CitadelConCommand', 'hud_free_cursor 1'],
  ])

  // Capturing it drops the focus a clicked panel holds in the HUD before the
  // game takes the cursor, so movement and the camera answer at once.
  sent.length = 0
  cursor.set(false, 0)
  expect(sent).toEqual([
    ['DropInputFocus', hud],
    ['CitadelConCommand', 'hud_free_cursor 0'],
  ])
})

test('the interface layer mounts under the HUD tooltips it can reach', () => {
  const adopt = (parent: FakePanel, child: FakePanel) => {
    child.parent = parent
    parent.children.push(child)
    return child
  }
  const create = (type: string, parent: FakePanel, id: string) =>
    adopt(parent, new FakePanel(type, id))

  // The game's HUD holds its TooltipManager as a direct child, so the layer
  // goes just before it.
  const hud = new FakePanel('CitadelHud', 'Hud')
  const context = adopt(hud, new FakePanel('Panel', 'Context'))
  adopt(hud, new FakePanel('CitadelTooltipManager', 'TooltipManager'))
  adopt(hud, new FakePanel('Panel', 'LoadInFadeCover'))
  mountInterfaceLayer(create, context, 'ModlockUi')
  expect(hud.children.map((panel) => panel.id)).toEqual([
    'Context',
    'ModlockUi',
    'TooltipManager',
    'LoadInFadeCover',
  ])

  // A tree whose TooltipManager is not the top's child keeps the layer last.
  const top = new FakePanel('Panel', 'Top')
  const db = adopt(top, new FakePanel('CitadelDB', 'Dashboard'))
  adopt(db, new FakePanel('CitadelTooltipManager', 'TooltipManager'))
  mountInterfaceLayer(create, db, 'ModlockUi')
  expect(top.children.map((panel) => panel.id)).toEqual([
    'Dashboard',
    'ModlockUi',
  ])
})

test('a host of Interfaces hears every report through its one command sink', () => {
  // A root that follows the overlay and placement, with a button and a slider.
  const root = new FakePanel('Panel', 'ModlockUi')
  root.actuallayoutheight = 1080
  const sent: string[] = []
  const interfaces = new Interfaces({
    panorama: $,
    layer: root,
    command: (line) => sent.push(line),
    overlay: () => Overlay.SHOP,
  })
  interfaces.draw(
    screen(
      {
        id: '',
        children: ['go', 'rate'],
        followsOverlay: true,
        followsPlacement: true,
      },
      { id: 'go', kind: 'KIND_BUTTON', text: 'Go' },
      { id: 'rate', kind: 'KIND_INPUT', slider: { value: 1, min: 0, max: 10 } },
    ),
  )

  // The overlay leaves at once, and placement once the game lays out the
  // screen and the HUD frame.
  expect(sent).toContain(overlayCommand('arena', Overlay.SHOP))
  root.FindChild('ModlockHud')!.actuallayoutheight = 1080
  runScheduled()
  expect(sent).toContain('modlockplacement arena 100 1080 0 0 100 1080')

  // A press and a slider's edit leave through the same sink.
  sent.length = 0
  const [button, slider] = root.children[0]!.children
  button!.events.get('onactivate')!()
  slider!.value = 0.5
  slider!.events.get('onvaluechanged')!()
  runScheduled()
  expect(sent).toContain('modlockpress arena go')
  expect(sent).toContain('modlockinput arena rate 5')

  // Leaving the game stops the reports.
  interfaces.release()
  scheduled.clear()
  sent.length = 0
  runScheduled()
  expect(sent).toEqual([])
})

test('overlay followers hear the current overlay, then each change', () => {
  // Only the root's flag counts, and the command names the enum number.
  expect([
    ...readScreenHud(
      Screen.fromJson({
        trees: [
          { mod: 'arena', nodes: [{ id: '', followsOverlay: true }] },
          { mod: 'brawl', nodes: [{ id: 'x', followsOverlay: true }] },
        ],
      }),
    ).overlayMods,
  ]).toEqual(['arena'])
  expect(overlayCommand('arena', Overlay.ESCAPE_MENU)).toBe(
    'modlockoverlay arena 6',
  )

  // The reader names the first open overlay, and the menus see its kind.
  const hud = gameHud()
  const reader = new OverlayReader(hud.game)
  expect(reader.read()).toBe(Overlay.NONE)
  hud.game.AddClass('ShowEscapeMenu')
  hud.game.AddClass('gItemDraftOpen')
  expect(reader.read()).toBe(Overlay.ITEM_DRAFT)
  hud.chat.AddClass(CHAT_OPEN)
  expect(reader.read()).toBe(Overlay.CHAT)
  expect(stockOf(Overlay.CHAT)).toBe('other')
  expect(stockOf(Overlay.ESCAPE_MENU)).toBe('escape')
  expect(stockOf(Overlay.NONE)).toBeNull()

  // A chat box the game replaced is found again.
  hud.chat.DeleteAsync(0)
  expect(reader.read()).toBe(Overlay.ITEM_DRAFT)
  hud.add(hud.game, 'Chat', CHAT_OPEN)
  expect(reader.read()).toBe(Overlay.CHAT)

  // A new follower hears the current overlay at once; each change reaches
  // every follower once, and a repeat reading reports nothing.
  const sent: string[] = []
  let overlay = Overlay.NONE
  const follow = new OverlayFollow(
    () => overlay,
    (mod, now) => sent.push(`${mod}:${Overlay[now]}`),
    (_, callback) => scheduled.set(scheduled.size + 1000, callback),
  )
  follow.follow(new Set(['arena']))
  overlay = Overlay.SHOP
  runScheduled()
  runScheduled()
  follow.follow(new Set(['arena', 'brawl']))
  overlay = Overlay.NONE
  runScheduled()
  expect(sent).toEqual([
    'arena:NONE',
    'arena:SHOP',
    'brawl:SHOP',
    'arena:NONE',
    'brawl:NONE',
  ])

  // With no followers left the reading stops.
  follow.follow(new Set())
  overlay = Overlay.POPUP
  runScheduled()
  expect(scheduled.size).toBe(0)
  expect(sent).toHaveLength(5)
})
