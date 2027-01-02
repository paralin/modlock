// The game sets a line's height from its font's own metrics, puts its letters a
// whole number of pixels apart, and cuts or shrinks a label's text to its box.
// The browser does none of these, so the stand-in measures and writes them.

import { type Shape, shapeText } from './shape.js'

/** Line is how far a family's line reaches from its baseline, per pixel of size. */
interface Line {
  readonly ascent: number
  readonly descent: number
}

/** lines holds each font family's line, once its face loads. */
const lines = new Map<string, Promise<Line>>()

/**
 * face sets the height of a line in an element's font family, which panels.css
 * rounds to whole pixels for the font size, as the game does. An element with
 * no family of its own inherits the document's, set when the page's fonts are
 * ready.
 */
export function face(element: HTMLElement, family: string): void {
  // An element without a family of its own inherits its parent's.
  element.dataset.family = family
  if (!family) {
    element.style.removeProperty('--line-ratio')
    element.style.removeProperty('--line-ascent')
    return
  }

  // Measure each family once, and give the element its line unless its family
  // changed while the face loaded.
  let line = lines.get(family)
  if (!line) {
    line = document.fonts.load(`100px ${family}`).then(() => faceLine(family))
    lines.set(family, line)
  }
  void line.then(({ ascent, descent }) => {
    if (element.dataset.family !== family) return
    element.style.setProperty('--line-ratio', String(ascent + descent))
    element.style.setProperty('--line-ascent', String(ascent))
    fit(element)
  })
}

/**
 * faceLine returns a loaded family's line. The server gives each of the game's
 * faces the ascent and descent the game does.
 */
function faceLine(family: string): Line {
  // Canvas gives the face's ascent and descent.
  const context = document.createElement('canvas').getContext('2d')
  if (!context) return { ascent: 0.9, descent: 0.3 }
  context.font = `1000px ${family}`
  const metrics = context.measureText('Hg')
  return {
    ascent: metrics.fontBoundingBoxAscent / 1000,
    descent: metrics.fontBoundingBoxDescent / 1000,
  }
}
void document.fonts.ready.then(() =>
  face(
    document.documentElement,
    getComputedStyle(document.body ?? document.documentElement).fontFamily,
  ),
)

/** waiting holds the labels the next frame fits to their boxes. */
const waiting = new Set<HTMLElement>()

/** fitted holds the labels whose text fit cut or shrank. */
const fitted = new WeakSet<HTMLElement>()

/** resized fits a label again when its box, or its parent's, changes size. */
const resized = new ResizeObserver((entries) => {
  for (const { target } of entries) {
    if (target.classList.contains('p-Label')) fit(target as HTMLElement)
    for (const child of target.children)
      if (fitted.has(child as HTMLElement)) fit(child as HTMLElement)
  }
})

/** boxed holds the cut labels whose lower edge cut hides text under. */
const boxed = new WeakSet<HTMLElement>()

// A face that loads after its labels were fitted changes how wide they are.
document.fonts.addEventListener?.('loadingdone', () => {
  for (const label of document.querySelectorAll<HTMLElement>('.p-Label'))
    fit(label)
})

/**
 * fit fits a label's text to its box, as Panorama does: by cutting it after
 * the last whole line, or, for text-overflow: shrink, by stepping its font
 * size down. It waits a frame, so the label is laid out and every label that
 * changed is measured at once, and fits the label again whenever its box or
 * its parent's changes size.
 */
export function fit(element: HTMLElement): void {
  if (!element.classList.contains('p-Label')) return
  if (!waiting.size) requestAnimationFrame(fitAll)
  waiting.add(element)
}

/** fitAll fits every waiting label, first undoing its last fit. */
function fitAll(): void {
  // Give back the whole text of each label that an earlier fit cut or shrank.
  const labels = [...waiting]
  waiting.clear()
  for (const label of labels) {
    resized.observe(label)
    if (fitted.delete(label)) release(label)
  }

  // Space every label's letters as the game does, and make room under each for
  // its pictures. Measure them all before writing any, so the browser lays out
  // once.
  for (const write of labels.map(spaceText)) write()
  dropText(labels)
  for (const write of labels.map(makeRoom)) write()
  const cuts = labels
    .filter((label) => !label.classList.contains('shrink'))
    .map((label) => ({ label, lines: linesThatFit(label) }))
  for (const { label, lines } of cuts) if (lines) cut(label, lines)
  for (const label of labels)
    if (label.classList.contains('shrink')) shrinkText(label)
}

