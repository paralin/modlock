// The page colors.test.ts opens in a browser, twice. It first draws panels, then
// reads the picture taken of them, since a page cannot read its own window.

import { DomPanel } from './dom.js'

/** Seen is the colors at the points asked for, as the page shows them. */
export type Seen = readonly (readonly number[])[]

/** Asked is what the page is given: panels to draw, or a picture to read. */
export interface Asked {
  /** panels are the styles of panels, one in the next, each from the left top. */
  readonly panels?: readonly (readonly Readonly<Record<string, string>>[])[]
  readonly picture?: string
  readonly points?: readonly (readonly [number, number])[]
}

/** draw puts each row of panels on the page, each panel in the one before. */
function draw(rows: NonNullable<Asked['panels']>): void {
  // Put white on the left and black on the right of what the panels cover.
  document.body.style.cssText = 'margin: 0; background: #000000'
  const root = new DomPanel('Panel', '')
  root.applyStyle({ width: '400px', height: '400px' })
  document.body.append(root.element)
  const white = new DomPanel('Panel', '')
  white.SetParent(root)
  white.applyStyle({
    width: '100px',
    height: '400px',
    backgroundColor: '#ffffff',
  })

  // Build each row from the outside in.
  for (const row of rows) {
    let parent = root
    for (const styles of row) {
      const panel = new DomPanel('Panel', '')
      panel.SetParent(parent)
      panel.applyStyle(styles)
      parent = panel
    }
  }
}

/** read reports the color of each point of the picture at url. */
async function read(
  url: string,
  points: NonNullable<Asked['points']>,
): Promise<void> {
  // Draw the picture where its points can be read.
  const picture = new Image()
  picture.src = url
  await picture.decode()
  const canvas = document.createElement('canvas')
  canvas.width = picture.width
  canvas.height = picture.height
  const pen = canvas.getContext('2d')!
  pen.drawImage(picture, 0, 0)

  // Leave out the opacity.
  const seen: Seen = points.map(([x, y]) =>
    Array.from(pen.getImageData(x, y, 1, 1).data.slice(0, 3)),
  )
  await fetch('/report', { method: 'POST', body: JSON.stringify(seen) })
}

const { input } = globalThis as unknown as { input: Asked }
if (input.picture) void read(input.picture, input.points ?? [])
else draw(input.panels ?? [])
