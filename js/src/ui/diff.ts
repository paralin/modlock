import type { Change, Node } from '../../../src/wasm/ui/ui.pb.js'

/** Layer is one independently laid out slice of a player's screen. */
export type Layer = 'view' | 'chat' | 'voice' | 'notices' | 'routes'

/** layers lists every layer in draw order. */
export const layers: readonly Layer[] = [
  'view',
  'chat',
  'voice',
  'notices',
  'routes',
]

/** DiffNodeEntry is a node with its cached JSON encoding. */
export interface DiffNodeEntry {
  readonly node: Node
  readonly encoded: string
}

/** DiffDelta records the nodes added to a layer relative to a previous part. */
export interface DiffDelta {
  readonly base: DiffPart | undefined
  readonly added: string[]
  kept: number
}

/** DiffPart is the portion of a laid-out layer needed by diff. */
export interface DiffPart {
  readonly nodes: Map<string, DiffNodeEntry>
  readonly lists: Map<string, unknown>
  delta?: DiffDelta
}

/** DiffScreen is the portion of a composed screen needed by diff. */
export interface DiffScreen {
  readonly parts: Map<Layer, DiffPart>
  readonly root: DiffNodeEntry
}

/**
 * diff returns the change from previous to next, or undefined when nothing
 * changed. A layer next shares with previous is unchanged and not walked, and
 * a layer laid out from previous's compares only the nodes its layout added.
 * diff clears each delta it reads.
 */
export function diff(
  previous: DiffScreen | undefined,
  next: DiffScreen,
): Change | undefined {
  // The root goes when it changed, and each changed layer sends its new and
  // changed nodes and removes the ones it no longer holds.
  const set: Node[] = []
  const removed: string[] = []
  if (previous?.root.encoded !== next.root.encoded) set.push(next.root.node)
  for (const layer of layers) {
    const before = previous?.parts.get(layer)
    const after = next.parts.get(layer)
    if (before === after) continue
    const delta = after?.delta
    if (after) after.delta = undefined
    if (before && after && delta?.base === before) {
      diffDelta(before, after, delta, set, removed)
      continue
    }
    for (const { node, encoded } of after?.nodes.values() ?? []) {
      if (before?.nodes.get(node.id!)?.encoded !== encoded) set.push(node)
    }
    for (const id of before?.nodes.keys() ?? []) {
      if (!after?.nodes.has(id)) removed.push(id)
    }
  }
  if (previous && set.length === 0 && removed.length === 0) return undefined
  return { reset: !previous, set, removed }
}

/**
 * diffDelta adds to set and removed the change from before to after, which a
 * layout built from before as delta says. Only the nodes it added and the
 * lists, which are filled after layout, can differ from before; the kept
 * nodes are before's own. before dropped nodes only when fewer of its nodes
 * are in after than it holds, so the walk over before runs only then.
 */
function diffDelta(
  before: DiffPart,
  after: DiffPart,
  delta: DiffDelta,
  set: Node[],
  removed: string[],
): void {
  // Send each added node that differs, counting those before held.
  let shared = delta.kept
  for (const id of delta.added) {
    const was = before.nodes.get(id)
    if (was) shared++
    const now = after.nodes.get(id)!
    if (was?.encoded !== now.encoded) set.push(now.node)
  }

  // A kept list may hold another window of rows.
  if (after.lists.size > 0) {
    const added = new Set(delta.added)
    for (const id of after.lists.keys()) {
      if (added.has(id)) continue
      const now = after.nodes.get(id)!
      if (before.nodes.get(id)?.encoded !== now.encoded) set.push(now.node)
    }
  }

  // Remove what before held and after does not.
  if (shared === before.nodes.size) return
  for (const id of before.nodes.keys()) {
    if (!after.nodes.has(id)) removed.push(id)
  }
}
