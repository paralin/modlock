import { expect, test } from 'bun:test'

import { maskOpacity } from './mask.js'

test('a mask shows its panel by how much of it applies', () => {
  const shown = (amount: number) =>
    [0, 0.5, 1].map((level) => maskOpacity(level, { amount, softness: 0 }))
  expect(shown(1)).toEqual([0, 0.5, 1])
  expect(shown(0.5)).toEqual([0.5, 0.75, 1])

  // None of it leaves the panel whole, and less than none hides where it shows.
  expect(shown(0)).toEqual([1, 1, 1])
  expect(shown(-1)).toEqual([1, 0.5, 0])
})

test("a mask's threshold slides from all of the panel to none of it", () => {
  const cut = { amount: 1, softness: 0.2 }
  const shown = (threshold: number) =>
    [0, 0.5, 0.99].map((level) => maskOpacity(level, { ...cut, threshold }))
  expect(shown(0)).toEqual([1, 1, 1])
  expect(shown(1)[2]).toBeLessThan(0.0001)
  expect(shown(0.5)[1]).toBeCloseTo(0.5)

  // With no softness it cuts at the level.
  const sharp = { amount: 1, threshold: 0.5, softness: 0 }
  expect([0.49, 0.5].map((level) => maskOpacity(level, sharp))).toEqual([0, 1])
})
