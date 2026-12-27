// Whether a border's picture shows in one piece, which takes a browser that draws
// the page.
import { expect, test } from 'bun:test'

import { chrome, pictured, reported } from './chrome.js'

test.skipIf(!chrome && !process.env.CI)(
  "a border's picture shows no lines between its pieces on a small stage",
  async () => {
    const page = await pictured('seams.page.ts', {}, [600, 120])
    const input = `data:image/png;base64,${page.toBase64()}`
    const darkest = await reported<number[]>('seams.page.ts', { input })
    expect(darkest).toEqual([255, 255, 255])
  },
  30000,
)
