import { expect, test } from 'bun:test'

import { placeMenu, positionOrder } from './context-script.js'

test('a menu tries the anchor sides in order and takes the first that fits', () => {
  // The game's default order, and a named side followed by its opposite.
  expect(positionOrder(undefined)).toEqual(['right', 'left', 'bottom', 'top'])
  expect(positionOrder(' bottom ')).toEqual(['bottom', 'top', 'right', 'left'])
  expect(positionOrder('top left')).toEqual(['top', 'left', 'bottom', 'right'])
  expect(positionOrder('middle')).toEqual(['right', 'left', 'bottom', 'top'])

  // A 50 by 20 anchor at 100, 40 holds an 80 by 30 menu on its right.
  const anchor = { x: 100, y: 40, width: 50, height: 20 }
  const menu = { width: 80, height: 30 }
  const wide = { width: 1920, height: 1080 }
  expect(placeMenu('', anchor, menu, wide)).toEqual({ x: 150, y: 40 })

  // On a narrow screen the right side does not fit, so it flips left.
  const narrow = { width: 200, height: 1080 }
  expect(placeMenu('right', anchor, menu, narrow)).toEqual({ x: 20, y: 40 })

  // The side the anchor names wins when it fits.
  expect(placeMenu('bottom', anchor, menu, wide)).toEqual({ x: 100, y: 60 })
  expect(placeMenu('top', anchor, menu, wide)).toEqual({ x: 100, y: 10 })

  // When no side fits, the first side in the order holds it.
  const tiny = { width: 60, height: 60 }
  expect(placeMenu('bottom', anchor, menu, tiny)).toEqual({ x: 100, y: 60 })
})
