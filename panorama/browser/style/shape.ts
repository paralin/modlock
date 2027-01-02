// The game's text engine puts each letter and each pair's kerning a whole number
// of pixels along, where a browser keeps the fractions. This measures how far
// that moves the letters of a run of text.

/** Shape is how the game lays a run of text out, beside how a browser does. */
export interface Shape {
  /** wider is how much wider the game's text is than a browser's. */
  readonly wider: number
  /** letters is how many characters the run has. */
  readonly letters: number
  /** left and right are how far the ink reaches past the ends of the text. */
  readonly left: number
  readonly right: number
  /** end is the run's last character and font, which the next run kerns to. */
  readonly end: string
}

/** Glyph is a character's advance and where its ink starts and ends, in em. */
interface Glyph {
  readonly advance: number
  readonly start: number
  readonly end: number
}

/** em is the size letters are measured at, in pixels, to keep their fractions. */
const em = 10000

/** gapFamily is the family the game draws a character its font lacks in. */
const gapFamily = '"Noto Sans JP"'

/**
 * spread is how far the game's smoothing takes ink past a letter's outline at a
 * size, in pixels. It fits nineteen in twenty of the ink boxes of its letters.
 */
const spread = (size: number) => 1.2 - 0.015 * size

/** context measures text, or is null where nothing can be drawn. */
const context = document.createElement('canvas').getContext('2d')

/** glyphs holds each character measured, and each pair, by font and text. */
const glyphs = new Map<string, Glyph>()

/** covered holds the characters each family's own faces draw, by its name. */
const covered = new Map<string, (code: number) => boolean>()

// A face that loads changes what its characters measure.
document.fonts.addEventListener?.('loadingdone', () => {
  glyphs.clear()
  covered.clear()
})

/**
 * shapeText returns how the game lays text out in the font and spacing of a
 * computed style, after a run that ended in after, or null where the page cannot
 * measure it.
 */
export function shapeText(
  text: string,
  style: CSSStyleDeclaration,
  after = '',
): Shape | null {
  // Read the font, and the text as it is drawn.
  if (!context) return null
  const { fontFamily, fontStyle, fontWeight } = style
  const size = parseFloat(style.fontSize)
  const spacing = parseFloat(style.getPropertyValue('--spacing')) || 0
  const drawn = transformed(text, style)

  // Go on from the last run where it ended in the same font.
  const face = `${fontStyle} ${fontWeight} ${em}px`
  const reach = spread(size)
  const key = `${fontStyle} ${fontWeight} ${size}px ${fontFamily}`
  let before = after.endsWith(key) ? after.slice(0, -key.length) : ''
  let gap = false

  // Lay each line out from its own start.
  const shape = { wider: 0, letters: 0, left: 0, right: 0 }
  let widest = 0
  for (const [i, line] of drawn.split('\n').entries()) {
    // Walk its characters, each kerned to the one before.
    let pen = 0
    let left = 0
    let right = 0
    if (i) before = ''
    const characters = Array.from(line)
    for (const each of characters) {
      // A space after a character the font lacks is drawn in the same face.
      const code = each.codePointAt(0) ?? 0
      gap = each === ' ' ? gap : !covers(fontFamily, code)
      const font = `${face} ${gap ? `${gapFamily}, ` : ''}${fontFamily}`
      const glyph = measure(font, each)
      if (before && !gap) {
        const kern =
          measure(font, before + each).advance -
          measure(font, before).advance -
          glyph.advance
        pen += Math.round(kern * size)
      }
      before = gap ? '' : each

      // Ink spreads to whole pixels on both sides of the letter.
      if (glyph.end > glyph.start) {
        left = Math.min(left, pen + Math.floor(glyph.start * size - reach))
        right = Math.max(right, pen + Math.ceil(glyph.end * size + reach))
      }
      pen += Math.round(glyph.advance * size) + spacing
    }

    // Compare the line with the browser's, and keep the widest one's end.
    context.font = key
    shape.wider += pen - context.measureText(line).width
    shape.letters += characters.length
    shape.left = Math.max(shape.left, -left)
    if (pen < widest) continue
    widest = pen
    shape.right = Math.max(0, right - pen) + spacing
  }
  return { ...shape, end: before + key }
}

/** transformed returns text as its style shows it. */
function transformed(text: string, style: CSSStyleDeclaration): string {
  const spaced =
    style.whiteSpaceCollapse === 'collapse' ? text.replace(/\s+/g, ' ') : text
  switch (style.textTransform) {
    case 'uppercase':
      return spaced.toUpperCase()
    case 'lowercase':
      return spaced.toLowerCase()
    default:
      return spaced
  }
}

/** measure returns a character or a pair in a font, measured once. */
function measure(font: string, text: string): Glyph {
  const key = `${font}\n${text}`
  let glyph = glyphs.get(key)
  if (!glyph && context) {
    context.font = font
    const metrics = context.measureText(text)
    glyph = {
      advance: metrics.width / em,
      start: -metrics.actualBoundingBoxLeft / em,
      end: metrics.actualBoundingBoxRight / em,
    }
    glyphs.set(key, glyph)
  }
  return glyph ?? { advance: 0, start: 0, end: 0 }
}

/**
 * covers reports whether a family's own faces draw a character. The server names
 * the characters of a face only when another fills in those it lacks.
 */
function covers(family: string, code: number): boolean {
  // Read the ranges of the faces of the first family, once.
  const name = unquoted(family.split(',')[0] ?? '')
  let holds = covered.get(name)
  if (!holds) {
    const ranges = [...document.fonts]
      .filter((face) => unquoted(face.family) === name)
      .filter((face) => face.unicodeRange !== 'U+0-10FFFF')
      .flatMap((face) => face.unicodeRange.split(','))
      .map((range) => {
        const [first = '', last = first] = range.trim().slice(2).split('-')
        return [parseInt(first, 16), parseInt(last, 16)] as const
      })
    holds = (each) =>
      !ranges.length ||
      ranges.some(([low, high]) => each >= low && each <= high)
    covered.set(name, holds)
  }
  return holds(code)
}

/** unquoted returns a family's name in lower case, without its quotes. */
function unquoted(family: string): string {
  return family
    .trim()
    .replace(/^["']|["']$/g, '')
    .toLowerCase()
}
