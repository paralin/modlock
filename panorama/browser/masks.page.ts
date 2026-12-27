// The page masks.test.ts opens in a browser. It masks a panel, reads the mask
// again as after two builds, fades it, and reports what the mask was each time.

import { DomPanel } from './dom.js'
import { forgetPictures } from './style/mask.js'

/** Seen is the mask a panel shows. */
export interface Seen {
  /** side is how many points wide its picture is, or 0 for no mask. */
  readonly side: number
  /** opacity is that of the picture's middle, from 0 to 255. */
  readonly opacity: number
}

/** wait lets the page run for a time in milliseconds. */
const wait = (time: number) =>
  new Promise((resolve) => setTimeout(resolve, time))

/** seen reads the mask panel shows now. */
async function seen({ element }: DomPanel): Promise<Seen> {
  // Load the picture, if there is one.
  const url = /^url\("(.*)"\)$/.exec(element.style.maskImage)?.[1]
  if (!url) return { side: 0, opacity: 255 }
  const picture = new Image()
  picture.src = url
  await picture.decode()

  // Read its middle.
  const canvas = document.createElement('canvas')
  canvas.width = canvas.height = 1
  const context = canvas.getContext('2d')
  const side = picture.naturalWidth
  context?.drawImage(picture, side / 2, side / 2, 1, 1, 0, 0, 1, 1)
  const [, , , opacity = 0] = context?.getImageData(0, 0, 1, 1).data ?? []
  return { side, opacity }
}

/** main masks the panel and sends what it saw. */
async function main(): Promise<void> {
  // Show the panel through a picture that is not there yet.
  const panel = new DomPanel('Panel', 'masked')
  panel.applyStyle({
    width: '80px',
    height: '40px',
    backgroundColor: '#ffffff',
    opacityMask: 'url("s2r://panorama/images/mask.svg")',
  })
  document.body.append(panel.element)
  await wait(300)
  const found = [await seen(panel)]

  // Read it again after a build adds it, and after one changes it.
  for (let build = 0; build < 2; build++) {
    forgetPictures()
    await wait(300)
    found.push(await seen(panel))
  }

  // Fade it for a few frames, then let it rest.
  for (let step = 1; step <= 5; step++) {
    panel.style.opacityMaskThreshold = `${step}% 50%`
    await wait(16)
  }
  found.push(await seen(panel))
  await wait(300)
  found.push(await seen(panel))

  // Take the panel off the page in a fade, and put it back once it rests.
  panel.style.opacityMaskThreshold = '10% 50%'
  await wait(16)
  panel.style.opacityMaskThreshold = '11% 50%'
  await wait(16)
  panel.element.remove()
  await wait(300)
  document.body.append(panel.element)
  found.push(await seen(panel))

  // Forbid the page to ask for a file, as an editor's view does, and mask a
  // panel with a picture its style holds.
  const policy = document.createElement('meta')
  policy.httpEquiv = 'Content-Security-Policy'
  policy.content = "img-src data:; connect-src 'self'"
  document.head.append(policy)

  // Draw the picture, which is clear, and see the panel through it.
  const held = new DomPanel('Panel', 'held')
  const source = document.createElement('canvas')
  source.width = source.height = 8
  held.applyStyle({
    width: '80px',
    height: '40px',
    opacityMask: `url("${source.toDataURL()}")`,
  })
  document.body.append(held.element)
  await wait(300)
  found.push(await seen(held))
  await fetch('/report', { method: 'POST', body: JSON.stringify(found) })
}

void main()
