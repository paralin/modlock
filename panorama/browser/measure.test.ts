// The sizes a browser gives panels, which the other tests cannot see, since
// their document lays nothing out. Each expected box is one the game gave the
// same panels.
import { expect, test } from 'bun:test'

import { chrome, reported } from './chrome.js'
import type { Described } from './measure.page.js'

/** panel describes a panel by its id, styles and children. */
function panel(
  id: string,
  styles: Record<string, string>,
  ...children: Described[]
): Described {
  return { type: 'Panel', id, styles, children }
}

/** size is the styles of a panel with a width and height. */
const size = (width: string, height: string) => ({ width, height })

/** share is the styles of a panel that takes the rest of a row. */
const share = size('fill-parent-flow(1.0)', '20px')

/** row is the styles of a row with no size of its own. */
const row = { flowChildren: 'right' }

/** column is the styles of a column as wide as its page's room. */
const column = { width: '200px', flowChildren: 'down' }

/** padded is the styles of a panel with padding on every side. */
const padded = { ...size('200px', '100px'), padding: '10px 18px 12px 34px' }

/** lines is how many lines the game gives each of these markups. */
const lines: Readonly<Record<string, number>> = {
  a: 1,

  // Names that would hide what the page calls on a form or a document.
  '<form><input name="matches"><input id="childNodes">a</form>': 1,
  '<form><input name="replaceWith">a</form><br>b': 2,
  '<form name="body">a<br>b</form>': 2,
  'a<br>b<br/>c': 3,
  '<p>a</p>': 3,
  '<p>a</p>b': 3,
  'a<p>b</p>c': 5,
  '<p>a</p><p>b</p>': 5,
  '<ul><li>a</li></ul>b': 2,
  'a<ul><li>b</li></ul>c': 3,
  '<ol><li>a</li><li>b</li></ol>': 3,
  '<h1>a</h1>': 2,
  '<h1>a</h1><h2>b</h2>': 3,
  'a <h1>b</h1> c': 3,
}

