// What travels between the game and the server: screens in, reports out.

import { beforeEach, expect, test } from 'bun:test'

import {
  ActionPhase,
  GameAction,
  Overlay,
  Screen,
} from '../../src/wasm/ui/ui.pb.js'
import { actionCommand, maxActionPayload } from '../src/draw.js'
import { readScreenHud } from '../src/hud.js'
import { overlayCommand } from '../src/overlay.js'
import { decodeUtf8 } from '../src/packed.js'
import {
  ClassAction,
  gameActionCommand,
  GameActions,
} from '../src/wire/actions.js'
import { Bridge } from '../src/wire/bridge.js'
import {
  maxPlacementLine,
  placementCommands,
  PlacementFollow,
} from '../src/wire/placement.js'
import { FakePanel } from './fake/panel.js'
import {
  handlers,
  installPanorama,
  runScheduled,
  scheduled,
} from './fake/panorama.js'

beforeEach(installPanorama)

test("a layout's press names its mod, node and action and carries a short payload", () => {
  // The payload travels as base64url of its UTF-8; an empty one is left off.
  expect(actionCommand('arena', 'card', 'vote', '{"vote":1}')).toBe(
    'modlockaction arena card vote eyJ2b3RlIjoxfQ',
  )
  expect(actionCommand('arena', 'card', 'close', '')).toBe(
    'modlockaction arena card close',
  )
  expect(actionCommand('arena', 'card', 'keep', 'é'.repeat(90))).toBe(
    `modlockaction arena card keep ${Buffer.from('é'.repeat(90)).toString('base64url')}`,
  )

  // A payload past the limit, or a name the host refuses, sends nothing.
  expect(actionCommand('arena', 'card', 'keep', 'é'.repeat(91))).toBe('')
  expect(
    actionCommand('arena', 'card', 'keep', 'x'.repeat(maxActionPayload + 1)),
  ).toBe('')
  for (const action of ['', 'a b', 'a;quit', 'a\nquit', 'x'.repeat(65)]) {
    expect(actionCommand('arena', 'card', action, '')).toBe('')
  }
  expect(actionCommand('Arena', 'card', 'vote', '')).toBe('')
  expect(actionCommand('arena', 'a;quit', 'vote', '')).toBe('')
})

test('reads screens in acknowledged parts', () => {
  // Start a bridge on a fake state panel, which loads the bridge page.
  const state = new FakePanel('HTML', 'ModlockUiState')
  const shown: (Screen | null)[] = []
  new Bridge(state, 'https://relay/bridge.html', (screen) => shown.push(screen))
  expect(state.url).toBe('https://relay/bridge.html')
  expect(scheduled.size).toBe(1)
  const title = (text: string) =>
    handlers.get(state)!.get('HTMLTitle')!(state.id, text)

  // A screen in two parts shows once both arrive, each acknowledged. The
  // packing writes printable ASCII as itself and other bytes above U+0100,
  // as the controller does; the name is not ASCII, so the UTF-8 decoder runs.
  const bytes = Screen.toBinary(
    Screen.create({ trees: [{ mod: 'arène', nodes: [{ id: '' }] }] }),
  )
  let source = ''
  for (const byte of bytes)
    source += String.fromCharCode(
      byte > 0x20 && byte < 0x7f && byte !== 0x5c ? byte : 0x100 + byte,
    )
  const half = Math.floor(source.length / 2)
  const part = (id: number, offset: number, chunk: string) =>
    `modlock:frame:${id}:${offset}:${source.length}:3:${chunk}`

  // The ready title ends the page's load deadline.
  title('modlock:bridge-ready')
  expect(scheduled.size).toBe(0)

  // The first part is acknowledged but not shown.
  title(part(7, 0, source.slice(0, half)))
  expect(state.url).toBe('https://relay/bridge.html#1')
  expect(shown).toEqual([])

  // The second part shows the screen and flips the acknowledgment.
  title(part(7, half, source.slice(half)))
  expect(state.url).toBe('https://relay/bridge.html#0')
  expect(shown.length).toBe(1)
  expect(shown[0]?.trees?.[0]?.mod).toBe('arène')
  expect(decodeUtf8(new TextEncoder().encode('arène ✓'))).toBe('arène ✓')

  // A part out of order is dropped.
  title(part(8, half, source.slice(half)))
  expect(shown.length).toBe(1)

  // An empty screen, which the controller sends when the player leaves,
  // packs to nothing and arrives as one empty part; it clears the trees.
  title('modlock:frame:9:0:0:4:')
  expect(state.url).toBe('https://relay/bridge.html#1')
  expect(shown.length).toBe(2)
  expect(shown[1]).not.toBeNull()
  expect(shown[1]?.trees ?? []).toEqual([])

  // A closed stream clears the screen.
  title('')
  expect(shown.slice(2)).toEqual([null])
})

