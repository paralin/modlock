import { expect, test } from 'bun:test'

import { gradient } from './gradient.js'

test('a gradient keeps its direction, center and stops', () => {
  // The endpoints give a linear gradient's angle, and a color with commas of
  // its own stays whole.
  const linear = (ends: string) =>
    gradient(
      `gradient( linear, ${ends}, from( #ff0000 ), color-stop( 0.4, rgba(0,255,0,0.5) ), to( #0000ff ) )`,
    )
  const stops = '#ff0000 0%, rgba(0,255,0,0.5) 40%, #0000ff 100%'
  expect(linear('0% 0%, 0% 100%')).toBe(`linear-gradient(180deg, ${stops})`)
  expect(linear('0% 100%, 0% 0%')).toBe(`linear-gradient(0deg, ${stops})`)
  expect(linear('0% 0%, 100% 0%')).toBe(`linear-gradient(90deg, ${stops})`)
  expect(linear('100% 0%, 0% 0%')).toBe(`linear-gradient(270deg, ${stops})`)

  // A radial one keeps its center and radii.
  expect(
    gradient(
      'gradient( radial, 50% 40%, 0% 0%, 80% 70%, from( #ff0000 ), to( #0000ff ) )',
    ),
  ).toBe(
    'radial-gradient(ellipse 80% 70% at 50% 40%, #ff0000 0%, #0000ff 100%)',
  )

  // A plain color passes through.
  expect(gradient('#445566')).toBe('#445566')
})
