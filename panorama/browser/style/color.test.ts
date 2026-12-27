import { expect, test } from 'bun:test'

import { type Color, matched, matchedOpacity, parseColor } from './color.js'

/** plain blends color over backdrop as a browser does, in 8-bit values. */
function plain(color: Color, backdrop: Color): number[] {
  return ([0, 1, 2] as const).map((i) =>
    Math.round((color[i] * color[3] + backdrop[i] * (1 - color[3])) * 255),
  )
}

test('a translucent color shows what the game shows over its backdrop', () => {
  // The game draws these over black and over the dark gray #2b3036. Each part
  // was read from its screen.
  const over = (color: string, backdrop: string) =>
    plain(
      matched(parseColor(color)!, parseColor(backdrop)!),
      parseColor(backdrop)!,
    )
  expect(over('#ffffff80', '#000000')).toEqual([188, 188, 188])
  expect(over('#00000080', '#ffffff')).toEqual([187, 187, 187])
  expect(over('#ffffff80', '#2b3036')).toEqual([190, 190, 191])

  // Black hides as much of any backdrop, so one answer serves them all.
  const [a, b] = ['#808080', '#ffffff'].map((backdrop) =>
    matched([0, 0, 0, 0.5], parseColor(backdrop)!),
  )
  expect(a![3]).toBeCloseTo(b![3], 1)

  // White stays near white over white, though the panel expected dark gray.
  const faint = matched([1, 1, 1, 0.1], parseColor('#404040')!)
  expect(plain(faint, [1, 1, 1, 1])[0]).toBeGreaterThan(240)

  // An opaque color and an invisible one stay as they are.
  expect(matched([1, 0, 0, 1], [0, 0, 0, 1])).toEqual([1, 0, 0, 1])
  expect(matched([1, 0, 0, 0], [0, 0, 0, 1])).toEqual([1, 0, 0, 0])
})

test('half opacity over dark shows more than half', () => {
  const dark = parseColor('#2b3036')!
  expect(matchedOpacity(0.5, [1, 1, 1, 1], dark)).toBeCloseTo(0.69, 1)
  expect([0, 1].map((each) => matchedOpacity(each, dark, dark))).toEqual([0, 1])
})

test('a color reads in every form a sheet writes it', () => {
  expect(parseColor('#f00')).toEqual([1, 0, 0, 1])
  expect(parseColor('#FF000000')).toEqual([1, 0, 0, 0])
  expect(parseColor('rgba( 255, 0, 0, 0.5 )')).toEqual([1, 0, 0, 0.5])
  expect(parseColor('white')).toEqual([1, 1, 1, 1])
  expect(parseColor('gradient( linear )')).toBeNull()
  expect(parseColor('none')).toBeNull()
})
