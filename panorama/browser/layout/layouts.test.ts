import { expect, test } from 'bun:test'
import { actionCommand } from '../../src/wire/data.js'
import {
  type Compile,
  layoutFile,
  layoutPath,
  LayoutScope,
  layoutPress,
  panelEvents,
  scriptPath,
  sheetPath,
} from './layouts.js'

test('a layout press reads back from the command the library writes', () => {
  // A press with a payload and one without come back as sent.
  const payload = JSON.stringify({ route: 'gate', note: 'é→' })
  expect(layoutPress(actionCommand('arena', 'card', 'retry', payload))).toEqual(
    { mod: 'arena', node: 'card', action: 'retry', payload },
  )
  expect(layoutPress(actionCommand('arena', 'card', 'close', ''))).toEqual({
    mod: 'arena',
    node: 'card',
    action: 'close',
    payload: '',
  })

  // Another command, a short one and a payload that is not UTF-8 read as none.
  expect(layoutPress('say hello')).toBeUndefined()
  expect(layoutPress('modlockaction arena card')).toBeUndefined()
  expect(layoutPress('modlockaction arena card keep _w')).toBeUndefined()
  expect(layoutPress('modlockaction arena card keep a+b')).toBeUndefined()
})

test('a layout script loads from the page', () => {
  // The layout library is the page's copy; a mod's script is its build's.
  expect(
    scriptPath('s2r://panorama/scripts/modlock/layout.vjs', '?build=2'),
  ).toBe('/layout.js')
  expect(
    scriptPath('file://{resources}/scripts/modlock/layout.js', '?build=2'),
  ).toBe('/layout.js')
  expect(
    scriptPath('s2r://panorama/scripts/arena-1a2b/board.vjs', '?build=2'),
  ).toBe('/scripts/arena-1a2b/board.js?build=2')

  // A game path the page does not serve has none.
  expect(scriptPath('s2r://panorama/scripts/board.vjs', '')).toBe('')
  expect(scriptPath('file://{resources}/layout/arena/board.xml', '')).toBe('')
})

test('a layout and its sheets load from the paths the page serves', () => {
  // A page path stays as it is, and either game path form maps to one, with
  // its query kept for the fetch and left out of the layout's reported file.
  const page = '/layout/arena/board.xml?build=4'
  expect(layoutPath(page)).toBe(page)
  expect(layoutPath(`file://{resources}${page}`)).toBe(page)
  expect(layoutPath('s2r://panorama/layout/arena/board.xml')).toBe(
    '/layout/arena/board.xml',
  )
  expect(layoutFile(page)).toBe('file://{resources}/layout/arena/board.xml')

  // A sheet goes by its addon and path, under the name it is served by.
  expect(sheetPath('file://{resources}/styles/arena/ui/board.css')).toBe(
    'arena/ui/board.css',
  )
  expect(sheetPath('s2r://panorama/styles/arena/board.vcss')).toBe(
    'arena/board.css',
  )

  expect(sheetPath('s2r://panorama/styles/citadel_base_styles.vcss')).toBe(
    'citadel_base_styles.css',
  )

  // The page serves nothing else.
  expect(layoutPath('https://example.com/board.xml')).toBe('')
  expect(sheetPath('file://{resources}/scripts/arena/board.js')).toBe('')
})

test("a layout's events bind in its own script scope", () => {
  // Two layouts, an outer one and one nested inside it, each compile an
  // event's code with their own scope.
  const outer = new LayoutScope()
  const inner = new LayoutScope()
  const ran: string[] = []
  const scoped =
    (layout: string): Compile =>
    (code) =>
    () => {
      ran.push(`${layout}:${code}`)
    }
  const handlers: (() => void)[] = []
  const set = (handler: () => void) => {
    handlers.push(handler)
  }

  // The outer layout's scripts run before the nested layout's panels are
  // built, and the nested layout's events wait for its own scripts.
  outer.bind('Open()', set)
  outer.ready(scoped('outer'))
  inner.bind('RollDice()', set)
  expect(handlers).toHaveLength(1)
  inner.ready(scoped('inner'))
  inner.ready(scoped('outer'))
  inner.bind('Close()', set)

  // Each handler runs its code in the scope of the layout that declared it.
  for (const handler of handlers) handler()
  expect(ran).toEqual(['outer:Open()', 'inner:RollDice()', 'inner:Close()'])
})

test('an event attribute in panel event syntax reads as its events', () => {
  expect(panelEvents('UIShowTextTooltip( #Hint )')).toEqual([
    { event: 'UIShowTextTooltip', values: ['#Hint'] },
  ])
  expect(
    panelEvents(
      "UIShowCustomLayoutParametersTooltip( Tip, 'a, b.xml', x=1&y=2 ); UIHideTextTooltip();",
    ),
  ).toEqual([
    {
      event: 'UIShowCustomLayoutParametersTooltip',
      values: ['Tip', 'a, b.xml', 'x=1&y=2'],
    },
    { event: 'UIHideTextTooltip', values: [] },
  ])
  expect(panelEvents('RollDice(1 + (2))')).toBeNull()
  expect(panelEvents('count++')).toBeNull()
})