test.skipIf(!chrome && !process.env.CI)(
  'panels take the sizes the game gives them',
  async () => {
    const side = panel('side', size('30px', '30px'))
    const icon = `data:image/svg+xml,${encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="40" height="80"/>')}`
    const html = (style: Record<string, string>) => ({
      type: 'Label',
      id: 'label',
      text: `Ask <img class="icon" src="${icon}"> 10`,
      styles: { fontSize: '34px' },
      pictures: style,
    })
    const words = (text: string, style: Record<string, string> = {}) => ({
      ...panel('o', size('100%', '100%')),
      children: [
        {
          type: 'Label',
          id: 'label',
          text,
          styles: { fontSize: '34px', ...style },
        },
      ],
    })
    const pages = {
      // A row with no width takes its parent's when a child asks for a share.
      share: panel(
        'column',
        column,
        panel('row', row, panel('f', share), side),
      ),
      nested: panel(
        'column',
        { ...column, flowChildren: 'right' },
        side,
        panel(
          'row',
          { width: 'fill-parent-flow(1.0)' },
          panel(
            'inner',
            row,
            panel('f', share),
            panel('end', size('30px', '30px')),
          ),
        ),
      ),
      capped: panel(
        'column',
        column,
        panel('row', row, panel('f', { ...share, maxWidth: '40px' }), side),
      ),
      upright: panel(
        'row',
        { ...size('200px', '120px'), flowChildren: 'right' },
        panel(
          'column',
          { flowChildren: 'down' },
          panel('f', size('20px', 'fill-parent-flow(1.0)')),
          side,
        ),
      ),

      // A percentage counts the parent's padding, then stops at its room.
      half: panel('o', padded, panel('p', size('50%', '20px'))),
      whole: panel('o', padded, panel('p', size('100%', '20px'))),
      out: panel(
        'o',
        padded,
        panel('p', { ...size('90%', '100%'), overflow: 'noclip' }),
      ),

      // A share of a row that lets its children out has the width of one cut to
      // its parent's padding, in the place of one that is not.
      lost: panel(
        'o',
        padded,
        panel(
          'p',
          {
            ...size('100%', '30px'),
            flowChildren: 'right',
            overflow: 'noclip',
          },
          panel('a', { ...share, margin: '0px 4px' }),
          panel('b', { ...share, margin: '0px 4px' }),
          panel('c', { ...share, margin: '0px 4px' }),
          panel('d', { ...share, margin: '0px 4px' }),
        ),
      ),
      upper: panel(
        'o',
        padded,
        panel(
          'p',
          { ...size('30px', '100%'), flowChildren: 'down', overflow: 'noclip' },
          panel('f', size('20px', 'fill-parent-flow(1.0)')),
          side,
        ),
      ),

      // A child of a row that wraps lies in all the room under its line's top.
      wrapped: panel(
        'o',
        { ...size('150px', '100px'), flowChildren: 'right-wrap' },
        ...['a', 'b', 'c'].map((id) =>
          panel(id, {
            ...size('30px', '30px'),
            margin: '12px',
            verticalAlign: 'center',
          }),
        ),
      ),

      // A least height takes nothing from the children before it.
      floored: panel(
        'o',
        { ...size('100px', '100px'), flowChildren: 'down' },
        panel('a', size('40px', '80px')),
        panel('b', { ...size('40px', '50px'), minHeight: '40px' }),
      ),

      // A child wholly outside a parent that lets its children out is not drawn.
      outside: panel(
        'o',
        {
          ...size('100px', '100px'),
          flowChildren: 'down',
          overflow: 'noclip',
        },
        panel('a', size('40px', '50px')),
        panel('b', { ...size('40px', '50px'), marginLeft: '90px' }),
        panel('c', size('40px', '50px')),
      ),

      // A panel cuts its children by what it draws itself.
      bare: panel('o', size('80px', '40px')),
      filled: panel('o', {
        ...size('80px', '40px'),
        backgroundColor: '#000000',
      }),
      faded: panel('o', { ...size('80px', '40px'), opacity: '0.5' }),
      turned: panel(
        'o',
        size('80px', '40px'),
        panel('p', { ...size('80px', '40px'), preTransformRotate2d: '20deg' }),
      ),

      // A tilted button leaves its label the height of its text.
      button: {
        type: 'Button',
        id: 'button',
        styles: {
          ...size('120px', '20px'),
          preTransformRotate2d: '-2deg',
        },
        children: [
          {
            type: 'Label',
            id: 'label',
            text: 'Pay',
            styles: {
              fontSize: '34px',
              overflow: 'noclip',
              verticalAlign: 'center',
            },
          },
        ],
      },

      // A number entry's field takes the room its buttons leave. No capture of
      // the game has one, so its boxes come from the game's own sheet.
      amount: { type: 'NumberEntry', id: 'amount', styles: {} },
      money: {
        type: 'NumberEntry',
        id: 'amount',
        styles: { ...size('142px', '40px'), border: '1px solid #ffefd724' },
      },

      // A child in front of its own parent stays under the parent's neighbor.
      order: panel(
        'o',
        size('200px', '100px'),
        panel(
          'a',
          { ...size('100px', '60px'), overflow: 'noclip' },
          panel('c', {
            ...size('40px', '40px'),
            marginLeft: '50px',
            zIndex: '5',
          }),
        ),
        panel('b', {
          ...size('60px', '60px'),
          marginLeft: '60px',
          zIndex: '2',
        }),
      ),

      // A child that blends does so with what is behind its parent.
      blended: panel(
        'o',
        size('200px', '100px'),
        panel(
          'a',
          {
            ...size('100px', '60px'),
            border: '4px solid transparent',
            borderImage: `url("${icon}") 4px`,
          },
          panel('c', {
            ...size('40px', '40px'),
            '-s2-mix-blend-mode': 'additive',
          }),
        ),
      ),

      // One that is collapsed blends with nothing.
      collapsed: panel(
        'o',
        size('200px', '100px'),
        panel(
          'a',
          size('100px', '60px'),
          panel(
            'b',
            { ...size('80px', '40px'), visibility: 'collapse' },
            panel('c', {
              ...size('40px', '40px'),
              '-s2-mix-blend-mode': 'additive',
            }),
          ),
        ),
      ),

      // A mask whose picture does not load leaves its panel in sight.
      masked: panel('o', {
        ...size('80px', '40px'),
        opacityMask: 'url("data:image/png,none")',
      }),

      // Markup keeps one space of several, and none at the start.
      spaced: {
        type: 'Label',
        id: 'label',
        text: '   a \n  b',
        styles: { fontSize: '34px' },
      },
      single: {
        type: 'Label',
        id: 'label',
        text: 'a b',
        styles: { fontSize: '34px' },
      },

      // Blocks start lines, and leave empty ones around a paragraph and at the
      // end of the label.
      ...Object.fromEntries(
        Object.keys(lines).map((text) => [
          text,
          { type: 'Label', id: 'label', text, styles: { fontSize: '20px' } },
        ]),
      ),

      // A picture stays with the words on both its sides.
      joined: {
        type: 'Label',
        id: 'label',
        text: 'a <span class="b"><img src="a.png">\u20601</span>',
        pictures: { width: '9px', height: '9px' },
        styles: { fontSize: '20px', width: '1px' },
      },

      // A label's picture keeps its shape, on the lower edge of its line.
      plain: html({ height: '16px' }),
      over: html({ height: '16px', marginBottom: '6px' }),
      bottom: html({
        height: '34px',
        marginTop: '2px',
        marginBottom: '10px',
        verticalAlign: 'bottom',
      }),

      // One taller than its line, with a line under it, and letters set apart.
      above: {
        ...html({ height: '90px' }),
        text: `Ask <img src="${icon}"><br>10`,
      },
      near: words('a b'),
      apart: words('a b', { letterSpacing: '10px' }),
    } satisfies Record<string, Described>
    const at = await reported<Record<string, Record<string, string>>>(
      'measure.page.ts',
      { input: pages },
    )

    // Each box is a panel's left, top, width and height in its page.
    expect(at.share).toMatchObject({
      row: '0 0 200 30',
      f: '0 0 170 20',
      side: '170 0 30 30',
    })
    expect(at.nested).toMatchObject({
      inner: '30 0 170 30',
      f: '30 0 140 20',
      end: '170 0 30 30',
    })
    expect(at.capped).toMatchObject({ row: '0 0 70 30', f: '0 0 40 20' })
    expect(at.upright).toMatchObject({
      column: '0 0 30 120',
      f: '0 0 20 90',
      side: '0 90 30 30',
    })
    expect(at.half?.p).toBe('34 10 100 20')
    expect(at.whole?.p).toBe('34 10 148 20')
    expect(at.out?.p).toBe('34 10 180 100')

    expect(at.lost).toMatchObject({
      a: '38 10 29 20',
      b: '88 10 29 20',
      c: '138 10 29 20',
      d: '188 10 29 20',
    })
    expect(at.upper).toMatchObject({ f: '34 10 20 48', side: '34 80 30 30' })
    expect(at.wrapped).toMatchObject({
      a: '12 35 30 30',
      b: '66 35 30 30',
      c: '12 66 30 22',
    })
    expect(at.floored).toMatchObject({ a: '0 0 40 80', b: '0 80 40 20' })
    const drawn = ['a', 'b', 'c'].map((id) => at.outside?.[`${id} drawn`])
    expect(drawn).toEqual(['visible', 'visible', 'hidden'])

    expect(at.amount).toMatchObject({
      amount: '0 0 100 36',
      TextEntry: '0 0 80 36',
      IncrementButton: '82 0 18 18',
      DecrementButton: '82 18 18 18',
    })
    expect(at.money).toMatchObject({
      amount: '0 0 142 40',
      TextEntry: '1 1 120 38',
      IncrementButton: '123 1 18 18',
      DecrementButton: '123 19 18 18',
    })

    // Then how each cuts, and whether its mask hides it.
    const cuts = [at.bare, at.filled, at.faded, at.turned]
    expect(cuts.map((page) => page?.['o cut'])).toEqual([
      'visible',
      'clip',
      'clip',
      'clip',
    ])
    expect(at.masked?.['o mask']).toBe('none')

    // Then which is in front, and what a blended panel may reach.
    expect([at.order?.['c top'], at.order?.['b top']]).toEqual(['b', 'b'])
    expect(at.blended?.['a layer']).toBe('auto auto')
    expect(at.order?.['a layer']).toBe('isolate auto')
    expect(at.collapsed?.['a layer']).toBe('isolate auto')

    // The label is taller than the button and shows whole.
    const [, , , height = 0] = (at.button?.label ?? '').split(' ').map(Number)
    expect(height).toBeGreaterThan(30)
    expect(at.button?.['label cut']).toBe('visible')

    // Both markups show the same words.
    expect(at.spaced?.label).toBe(at.single?.label ?? '')

    // Count the lines of each markup by the height of one.
    const tall = (page: string) => Number(at[page]?.label?.split(' ')[3])
    const counted = Object.keys(lines).map((text) => [
      text,
      Math.round(tall(text) / tall('a')),
    ])
    expect(Object.fromEntries(counted)).toEqual(lines)
    expect(tall('joined')).toBe(tall('a'))

    // Measure the pictures from the top of a label 45 pixels high, whose line
    // ends a pixel over its lower edge.
    const line = Number(at.plain?.label?.split(' ')[3])
    const picture = (page?: Record<string, string>) =>
      (page?.picture ?? '').split(' ').map(Number).slice(1)
    expect(picture(at.plain)).toEqual([line - 17, 8, 16])
    expect(picture(at.over)).toEqual([line - 23, 8, 16])
    expect(picture(at.bottom)).toEqual([2, 17, 34])

    // The line under a tall picture starts over the picture's lower edge, by as
    // much as letters reach under their line's baseline.
    const over = line + 90 - tall('above')
    expect(over).toBeGreaterThan(line * 0.1)
    expect(over).toBeLessThan(line * 0.35)

    // Spacing follows each letter, and the last one's twice.
    const wide = (page: string) => Number(at[page]?.label?.split(' ')[2])
    expect(wide('apart') - wide('near')).toBeGreaterThanOrEqual(38)
  },
  30000,
)