test("acknowledges the relay's keepalive and reports it", () => {
  // The relay's alive line arrives as a JSON line part, which the bridge
  // acknowledges so the page reads on, and reports once.
  const state = new FakePanel('HTML', 'ModlockUiState')
  const shown: (Screen | null)[] = []
  let alive = 0
  new Bridge(
    state,
    'https://relay/bridge.html',
    (screen) => shown.push(screen),
    () => alive++,
  )
  const title = (text: string) =>
    handlers.get(state)!.get('HTMLTitle')!(state.id, text)
  const line = (id: number, chunk: string) =>
    `modlock:snapshot:${JSON.stringify({ id, offset: 0, total: chunk.length, chunk })}`
  title(line(1, 'alive'))
  expect(state.url).toBe('https://relay/bridge.html#1')
  expect(alive).toBe(1)

  // A repeated title is not read twice, a later keepalive is, and any other
  // line is acknowledged without a report.
  title(line(1, 'alive'))
  expect(alive).toBe(1)
  title(line(2, 'alive'))
  expect(alive).toBe(2)
  expect(state.url).toBe('https://relay/bridge.html#0')
  title(line(3, '%7B%7D'))
  expect(alive).toBe(2)
  expect(state.url).toBe('https://relay/bridge.html#1')
  expect(shown).toEqual([])
})

test('game actions report each press once, as released or cancelled', () => {
  // Only the root's list counts, and the command names the enum numbers.
  const following = readScreenHud(
    Screen.fromJson({
      trees: [
        {
          mod: 'arena',
          nodes: [{ id: '', gameActions: ['GAME_ACTION_SCOREBOARD'] }],
        },
        {
          mod: 'brawl',
          nodes: [{ id: 'x', gameActions: ['GAME_ACTION_SCOREBOARD'] }],
        },
      ],
    }),
  ).gameActionMods
  expect([...(following.get(GameAction.SCOREBOARD) ?? [])]).toEqual(['arena'])
  expect(
    gameActionCommand('arena', GameAction.SCOREBOARD, ActionPhase.CANCELLED),
  ).toBe('modlockgame arena 1 3')

  // A press reports pressed once and released once, ignoring repeats.
  const sent: string[] = []
  let stock: 'escape' | 'other' | null = null
  const actions = new GameActions(
    (mod, _, phase) => sent.push(`${mod}:${ActionPhase[phase]}`),
    { allowed: () => true, stock: () => stock },
    (_, callback) => scheduled.set(scheduled.size + 1000, callback),
  )
  actions.follow(following)
  actions.change(GameAction.SCOREBOARD, true)
  actions.change(GameAction.SCOREBOARD, true)
  actions.change(GameAction.SCOREBOARD, false)
  expect(sent).toEqual(['arena:PRESSED', 'arena:RELEASED'])

  // A stock overlay cancels a held press, and its release reports nothing.
  sent.length = 0
  actions.change(GameAction.SCOREBOARD, true)
  stock = 'other'
  runScheduled()
  actions.change(GameAction.SCOREBOARD, false)
  expect(sent).toEqual(['arena:PRESSED', 'arena:CANCELLED'])

  // A press made while the overlay holds input reports nothing at all, even
  // after the overlay closes before the release.
  sent.length = 0
  actions.change(GameAction.SCOREBOARD, true)
  stock = null
  actions.change(GameAction.SCOREBOARD, false)
  expect(sent).toEqual([])

  // A mod that stops following mid-press hears nothing more of it.
  actions.change(GameAction.SCOREBOARD, true)
  actions.follow(new Map())
  actions.change(GameAction.SCOREBOARD, false)
  expect(sent).toEqual(['arena:PRESSED'])
})

