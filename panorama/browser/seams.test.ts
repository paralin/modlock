// Whether a border's picture shows in one piece, which takes a browser that draws
// the page.
import { expect, test } from 'bun:test'

import { chrome, pictured, reported } from './chrome.js'

test.skipIf(!chrome && !process.env.CI)(
  "a border's picture shows no lines between its pieces on a small stage",
  async () => {
    // Leave room for the frame that some builds of Chrome count in the window.
    const page = await pictured('seams.page.ts', {}, [600, 400])
    const input = `data:image/png;base64,${page.toBase64()}`
    const darkest = await reported<number[]>('seams.page.ts', { input })
    expect(darkest).toEqual([255, 255, 255])
  },
  30000,
)
