import { expect, test } from 'bun:test'

import { unknown } from './color.js'
import { gradientImage, parseGradient } from './gradient.js'

/** css writes a Panorama gradient as the browser's. */
const css = (value: string) => gradientImage(parseGradient(value)!, unknown)

test('a gradient runs between its two points', () => {
  // The points give a linear gradient's angle and where along it each color
  // is, and two colors blend in linear light.
  const linear = (ends: string) =>
    css(`gradient( linear, ${ends}, from( #ff0000 ), to( #0000ff ) )`)
  const [red, blue] = ['rgba(255, 0, 0, 1)', 'rgba(0, 0, 255, 1)']
  const over = (angle: number, from: number, to: number) =>
    `linear-gradient(${angle}deg in srgb-linear, ${red} ${from}%, ${blue} ${to}%)`
  expect(linear('0% 0%, 0% 100%')).toBe(over(180, 0, 100))
  expect(linear('0% 100%, 0% 0%')).toBe(over(0, 0, 100))
  expect(linear('0% 0%, 100% 0%')).toBe(over(90, 0, 100))
  expect(linear('100% 0%, 0% 0%')).toBe(over(270, 0, 100))
  expect(linear('0% 20%, 0% 80%')).toBe(over(180, 20, 80))

  // A slanted one keeps its points, which CSS has no words for.
  expect(decodeURIComponent(linear('0% 0%, 100% 50%'))).toContain(
    'x1="0%" y1="0%" x2="100%" y2="50%"',
  )

  // A radial one keeps its center and radii.
  expect(
    css(
      'gradient( radial, 50% 40%, 0% 0%, 80% 70%, from( #ff0000 ), to( #0000ff ) )',
    ),
  ).toBe(
    `radial-gradient(ellipse 80% 70% at 50% 40% in srgb-linear, ${red} 0%, ${blue} 100%)`,
  )
})

test('a gradient of more colors blends their encoded values', () => {
  expect(
    css(
      'gradient( linear, 0% 0%, 0% 100%, from( #ff0000 ), color-stop( 0.4, rgb(0, 255, 0) ), to( #0000ff ) )',
    ),
  ).toBe(
    'linear-gradient(180deg, rgba(255, 0, 0, 1) 0%, rgba(0, 255, 0, 1) 40%, rgba(0, 0, 255, 1) 100%)',
  )
})

test('any other value is no gradient', () => {
  expect(parseGradient('#445566')).toBeNull()
  expect(parseGradient('none')).toBeNull()
})
