import { expect, test } from 'bun:test'

import { readValue, split } from './read-value.js'

/** Read is a property, a value written for it, and what the game reads. */
type Read = readonly [string, string, string | null]

/** check expects every value to read as the game reads it. */
function check(reads: readonly Read[]): void {
  for (const [property, value, read] of reads)
    expect([property, value, readValue(property, value)]).toEqual([
      property,
      value,
      read,
    ])
}

test('a line without its semicolon keeps what the game reads of it', () => {
  // Each value runs on into the next declaration.
  const next = 'overflow: noclip'
  const read = (property: string, value: string): Read => [
    property,
    `${value} ${next}`,
    value,
  ]
  check([
    read('color', '#ffefd7aa'),
    read(
      'background-color',
      'gradient( linear, 0% 0%, 0% 100%, from( #fff ) )',
    ),
    read('width', '60px'),
    read('height', 'fill-parent-flow( 1.0 )'),
    read('margin', '4px 8px'),
    read('padding', '30px 10px'),
    read('font-size', '20px'),
    read('font-family', '"Retail Demo"'),
    read('font-weight', 'bold'),
    read('opacity', '0.3'),
    read('horizontal-align', 'center'),
    read('border', '2px solid #40ff40'),
    read('border-radius', '8px'),
    read('box-shadow', 'fill #ff404080 0px 0px 8px 8px'),
    read('text-shadow', '0px 0px 4px 2.0 #000000'),
    read('background-image', 'url( "file://{images}/a b.png" )'),
    read('background-size', '100% 100%'),
    read('transform', 'translateX( 40px ) scale( 2 )'),
  ])
})

test('some properties are left alone for one wrong word', () => {
  const next = 'overflow: noclip'
  check([
    ['flow-children', `right ${next}`, null],
    ['visibility', `collapse ${next}`, null],
    ['text-transform', `uppercase ${next}`, null],
    ['white-space', `nowrap ${next}`, null],
    ['text-overflow', `shrink ${next}`, null],
    ['ui-scale', `50% ${next}`, null],
    ['pre-transform-rotate2d', `20deg ${next}`, null],
    ['background-repeat', `no-repeat ${next}`, null],
    ['background-position', `50% 50% ${next}`, null],
  ])
})

test('a value stops at the first word its property has no use for', () => {
  check([
    // An unknown word, after what reads and before it.
    ['color', '#ff4040 and more', '#ff4040'],
    ['color', 'and #40ff40', null],
    ['background-color', 'and #40ff40', null],
    ['opacity', '0.4and 1', null],
    [
      'transform',
      'translateX( 40px ) and translateY( 40px )',
      'translateX( 40px )',
    ],

    // A number that runs into a word, and a side with no unit.
    ['opacity', '0.4and', null],
    ['width', '60', null],
    ['width', '0', '0'],
    ['font-size', '30', '30'],

    // Two values where the property takes one.
    ['background-color', '#ff4040 #40ff40', '#ff4040'],
    ['height', '60px 20px', '60px'],
    ['opacity', '0.3 0.9', '0.3'],
    ['text-align', 'center right', 'center'],
  ])
})

test('a whole value stays as it is written', () => {
  const kept = (property: string, value: string): Read => [
    property,
    value,
    value,
  ]
  check([
    kept('color', 'crimson'),
    kept('background-position', 'right 36px 50%'),
    kept('text-overflow', 'shrink min( 10px )'),
    kept('ui-scale', '100% 100% 100%'),
    kept('font-family', 'Radiance, Retail Demo, sans-serif'),
    kept('box-shadow', 'inset #00000088 0px 8px 5px 0px'),
    kept('margin', '0px 4px 0px 8px'),
    kept('color', 'rgba (1, 2, 3, 0.5)'),
    kept('sound', 'a b c'),
  ])
})

test('a quote or a bracket holds a separator only when it closes', () => {
  expect(split(String.raw`a: "x\";y"; b: c`, ';')).toEqual([
    String.raw`a: "x\";y"`,
    'b: c',
  ])
  expect(split("a: 'x; b: y( 1; c: d", ';')).toEqual([
    "a: 'x",
    'b: y( 1',
    'c: d',
  ])
})