/**
 * spaceText measures how far apart the game puts the letters of each run of a
 * label's text, and returns what writes it. A label is also wider than its
 * text by the ink that reaches past its ends.
 */
function spaceText(label: HTMLElement): () => void {
  // Shape each piece of its text in the font it is drawn in, and add them up
  // for the element that holds them. Pieces in one font run on as one.
  const spaces = new Map<HTMLElement, { wider: number; letters: number }>()
  const shaped: Shape[] = []
  const texts = document.createTreeWalker(label, NodeFilter.SHOW_TEXT)
  while (texts.nextNode()) {
    const { parentElement: element, nodeValue } = texts.currentNode
    if (!element || !nodeValue) continue
    const shape = shapeText(
      nodeValue,
      getComputedStyle(element),
      shaped.at(-1)?.end,
    )
    if (!shape) return () => {}
    shaped.push(shape)
    const space = spaces.get(element) ?? { wider: 0, letters: 0 }
    space.wider += shape.wider
    space.letters += shape.letters
    spaces.set(element, space)
  }
  const writes = [...spaces].map(([element, { wider, letters }]) => () => {
    const tracking = letters ? wider / letters : 0
    element.style.setProperty('--tracking', `${tracking.toFixed(3)}px`)
  })

  // The label leaves room at its right for the ink that reaches out there, and
  // twice for what does at the left. A picture at an end has no ink to let out.
  const pictured = (end: Node | null): boolean =>
    end instanceof HTMLElement &&
    (end.classList.contains('p-InlineImage') || pictured(end.firstChild))
  const left = pictured(label.firstChild) ? 0 : (shaped[0]?.left ?? 0)
  const ink = 2 * left + (shaped.at(-1)?.right ?? 0)
  writes.push(() => label.style.setProperty('--ink', `${ink}px`))
  return () => writes.forEach((write) => write())
}

/** Lines is where the game puts the text in a label's lines, in pixels. */
interface Lines {
  /** lead is the room a line height of the mod's own leaves over the text. */
  readonly lead: number
  /** natural is the height of a line with none of its own. */
  readonly natural: number
  /** below is how much of it is under the baseline. */
  readonly below: number
  /** lift is how much lower the game draws the text than a browser. */
  readonly lift: number
}

/** linesOf measures a label's lines. */
function linesOf(style: CSSStyleDeclaration): Lines {
  // The game rounds the line to whole pixels and its ascent up, and puts all
  // the room that a greater line height adds above the text.
  const size = parseFloat(style.fontSize)
  const ascent = parseFloat(style.getPropertyValue('--line-ascent')) * size || 0
  const whole = parseFloat(style.getPropertyValue('--line-ratio')) * size || 0
  const natural = Math.round(whole)
  const height = parseFloat(style.lineHeight) || natural
  const lead = Math.max(0, height - natural)
  const baseline = Math.ceil(ascent)

  // A browser puts half of it above, and half below.
  const face = Math.round(ascent) + Math.round(whole - ascent)
  const browser = (height - face) / 2 + Math.round(ascent)
  return {
    lead,
    natural,
    below: natural - baseline,
    lift: whole ? Math.max(0, lead + baseline - browser) : 1,
  }
}

/** lifts holds how much lower each label's text is drawn than a browser would. */
const lifts = new WeakMap<HTMLElement, number>()

/** dropText draws each label's text as low in its lines as the game does. */
function dropText(labels: readonly HTMLElement[]): void {
  const drops = labels.map((label) => linesOf(getComputedStyle(label)).lift)
  labels.forEach((label, i) => {
    const lift = drops[i] ?? 1
    lifts.set(label, lift)
    label.style.setProperty('--lift', `${lift}px`)
    label.classList.toggle('dropped', lift > 1)
  })
}

/**
 * makeRoom measures how far the pictures in a label's text reach below its last
 * line, and returns what makes the label that much taller.
 */
