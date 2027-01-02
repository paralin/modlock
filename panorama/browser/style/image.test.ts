import { expect, test } from 'bun:test'

import { backgroundSize, clip, filter, imagePath, imageUrl } from './image.js'

/** bare is an element as far as a picture's styles go. */
function bare() {
  const style: Record<string, string> = { transitionProperty: '' }
  const classList = { toggle: () => true }
  return { style, element: { style, classList } as unknown as HTMLElement }
}

test('an image that names no scaling stretches to its panel', () => {
  expect(backgroundSize('')).toBe('100% 100%')
  expect(backgroundSize('stretch-to-fit-preserve-aspect')).toBe('contain')
  expect(backgroundSize('stretch-to-fit-x-preserve-aspect')).toBe('100% auto')
  expect(backgroundSize('stretch-to-cover-preserve-aspect')).toBe('cover')
  expect(backgroundSize('none')).toBe('auto')
})

test("the game's image paths are the page's", () => {
  expect(imagePath('s2r://panorama/images/hud/soul.vsvg')).toBe(
    '/images/hud/soul.vsvg',
  )
  expect(imagePath('file://{images}/hud/soul.svg')).toBe('/images/hud/soul.svg')
  expect(imageUrl(`url('file://{resources}/images/arena/a.png')`)).toBe(
    'url("/images/arena/a.png")',
  )

  // A web address stays, and none is no image.
  expect(imagePath('https://example.com/a.png')).toBe(
    'https://example.com/a.png',
  )
  expect([imageUrl('none'), imageUrl('')]).toEqual(['', ''])
})

test('filters add up in the order the game applies them', () => {
  // The game doubles the light, which is less than twice its encoding. A blur
  // that eases keeps CSS's own.
  const { element, style } = bare()
  const shadow = 'drop-shadow(1px 2px 2px #000000)'
  style.transitionProperty = 'filter'
  filter(element, '1px 2px 4px 1.0 #000000', 'imgShadow')
  filter(element, 'gaussian( 3, 3, 1 )', 'blur')
  filter(element, '2', 'brightness')
  expect(style.filter).toBe(`blur(3px) brightness(1.3704) ${shadow}`)

  // One, nothing, a whole turn and no blur leave the picture as it is, and the
  // game draws no blur from one number alone.
  filter(element, '1', 'brightness')
  filter(element, 'gaussian( 3 )', 'blur')
  filter(element, '360deg', 'hueRotation')
  expect(style.filter).toBe(shadow)
  filter(element, 'none', 'imgShadow')
  expect(style.filter).toBe('')

  // Another element's filters are its own.
  const other = bare()
  filter(other.element, '0.5', 'brightness')
  expect([style.filter, other.style.filter]).toEqual(['', 'brightness(0.7297)'])
})

test('a clip replaces the one before it', () => {
  // Panorama measures each side of a rect from the top or left edge, and CSS
  // measures an inset from the side it is on.
  const { element, style } = bare()
  clip(element, 'rect( 10%, 75%, 80%, 5% )')
  expect(style.clipPath).toBe('inset(10% 25% 20% 5%)')

  // A slice starts at its center, and its angles stretch with the panel.
  clip(element, 'radial( 50% 40%, 0deg, 90deg )')
  expect(style.clipPath).toStartWith('polygon(50% 40%, 50.00% -260.00%, ')
  expect(style.clipPath).toEndWith(', 350.00% 40.00%)')

  // A shape with a number missing is no clip.
  for (const none of ['radial( 50% 50%, 0deg )', 'rect( 1% )', 'none', '']) {
    clip(element, 'rect( 0%, 50%, 100%, 0% )')
    clip(element, none)
    expect(style.clipPath).toBe('')
  }
})
