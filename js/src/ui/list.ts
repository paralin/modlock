import type { Node, Row } from '../../../src/wasm/ui/ui.pb.js'
import type { ListState, ListWindow, NodeEntry } from './diff.js'
import type { ListRow } from './element.js'

/** Rows is a sorted, indexed copy of a list's rows. */
export interface Rows {
  readonly order: readonly ListRow[]
  readonly at: Map<string, number>
}

/** ordered caches the sorted rows for each immutable rows array. */
const ordered = new WeakMap<readonly ListRow[], Rows>()

/**
 * listRows orders a list's rows by rank, then sort, then key, and indexes
 * each key's place. Rows already in order are kept as they are, so ordering
 * a sorted array costs one pass. Each array is ordered once; drawing it again
 * finds that order.
 */
export function listRows(source: readonly ListRow[]): Rows {
  // Reuse the order of an array drawn before.
  const held = ordered.get(source)
  if (held) return held

  // Index the keys, noting whether the rows are in order with no key twice.
  const at = new Map<string, number>()
  let sorted = true
  let prev: ListRow | undefined
  for (const [i, row] of source.entries()) {
    if (at.has(row.key) || (prev !== undefined && compareRows(prev, row) > 0)) {
      sorted = false
    }
    at.set(row.key, i)
    prev = row
  }

  // Otherwise keep each key's last row, in order.
  let order: readonly ListRow[] = source
  if (!sorted) {
    const deduped: ListRow[] = []
    for (const i of at.values()) {
      const row = source[i]
      if (row !== undefined) deduped.push(row)
    }
    deduped.sort(compareRows)
    order = deduped
    at.clear()
    order.forEach((row, i) => at.set(row.key, i))
  }
  const rows = { order, at }
  ordered.set(source, rows)
  return rows
}

/** compareRows orders two rows by rank, then sort, then key. */
function compareRows(a: ListRow, b: ListRow): number {
  // Compare the ranks, then the sort keys, then the keys.
  const rank = (a.rank ?? 0) - (b.rank ?? 0)
  if (rank !== 0) return rank
  const sort = a.sort ?? ''
  const other = b.sort ?? ''
  if (sort !== other) return sort < other ? -1 : 1
  return a.key < b.key ? -1 : a.key > b.key ? 1 : 0
}

/** defaultWindow is what a list shows before the screen asks for a window. */
export const defaultWindow: ListWindow = { first: 0, count: 50, focus: '' }

/** maxWindow is the most rows a window holds. */
export const maxWindow = 256

/**
 * fillList returns the list's node with the window of its rows: the window
 * moved back to end at the last row, the list's total, the focused key with
 * its place while the list holds it, and the selected key only while the
 * list holds it. A fill with the rows and window of the last returns it.
 */
export function fillList(list: ListState, window: ListWindow): NodeEntry {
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
