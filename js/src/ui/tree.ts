import {
  type Binding as BindingNode,
  Kind,
  type Node,
} from '../../../src/wasm/ui/ui.pb.js'
import type {
  Handlers,
  ListState,
  NodeEntry,
  Part,
  Placed,
  Screen,
} from './diff.js'
import type { Child, Component, UiElement } from './element.js'
import {
  handlersOf,
  holdsNodes,
  ownFields,
  sharedNode,
  wireBinding,
} from './encode.gen.js'
import { listRows } from './list.js'
import type { Binding, Props } from './types.gen.js'
import { isElement, isList } from './value.js'

/**
 * jsx builds one element, rendering a component in place; the TypeScript
 * compiler calls it for JSX.
 */
export function jsx(
  type: string | Component<Props>,
  props: Props,
  key?: string | number,
): UiElement {
  const named = key === undefined ? undefined : String(key)
  if (typeof type === 'function') {
    return { type: fragment, props: { children: type(props) }, key: named }
  }
  return { type, props, key: named }
}

/** fragment is the type of a component's element. */
const fragment = 'fragment'

/** jsxs builds an element with several children, as jsx does. */
export const jsxs = jsx

/** Fragment groups children without a panel of its own. */
export function Fragment(props: { children?: Child }): Child {
  return props.children
}

/** Mark is where a layout's logs ended: places, nodes, extras and elements. */
type Mark = [number, number, number, number]

/**
 * Layout holds one layer while place lays it out. The steps are not closures:
 * a closure that calls itself holds itself, and QuickJS frees such a cycle,
 * with the screens it reaches, only in a full collection that walks the mod's
 * whole heap in one frame. place is a function rather than a method because
 * scriptc cannot hold a method that takes a Child as a prototype value.
 */
export class Layout {
  private readonly part: Part
  private readonly previous: Part | undefined
  private readonly screen: Screen
  // The logs list, in order, what the layout gave each place, node and
  // element, so an element's subtree is the stretch its placing added and a
  // reused subtree is copied from its record without a lookup. placesAt and
  // placesId run in step, as do elementsAt and elementsRecord; extrasLog
  // holds the ids of the nodes with handlers or a list.
  private readonly placesAt: string[]
  private readonly placesId: string[]
  private readonly nodesLog: NodeEntry[]
  private readonly extrasLog: string[]
  private readonly elementsAt: string[]
  private readonly elementsRecord: Placed[]
  // compared holds each element same compared, with the element it was
  // compared to and the answer, so an element compared while its parent was
  // is not compared again when it is placed: each pair is walked once.
  private readonly compared: Map<
    UiElement,
    { readonly last: UiElement; readonly same: boolean }
  >

  /** The layout keeps previous's ids and numbers new nodes from screen's counter. */
  constructor(previous: Part | undefined, screen: Screen) {
    // Keep what the layout builds against.
    this.previous = previous
    this.screen = screen

    // Start with empty logs and an empty part.
    this.placesAt = []
    this.placesId = []
    this.nodesLog = []
    this.extrasLog = []
    this.elementsAt = []
    this.elementsRecord = []
    this.compared = new Map()
    this.part = {
      nodes: new Map(),
      ids: new Map(),
      handlers: new Map(),
      placed: new Map(),
      lists: new Map(),
      top: [],
      delta: { base: previous, added: [], kept: 0 },
    }
  }

  /** finishRoutes records every route node and returns the built part. */
  finishRoutes(routes: ReadonlyMap<string, string>): Part {
    // A route's id holds a colon, which no element's id does.
    for (const [name, data] of routes) {
      this.add({ id: `route:${name}`, kind: Kind.ROUTE, route: name, data })
    }
    return this.part
  }

  /** finishLayer sets the top-level ids and returns the built part. */
  finishLayer(top: string[]): Part {
    this.part.top = top
    return this.part
  }

  /** nodes returns the nodes recorded in this layout's part. */
  nodes(): Node[] {
    return [...this.part.nodes.values()].map(({ node }) => node)
  }

  /** add records a node. */
  add(node: Node): void {
    // Steam id is Node's only bigint. Convert it once instead of calling a
    // replacer for every property of every node and its nested styles. The
    // value is unknown to JSON.stringify, since scriptc stringifies unknown
    // but not Node's full record type.
    const value: unknown =
      node.steamId === undefined
        ? node
        : { ...node, steamId: String(node.steamId) }
    const entry = { node, encoded: JSON.stringify(value) }
    this.part.nodes.set(node.id!, entry)
    this.part.delta!.added.push(node.id!)
    this.nodesLog.push(entry)
  }

