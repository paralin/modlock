// How a mask follows its picture and keeps up with a fade, which takes a browser
// that loads and draws pictures.
import { expect, test } from 'bun:test'

import { chrome, reported } from './chrome.js'
import type { Seen } from './masks.page.js'

/** picture is a mask 1024 points a side with one opacity all over. */
const picture = (opacity: number) =>
  `<svg xmlns="http://www.w3.org/2000/svg" width="1024" height="1024">` +
  `<rect width="1024" height="1024" opacity="${opacity}"/></svg>`

test.skipIf(!chrome && !process.env.CI)(
  'a mask reads its picture again after a build, and fades in fewer points',
  async () => {
    // Answer the first request with nothing, then with two pictures in turn.
    let asked = 0
    const answer = (path: string) => {
      if (path !== '/images/mask.svg') return new Response('', { status: 404 })
      const opacity = [0, 0.25][asked++] ?? 0.75
      return new Response(opacity ? picture(opacity) : '', {
        status: opacity ? 200 : 404,
        headers: {
          'content-type': 'image/svg+xml',
          'cache-control': 'no-store',
        },
      })
    }
    const found = await reported<Seen[]>('masks.page.ts', { answer })
    const [missing, added, changed, fading, rested, returned, held] = found

    // The panel shows whole until a build adds the picture.
    expect(missing?.side).toBe(0)
    expect(added?.side).toBe(1024)
    expect(changed?.opacity).toBeGreaterThan((added?.opacity ?? 255) + 50)

    // A fade cuts a quarter of the points, and the mask then turns sharp.
    expect([fading?.side, rested?.side]).toEqual([512, 1024])
    expect(returned?.side).toBe(1024)

    // A picture in the style itself needs no request.
    expect(held).toEqual({ side: 8, opacity: 0 })
  },
  30000,
)
