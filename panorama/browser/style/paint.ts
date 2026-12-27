// What a panel paints: its background color and image, its opacity, its text
// color and its shadows. A translucent one depends on what is behind the
// panel, so the stand-in keeps what the mod wrote, and paints again when a
// panel that could be behind it changes.

import {
  blend,
  type Color,
  formatColor,
  matched,
  matchedOpacity,
  parseColor,
  unknown,
} from './color.js'
import { average, gradientImage, parseGradient } from './gradient.js'
import { imageUrl } from './image.js'
import { boxShadow, parseShadow, textShadow } from './shadow.js'

/** Paint is what a panel's styles ask it to paint, as Panorama writes it. */
interface Paint {
  backgroundColor?: string
  backgroundImage?: string
  backgroundSize?: string
  backgroundRepeat?: string
  backgroundPosition?: string
  backgroundImgOpacity?: string
  opacity?: string
  color?: string
  boxShadow?: string
  textShadow?: string
}

/** paints holds each panel's paint, by its element. */
const paints = new WeakMap<Element, Paint>()

/**
 * blended holds the panels on the page whose paint depends on what is behind
 * them.
 */
const blended = new Set<HTMLElement>()

/** pending is true while a repaint waits for the current task to finish. */
let pending = false

/** setPaint keeps one of element's paint values and paints it. */
export function setPaint(
  element: HTMLElement,
  name: keyof Paint,
  value: string,
): void {
  // Paint only when the value changes, then whatever shows through it.
  const paint = paints.get(element) ?? {}
  paints.set(element, paint)
  if ((paint[name] ?? '') === value) return
  paint[name] = value
  write(element, paint)
  repaint()
}

/**
 * repaint paints the blended panels again once the current task has written
 * its styles, since a panel's backdrop may be written after it. It walks up
 * from each such panel once, however many styles changed.
 */
function repaint(): void {
  if (pending || !blended.size) return
  pending = true
  queueMicrotask(() => {
    pending = false
    for (const element of blended) {
      const paint = paints.get(element)
      if (!element.isConnected || !paint) blended.delete(element)
      else write(element, paint)
    }
  })
}

/**
 * backdrop returns the color behind what element's children draw: the
 * backgrounds of element and the panels above it, down to an opaque one.
 */
function backdrop(element: Element | null): Color {
  // Collect the backgrounds, the nearest first.
  const layers: Color[] = []
  for (let each = element; each; each = each.parentElement) {
    const color = surface(paints.get(each)?.backgroundColor)
    if (color?.[3]) layers.push(color)
    if (color?.[3] === 1) break
  }

  // Blend them as the game does, from the back.
  return layers.reduceRight<Color>(
    (under, color) => blend(color, under),
    unknown,
  )
}

/** surface is the color a background shows on the whole, if it has one. */
function surface(value: string | undefined): Color | null {
  if (!value) return null
  const gradient = parseGradient(value)
  return gradient ? average(gradient) : parseColor(value)
}

/** seeThrough reports whether a value may let what is behind it show. */
function seeThrough(value: string | undefined): boolean {
  return !!value && parseColor(value)?.[3] !== 1
}

/**
 * shownOpacity returns the opacity that blends a panel over behind, or over
 * what is behind it now, as the game blends it at opacity.
 */
export function shownOpacity(
  element: HTMLElement,
  opacity: number,
  behind = backdrop(element.parentElement),
): number {
  // The panel's opaque color is what its opacity shows. One without mostly
  // holds light text.
  const own = surface(paints.get(element)?.backgroundColor)
  const content = own?.[3] === 1 ? own : ([0.8, 0.8, 0.8, 1] as const)
  return matchedOpacity(opacity, content, behind)
}