  /** handle records the handlers of the node with id. */
  handle(id: string, handlers: Handlers): void {
    if (!this.part.lists.has(id)) this.extrasLog.push(id)
    this.part.handlers.set(id, handlers)
  }

  /** list records the list the node with id holds. */
  list(id: string, list: ListState): void {
    if (!this.part.handlers.has(id)) this.extrasLog.push(id)
    this.part.lists.set(id, list)
  }

  /**
   * reuse carries over what element laid out at place last time when the
   * previous part drew the same element there, and returns its top ids;
   * otherwise it returns undefined. The copy reads each node, place and
   * element from the record, so it touches each once and encodes none.
   */
  reuse(element: UiElement, place: string): string[] | undefined {
    // Only an element the same as the one drawn at this place is unchanged.
    const previous = this.previous
    const placed = previous?.placed.get(place)
    if (!previous || !placed || !this.same(element, placed.element)) {
      return undefined
    }

    // Carry over its ids, nodes, handlers and lists, and the elements in it.
    const part = this.part
    for (let i = 0; i < placed.placesAt.length; i++) {
      const at = placed.placesAt[i]!
      const id = placed.placesId[i]!
      part.ids.set(at, id)
      this.placesAt.push(at)
      this.placesId.push(id)
    }
    for (const entry of placed.nodes) {
      part.nodes.set(entry.node.id!, entry)
      this.nodesLog.push(entry)
    }
    part.delta!.kept += placed.nodes.length
    for (const id of placed.extras) {
      const handlers = previous.handlers.get(id)
      if (handlers) part.handlers.set(id, handlers)
      const list = previous.lists.get(id)
      if (list) part.lists.set(id, list)
      this.extrasLog.push(id)
    }
    for (let i = 0; i < placed.elementsAt.length; i++) {
      const at = placed.elementsAt[i]!
      const record = placed.elementsRecord[i]!
      part.placed.set(at, record)
      this.elementsAt.push(at)
      this.elementsRecord.push(record)
    }

    // The place now holds element, the object its parent's props hold, so
    // the next draw compares the pair its parent's comparison compares.
    const record = placed.element === element ? placed : { ...placed, element }
    part.placed.set(place, record)
    this.elementsAt.push(place)
    this.elementsRecord.push(record)
    return placed.top
  }

  /**
   * same reports whether next draws what last drew: one type, key and props,
   * compared by value. Since a shown element's props do not change, a mod
   * that builds its tree again each draw reuses every subtree whose props
   * match, as one that keeps the subtree's object does. Handlers and objects
   * that are not plain data match only themselves, so a new handler is always
   * taken. A speaking element never matches another, since its node names
   * the speaker's current connection, which its props do not hold.
   */
  same(next: UiElement, last: UiElement): boolean {
    // The same object matches, and so do elements sharing one props object.
    if (next === last) return true
    if (next.type !== last.type || next.key !== last.key) return false
    if (next.props.speaking !== undefined) return false
    if (next.props === last.props) return true

    // Compare any other pair by value, once.
    const known = this.compared.get(next)
    if (known?.last === last) return known.same
    const same = sameValue(this, next.props, last.props)
    this.compared.set(next, { last, same })
    return same
  }

  /** mark notes where the logs end, before placing an element. */
  mark(): Mark {
    return [
      this.placesAt.length,
      this.nodesLog.length,
      this.extrasLog.length,
      this.elementsAt.length,
    ]
  }

  /** placed records that element, laid out at place since mark, made top. */
  placed(element: UiElement, place: string, mark: Mark, top: string[]): void {
    const record: Placed = {
      element,
      top,
      placesAt: this.placesAt.slice(mark[0]),
      placesId: this.placesId.slice(mark[0]),
      nodes: this.nodesLog.slice(mark[1]),
      extras: this.extrasLog.slice(mark[2]),
      elementsAt: this.elementsAt.slice(mark[3]),
      elementsRecord: this.elementsRecord.slice(mark[3]),
    }
    this.part.placed.set(place, record)
    this.elementsAt.push(place)
    this.elementsRecord.push(record)
  }

  /** id returns the node id for the element at place. */
  id(place: string): string {
    // Keep the id the place had, or number a new node.
    let found = this.previous?.ids.get(place)
    if (found === undefined) {
      found = (this.screen.next++).toString(36)
    }
    this.part.ids.set(place, found)
    this.placesAt.push(place)
    this.placesId.push(found)
    return found
  }
}

