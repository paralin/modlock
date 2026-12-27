// How much of a value the game reads. Its style parser stops at the first word
// a property has no use for, as when a line lacks its semicolon and the next
// one runs on, where a browser refuses the whole value.

import { parseColor } from './color.js'

/** Shape is the words a property's value may have. */
interface Shape {
  /** most is how many words count, in each part between commas. */
  readonly most: number
  /** fits reports whether a word is one the property reads. */
  readonly fits: (word: string) => boolean
  /**
   * whole is set for a property the game leaves alone when anything is wrong
   * with its value. The others keep the words before the first wrong one.
   */
  readonly whole?: true
}

/** call matches a word that calls a function, such as translateX( 4px ). */
const call = /^[\w-]+\s*\(/

const called = (word: string) => call.test(word)

/** size is a number, with a unit or without. */
const size = (word: string) =>
  /^-?(?:\d+\.?\d*|\.\d+)(?:px|%|deg|rad|s|ms)?$/.test(word) || called(word)

/** length is a size with its unit, which a panel's own sides must name. */
const length = (word: string) =>
  size(word) && (/[%)a-z]$/.test(word) || !parseFloat(word))

/** name is a word or a quoted string, but not the next property's name. */
const name = (word: string) => /^['"\w-]/.test(word) && !word.endsWith(':')

/** color also takes the names only the browser knows. */
const color = (word: string) =>
  !!parseColor(word) ||
  called(word) ||
  !!globalThis.CSS?.supports('color', word)

/** either matches a word of any of the kinds. */
const either =
  (...kinds: ((word: string) => boolean)[]) =>
  (word: string) =>
    kinds.some((kind) => kind(word))

/** words matches the words of a list. */
const words = (list: string) => {
  const known = new Set(list.split(' '))
  return (word: string) => known.has(word)
}

/** shapes holds each property's shape, by its name in kebab case. */
const shapes = new Map<string, Shape>()

/** shape gives the properties listed one shape. */
function shape(list: string, value: Shape): void {
  for (const each of list.split(' ')) shapes.set(each, value)
}

// The game reads a value of these from its start: first those of one word.
shape(
  'color background-color wash-color border-color border-top-color ' +
    'border-right-color border-bottom-color border-left-color',
  { most: 1, fits: color },
)
shape('width height min-width min-height max-width max-height', {
  most: 1,
  fits: either(length, words('fit-children none')),
})
shape(
  'x y margin-top margin-right margin-bottom margin-left padding-top ' +
    'padding-right padding-bottom padding-left font-size line-height ' +
    'letter-spacing opacity brightness saturation contrast hue-rotation ' +
    'blur z-index background-img-opacity border-top-left-radius ' +
    'border-top-right-radius border-bottom-left-radius ' +
    'border-bottom-right-radius',
  { most: 1, fits: size },
)
shape(
  'horizontal-align vertical-align text-align font-weight font-style ' +
    'ignore-parent-flow border-style',
  { most: 1, fits: name },
)
shape('background-image clip', {
  most: 1,
  fits: either(called, words('none')),
})

// Then those of several.
shape('margin padding border-width', { most: 4, fits: size })
shape('opacity-mask-threshold opacity-mask-scale opacity-mask-position', {
  most: 2,
  fits: size,
})
shape('opacity-mask', { most: 2, fits: either(size, words('none')) })
shape('background-size', {
  most: 2,
  fits: either(size, words('auto contain cover')),
})
shape('position', { most: 3, fits: size })
shape('border-radius', { most: 9, fits: either(size, words('/')) })
shape('font-family', { most: 9, fits: name })
shape('transform', { most: 99, fits: either(called, words('none')) })
shape('border border-top border-right border-bottom border-left', {
  most: 3,
  fits: either(size, color, words('none solid dashed')),
})
shape('box-shadow', { most: 7, fits: either(size, color, name) })
shape('text-shadow img-shadow', {
  most: 5,
  fits: either(size, color, words('none')),
})

// It leaves these alone for one wrong word.
shape(
  'visibility flow-children text-transform text-decoration white-space ' +
    '-s2-mix-blend-mode',
  { most: 1, fits: name, whole: true },
)
shape('pre-transform-rotate2d pre-transform-scale2d', {
  most: 1,
  fits: size,
  whole: true,
})
shape('ui-scale', { most: 3, fits: size, whole: true })
shape('text-overflow', {
  most: 2,
  fits: either(called, words('clip ellipsis shrink noclip')),
  whole: true,
})
shape('background-repeat', {
  most: 2,
  fits: words('repeat repeat-x repeat-y no-repeat round space'),
  whole: true,
})
shape('background-position', {
  most: 4,
  fits: either(size, words('left center right top bottom')),
  whole: true,
})

/**
 * readValue returns the part of a value the game reads for a property, named in
 * kebab case, or null when it leaves the property to a weaker rule. A property
 * it has no shape for keeps its value.
 */
export function readValue(property: string, value: string): string | null {
  // Leave alone a property with no shape.
  const found = shapes.get(property)
  if (!found) return value

  // Most values are a single word, which the property's writer judges unless it
  // is a broken number.
  if (!/\s/.test(value))
    return /^-?\.?\d/.test(value) && !found.fits(value) ? null : value

  // Keep each part's words up to the first that does not fit.
  const kept: string[] = []
  for (const part of split(value, ',')) {
    const each = split(part, ' ')
    const wrong = each.findIndex(
      (word, at) => at >= found.most || !found.fits(word),
    )
    if (wrong < 0) {
      kept.push(each.join(' '))
      continue
    }
    if (found.whole) return null
    if (wrong > 0) kept.push(each.slice(0, wrong).join(' '))
    break
  }
  return kept.length ? kept.join(', ') : null
}

/** quoted matches a string, in which a backslash may stand before a quote. */
const quoted = /"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'/y

/**
 * split cuts text at each separator outside quotes and brackets, dropping empty
 * parts. A quote or bracket that nothing closes is a letter like any other. A
 * space stands for any run of white space, except one before a bracket, which
 * belongs to the word it follows.
 */
export function split(text: string, separator: ';' | ',' | ' '): string[] {
  // Keep the part so far, and how many brackets are open around it.
  const parts: string[] = []
  let part = ''
  let depth = 0

  // Collect the letters of each part.
  for (let i = 0; i < text.length; i++) {
    // Take a string whole.
    quoted.lastIndex = i
    const each = quoted.exec(text)?.[0] ?? text.charAt(i)
    i += each.length - 1

    // Follow the brackets.
    if (each === '(' && text.includes(')', i)) depth++
    else if (each === ')') depth = Math.max(0, depth - 1)

    // Cut here, or go on.
    const at =
      separator === ' '
        ? /^\s$/.test(each) && !/^\s*\(/.test(text.slice(i))
        : each === separator
    if (at && !depth) {
      if (part.trim()) parts.push(part.trim())
      part = ''
    } else part += each
  }
  if (part.trim()) parts.push(part.trim())
  return parts
}