test('extra info reports a press while the game shows its detail view', () => {
  // The game shows Extra Info only as a class, which the action reads each
  // tick while a mod follows it.
  const sent: string[] = []
  const actions = new GameActions(
    (mod, action, phase) =>
      sent.push(`${mod}:${GameAction[action]}:${ActionPhase[phase]}`),
    { allowed: () => true, stock: () => null },
  )
  const ticks: (() => void)[] = []
  const tick = () => ticks.splice(0).forEach((callback) => callback())
  let detail = false
  let reads = 0
  const extraInfo = new ClassAction(
    GameAction.EXTRA_INFO,
    () => {
      reads++
      return detail
    },
    actions,
    (_, callback) => ticks.push(callback),
  )
  const following = new Map([[GameAction.EXTRA_INFO, new Set(['arena'])]])
  actions.follow(following)
  extraInfo.follow(following)
  detail = true
  tick()
  tick()
  detail = false
  tick()
  expect(sent).toEqual([
    'arena:EXTRA_INFO:PRESSED',
    'arena:EXTRA_INFO:RELEASED',
  ])

  // Following again does not start a second reader.
  extraInfo.follow(following)
  expect(ticks.length).toBe(1)

  // A press held as the mod stops following reports nothing more, and the
  // class is no longer read.
  sent.length = 0
  detail = true
  tick()
  actions.follow(new Map())
  extraInfo.follow(new Map())
  tick()
  const after = reads
  tick()
  expect(sent).toEqual(['arena:EXTRA_INFO:PRESSED'])
  expect(reads).toBe(after)
  expect(ticks.length).toBe(0)
})

test('reports a placement whole, then each change, in lines that fit', () => {
  // A change too large for one line goes in several, each with the head.
  const head = 'modlockplacement arena 2520 1080 300 0 1920 1080'
  const many = Array.from(
    { length: 40 },
    (_, i): [string, [number, number, number, number]] => [
      `node${i}`,
      [i, i, 10, 10],
    ],
  )
  const lines = placementCommands(
    'arena',
    { screen: [2520, 1080], hud: [300, 0, 1920, 1080], boxes: new Map() },
    many,
  )
  expect(lines.length).toBeGreaterThan(1)
  for (const line of lines) {
    expect(line.startsWith(head + ' ')).toBe(true)
    expect(line.length).toBeLessThanOrEqual(maxPlacementLine)
  }
  expect(lines.join('').split(' node').length - 1).toBe(40)

  // A new follower hears everything; then only a changed box, or the head
  // alone when only the HUD moved, and nothing when nothing moved.
  const sent: string[] = []
  let hud: [number, number, number, number] = [300, 0, 1920, 1080]
  let bar: [number, number, number, number] = [10, 20, 30, 40]
  const read = () =>
    new Map([
      [
        'arena',
        {
          screen: [2520, 1080] as const,
          hud,
          boxes: new Map([
            ['preview', [1, 2, 3, 4] as const],
            ['bar', bar],
          ]),
        },
      ],
    ])
  const follow = new PlacementFollow(
    read,
    (line) => sent.push(line),
    (_, callback) => scheduled.set(scheduled.size + 1000, callback),
  )
  follow.follow(new Map([['arena', 1n]]))
  runScheduled()
  bar = [11, 20, 30, 40]
  runScheduled()
  hud = [0, 0, 2520, 1080]
  runScheduled()
  expect(sent).toEqual([
    `${head} preview 1 2 3 4 bar 10 20 30 40`,
    `${head} bar 11 20 30 40`,
    'modlockplacement arena 2520 1080 0 0 2520 1080',
  ])

  // A cleared tree, which the host forgets, hears everything again; once no
  // mod follows, the reading stops.
  sent.length = 0
  follow.follow(new Map([['arena', 2n]]))
  expect(sent).toEqual([
    'modlockplacement arena 2520 1080 0 0 2520 1080 preview 1 2 3 4 bar 11 20 30 40',
  ])
  follow.follow(new Map())
  runScheduled()
  expect(scheduled.size).toBe(0)
})

test('a name that would end a console command joins none', () => {
  // A mod's own name is left unsent.
  for (const mod of ['', 'x;quit', 'x\nquit', 'x"', "x'", 'x y']) {
    expect(overlayCommand(mod, Overlay.SHOP)).toBe('')
    expect(
      gameActionCommand(mod, GameAction.SCOREBOARD, ActionPhase.CANCELLED),
    ).toBe('')
    expect(
      placementCommands(
        mod,
        { screen: [1, 2], hud: [0, 0, 1, 2], boxes: new Map() },
        [],
      ),
    ).toEqual([])
  }

  // Only the box with such a name is left out of its mod's report.
  expect(
    placementCommands(
      'arena',
      { screen: [1, 2], hud: [0, 0, 1, 2], boxes: new Map() },
      [
        ['a;quit', [1, 1, 1, 1]],
        ['card', [3, 4, 5, 6]],
      ],
    ),
  ).toEqual(['modlockplacement arena 1 2 0 0 1 2 card 3 4 5 6'])
})
