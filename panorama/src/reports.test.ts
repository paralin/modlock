import { expect, test } from 'bun:test'

import { ActionPhase, GameAction, Overlay } from '../../src/wasm/ui/ui.pb.js'
import { placementCommands } from './placement.js'
import {
  type InputValue,
  maxActionPayload,
  readAction,
  writeAction,
  writeDocument,
  writeGameAction,
  writeInput,
  writeLanguage,
  writeLeave,
  writeOverlay,
  writePlacement,
  writePress,
  writeWindow,
} from './gen/reports.js'

// The host parses these lines, so each is pinned character for character.

test('every input value has its own word', () => {
  const words: [InputValue, string][] = [
    [{ case: 'text', value: 'héllo' }, 'aMOpbGxv'],
    [{ case: 'text', value: '' }, ''],
    [{ case: 'number', value: 1.5 }, '1.5'],
    [{ case: 'number', value: NaN }, '0'],
    [{ case: 'on', value: true }, '1'],
    [{ case: 'on', value: false }, '0'],
    [{ case: 'choice', value: 2.9 }, '2'],
    [{ case: 'wheel', value: { delta: -1, fraction: 2 } }, 'wheel:-1:1'],
    [{ case: 'row', value: 'ada' }, 'row:YWRh'],
    [
      {
        case: 'range',
        value: { phase: ActionPhase.PRESSED, handle: 'low', values: [1, 2] },
      },
      `range:${ActionPhase.PRESSED}:low`,
    ],
    [
      {
        case: 'range',
        value: { phase: ActionPhase.MOVED, handle: 'low', values: [1, 2.5] },
      },
      `range:${ActionPhase.MOVED}:low:1,2.5`,
    ],
  ]
  for (const [value, word] of words) {
    expect(writeInput('arena', 'box', value)).toBe(
      `modlockinput arena box ${word}`,
    )
  }

  // A long text ends at a whole character, not inside one.
  const long = writeInput('arena', 'box', {
    case: 'text',
    value: 'é'.repeat(200),
  })
  expect(atob(long.split(' ')[3]!)).toHaveLength(240)
})

test('every other report has its own line', () => {
  // Reports about a node name its mod and the node.
  expect(writePress('arena', 'go')).toBe('modlockpress arena go')
  expect(writeWindow('arena', 'rows', 3, 20, '')).toBe(
    'modlockwindow arena rows 3 20',
  )
  expect(writeWindow('arena', 'rows', 3, 20, 'ada')).toBe(
    'modlockwindow arena rows 3 20 YWRh',
  )

  // A document goes in pieces.
  const pieces = [
    { case: 'begin', value: { length: 3 } },
    { case: 'part', value: { offset: 0, bytes: [97, 100, 97] } },
    { case: 'end' },
    { case: 'cancel' },
  ] as const
  expect(
    pieces.map((each) => writeDocument('arena', 'doc', 7n, 2, each)),
  ).toEqual([
    'modlockinput arena doc d:7:2:b:3',
    'modlockinput arena doc d:7:2:p:0:YWRh',
    'modlockinput arena doc d:7:2:e',
    'modlockinput arena doc d:7:2:x',
  ])

  // The rest describe the player's whole game. A mod can run under a name that
  // is not a slug, so these take any.
  expect(
    writeGameAction('My_Mod', GameAction.EXTRA_INFO, ActionPhase.PRESSED),
  ).toBe(`modlockgame My_Mod ${GameAction.EXTRA_INFO} ${ActionPhase.PRESSED}`)
  expect(writeOverlay('My_Mod', Overlay.CHAT)).toBe(
    `modlockoverlay My_Mod ${Overlay.CHAT}`,
  )
  expect(
    writePlacement(
      'My_Mod',
      [1920, 1080],
      [0, 0, 1920, 1080],
      [['card', [1, 2, 3, 4]]],
    ),
  ).toBe('modlockplacement My_Mod 1920 1080 0 0 1920 1080 card 1 2 3 4')
  expect(writeLanguage('pt-BR')).toBe('modlocklang pt-BR')
  expect(writeLeave()).toBe('modlockleave')
})

test('a report about a node refuses a bad name', () => {
  // The host would reject each of these lines.
  for (const [mod, node] of [
    ['My_Mod', 'go'],
    ['arena', 'two words'],
    ['arena', ''],
    ['arena', 'x'.repeat(65)],
  ] as const) {
    const lines = [
      writePress(mod, node),
      writeAction(mod, node, 'buy', ''),
      writeInput(mod, node, { case: 'on', value: true }),
      writeWindow(mod, node, 0, 1, ''),
      writeDocument(mod, node, 1n, 1, { case: 'end' }),
    ]
    expect(lines).toEqual(['', '', '', '', ''])
  }

  // A document also needs the control the host stamped.
  expect(writeDocument('arena', 'doc', 0n, 1, { case: 'end' })).toBe('')
})