/** place lays out child at place in layout and returns its nodes' ids. */
export function place(layout: Layout, child: Child, at: string): string[] {
  // Lay out empty values, lists, text, and the fragments components return.
  if (child === null || child === undefined || typeof child === 'boolean') {
    return []
  }
  if (isList(child)) {
    return child.flatMap((item, index) => {
      const key = isElement(item) ? item.key : undefined
      return place(
        layout,
        item,
        key === undefined ? `${at},${index}` : `${at},=${key}`,
      )
    })
  }
  if (!isElement(child)) {
    const node: Node = {
      id: layout.id(at),
      kind: Kind.LABEL,
      text: String(child),
    }
    layout.add(node)
    return [node.id!]
  }

  // Reuse an element drawn there last time, or lay it out and note what it
  // made.
  const reused = layout.reuse(child, at)
  if (reused) return reused
  const mark = layout.mark()
  const top =
    child.type === fragment
      ? place(layout, child.props.children, `${at}>`)
      : intrinsic(layout, child, at)
  layout.placed(child, at, mark, top)
  return top
}

/**
 * sameValue reports whether two prop values are equal: primitives and
 * functions by identity, arrays and plain objects by their entries, and
 * elements through layout.same, which remembers each pair. Any other object,
 * such as a Player, equals only itself.
 */
function sameValue(layout: Layout, a: unknown, b: unknown): boolean {
  // Identical values match; of the rest, only two objects can.
  if (a === b) return true
  if (typeof a !== 'object' || typeof b !== 'object' || !a || !b) return false

  // Arrays match entry by entry.
  if (Array.isArray(a)) {
    if (!Array.isArray(b) || a.length !== b.length) return false
    for (let i = 0; i < a.length; i++) {
      if (!sameValue(layout, a[i], b[i])) return false
    }
    return true
  }

  // Of other objects, only object literals can match. Elements match through
  // the layout.
  if (
    Object.getPrototypeOf(a) !== Object.prototype ||
    Object.getPrototypeOf(b) !== Object.prototype
  ) {
    return false
  }

  // Read the shape through a record, because scriptc checks a cast to
  // UiElement against the type and a style literal has no props.
  const left = a as Record<string, unknown>
  const right = b as Record<string, unknown>
  if (
    typeof left.type === 'string' &&
    typeof right.type === 'string' &&
    typeof left.props === 'object' &&
    typeof right.props === 'object'
  ) {
    return layout.same(a as UiElement, b as UiElement)
  }

  // Other object literals match by their own entries, which QuickJS lists
  // faster with Object.keys than with for-in.
  const names = Object.keys(left)
  if (names.length !== Object.keys(right).length) return false
  for (let i = 0; i < names.length; i++) {
    const name = names[i]!
    if (!sameValue(layout, left[name], right[name])) return false
  }
  return true
}

/** intrinsic lays out an intrinsic element at place in layout. */
function intrinsic(layout: Layout, child: UiElement, at: string): string[] {
  // Build the node's own fields.
  const { type, props } = child
  const id = layout.id(at)
  const node = sharedNode(id, props)
  ownFields(node, type, props)

  // Add what the tree holds: the elements inside, a list's rows, and a
  // layout's bindings.
  let handlers = handlersOf(type, props)
  if (holdsNodes(type)) {
    node.children = place(layout, props.children, `${at}/`)
  } else if (node.list) {
    node.list.row = template(props.row)
    layout.list(id, { rows: listRows(props.rows ?? []), node })
  } else if (type === 'layout' && props.bindings) {
    node.bindings = bindings(props.bindings)
    handlers = { ...handlers, bound: pressed(props.bindings) }
  }
  if (handlers) layout.handle(id, handlers)
  layout.add(node)
  return [id]
}

/**
 * template lays row out as a list's row template: its own nodes, the root
 * named "".
 */
function template(row: Child): Node[] {
  // Lay the row out alone, then rename its root.
  const own = new Layout(undefined, {
    parts: new Map(),
    root: { node: {}, encoded: '' },
    next: 0,
  })
  const top = place(own, row, '')
  if (top.length !== 1) return []
  const nodes = own.nodes()
  for (const node of nodes) {
    if (node.id === top[0]) node.id = ''
  }
  return nodes
}

/** pressed maps the panels whose bindings hear a press to their handlers. */
function pressed(
  value: Readonly<Record<string, Binding>>,
): NonNullable<Handlers['bound']> {
  const bound: NonNullable<Handlers['bound']> = new Map()
  for (const [panel, { onPress }] of Object.entries(value)) {
    if (onPress) bound.set(panel, { handler: onPress })
  }
  return bound
}

/**
 * bindings encodes a layout's bindings in their panels' order, so a redraw
 * sends the same node.
 */
function bindings(value: Readonly<Record<string, Binding>>): BindingNode[] {
  return Object.entries(value)
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
    .map(([panel, binding]) => ({ ...wireBinding(binding), panel }))
}
