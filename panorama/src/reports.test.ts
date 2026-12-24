import { expect, test } from 'bun:test'

import * as names from './gen/names.js'
import {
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

// Each line is what released hosts read, so a change to one breaks the players
// whose host is a release behind.
test('writers write the lines the host reads', () => {
  const box = { x: 1, y: 2, width: 3, height: 4 }
  const lines = [
    [writePress('duel', 'root.go:1'), 'modlockpress duel root.go:1'],
    [writeAction('duel', 'pad', 'buy', ''), 'modlockaction duel pad buy'],
    [
      writeAction('duel', 'pad', 'buy', '{"é":1}'),
      'modlockaction duel pad buy eyLDqSI6MX0',
    ],
    [
      writeInput('duel', 'name', { case: 'text', value: 'hi' }),
      'modlockinput duel name aGk',
    ],
    [
      writeInput('duel', 'size', { case: 'number', value: 0.5 }),
      'modlockinput duel size 0.5',
    ],
    [
      writeInput('duel', 'size', { case: 'number', value: NaN }),
      'modlockinput duel size 0',
    ],
    [
      writeInput('duel', 'on', { case: 'on', value: true }),
      'modlockinput duel on 1',
    ],
    [
      writeInput('duel', 'pick', { case: 'choice', value: 2.9 }),
      'modlockinput duel pick 2',
    ],
    [
      writeInput('duel', 'size', {
        case: 'wheel',
        value: { delta: -1, fraction: 7 },
      }),
      'modlockinput duel size wheel:-1:1',
    ],
    [
      writeInput('duel', 'span', {
        case: 'range',
        value: { phase: 4, handle: 'low', values: [1, 2.5] },
      }),
      'modlockinput duel span range:4:low:1,2.5',
    ],
    [
      writeInput('duel', 'span', {
        case: 'range',
        value: { phase: 1, handle: 'low', values: [1, 2.5] },
      }),
      'modlockinput duel span range:1:low',
    ],
    [
      writeInput('duel', 'rows', { case: 'row', value: 'a b' }),
      'modlockinput duel rows row:YSBi',
    ],
    [
      writeDocument('duel', 'doc', 'c1', 3, { case: 'begin', value: 9 }),
      'modlockinput duel doc d:c1:3:b:9',
    ],
    [
      writeDocument('duel', 'doc', 'c1', 3, {
        case: 'part',
        value: { offset: 180, chunk: [104, 105] },
      }),
      'modlockinput duel doc d:c1:3:p:180:aGk',
    ],
    [
      writeDocument('duel', 'doc', 'c1', 3, { case: 'end', value: undefined }),
      'modlockinput duel doc d:c1:3:e',
    ],
    [
      writeDocument('duel', 'doc', 'c1', 3, {
        case: 'cancel',
        value: undefined,
      }),
      'modlockinput duel doc d:c1:3:x',
    ],
    [writeWindow('duel', 'rows', 20, 12, ''), 'modlockwindow duel rows 20 12'],
    [
      writeWindow('duel', 'rows', 20, 12, 'k1'),
      'modlockwindow duel rows 20 12 azE',
    ],
    [writeGameAction('My Mod', 3, 1), 'modlockgame My Mod 3 1'],
    [writeOverlay('duel', 2), 'modlockoverlay duel 2'],
    [
      writePlacement('duel', { width: 1920, height: 1080 }, box, [
        { name: 'a', box },
        { name: 'b', box },
      ]),
      'modlockplacement duel 1920 1080 1 2 3 4 a 1 2 3 4 b 1 2 3 4',
    ],
    [writeLanguage('pt-BR'), 'modlocklang pt-BR'],
    [writeLeave(), 'modlockleave'],
  ]
  for (const [got, want] of lines) expect(got).toBe(want)
})

test('writers refuse what the host refuses', () => {
  expect(writePress('My Mod', 'go')).toBe('')
  expect(writePress('duel', 'go now')).toBe('')
  expect(writePress('duel', 'n'.repeat(65))).toBe('')
  expect(writeAction('duel', 'pad', 'buy:1', '')).toBe('')
  expect(writeAction('duel', 'pad', 'buy', 'x'.repeat(181))).toBe('')
  expect(writeWindow('duel', '', 0, 1, '')).toBe('')
})

test('readAction reads what writeAction writes', () => {
  const payload = 'é'.repeat(maxActionPayload / 2)
  expect(readAction(writeAction('duel', 'pad', 'buy', payload))).toEqual({
    case: 'action',
    mod: 'duel',
    node: 'pad',
    action: 'buy',
    payload,
  })
  expect(readAction('modlockaction duel pad buy')?.payload).toBe('')
  expect(readAction('modlockaction duel pad buy =')).toBeUndefined()
  expect(readAction('modlockaction duel pad buy _w')).toBeUndefined()
  expect(readAction('modlockaction duel pad buy aGk aGk')).toBeUndefined()
  expect(readAction('modlockpress duel pad')).toBeUndefined()
})

test('names follow their rules', () => {
  expect(names.isModSlug('gun-game')).toBe(true)
  expect(names.isModSlug('gun--game')).toBe(false)
  expect(names.isSheetPath('styles/hud.css')).toBe(true)
  expect(names.isSheetPath('../hud.css')).toBe(false)
  expect(names.isLayoutPath('hud.css')).toBe(false)
  expect(names.isTextToken('#duel.title')).toBe(true)
  expect(names.isTextToken('duel.title')).toBe(false)
  expect(names.isImagePlaceholder('{portrait}')).toBe(true)
  expect(names.isLanguageTag('zh-Hant')).toBe(true)
  expect(names.isLanguageTag('ZH')).toBe(false)
})
