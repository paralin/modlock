import { expect, test } from 'bun:test'

import { format } from './formats.js'

test('a count of thousands shortens as in the game', () => {
  // A number below a thousand stays whole, and one below ten thousand keeps a
  // tenth.
  const shown = (value: string | number) => format('citadel_thousands', value)
  expect([999, 1000, 1500, 9949].map(shown)).toEqual([
    '999',
    '1.0k',
    '1.5k',
    '9.9k',
  ])
  expect([9950, 12345, 1234567].map(shown)).toEqual(['10k', '12k', '1,235k'])

  // Text counts as none.
  expect(shown('12345')).toBe('0')
})

test('a kind the page has no words for formats to nothing', () => {
  expect(format('citadel_ability_name', 'ability')).toBeUndefined()
  expect(format('citadel_hero_name', 0)).toBe('')
})
