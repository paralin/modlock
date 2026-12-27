// The picture a panel shows through, as Panorama's opacity-mask draws it. CSS
// masks have no threshold, no strength and no inverse, so the stand-in works
// each point of the picture out into a mask of its own.

import { imageUrl } from './image.js'
import { shownOpacity } from './paint.js'

/** Mask is what a panel's opacity-mask properties ask for. */
interface Mask {
  opacityMask?: string
  opacityMaskThreshold?: string
  opacityMaskScale?: string
  opacityMaskPosition?: string
}

/** Cut is how a mask's picture turns into the opacity of a panel. */
export interface Cut {
  /**
   * amount is how much of the mask applies, from 0 for none to 1 for all. A
   * negative one shows the panel where the picture hides it.
   */
  readonly amount: number
  /** threshold is the level the picture shows from, and unset for none. */
  readonly threshold?: number
  /** softness is how far under the threshold the panel starts to show. */
  readonly softness: number
}

/** masks holds each panel's mask, by its element. */
const masks = new WeakMap<Element, Mask>()

/**
 * levels holds each picture as the opacity of its points, by its path and the
 * most points a side has.
 */
const levels = new Map<string, Promise<ImageData | null>>()

/** cuts holds the pictures cut last, by their path and opacities. */
const cuts = new Map<string, Promise<string>>()

/** kept is how many cut pictures the page holds, since a script may fade one. */
const kept = 64

/** sharp is the most points a side of a cut picture has. */
const sharp = 1024

/** quick is the most it has while the mask changes, to keep up with a fade. */
const quick = 512

/** rest is how long a mask stays the same, in milliseconds, to turn sharp. */
const rest = 100

/** waiting holds the panels whose masks the end of the current task cuts. */
const waiting = new Set<HTMLElement>()

/** cutAt holds when each panel's mask was last cut, by its element. */
const cutAt = new WeakMap<Element, number>()

/**
 * forgetPictures reads every mask's picture again, since a new build may have
 * changed or added its file.
 */
export function forgetPictures(): void {
  levels.clear()
  cuts.clear()
  for (const each of document.querySelectorAll<HTMLElement>('.cuts-mask'))
    recut(each)
}

/**
 * recut cuts a panel's mask once the current task has written its styles,
 * quickly when it was cut a moment ago.
 */
function recut(element: HTMLElement): void {
  if (!waiting.size)
    queueMicrotask(() => {
      const panels = [...waiting]
      waiting.clear()
      for (const each of panels) {
        const last = cutAt.get(each) ?? -Infinity
        const now = performance.now()
        cutAt.set(each, now)
        apply(each, now - last < rest ? quick : sharp)
      }
    })
  waiting.add(element)
}

/** mask sets one of a panel's opacity-mask properties, named in camel case. */
export function mask(element: HTMLElement, value: string, name: string): void {
  // Keep the property with the panel's others.
  const own: Mask = { ...masks.get(element), [name]: value }
  masks.set(element, own)
  const css = element.style
  const { image } = readMask(own)
  element.classList.toggle('cuts-mask', !!image)
  if (!image) {
    css.maskImage = ''
    return
  }

  // Place the picture over the panel's middle, stretched to it unless scaled.
  const [x, y = x] = own.opacityMaskScale?.trim().split(/\s+/) ?? []
  const [left = '0px', top = '0px'] =
    own.opacityMaskPosition?.trim().split(/\s+/) ?? []
  css.maskSize = x ? (x.startsWith('c') ? x : `${x} ${y}`) : '100% 100%'
  css.maskPosition = `calc(50% + ${left}) calc(50% + ${top})`
  css.maskRepeat = 'no-repeat'
  recut(element)
}

/** readMask reads the picture a mask names, as CSS, and its strength. */
function readMask(own: Mask): { image: string; amount: number } {
  const words = /^(url\([^)]*\))\s*(-?[\d.]+)?/.exec(
    own.opacityMask?.trim() ?? '',
  )
  return { image: imageUrl(words?.[1] ?? ''), amount: Number(words?.[2] ?? 1) }
}

/**
 * apply shows a panel through its mask, cut with at most widest points a side.
 */
function apply(element: HTMLElement, widest: number): void {
  // Leave a panel that has lost its mask.
  const own = masks.get(element)
  const { image, amount } = readMask(own ?? {})
  if (!own || !image) return

  // Cut the picture, or take one already cut alike.
  const cut = readCut(amount, own.opacityMaskThreshold ?? '')
  const shown = Array.from({ length: 256 }, (_, level) =>
    shownOpacity(element, maskOpacity(level / 255, cut)),
  )
  const key = [
    image,
    widest,
    ...shown.map((each) => Math.round(each * 255)),
  ].join(' ')
  let picture = cuts.get(key)
  if (!picture) {
    cuts.set(key, (picture = cutPicture(image, shown, widest)))
    for (const oldest of cuts.keys()) {
      if (cuts.size <= kept) break
      cuts.delete(oldest)
    }
  }

  // Show it unless the mask has changed by the time it loads, and sharpen a
  // quick one if the mask then rests.
  const current = () => masks.get(element) === own
  void picture.then((url) => {
    if (current()) element.style.maskImage = url
  })
  if (widest < sharp)
    setTimeout(() => {
      if (current()) apply(element, sharp)
    }, rest)
}

