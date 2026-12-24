import { expect, test } from 'bun:test'

import { Drag, type DragHost, type DragSettings } from './drag.js'

/** Handler is a test panel's handler for one drag event. */
type Handler = (panel: Node, value: unknown) => boolean | void

/** Node is a test panel: its parent, place, flag and handlers. */
interface Node {
  readonly id: string
  readonly parent: Node | null
  readonly x: number
  readonly y: number
  draggable: boolean
  readonly handlers: Map<string, Handler>
}

const node = (id: string, parent: Node | null, x = 0, y = 0): Node => ({
  id,
  parent,
  x,
  y,
  draggable: false,
  handlers: new Map(),
})

// tree builds a bag with a draggable slot holding a label, a target holding
// a cell, and a host that logs each handler it runs and what the drag does to
// the display panel.
function tree() {
  // Lay out a draggable slot and a drop target, each with a panel inside it.
  const root = node('root', null)
  const slot = node('slot', root, 100, 50)
  slot.draggable = true
  const label = node('label', slot, 100, 50)
  const target = node('target', root, 400, 50)
  const cell = node('cell', target, 400, 50)
  const ghost = node('ghost', null)

  // Write down what the drag asks of its host.
  const log: string[] = []
  const host: DragHost<Node> = {
    source: (panel) => {
      let at: Node | null = panel
      while (at && !at.draggable) at = at.parent
      return at
    },
    fire: (panel, event, value) => {
      // DragEnter, DragLeave and DragDrop pass every handler the innermost
      // panel under the pointer, as the game does.
      const under =
        event === 'DragEnter' || event === 'DragLeave' || event === 'DragDrop'
      for (let at: Node | null = panel; at; at = at.parent) {
        if (at.handlers.get(event)?.(under ? panel : at, value) === true)
          return true
      }
      return false
    },
    origin: (panel) => ({ x: panel.x, y: panel.y }),
    lift: (display) => log.push(`lift ${display.id}`),
    place: (display, x, y) => log.push(`place ${display.id} ${x},${y}`),
    settle: (display) => log.push(`settle ${display.id}`),
  }

  // Record each event a panel hears, with the panel the event names.
  const on = (panel: Node, event: string, handler?: Handler) =>
    panel.handlers.set(event, (at, value) => {
      const named = value !== null && 'id' in (value as object)
      log.push(`${event} ${at.id} ${named ? (value as Node).id : ''}`.trim())
      return handler?.(at, value)
    })
  return { root, slot, label, target, cell, ghost, log, host, on }
}

test('a drag runs the handlers with the game signatures and settings', () => {
  // Listen on the slot and the target, and carry the ghost.
  const { slot, label, target, cell, ghost, log, host, on } = tree()
  let given: DragSettings<Node> | undefined
  on(slot, 'DragStart', (_, settings) => {
    // Take the drag without returning true, as a handler may.
    given = { ...(settings as DragSettings<Node>) }
    Object.assign(settings as DragSettings<Node>, {
      displayPanel: ghost,
      offsetX: 5,
      offsetY: 6,
    })
  })
  on(slot, 'DragEnd')
  on(target, 'DragEnter')
  on(target, 'DragLeave')
  on(target, 'DragDrop')
  const drag = new Drag(host)

  // A press inside the slot that barely moves starts nothing.
  expect(drag.press(label, 110, 60)).toBe(true)
  drag.move(label, 111, 61)
  expect(log).toEqual([])

  // Moving on starts the drag: the slot's handler gets the slot and the
  // settings the game passes, and its display panel lifts at its offset.
  drag.move(label, 120, 60)
  expect(given).toEqual({
    removePositionBeforeDrop: true,
    offsetX: 2147483647,
    offsetY: 2147483647,
    displayPanel: null,
  })
  expect(log.splice(0)).toEqual([
    'DragStart slot',
    'lift ghost',
    'place ghost 115,54',
  ])

  // The target hears the drag enter and leave, with the cell under the
  // pointer and the display panel.
  drag.move(cell, 410, 60)
  drag.move(null, 600, 60)
  expect(log.splice(0)).toEqual([
    'place ghost 405,54',
    'DragEnter cell ghost',
    'place ghost 595,54',
    'DragLeave cell ghost',
  ])

  // A release over the target clears the display panel's position, drops
  // there, leaves, then ends at the source.
  expect(drag.release(cell)).toBe(true)
  expect(log).toEqual([
    'DragEnter cell ghost',
    'settle ghost',
    'DragDrop cell ghost',
    'DragLeave cell ghost',
    'DragEnd slot ghost',
  ])
  expect(drag.state.kind).toBe('idle')
})

test('a drag keeps its hold, its position on request, or never starts', () => {
  // Set up a drag that no panel has taken yet.
  const { root, slot, label, cell, ghost, log, host, on } = tree()
  const drag = new Drag(host)

  // A handler that leaves the offsets keeps the point the press took hold of,
  // and one that keeps the position has it kept through the drop.
  on(slot, 'DragStart', (_, settings) => {
    Object.assign(settings as DragSettings<Node>, {
      displayPanel: ghost,
      removePositionBeforeDrop: false,
    })
  })
  drag.press(label, 110, 60)
  drag.move(cell, 410, 70)
  expect(drag.release(cell)).toBe(true)
  expect(log.splice(0)).toEqual([
    'DragStart slot',
    'lift ghost',
    'place ghost 400,60',
  ])

  // A handler that neither sets a display panel nor returns true refuses
  // the drag, and the release is a click.
  on(slot, 'DragStart', () => false)
  drag.press(label, 110, 60)
  drag.move(cell, 410, 70)
  expect(drag.state.kind).toBe('idle')
  expect(drag.release(cell)).toBe(false)
  expect(log).toEqual(['DragStart slot'])

  // A press outside any draggable panel starts nothing.
  expect(drag.press(root, 0, 0)).toBe(false)
})

test('a right press drags only after it moves', () => {
  // Let the slot take every drag.
  const { slot, label, log, host, on } = tree()
  on(slot, 'DragStart', () => true)
  on(slot, 'DragEnd')
  const drag = new Drag(host)

  // Inside the slop, the release is not a drag, so it can be a context menu.
  expect(drag.press(label, 110, 60, 2)).toBe(true)
  drag.move(label, 112, 61)
  expect(drag.release(label)).toBe(false)
  expect(drag.state.kind).toBe('idle')
  expect(log).toEqual([])

  // Past the slop it drags, the same way the primary button does.
  expect(drag.press(label, 110, 60, 2)).toBe(true)
  drag.move(label, 120, 60)
  expect(drag.state.kind).toBe('dragging')
  expect(drag.release(label)).toBe(true)
  expect(log.splice(0)[0]).toBe('DragStart slot')

  // Any other button, such as the middle one, is neither.
  expect(drag.press(label, 110, 60, 1)).toBe(false)
  expect(drag.state.kind).toBe('idle')
})
