// The page seams.test.ts opens in a browser, twice. It first draws panels with a
// white border picture on a stage scaled down, then reads the picture taken of
// them, since a page cannot read its own window.

import { DomPanel } from './dom.js'

/** boxes are the panels' left, top, width and height on the stage. */
const boxes = [
  [11.5, 8.4, 180, 68],
  [203.6, 8.4, 180, 68],
  [431.3, 9.7, 201, 47],
] as const

/** scale is the stage's. */
const scale = 0.63333

/** draw puts the panels on the stage. */
function draw(): void {
  // Paint a picture white all over.
  const white = document.createElement('canvas')
  white.width = white.height = 256
  const pen = white.getContext('2d')!
  pen.fillStyle = '#ffffff'
  pen.fillRect(0, 0, 256, 256)
  const url = white.toDataURL()

  // Scale the stage as the preview does in a small window.
  document.body.style.cssText = 'margin: 0; background: #000000'
  const stage = document.createElement('div')
  stage.style.cssText =
    `position: absolute; width: 900px; height: 300px; ` +
    `transform: scale(${scale}); transform-origin: 0 0`
  document.body.append(stage)

  // Give each panel the picture in three pieces, side by side.
  for (const [x, y, width, height] of boxes) {
    const panel = new DomPanel('Panel', '')
    panel.element.style.cssText = `position: absolute; left: ${x}px; top: ${y}px`
    stage.append(panel.element)
    panel.applyStyle({
      width: `${width}px`,
      height: `${height}px`,
      borderLeft: '24px solid transparent',
      borderRight: '24px solid transparent',
      borderTop: '100% solid transparent',
      borderImage: `url("${url}") 176px 84px 0px 84px`,
    })
  }
}

/** darkest reports the least light inside each panel of the picture at url. */
async function darkest(url: string): Promise<void> {
  // Read the picture's points.
  const picture = new Image()
  picture.src = url
  await picture.decode()
  const canvas = document.createElement('canvas')
  canvas.width = picture.width
  canvas.height = picture.height
  const pen = canvas.getContext('2d')!
  pen.drawImage(picture, 0, 0)

  // Leave out each panel's own soft edge.
  const found = boxes.map((box) => {
    const [x, y, width, height] = box.map((each) => each * scale) as [
      number,
      number,
      number,
      number,
    ]
    const { data } = pen.getImageData(x + 2, y + 2, width - 4, height - 4)
    return Math.min(...data.filter((_, at) => at % 4 !== 3))
  })
  await fetch('/report', { method: 'POST', body: JSON.stringify(found) })
}

const { input } = globalThis as unknown as { input: string | null }
if (input) void darkest(input)
else draw()
