// The game blends a translucent color with what is behind it in linear light,
// and a browser blends the encoded values, which draws a translucent surface
// too dark over a dark one. A browser cannot be told to blend otherwise, so
// the stand-in writes the color and opacity whose plain blend comes out as the
// game's over the backdrop it expects.

/** Color is a color's red, green, blue and opacity, encoded, from 0 to 1. */
export type Color = readonly [number, number, number, number]

/**
 * unknown stands for a backdrop no panel paints, which in the game is the
 * world: a middling dark gray.
 */
export const unknown: Color = [0.25, 0.25, 0.25, 1]

/** names are the color names Panorama sheets use. */
const names: Readonly<Record<string, string>> = {
  transparent: '#00000000',
  black: '#000000',
  white: '#ffffff',
  red: '#ff0000',
  green: '#008000',
  blue: '#0000ff',
  yellow: '#ffff00',
  gray: '#808080',
  grey: '#808080',
  orange: '#ffa500',
}

/** parsed holds each color read so far, since panels write the same few. */
const parsed = new Map<string, Color | null>()

/**
 * parseColor reads a color written as #rgb, #rgba, #rrggbb, #rrggbbaa, rgb(),
 * rgba() or a common name, or returns null for any other value.
 */
export function parseColor(value: string): Color | null {
  let color = parsed.get(value)
  if (color === undefined) {
    // A script that fades a color writes a new one each frame, so start again
    // before the table grows without end.
    if (parsed.size > 2000) parsed.clear()
    color = readColor(value.trim().toLowerCase())
    parsed.set(value, color)
  }
  return color
}

/** readColor reads one color for parseColor. */
function readColor(value: string): Color | null {
  // Read a hex color, doubling the digits of a short one.
  const hex = /^#([0-9a-f]{3,8})$/.exec(names[value] ?? value)?.[1]
  if (hex) {
    if (hex.length === 5 || hex.length === 7) return null
    const digits = hex.length < 6 ? hex.replace(/./g, '$&$&') : hex
    const part = (at: number) => parseInt(digits.slice(at, at + 2), 16) / 255
    return [part(0), part(2), part(4), digits.length === 8 ? part(6) : 1]
  }

  // Read an rgb() or rgba() color.
  const parts = /^rgba?\(([^)]*)\)$/.exec(value)?.[1]?.split(/[\s,/]+/)
  const numbers = parts?.filter(Boolean).map(Number)
  if (!numbers || numbers.length < 3 || numbers.some(Number.isNaN)) return null
  const [r = 0, g = 0, b = 0, a = 1] = numbers
  return [r / 255, g / 255, b / 255, a]
}

/** formatColor writes a color as CSS. */
export function formatColor([r, g, b, a]: Color): string {
  const byte = (part: number) => Math.round(clamp(part) * 255)
  return `rgba(${byte(r)}, ${byte(g)}, ${byte(b)}, ${+clamp(a).toFixed(4)})`
}

/** clamp keeps a part of a color between 0 and 1. */
function clamp(part: number): number {
  return Math.min(1, Math.max(0, part))
}

/** toLinear decodes an sRGB value to linear light. */
export function toLinear(part: number): number {
  return part <= 0.04045 ? part / 12.92 : ((part + 0.055) / 1.055) ** 2.4
}

/** toEncoded encodes linear light as an sRGB value. */
export function toEncoded(part: number): number {
  return part <= 0.0031308 ? part * 12.92 : 1.055 * part ** (1 / 2.4) - 0.055
}

/** mix blends from a to b by amount in linear light, opacity included. */
export function mix(a: Color, b: Color, amount: number): Color {
  const part = (i: 0 | 1 | 2) =>
    toEncoded(toLinear(a[i]) * (1 - amount) + toLinear(b[i]) * amount)
  return [part(0), part(1), part(2), a[3] * (1 - amount) + b[3] * amount]
}

/** mixEncoded blends from a to b by amount by their encoded values. */
export function mixEncoded(a: Color, b: Color, amount: number): Color {
  const part = (i: 0 | 1 | 2 | 3) => a[i] * (1 - amount) + b[i] * amount
  return [part(0), part(1), part(2), part(3)]
}

/** blend returns what the game shows of color over an opaque backdrop. */
export function blend(color: Color, backdrop: Color): Color {
  const [r, g, b] = mix(backdrop, color, color[3])
  return [r, g, b, 1]
}

/**
 * matched returns the color whose plain blend over backdrop comes out as the
 * game's blend of color. Many do, so it takes the one that also comes closest
 * over black and over white, since the panel may lie on something other than
 * the backdrop expected.
 */
export function matched(color: Color, backdrop: Color): Color {
  // An opaque or invisible color blends alike either way.
  const alpha = color[3]
  if (alpha <= 0 || alpha >= 1) return color

  // Fit how much of a change in the backdrop shows, by least squares, and find
  // the least opacity that reaches the game's result with a color that exists.
  const shown = blend(color, backdrop)
  const ends = [blend(color, [0, 0, 0, 1]), blend(color, [1, 1, 1, 1])] as const
  let change = 0
  let total = 0
  let least = 0.004
  for (const i of [0, 1, 2] as const) {
    const [under, out] = [backdrop[i], shown[i]]
    change += (out - ends[0][i]) * under + (ends[1][i] - out) * (1 - under)
    total += under ** 2 + (1 - under) ** 2
    least = Math.max(
      least,
      out > under ? (out - under) / (1 - under) : (under - out) / (under || 1),
    )
  }
  const opacity = Math.min(1, Math.max(least, 1 - change / total))

  // Solve for the color that gives the game's result at that opacity.
  const part = (i: 0 | 1 | 2) =>
    clamp((shown[i] - (1 - opacity) * backdrop[i]) / opacity)
  return [part(0), part(1), part(2), opacity]
}

/**
 * matchedOpacity returns the opacity whose plain blend of a panel showing
 * content over backdrop comes closest to the game's.
 */
export function matchedOpacity(
  opacity: number,
  content: Color,
  backdrop: Color,
): number {
  // Compare how far each moves from the backdrop toward the content.
  if (opacity <= 0 || opacity >= 1) return opacity
  const shown = mix(backdrop, content, opacity)
  let moved = 0
  let whole = 0
  for (const i of [0, 1, 2] as const) {
    moved += Math.abs(shown[i] - backdrop[i])
    whole += Math.abs(content[i] - backdrop[i])
  }
  return whole < 0.05 ? opacity : +(moved / whole).toFixed(4)
}
