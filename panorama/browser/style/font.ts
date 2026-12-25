// The game sets a line's height from its font's own metrics, and shrinks a label's
// font to its box. The browser does neither, so the stand-in measures and
// writes both.

/** ratios holds each font family's line height ratio, once its face loads. */
const ratios = new Map<string, Promise<number>>()

/**
 * lineRatio sets the line height ratio of an element's font family. Panorama
 * sets a line to the face's ascent plus descent plus half its line gap, which
 * matches the game for every Deadlock face, and panels.css floors the ratio
 * times the font size to whole pixels, as the game does. An element with no
 * family of its own inherits the document's, set when the page's fonts are
 * ready.
 */
export function lineRatio(element: HTMLElement, family: string): void {
  // An element without a family of its own inherits its parent's ratio.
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
    shrink(element)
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
  lineRatio(
    document.documentElement,
    getComputedStyle(document.body ?? document.documentElement).fontFamily,
  ),
)

/** shrinking holds the labels waiting for the frame that fits them. */
const shrinking = new WeakSet<HTMLElement>()

/** fitted holds the labels shrink keeps fitting, which resized watches. */
const fitted = new WeakSet<HTMLElement>()
const resized = new ResizeObserver((entries) => {
  for (const entry of entries) shrink(entry.target as HTMLElement)
})

/**
 * shrink fits a label set to text-overflow: shrink, as Panorama does, by
 * stepping its font size down from the declared one until the text fits its
 * box, while its line box keeps the declared size's height. A label whose
 * height fits its text grows with it, so only a fixed height is a bound;
 * measuring a fitted one would compare a fractional line box rounded two ways
 * and shrink a label that fits. It waits a frame so the label is laid out,
 * and fits it again whenever its box resizes, so a label measured before its
 * row had a width, or before the window changed size, does not stay shrunk. A
 * label that leaves shrink gets its declared size back.
 */
export function shrink(element: HTMLElement): void {
  const wants = element.classList.contains('shrink')
  if ((!wants && !fitted.has(element)) || shrinking.has(element)) return
  shrinking.add(element)
  requestAnimationFrame(() => {
    // Start from the declared size; a label that left shrink stops there.
    shrinking.delete(element)
    element.style.fontSize = element.dataset.fontSize ?? ''
    element.style.lineHeight = ''
    if (!element.classList.contains('shrink')) {
      fitted.delete(element)
      resized.unobserve(element)
      return
    }
    if (!fitted.has(element)) {
      fitted.add(element)
      resized.observe(element)
    }

    // A label with no box yet keeps its size until the observer sees one.
    if (!element.clientWidth) return
    const fixed =
      element.style.height !== '' || element.classList.contains('grow-height')
    const fits = () =>
      element.scrollWidth <= element.clientWidth &&
      (!fixed || element.scrollHeight <= element.clientHeight)
    if (fits()) return
    const declared = getComputedStyle(element)
    element.style.lineHeight = declared.lineHeight
    let size = parseFloat(declared.fontSize)
    while (!fits() && size > 6) element.style.fontSize = `${--size}px`
  })
}
