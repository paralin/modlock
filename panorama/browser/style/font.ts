// The game sets a line's height from its font's own metrics, and cuts or
// shrinks a label's text to its box. The browser does neither, so the stand-in
// measures and writes both.

/** ratios holds each font family's line height ratio, once its face loads. */
const ratios = new Map<string, Promise<number>>()

/**
 * trackings hold how much closer than its font asks the game sets each letter,
 * in pixels by font size. The game hints letters to whole pixels, so the sizes
 * do not follow one line. They are the averages of the game's own labels in
 * each of its interface fonts.
 */
const trackings: readonly (readonly [number, number])[] = [
  [11, 0.38],
  [12, 0.29],
  [13, 0.15],
  [14, 0.28],
  [15, 0.36],
  [16, 0.36],
  [17, 0.13],
  [18, 0.35],
  [20, 0.37],
  [22, 0.18],
  [24, 0.28],
  [28, 0.47],
  [32, 0.55],
  [40, 0.56],
]

/** tracking returns the letter spacing the game gives text of size pixels. */
export function tracking(size: number): string {
  // Leave a size that is not a number to the sheet's own.
  if (Number.isNaN(size)) return ''
  const after = trackings.findIndex(([each]) => each >= size)
  if (after <= 0) return `-${trackings.at(after)?.[1] ?? 0}px`

  // Go between the sizes on either side.
  const [low, below] = trackings[after - 1]!
  const [high, above] = trackings[after]!
  const share = (size - low) / (high - low)
  return `${(-below - (above - below) * share).toFixed(3)}px`
}

/**
 * face sets the line height of an element's font family. Panorama
 * sets a line to the face's ascent plus descent plus half its line gap, which
 * matches the game for every Deadlock face, and panels.css floors the ratio
 * times the font size to whole pixels, as the game does. An element with no
 * family of its own inherits the document's, set when the page's fonts are
 * ready.
 */
export function face(element: HTMLElement, family: string): void {
  // An element without a family of its own inherits its parent's.
  element.dataset.family = family
  if (!family) {
    element.style.removeProperty('--line-ratio')
    return
  }

  // Measure each family once, and give the element its ratio unless its
  // family changed while the face loaded.
  let ratio = ratios.get(family)
  if (!ratio) {
    ratio = document.fonts.load(`100px ${family}`).then(() => faceRatio(family))
    ratios.set(family, ratio)
  }
  void ratio.then((value) => {
    if (element.dataset.family !== family) return
    element.style.setProperty('--line-ratio', String(value))
    fit(element)
  })
}

/**
 * faceRatio returns a loaded family's ascent plus descent plus half its line
 * gap, per unit of font size.
 */
function faceRatio(family: string): number {
  // Canvas gives the face's ascent and descent.
  const context = document.createElement('canvas').getContext('2d')
  if (!context) return 1.2
  context.font = `1000px ${family}`
  const metrics = context.measureText('Hg')
  const face = metrics.fontBoundingBoxAscent + metrics.fontBoundingBoxDescent

  // A line at normal height adds the whole gap.
  const line = document.createElement('div')
  line.style.cssText = `position: absolute; visibility: hidden; font: 1000px/normal ${family}`
  line.textContent = 'Hg'
  document.body.append(line)
  const normal = line.offsetHeight
  line.remove()
  return (face + Math.max(0, normal - face) / 2) / 1000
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

  // Measure them all before writing any, so the browser lays out once.
  const cuts = labels
    .filter((label) => !label.classList.contains('shrink'))
    .map((label) => ({ label, lines: linesThatFit(label) }))
  for (const { label, lines } of cuts) if (lines) cut(label, lines)
  for (const label of labels)
    if (label.classList.contains('shrink')) shrinkText(label)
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
  if (!label.clientHeight || label.scrollHeight <= label.clientHeight + 1)
    return 0
  const { lineHeight, paddingTop, paddingBottom } = getComputedStyle(label)
  const room =
    label.clientHeight - parseFloat(paddingTop) - parseFloat(paddingBottom)
  return Math.max(1, Math.floor((room + 1) / parseFloat(lineHeight)))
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
  while (!fits() && size > 6) label.style.fontSize = `${--size}px`
}