test('an action reads back, and one too long is not sent', () => {
  // Fill the payload to its last byte.
  const payload = 'é'.repeat(maxActionPayload / 2)
  const line = writeAction('arena', 'go', 'buy', payload)
  expect(readAction(line)).toEqual({
    mod: 'arena',
    node: 'go',
    action: 'buy',
    payload,
  })
  expect(writeAction('arena', 'go', 'buy', `${payload}!`)).toBe('')

  // Any other line is not an action.
  for (const other of [
    'modlockpress arena go',
    'modlockaction arena go',
    'modlockaction arena go buy !',
    'modlockaction arena go buy _w',
    'modlockaction arena go buy YQ more',
  ]) {
    expect(readAction(other)).toBeUndefined()
  }
})

/** decoded reads unpadded base64url back to text. */
const decoded = (text: string) => Buffer.from(text, 'base64url').toString()

test('a list asks for its rows and names the focused one', () => {
  expect(writeWindow('arena', 'shop', 40, 20, '')).toBe(
    'modlockwindow arena shop 40 20',
  )
  const line = writeWindow('arena', 'shop', 0, 20, 'épée; quit')
  const [name, mod, node, first, count, focus = '', ...rest] = line.split(' ')
  expect([name, mod, node, first, count]).toEqual([
    'modlockwindow',
    'arena',
    'shop',
    '0',
    '20',
  ])
  expect(decoded(focus)).toBe('épée; quit')
  expect(rest).toEqual([])

  // A key is cut to the 64 bytes one holds, at a character.
  const long = writeWindow('arena', 'shop', 0, 20, `x${'é'.repeat(40)}`)
  expect(decoded(long.split(' ')[5]!)).toBe(`x${'é'.repeat(31)}`)
})

test('a list the host would refuse asks for nothing', () => {
  expect(writeWindow('Arena', 'shop', 0, 20, '')).toBe('')
  expect(writeWindow('arena', 'shop;quit', 0, 20, '')).toBe('')
})

test('each kind of value is one word of a command', () => {
  const word = (value: InputValue) =>
    writeInput('arena', 'box', value).replace(/^modlockinput arena box /, '')

  // A toggle and a chosen row.
  expect(word({ case: 'on', value: true })).toBe('1')
  expect(word({ case: 'on', value: false })).toBe('0')
  expect(word({ case: 'row', value: 'a b' })).toBe('row:YSBi')

  // A number that is not one is sent as zero, and a choice is whole.
  expect(word({ case: 'number', value: -1.5 })).toBe('-1.5')
  expect(word({ case: 'number', value: Number.NaN })).toBe('0')
  expect(word({ case: 'choice', value: 2.9 })).toBe('2')
  expect(word({ case: 'choice', value: Infinity })).toBe('0')

  // A wheel step's place on the track stays on the track.
  const wheel = (delta: number, fraction: number) =>
    word({ case: 'wheel', value: { delta, fraction } })
  expect(wheel(-1, 0.25)).toBe('wheel:-1:0.25')
  expect(wheel(1, 7)).toBe('wheel:1:1')
  expect(wheel(1, Number.NaN)).toBe('wheel:1:0')
})

test('a range names its handle, and its values once it moves', () => {
  const word = (value: InputValue) =>
    writeInput('arena', 'box', value).replace(/^modlockinput arena box /, '')
  const values = [1, Number.NaN, 3]
  const range = (phase: ActionPhase) =>
    word({ case: 'range', value: { phase, handle: 'low', values } })
  expect(range(ActionPhase.PRESSED)).toBe(`range:${ActionPhase.PRESSED}:low`)
  expect(range(ActionPhase.MOVED)).toBe(`range:${ActionPhase.MOVED}:low:1,0,3`)
  expect(range(ActionPhase.RELEASED)).toBe(
    `range:${ActionPhase.RELEASED}:low:1,0,3`,
  )
  expect(word({ case: 'range', value: {} })).toBe('range:0:')
})

test('a name that would end a console command joins none', () => {
  // A mod's own name is left unsent.
  for (const mod of ['', 'x;quit', 'x\nquit', 'x"', "x'", 'x y']) {
    expect(writeOverlay(mod, Overlay.SHOP)).toBe('')
    expect(
      writeGameAction(mod, GameAction.SCOREBOARD, ActionPhase.CANCELLED),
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
