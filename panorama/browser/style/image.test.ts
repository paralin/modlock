import { expect, test } from 'bun:test'

import { backgroundSize, clip, filter, wash } from './image.js'

/** bare is an element as far as a picture's styles go. */
function bare(style: Record<string, string> = {}) {
  const element = { style, dataset: {} as Record<string, string> }
  return { ...element, element: element as unknown as HTMLElement }
}

test('an image that names no scaling fits its panel whole', () => {
  expect(backgroundSize('stretch')).toBe('100% 100%')
  expect(backgroundSize('stretch-to-fit-x-preserve-aspect')).toBe('100% auto')
  expect(backgroundSize('stretch-to-cover-preserve-aspect')).toBe('cover')
  expect(backgroundSize('none')).toBe('auto')
  expect(backgroundSize('')).toBe('contain')
})

test('filters add up, and one at rest drops out', () => {
  const { element, style } = bare()
  filter(element, '0.5', 'brightness')
  filter(element, 'gaussian( 3px )', 'blur')
  filter(element, '0', 'saturate')
  expect(style.filter).toBe('brightness(0.5) blur(3px) saturate(0)')

  // One, nothing and no blur leave the picture as it is.
  filter(element, '1', 'brightness')
  filter(element, 'none', 'blur')
  expect(style.filter).toBe('saturate(0)')
  filter(element, '', 'saturate')
  expect(style.filter).toBe('')

  // Another element's filters are its own.
  const other = bare()
  filter(other.element, '2', 'contrast')
  expect([style.filter, other.style.filter]).toEqual(['', 'contrast(2)'])
})

test('a clip replaces the one before it', () => {
  // Panorama measures each side of a rect from the top or left edge, and CSS
  // measures an inset from the side it is on.
  const { element, style } = bare()
  clip(element, 'rect( 10%, 75%, 80%, 5% )')
  expect(style.clipPath).toBe('inset(10% 25% 20% 5%)')

  clip(element, 'radial( 50% 40%, -90deg, 120.5deg )')
  expect(style.clipPath).toBe('')
  expect(style.maskImage).toBe(
    'conic-gradient(from -90deg at 50% 40%, #000 120.5deg, transparent 0)',
  )

  // A shape with a number missing is no clip.
  for (const none of ['radial( 50% 50%, 0deg )', 'rect( 1% )', 'none', '']) {
    clip(element, 'rect( 0%, 50%, 100%, 0% )')
    clip(element, none)
    expect([style.clipPath, style.maskImage]).toEqual(['', ''])
  }
})

test('a wash takes the background only where there is an image', () => {
  // A color with no image leaves the panel's own background alone.
  const plain = bare({ backgroundColor: 'black', backgroundImage: '' })
  plain.dataset.wash = '#ff0000'
  wash(plain.element)
  expect(plain.style.backgroundColor).toBe('black')
  expect(plain.style.maskImage).toBe('')

  // An image is multiplied by the color inside its own shape.
  const { element, style, dataset } = bare({ backgroundImage: 'url("a.png")' })
  dataset.wash = '#ff0000'
  wash(element)
  expect(style).toMatchObject({
    backgroundColor: '#ff0000',
    backgroundBlendMode: 'multiply',
    maskImage: 'url("a.png")',
    maskSize: '100% 100%',
  })

  // Taking the image away takes the tint with it.
  style.backgroundImage = ''
  wash(element)
  expect([style.backgroundBlendMode, style.maskImage]).toEqual(['', ''])
})
