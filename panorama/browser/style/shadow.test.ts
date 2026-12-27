import { expect, test } from 'bun:test'

import { boxShadow, parseShadow } from './shadow.js'

test('an outer shadow shows as strong as the two the game draws', () => {
  // The game showed these opacities, whatever was behind the panel.
  for (const [written, shown] of [
    ['33', 0.36],
    ['66', 0.64],
    ['99', 0.84],
    ['cc', 0.96],
    ['ff', 1],
  ] as const) {
    const shadow = parseShadow(`fill #ffc000${written} 0px 0px 8px 8px`)
    expect(shadow?.color[3]).toBeCloseTo(shown, 2)
  }
})

test('an inner shadow keeps its opacity, and one with no color draws nothing', () => {
  expect(parseShadow('inset #00000080 0px 0px 8px')?.color[3]).toBeCloseTo(0.5)
  expect(parseShadow('0px 0px 8px')).toBeNull()
  expect(boxShadow('none', [0, 0, 0, 1])).toBe('')
})
