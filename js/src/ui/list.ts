import type { ListRow } from './element-types.js'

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