/** write paints element as CSS, over what is behind it now. */
function write(element: HTMLElement, paint: Paint): void {
  // Remember the panel when any of its paint depends on its backdrop.
  if (
    seeThrough(paint.backgroundColor) ||
    seeThrough(paint.color) ||
    paint.opacity ||
    paint.boxShadow ||
    paint.textShadow
  )
    blended.add(element)

  // A panel with a color or an opacity of its own cuts its children.
  element.classList.toggle(
    'cuts-paint',
    !!surface(paint.backgroundColor)?.[3] ||
      parseFloat(paint.opacity ?? '') < 1,
  )

  // Paint the background, then the panel's opacity over what is behind it.
  const css = element.style
  const behind = backdrop(element.parentElement)
  writeBackground(element, paint, behind)
  if (paint.opacity !== undefined) {
    const opacity = parseFloat(paint.opacity)
    css.opacity = Number.isNaN(opacity)
      ? paint.opacity
      : String(shownOpacity(element, opacity, behind))
  }

  // Paint the shadows, then the text.
  if (paint.boxShadow !== undefined)
    css.boxShadow = boxShadow(paint.boxShadow, behind)
  if (paint.color === undefined && paint.textShadow === undefined) return
  const under = backdrop(element)
  if (paint.color !== undefined) writeText(element, paint.color, under)
  if (paint.textShadow !== undefined)
    css.textShadow = textShadow(paint.textShadow, under)
}

/**
 * writeBackground paints a panel's color or gradient, and its image over it. It
 * also clears the gradient that writeText leaves there, so it runs first.
 */
function writeBackground(
  element: HTMLElement,
  paint: Paint,
  behind: Color,
): void {
  // An outer shadow also lies under the whole panel, where a background that
  // is not opaque shows it.
  const { backgroundColor, backgroundImage } = paint
  const value = backgroundColor === 'none' ? '' : (backgroundColor ?? '')
  const shadow = seeThrough(value || 'none') ? outerShadow(paint) : null
  if (
    backgroundColor === undefined &&
    backgroundImage === undefined &&
    paint.boxShadow === undefined &&
    paint.color === undefined
  )
    return
  const under = shadow ? blend(shadow, behind) : behind

  // Paint each layer that is not the lowest color as an image, the panel's own
  // image over the rest.
  const css = element.style
  const gradient = parseGradient(value)
  const images: string[] = []
  if (gradient) images.push(gradientImage(gradient, under))
  else if (shadow && value) {
    const color = shown(value, under)
    images.push(`linear-gradient(${color}, ${color})`)
  }
  css.backgroundColor = shadow
    ? formatColor(matched(shadow, behind))
    : shown(gradient ? '' : value, behind)
  const picture = imageUrl(backgroundImage ?? '')
  if (picture) images.unshift(picture)

  // A faint image is one under a wash of the color it fades to.
  const opacity = Number(paint.backgroundImgOpacity || 1)
  if (picture && opacity < 1) {
    const [r, g, b] = blend(surface(value) ?? [0, 0, 0, 0], under)
    const wash = formatColor(matched([r, g, b, 1 - opacity], unknown))
    images.unshift(`linear-gradient(${wash}, ${wash})`)
  }
  css.backgroundImage = images.join(', ')

  // Place the panel's own image, which Panorama draws at its own size from
  // the top left, repeating. The others cover the panel.
  const at = picture ? images.indexOf(picture) : -1
  const place = (own: string, cover: string) =>
    at < 0 ? '' : images.map((_, i) => (i === at ? own : cover)).join(', ')
  css.backgroundSize = place(paint.backgroundSize || 'auto', '100% 100%')
  css.backgroundPosition = place(paint.backgroundPosition || '0% 0%', '0% 0%')
  css.backgroundRepeat = place(paint.backgroundRepeat || 'repeat', 'no-repeat')
}

/** outerShadow is the color of a panel's outer shadow, or null for none. */
function outerShadow({ boxShadow: value }: Paint): Color | null {
  const shadow = value ? parseShadow(value) : null
  return shadow && !shadow.inset && shadow.color[3] ? shadow.color : null
}

/** writeText colors a panel's text, by a gradient across it too. */
function writeText(element: HTMLElement, value: string, under: Color): void {
  // Draw a gradient as the panel's background, cut to the text's shape.
  const css = element.style
  const gradient = parseGradient(value)
  css.setProperty('-webkit-background-clip', gradient ? 'text' : '')
  if (gradient) css.backgroundImage = gradientImage(gradient, under)
  css.color = gradient ? 'transparent' : shown(value, under)
}

/** shown writes a color over behind, or value itself when it needs no change. */
function shown(value: string, behind: Color): string {
  const color = parseColor(value)
  return color && color[3] > 0 && color[3] < 1
    ? formatColor(matched(color, behind))
    : value
}
