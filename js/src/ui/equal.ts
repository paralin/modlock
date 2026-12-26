// Whether a player already holds what a draw made: the comparison of two
// elements' props and of two nodes. The runtime compares plain data itself
// where it can, which takes about a tenth of the time this library does.

import type { Node } from '../../../src/wasm/ui/ui.pb.js'
import type { NodeEntry } from './diff.js'

/**
 * Equal compares two values: arrays and object literals by their entries, and
 * everything else by identity. An object literal that sets the property named
 * never equals only itself.
 */
export type Equal = (a: unknown, b: unknown, never: string) => boolean

/** engine holds the comparison the runtime provides, if it has one. */
export const engine: { equal?: Equal } = {}

/** compareWith has every layout compare elements and nodes with equal. */
export function compareWith(equal: Equal): void {
  engine.equal = equal
}

/**
 * entryOf returns the entry of a finished node, which does not change after.
 * Without the runtime's comparison it holds the node's JSON.
 */
export function entryOf(node: Node): NodeEntry {
  if (engine.equal !== undefined) return { node }

  // Steam id is Node's only bigint. Convert it once instead of calling a
  // replacer for every property of every node and its nested styles. The value
  // is unknown to JSON.stringify, since scriptc stringifies unknown but not
  // Node's full record type.
  const value: unknown =
    node.steamId === undefined
      ? node
      : { ...node, steamId: String(node.steamId) }
  return { node, encoded: JSON.stringify(value) }
}

/** sameEntry reports whether two entries hold the same node. */
export function sameEntry(a: NodeEntry | undefined, b: NodeEntry): boolean {
  if (a === undefined) return false
  if (a === b || a.node === b.node) return true
  return engine.equal === undefined
    ? a.encoded === b.encoded
    : engine.equal(a.node, b.node, '')
}
