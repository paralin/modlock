// The colors a browser shows, which takes one that draws the page. Each expected
// color is one the game drew for the same panels.
import { expect, test } from 'bun:test'

import { chrome, pictured, reported } from './chrome.js'
import type { Asked, Seen } from './colors.page.js'

/** place is the styles of a panel 40 pixels high across both halves. */
const place = (top: number) => ({
  width: '200px',
  height: '40px',
  marginTop: `${top}px`,
})

/** cells are panels to draw, each with points to read and the game's colors. */
const cells: readonly {
  readonly panels: readonly Readonly<Record<string, string>>[]
  readonly points: readonly (readonly [number, number, string])[]
}[] = [
  // A translucent color blends in linear light with whatever it covers.
  ...(
    [
      [0, '#ffffff0a', '255 255 255', '56 56 56'],
      [40, '#c0402080', '226 191 188', '141 45 21'],
      [80, '#00000080', '187 187 187', '0 0 0'],
      [120, '#ffffff80', '255 255 255', '188 188 188'],
    ] as const
  ).map(([top, backgroundColor, white, black]) => ({
    panels: [{ ...place(top), backgroundColor }],
    points: [
      [50, top + 20, white],
      [150, top + 20, black],
    ] as const,
  })),

  // A hue turns in linear light, and keeps its brightest and darkest parts.
  ...(
    [
      ['#c04020', '90deg', '132 192 33'],
      ['#4080c0', '90deg', '192 65 180'],
      ['#ffffff', '90deg', '255 255 255'],
      ['#203018', '90deg', '25 44 49'],
      ['#4080c0', '40deg', '124 65 192'],
      ['#ff0000', '120deg', '0 255 0'],
      ['#ff0000', '-120deg', '0 0 255'],
      ['#4080c0', '360deg', '64 128 192'],
    ] as const
  ).map(([backgroundColor, hueRotation, color], i) => ({
    panels: [
      {
        ...place(200),
        width: '20px',
        marginLeft: `${20 * i}px`,
        backgroundColor,
        hueRotation,
      },
    ],
    points: [[20 * i + 10, 220, color]] as const,
  })),

  // A blur leaves the edge of an opaque panel sharp.
  {
    panels: [
      {
        width: '60px',
        height: '60px',
        marginLeft: '120px',
        marginTop: '260px',
        backgroundColor: '#c04020',
        blur: 'gaussian( 6, 6, 3 )',
      },
    ],
    points: [
      [119, 290, '0 0 0'],
      [120, 290, '193 65 33'],
      [121, 261, '193 65 33'],
      [150, 319, '193 65 33'],
      [150, 320, '0 0 0'],
    ],
  },
]

test.skipIf(!chrome && !process.env.CI)(
  'panels show the colors the game gives them',
  async () => {
    // Draw them all in one window, then read it.
    const panels = cells.map((cell) => cell.panels)
    const points = cells.flatMap((cell) =>
      cell.points.map(([x, y]) => [x, y] as const),
    )
    const drawn: Asked = { panels }
    const page = await pictured('colors.page.ts', { input: drawn }, [600, 600])
    const input: Asked = {
      picture: `data:image/png;base64,${page.toBase64()}`,
      points,
    }
    const seen = await reported<Seen>('colors.page.ts', { input })

    // A filter holds dark colors in few steps, so let each part differ a bit.
    const wanted = cells.flatMap((cell) =>
      cell.points.map(([, , color]) => color.split(' ').map(Number)),
    )
    const off = seen.map((color, i) =>
      Math.max(...color.map((part, j) => Math.abs(part - wanted[i]![j]!))),
    )
    expect(seen).toHaveLength(wanted.length)
    expect(seen.filter((_, i) => off[i]! > 6)).toEqual([])
  },
  30000,
)
