// Panorama's box and text shadows. The game's fade from full at the edge to
// nothing a blur's length away, in linear light, where CSS's straddle the edge.

import {
  type Color,
  formatColor,
  matched,
  parseColor,
  toLinear,
} from './color.js'

/** Shadow is a box-shadow, its lengths in pixels. */
export interface Shadow {
  readonly inset: boolean
  readonly color: Color
  readonly x: number
  readonly y: number
  readonly blur: number
  readonly spread: number
}

/**
 * parseShadow reads a box-shadow, or returns null for none. Its fill word
 * changes nothing, since the game draws every outer shadow under its panel. It
 * draws an outer one twice, so its color comes with the opacity both leave.
 */
export function parseShadow(value: string): Shadow | null {
  // Tell the words of the value apart by their form, since they come in any
  // order.
  const words: string[] = value.match(/[\w-]+\([^)]*\)|\S+/g) ?? []
  const numbers = words.filter((word) => /^-?[\d.]/.test(word)).map(parseFloat)
  const color = words.map(parseColor).find((each) => each)
  if (!color || numbers.length < 2) return null
  const [x = 0, y = 0, blur = 0, spread = 0] = numbers
  const inset = words.includes('inset')

  // Count both draws of an outer shadow.
  const [r, g, b, a] = color
  const twice: Color = [r, g, b, 1 - (1 - a) ** 2]
  return { inset, color: inset ? color : twice, x, y, blur, spread }
}

/**
 * boxShadow writes a shadow over behind as CSS: half as soft, since CSS fades
 * it on both sides of its edge, and starting further out, more so when it is
 * brighter than what it falls on.
 */
export function boxShadow(value: string, behind: Color): string {
  // Leave a value the stand-in cannot read to the browser.
  const shadow = parseShadow(value)
  if (!shadow) return value === 'none' ? '' : value

  // Reach as far as the shadow shows in the game.
  const { inset, color, x, y, blur, spread } = shadow
  const reach = inset || light(color) > light(behind) ? 0.5 : 0.31
  const grown = +(spread + blur * reach).toFixed(2)
  const lengths = `${x}px ${y}px ${blur / 2}px ${grown}px`
  return `${inset ? 'inset ' : ''}${lengths} ${formatColor(matched(color, behind))}`
}

/** light is how bright a color is, in linear light. */
function light([r, g, b]: Color): number {
  return 0.21 * toLinear(r) + 0.72 * toLinear(g) + 0.07 * toLinear(b)
}

/**
 * textShadow writes a text shadow, whose number after the blur is how many
 * times over the game draws it. With no offset and no blur the game spreads
 * it around the letters.
 */
export function textShadow(value: string, behind: Color): string {
  // Leave a value in any other form to the browser, unless it names no color.
  const match =
    /^(-?[\d.]+)(?:px)? (-?[\d.]+)(?:px)? ([\d.]+)(?:px)?(?: ([\d.]+))? (\S.*)$/.exec(
      value.trim(),
    )
  const authored = match?.[5] ?? ''
  const color = parseColor(authored)
  if (!match || !color) return /^(?:none|[-\d.px\s]*)$/.test(value) ? '' : value

  // Draw a strong one as many times as it asks, and a bright one once more,
  // since the game fades it in linear light.
  const [x, y, blur, strength] = match
    .slice(1, 5)
    .map((each) => Number(each ?? 1))
  const strong = Math.max(1, Math.round(strength ?? 1))
  const around = strong > 1 && !x && !y && !blur
  const more = (around || blur) && light(color) > light(behind) ? 1 : 0
  const times = Math.min(6, strong + more)
  const css = color[3] < 1 ? formatColor(matched(color, behind)) : authored
  const one = `${x}px ${y}px ${around ? 2 : blur}px ${css}`
  return Array.from({ length: times }, () => one).join(', ')
}