/** readCut reads a threshold and its softness, each a percent. */
function readCut(amount: number, value: string): Cut {
  const [threshold, softness = 0] = (value.match(/[\d.]+/g) ?? []).map(
    (each) => Number(each) / 100,
  )
  return { amount, threshold, softness }
}

/**
 * maskOpacity is how much of a panel shows where its mask's picture has level,
 * from 0 for black or clear to 1. The ramp of a threshold's softness slides
 * with the threshold, so 0% shows all of the panel and 100% none of it.
 */
export function maskOpacity(level: number, cut: Cut): number {
  const { amount, threshold, softness } = cut
  let shown = level
  if (threshold !== undefined) {
    const full = threshold * (1 + softness)
    shown =
      softness > 0
        ? Math.min(1, Math.max(0, (level - full) / softness + 1))
        : Number(level >= full)
  }
  return amount < 0 ? 1 + amount * shown : 1 - amount + amount * shown
}

/**
 * cutPicture draws a picture whose every point has the opacity shown gives it,
 * or returns no picture when image does not load, which leaves the panel in
 * sight.
 */
async function cutPicture(
  image: string,
  shown: readonly number[],
  widest: number,
): Promise<string> {
  // Read the picture once however many panels it masks.
  const name = `${widest} ${image}`
  let read = levels.get(name)
  if (!read) levels.set(name, (read = readLevels(image, widest)))
  const data = await read
  const canvas = document.createElement('canvas')
  const context = canvas.getContext('2d')
  if (!data || !context) return ''

  // Write the opacities.
  const cut = new ImageData(data.width, data.height)
  for (let i = 3; i < cut.data.length; i += 4)
    cut.data[i] = (shown[data.data[i] ?? 0] ?? 0) * 255
  canvas.width = data.width
  canvas.height = data.height
  context.putImageData(cut, 0, 0)
  return `url("${canvas.toDataURL()}")`
}

/**
 * readLevels loads a picture, at most widest points a side, and returns its
 * level at each point as its opacity, or null when it does not load. The level
 * is the picture's own opacity, or its brightness when it is opaque throughout.
 */
async function readLevels(
  image: string,
  widest: number,
): Promise<ImageData | null> {
  // Take a picture the address itself holds as it is, since it never changes
  // and a page may forbid asking for it.
  const quoted = /^url\((".*")\)$/.exec(image)?.[1]
  const path = String(JSON.parse(quoted ?? '""'))
  if (path.startsWith('data:')) return drawLevels(path, widest)

  // Ask for any other file, since a browser shows the picture it has for a path
  // it has loaded before, whatever the file is now.
  const file = await fetch(path)
    .then(async (answer) => {
      // Read a refusal too, or its connection stays open.
      const body = await answer.blob()
      return answer.ok ? body : null
    })
    .catch(() => null)
  if (!file) return null

  // Read the picture from it.
  const url = URL.createObjectURL(file)
  try {
    return await drawLevels(url, widest)
  } finally {
    URL.revokeObjectURL(url)
  }
}

/** drawLevels reads the levels of the picture at url, as readLevels does. */
async function drawLevels(
  url: string,
  widest: number,
): Promise<ImageData | null> {
  // Load the picture.
  const picture = new Image()
  picture.src = url
  try {
    await picture.decode()
  } catch {
    return null
  }

  // Make a canvas no larger than a panel needs.
  const { naturalWidth, naturalHeight } = picture
  const scale = Math.min(1, widest / Math.max(naturalWidth, naturalHeight))
  const canvas = document.createElement('canvas')
  canvas.width = Math.max(1, Math.round(naturalWidth * scale))
  canvas.height = Math.max(1, Math.round(naturalHeight * scale))

  // Draw the picture on it.
  const context = canvas.getContext('2d', { willReadFrequently: true })
  if (!context) return null
  context.drawImage(picture, 0, 0, canvas.width, canvas.height)
  const read = context.getImageData(0, 0, canvas.width, canvas.height)

  // Give an opaque picture its brightness as its opacity.
  const { data } = read
  for (let i = 3; i < data.length; i += 4) if (data[i] !== 255) return read
  for (let i = 0; i < data.length; i += 4) {
    const [r = 0, g = 0, b = 0] = data.subarray(i, i + 3)
    data[i + 3] = 0.21 * r + 0.72 * g + 0.07 * b
  }
  return read
}
