import type { Change, Node } from '../../../src/wasm/ui/ui.pb.js'
import type { DocumentFailure, Player, Wheel } from '../host.gen.js'
import type {
  ChangeHandler,
  LayoutPressHandler,
  UiElement,
} from './element-types.js'
import type { Rows } from './list.js'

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

/** NodeEntry is one node and its JSON encoding, to find what changed. */
export interface NodeEntry {
  readonly node: Node
  readonly encoded: string
}

/**
 * Delta is how a layout built a part from base: the ids of the nodes it
 * added, encoded anew, and the count of nodes it kept from base unchanged,
 * which tells diff whether base had nodes the part dropped.
 */
interface Delta {
  readonly base: Part | undefined
  readonly added: string[]
  kept: number
}

/** DocumentHandlers are a document input's handlers for its two outcomes. */
interface DocumentHandlers {
  readonly submit: (player: Player, text: string) => void
  readonly fail?: (player: Player, failure?: DocumentFailure) => void
}

/**
 * Handlers are one node's handlers, each held in a record since scriptc has
 * no slot for a bare function. Layout fills a node's record while it lays the
 * node out and never changes it after, so a reused node shares its record.
 */
export interface Handlers {
  /** press is an enabled button's handler. */
  press?: { readonly handler: (player: Player) => void }
  /** change is an enabled input's handler. */
  change?: { readonly handler: ChangeHandler }
  /** action is a layout's press handler. */
  action?: { readonly handler: LayoutPressHandler }
  /** document is an enabled document input's handlers. */
  document?: DocumentHandlers
  /** wheel is an enabled slider's wheel handler, when it opted in. */
  wheel?: { readonly handler: (player: Player, wheel: Wheel) => void }
  /** bound maps a layout's bound panels to their press handlers. */
  bound?: Map<string, { readonly handler: (player: Player) => void }>
}

/**
 * ListWindow is the run of a list's rows a player's screen asks for: the
 * place of the first, how many, and the key of the row with the focus.
 */
export interface ListWindow {
  readonly first: number
  readonly count: number
  readonly focus: string
}

/**
 * ListState is one list as a layer lays it out: its rows, its node without a
 * window, and the window and node the last fill made, which a fill with the
 * same rows and window reuses.
 */
export interface ListState {
  readonly rows: Rows
  readonly node: Node
  readonly window?: ListWindow
  readonly filled?: { readonly node: Node; readonly encoded: string }
}

/**
 * Placed is what one element laid out in a part, held as the values its
 * reuse copies, so a reused subtree is copied without a lookup.
 */
export interface Placed {
  readonly element: UiElement
  /** top lists the ids of the element's outermost nodes, as place returns. */
  readonly top: string[]
  /** placesAt lists the places in the subtree that have an id, and placesId those ids. */
  readonly placesAt: string[]
  readonly placesId: string[]
  /** nodes lists the subtree's nodes as the layout added them. */
  readonly nodes: NodeEntry[]
  /** extras lists the ids of the subtree's nodes with handlers or a list. */
  readonly extras: string[]
  /**
   * elementsAt lists the places of the elements inside the subtree, and
   * elementsRecord their records.
   */
  readonly elementsAt: string[]
  readonly elementsRecord: Placed[]
}

/**
 * Part is what one layer of a player's interface holds, as the host last
 * accepted it.
 */
export interface Part {
  /** nodes maps each node's id to its encoding, to find what changed. */
  readonly nodes: Map<string, NodeEntry>
  /**
   * ids maps each element's place in the tree to its node's id. A place is
   * its parent's place, then "/" for the children, ",index" or ",=key" in an
   * array, and ">" for what a component returned.
   */
  readonly ids: Map<string, string>
  /** handlers maps the id of each node that has a handler to its handlers. */
  readonly handlers: Map<string, Handlers>
  /**
   * placed maps each element's place to the element drawn there and what it
   * laid out, so the same element drawn there again reuses it.
   */
  readonly placed: Map<string, Placed>
  /**
   * lists maps each list's id to its rows and the node they fill, which
   * compose fills with the player's window.
   */
  readonly lists: Map<string, ListState>
  /** top lists the ids of the layer's outermost nodes, the root's children. */
  top: string[]
  /**
   * delta says how the layout that made the part changed base, so diff
   * compares only the nodes it added. diff clears it, since it holds base,
   * and each part holding the one before it would keep every layer the
   * player was ever sent. A part copied before then, as a list's new window
   * copies one, holds a delta whose base is not the part diff compares it
   * against, so diff walks such a part whole.
   */
  delta?: Delta
}

/** Screen is what one player's interface holds: the root and its layers. */
export interface Screen {
  readonly parts: Map<Layer, Part>
  root: { node: Node; encoded: string }
  /** next numbers the next new node in any layer, so an id is never reused. */
  next: number
}

/**
 * diff returns the change from previous to next, or undefined when nothing
 * changed. A layer next shares with previous is unchanged and not walked, and
 * a layer laid out from previous's compares only the nodes its layout added.
 * diff clears each delta it reads.
 */
export function diff(
  previous: Screen | undefined,
  next: Screen,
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
  before: Part,
  after: Part,
  delta: Delta,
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