function makeRoom(label: HTMLElement): () => void {
  // Leave a label with no pictures the height of its lines.
  const pictures = [...label.querySelectorAll<HTMLElement>('.p-InlineImage')]
  if (!pictures.length) return () => label.style.removeProperty('--under')

  // Find how far under the last line each picture reaches, from where the line
  // it grows starts.
  const style = getComputedStyle(label)
  const { lead, natural, below, lift } = linesOf(style)
  const end = label.clientHeight - parseFloat(style.paddingBottom)
  const reach = pictures
    .filter((picture) => picture.offsetTop < end)
    .map((picture) => {
      // Count its margins, and the room over the text its line has left.
      const { marginTop, marginBottom } = picture.style
      const under = parseFloat(marginBottom) || 0
      const tall = picture.offsetHeight + (parseFloat(marginTop) || 0) + under
      const grown = Math.max(0, tall - natural - below)
      const top = picture.offsetTop - lift + Math.max(0, lead - grown)
      return top + picture.offsetHeight + under - end
    })
  const under = Math.max(0, ...reach)
  return () => label.style.setProperty('--under', `${under}px`)
}

/** release gives a label its declared size and all its lines back. */
function release(label: HTMLElement): void {
  // Take off what cut and shrinkText wrote.
  const { style, dataset } = label
  style.fontSize = dataset.fontSize ?? ''
  style.lineHeight = ''
  style.minHeight = dataset.minHeight ?? ''
  style.display = ''
  if (boxed.delete(label)) style.borderBottom = ''
  style.setProperty('-webkit-line-clamp', '')
}

/**
 * linesThatFit returns how many whole lines of a label fit its box, or 0 when
 * all of them do or its text-overflow lets them run on.
 */
function linesThatFit(label: HTMLElement): number {
  // Leave text that may run on or that fits.
  if (label.classList.contains('cut') || label.classList.contains('spill'))
    return 0
  const slack = Math.max(1, lifts.get(label) ?? 1)
  if (!label.clientHeight || label.scrollHeight <= label.clientHeight + slack)
    return 0
  const { lineHeight, paddingTop, paddingBottom } = getComputedStyle(label)
  const room =
    label.clientHeight - parseFloat(paddingTop) - parseFloat(paddingBottom)
  return Math.max(1, Math.floor((room + slack) / parseFloat(lineHeight)))
}

/** cut ends a label's text in an ellipsis after lines, in the same box. */
function cut(label: HTMLElement, lines: number): void {
  // Keep the box, which would follow the shorter text.
  fitted.add(label)
  if (label.parentElement) resized.observe(label.parentElement)
  label.style.minHeight = `${label.offsetHeight}px`
  label.style.display = '-webkit-box'
  label.style.setProperty('-webkit-box-orient', 'vertical')
  label.style.setProperty('-webkit-line-clamp', String(lines))

  // The browser still draws the lines after them in the room left over, so
  // cover it with a border, past which a label draws no text.
  const box = getComputedStyle(label)
  if (parseFloat(box.borderBottomWidth)) return
  const text = lines * parseFloat(box.lineHeight) + parseFloat(box.paddingTop)
  const rest = label.clientHeight - parseFloat(box.paddingBottom) - text
  if (rest <= 0) return
  boxed.add(label)
  label.style.borderBottom = `${rest}px solid transparent`
}

/**
 * shrinkText steps a label's font size down from the declared one until its
 * text fits its box, while its line box keeps the declared size's height. A
 * label whose height fits its text grows with it, so only a fixed height is a
 * bound; measuring a fitted one would compare a fractional line box rounded
 * two ways and shrink a label that fits.
 */
function shrinkText(label: HTMLElement): void {
  // A label with no box yet keeps its size until the observer sees one.
  if (!label.clientWidth) return
  const fixed =
    label.style.height !== '' || label.classList.contains('grow-height')
  const fits = () =>
    label.scrollWidth <= label.clientWidth &&
    (!fixed || label.scrollHeight <= label.clientHeight)
  if (fits()) return

  // Hold the line at the declared size's height, then step down.
  fitted.add(label)
  const declared = getComputedStyle(label)
  label.style.lineHeight = declared.lineHeight
  let size = parseFloat(declared.fontSize)
  while (!fits() && size > 6) {
    label.style.fontSize = `${--size}px`
    spaceText(label)()
  }
}
