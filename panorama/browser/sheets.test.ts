import { describe, expect, test } from 'bun:test'

import { parseSheet } from './sheets.js'

describe('parseSheet', () => {
  test('reads a decompiled sheet into ranked stand-in rules', () => {
    const rules = parseSheet(`
      @define Gold: #f2e6c9;
      /* a comment { with braces } */
      @keyframes 'pulse' { 0% { opacity: 0; } 100% { opacity: 1; } }
      Label#Title:hover,.Bag > .slot { color: Gold !important; margin: 0px 4px; }
      Panel:disabled { opacity: 0.5 }
      Button:selected .mark { wash-color: Gold; }
    `)
    expect(rules).toEqual([
      {
        selector: '.p-Label[data-id="Title"]:hover',
        specificity: 10101,
        needs: ['p-Label', '#Title'],
        declarations: [
          ['color', '#f2e6c9'],
          ['margin', '0px 4px'],
        ],
      },
      {
        selector: '.Bag > .slot',
        specificity: 200,
        needs: ['Bag', 'slot'],
        declarations: [
          ['color', '#f2e6c9'],
          ['margin', '0px 4px'],
        ],
      },
      {
        selector: '.p-Panel.disabled',
        specificity: 101,
        needs: ['p-Panel', 'disabled'],
        declarations: [['opacity', '0.5']],
      },
      {
        selector: '.p-Button[aria-pressed="true"] .mark',
        specificity: 201,
        needs: ['p-Button', 'mark'],
        declarations: [['wash-color', '#f2e6c9']],
      },
    ])
  })

  test('gives a color it defines an opacity, and no other color', () => {
    const [rule] = parseSheet(`
      @define ink: #102030;
      .a { background-color: ink&90; color: #102030&90; border: 1px solid ink; }
    `)
    expect(rule?.declarations).toEqual([
      ['background-color', '#10203090'],
      ['color', '#102030&90'],
      ['border', '1px solid #102030'],
    ])
  })

  test('keeps what the game reads of a line without its semicolon', () => {
    const [rule] = parseSheet(`
      .a {
        color: offWhite&aa overflow: noclip;
        flow-children: right
        margin: 4px;
        width: 60px;
      }
    `)
    expect(rule?.declarations).toEqual([
      ['color', '#FFEFD7aa'],
      ['width', '60px'],
    ])
  })

  test('leaves alone what quotes hold', () => {
    const rules = parseSheet(`
      @define odd: "a;b";
      .a { color: #111111; font-family: "x; color: #222222; } y"; width: 60px; }
      .b { background-image: url("s2r://a;b.png"); font-family: '/*'; }
      .c { font-family: odd; } /* end */
    `)
    expect(rules.map((rule) => rule.declarations)).toEqual([
      [
        ['color', '#111111'],
        ['font-family', '"x; color: #222222; } y"'],
        ['width', '60px'],
      ],
      [
        ['background-image', 'url("s2r://a;b.png")'],
        ['font-family', "'/*'"],
      ],
      [['font-family', '"a;b"']],
    ])
  })

  test('reads a quote after a backslash as part of its string', () => {
    const rules = parseSheet(String.raw`
      .a { font-family: "x\"y"; width: 5px; }
      .b { width: 6px; }
      .c { font-family: "z"; height: 7px; }
    `)
    expect(rules.map(({ declarations }) => declarations)).toEqual([
      [
        ['font-family', String.raw`"x\"y"`],
        ['width', '5px'],
      ],
      [['width', '6px']],
      [
        ['font-family', '"z"'],
        ['height', '7px'],
      ],
    ])
  })

  test('keeps the text a selector quotes', () => {
    const rules = parseSheet(`Label[text="Hi, B"], .b { width: 6px; }`)
    expect(rules.map(({ selector }) => selector)).toEqual([
      '.p-Label[text="Hi, B"]',
      '.b',
    ])
  })

  test("gives every sheet the game's base defines, under its own", () => {
    const rules = parseSheet(`
      @import url("s2r://panorama/styles/citadel_base_styles.vcss_c");
      @define accent: goldColor;
      @define serif: Georgia;
      .title { font-family: sans; color: accent; }
      .note { font-family: serif; background-image: url("file://{resources}/images/block.png"); }
      .count { font-family: numericOracle; wash-color: #block; }
    `)
    expect(rules.map((rule) => rule.declarations)).toEqual([
      [
        ['font-family', 'Radiance, Retail Demo, Noto Sans, sans-serif'],
        ['color', '#FFED79'],
      ],
      [
        ['font-family', 'Georgia'],
        ['background-image', 'url("file://{resources}/images/block.png")'],
      ],
      [
        ['font-family', 'Gulim, VALVEOracle, Reaver, Noto Sans, sans-serif'],
        ['wash-color', '#block'],
      ],
    ])
  })
})
