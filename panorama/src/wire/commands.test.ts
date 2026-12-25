import { expect, test } from 'bun:test'

import { ActionPhase } from '../../../src/wasm/ui/ui.pb.js'
import { encodeInput, windowCommand } from './commands.js'

/** decoded reads unpadded base64url back to text. */
const decoded = (text: string) => Buffer.from(text, 'base64url').toString()

test('a list asks for its rows and names the focused one', () => {
  expect(windowCommand('arena', 'shop', 40, 20, '')).toBe(
    'modlockwindow arena shop 40 20',
  )
  const line = windowCommand('arena', 'shop', 0, 20, 'épée; quit')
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
  const long = windowCommand('arena', 'shop', 0, 20, `x${'é'.repeat(40)}`)
  expect(decoded(long.split(' ')[5]!)).toBe(`x${'é'.repeat(31)}`)
})

test('a list the host would refuse asks for nothing', () => {
  expect(windowCommand('Arena', 'shop', 0, 20, '')).toBe('')
  expect(windowCommand('arena', 'shop;quit', 0, 20, '')).toBe('')
})

test('each kind of value is one word of a command', () => {
  // A toggle and a chosen row.
  expect(encodeInput({ case: 'on', value: true })).toBe('1')
  expect(encodeInput({ case: 'on', value: false })).toBe('0')
  expect(encodeInput({ case: 'row', value: 'a b' })).toBe('row:YSBi')

  // A number that is not one is sent as zero, and a choice is whole.
  expect(encodeInput({ case: 'number', value: -1.5 })).toBe('-1.5')
  expect(encodeInput({ case: 'number', value: Number.NaN })).toBe('0')
  expect(encodeInput({ case: 'choice', value: 2.9 })).toBe('2')
  expect(encodeInput({ case: 'choice', value: Infinity })).toBe('0')

  // A wheel step's place on the track stays on the track.
  const wheel = (delta: number, fraction: number) =>
    encodeInput({ case: 'wheel', value: { delta, fraction } })
  expect(wheel(-1, 0.25)).toBe('wheel:-1:0.25')
  expect(wheel(1, 7)).toBe('wheel:1:1')
  expect(wheel(1, Number.NaN)).toBe('wheel:1:0')
})

test('a range names its handle, and its values once it moves', () => {
  const values = [1, Number.NaN, 3]
  const range = (phase: ActionPhase) =>
    encodeInput({ case: 'range', value: { phase, handle: 'low', values } })
  expect(range(ActionPhase.PRESSED)).toBe(`range:${ActionPhase.PRESSED}:low`)
  expect(range(ActionPhase.MOVED)).toBe(`range:${ActionPhase.MOVED}:low:1,0,3`)
  expect(range(ActionPhase.RELEASED)).toBe(
    `range:${ActionPhase.RELEASED}:low:1,0,3`,
  )
  expect(encodeInput({ case: 'range', value: {} })).toBe('range:0:')
})
