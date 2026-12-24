// A list draws only a window of its rows, which each player's screen asks for
// as it scrolls. The windows outlive a draw, so a list drawn again shows the
// rows its player was looking at.

import type { Node, Row } from '../../../src/wasm/ui/ui.pb.js'
import type { ListState, ListWindow, Part, Screen } from './diff.js'

/** defaultWindow is what a list shows before the screen asks for a window. */
const defaultWindow: ListWindow = { first: 0, count: 50, focus: '' }

/** maxWindow is the most rows a window holds. */
const maxWindow = 256

/** windows holds each player's list windows, by slot and then list id. */
const windows = new Map<number, Map<string, ListWindow>>()

/** keepWindow keeps the window slot's screen asked for of the list with id. */
export function keepWindow(slot: number, id: string, window: ListWindow): void {
  let held = windows.get(slot)
  if (!held) {
    held = new Map()
    windows.set(slot, held)
  }
  held.set(id, { ...window, count: Math.min(window.count, maxWindow) })
}

/** trimWindows drops slot's windows of lists screen does not hold. */
export function trimWindows(slot: number, screen: Screen): void {
  const held = windows.get(slot)
  if (!held) return
  for (const id of held.keys()) {
    if (![...screen.parts.values()].some((part) => part.lists.has(id))) {
      held.delete(id)
    }
  }
  if (held.size === 0) windows.delete(slot)
}

/** dropWindows forgets the windows of the player who left slot. */
export function dropWindows(slot: number): void {
  windows.delete(slot)
}

/**
 * fillList returns the list's node with the window of its rows: the window
 * moved back to end at the last row, the list's total, the focused key with
 * its place while the list holds it, and the selected key only while the
 * list holds it. A fill with the rows and window of the last returns it.
 */
function fillList(
  list: ListState,
  window: ListWindow,
): { node: Node; encoded: string } {
  // Reuse the last fill of these rows and this window.
  if (list.filled && list.window === window) return list.filled

  // Clamp the window to the list, ending it at the last row.
  const { order, at } = list.rows
  const total = order.length
  const count = Math.min(window.count, maxWindow, total)
  const first = Math.min(window.first, total - count)

  // Take the window's rows, then the focus and the selection.
  const rows: Row[] = []
  for (let i = first; i < first + count; i++) {
    const { key, fields } = order[i]!
    rows.push({ key, fields })
  }
  const focusAt = window.focus === '' ? undefined : at.get(window.focus)
  const selected = list.node.list!.selected
  const node: Node = {
    ...list.node,
    list: {
      ...list.node.list,
      first,
      total,
      rows,
      focus: window.focus === '' ? undefined : window.focus,
      focusAt,
      selected:
        selected !== undefined && at.has(selected) ? selected : undefined,
    },
  }
  const value: unknown = node
  return { node, encoded: JSON.stringify(value) }
}

/**
 * fillLists fills each list of part with slot's window of it.
 */
export function fillLists(slot: number, part: Part): void {
  const held = windows.get(slot)
  for (const [id, list] of part.lists) {
    const window = held?.get(id) ?? defaultWindow
    const filled = fillList(list, window)
    part.nodes.set(id, filled)
    if (filled !== list.filled) {
      part.lists.set(id, { ...list, window, filled })
    }
  }
}
