// A list scrolls a keyed run of rows far longer than a tree may hold. The host
// sends a window of the rows, and the renderer builds panels only for the rows
// on screen: a clipped panel holds one panel as tall as every row, which holds
// a fixed pool of row panels drawn from the list's template. Scrolling moves
// that tall panel and refills the pool. VirtualList.tla gives the states.
//
// The list takes the keyboard as one panel, and the renderer keeps which row it
// focuses by the row's key, so the focus stays on that row as others come and
// go. Each window request names the focused key. The host echoes it with the
// row's place, even outside the window, or without one once the row has left;
// the focus then moves to the row that took its place. Choosing a row tells the
// mod, which owns the selection and draws it back.

import {
  Kind,
  type List,
  type Node,
  Overflow,
  type Row,
  type Style,
} from '../../src/wasm/ui/ui.pb.js'
import { isImagePlaceholder } from './gen/names.js'
import { finite } from './props.js'

/** maxWindow is the most rows one window request asks the host for. */
const maxWindow = 256

/** scrollRows is the number of rows one wheel step moves a list. */
const scrollRows = 3

/** fallbackRows is the viewport in rows of a list not yet laid out. */
const fallbackRows = 10

/**
 * Window asks the host for the run of a list's rows starting at first,
 * count long, and tells it the key of the focused row, or "" for none.
 */
export type Window = (
  mod: string,
  node: string,
  first: number,
  count: number,
  focus: string,
) => void

/** Span is a run of row places: from first, up to but not including end. */
interface Span {
  readonly first: number
  readonly end: number
}

/** Scroll is where one list is scrolled to, and the row it focuses. */
interface Scroll {
  /** node is the list as last drawn. */
  node: Node
  /** offset is the distance scrolled from the first row, in pixels. */
  offset: number
  /** laid is the height the list was laid out at, or 0 before it was. */
  laid: number
  /** waited is true once a draw waited for the list to be laid out. */
  waited: boolean
  /** asked is the window last asked for, which a later screen answers. */
  asked: Span
  /** key is the focused row's key, or "" while no held row has the focus. */
  key: string
  /** at is the focused row's place, or -1 for none. */
  at: number
  /** told is the focused key the host was last told. */
  told: string
  /** slots maps each drawn row panel's node to the key of the row it shows. */
  slots: Map<string, string>
}

/** Expanded says which nodes draw lists, and which list each row belongs to. */
export interface Expanded {
  readonly lists: readonly string[]
  readonly rows: ReadonlyMap<string, string>
}

/** Metrics are the numbers a list is laid out by. */
interface Metrics {
  /** row is a row's height, at least one pixel. */
  readonly row: number
  readonly total: number
  /** viewport is the height the list shows. */
  readonly viewport: number
  /** end is the farthest the list scrolls. */
  readonly end: number
}

/** Lists keeps where each list is scrolled to, and draws lists as panels. */
export class Lists {
  /** scrolls holds each drawn list's scroll, by mod, then node id. */
  private readonly scrolls = new Map<string, Map<string, Scroll>>()

  constructor(private readonly window?: Window) {}

  /** drop forgets every list of mod. */
  drop(mod: string): void {
    this.scrolls.delete(mod)
  }

  /**
   * expand replaces each list in nodes with the panels that draw its shown
   * rows, asks the host for the rows the screen needs next, and forgets each
   * list that mod no longer draws.
   */
  expand(mod: string, nodes: Map<string, Node>): Expanded {
    // Keep the scroll of each list that stays.
    const lists = [...nodes].flatMap(([id, node]) =>
      node.kind === Kind.LIST && node.list ? [id] : [],
    )
    const old = this.scrolls.get(mod)
    const kept = new Map(lists.map((id) => [id, old?.get(id) ?? unscrolled()]))
    this.scrolls.set(mod, kept)

    // Draw each as the rows it shows.
    const rows = new Map<string, string>()
    for (const [id, scroll] of kept) {
      scroll.node = nodes.get(id)!
      this.settle(scroll)
      this.draw(id, scroll, nodes)
      for (const slot of scroll.slots.keys()) rows.set(slot, id)
      this.ask(mod, id, scroll)
    }
    return { lists, rows }
  }

  /**
   * measure takes the height a list was laid out at, and reports whether it
   * must be drawn again: when the height changed, and once when it has none.
   */
  measure(mod: string, id: string, height: number): boolean {
    // A list without a height waits one draw for its layout.
    const scroll = this.find(mod, id)
    if (!scroll) return false
    if (height > 0) {
      const changed = height !== scroll.laid
      scroll.laid = height
      return changed
    }
    const first = !scroll.waited
    scroll.waited = true
    return first
  }

  /** step scrolls a list by wheel steps, and reports whether it moved. */
  step(mod: string, id: string, steps: number): boolean {
    // Stop at the first row and at the last page.
    const scroll = this.find(mod, id)
    if (!scroll) return false
    const { row, end } = metricsOf(scroll)
    const offset = within(scroll.offset + steps * scrollRows * row, 0, end)
    const moved = offset !== scroll.offset
    scroll.offset = offset
    return moved
  }

  /**
   * move steps a list's focus by rows, kept within the list, and scrolls it
   * into view; with no row focused, it focuses the first row shown. It reports
   * whether the focus moved.
   */
  move(mod: string, id: string, rows: number): boolean {
    // Find the place to focus.
    const scroll = this.find(mod, id)
    if (!scroll) return false
    const { row, total, viewport } = metricsOf(scroll)
    const wanted =
      scroll.at < 0 ? Math.floor(scroll.offset / row) : scroll.at + rows
    const at = within(wanted, 0, total - 1)
    if (total === 0 || at === scroll.at) return false

    // Focus it, and scroll by as little as shows it whole.
    scroll.at = at
    scroll.key = keyAt(scroll.node.list, at)
    scroll.offset = Math.min(
      at * row,
      Math.max(scroll.offset, (at + 1) * row - viewport),
    )
    return true
  }

  /** focus focuses the row that slot shows, and returns its key, or "". */
  focus(mod: string, id: string, slot: string): string {
    // The slot may show a row that the mod has since taken away.
    const scroll = this.find(mod, id)
    const key = scroll?.slots.get(slot) ?? ''
    const at = scroll ? placeOf(scroll.node.list, key) : -1
    if (!scroll || key === '' || at < 0) return ''
    scroll.key = key
    scroll.at = at
    return key
  }

  /** focused returns the key of the row a list focuses, or "". */
  focused(mod: string, id: string): string {
    return this.find(mod, id)?.key ?? ''
  }

  private find(mod: string, id: string): Scroll | undefined {
    return this.scrolls.get(mod)?.get(id)
  }

  /** settle keeps the scroll and the focus on their rows as rows change. */
  private settle(scroll: Scroll): void {
    // Keep the scroll inside the rows.
    const { total, end } = metricsOf(scroll)
    scroll.offset = Math.min(scroll.offset, end)

    // Find the focused row among those held, else where the host's echo puts
    // it. An echo of an earlier focus says nothing about this one.
    const list = scroll.node.list ?? {}
    const held = placeOf(list, scroll.key)
    if (scroll.key !== '' && held >= 0) scroll.at = held
    else if (scroll.key !== '' && list.focus === scroll.key) {
      if (list.focusAt === undefined) scroll.key = ''
      else scroll.at = list.focusAt
    }

    // Keep the place within the list, and take the key of the row there.
    scroll.at = Math.min(scroll.at, total - 1)
    if (scroll.key === '' && scroll.at >= 0) {
      scroll.key = keyAt(list, scroll.at)
    }
  }

  /** draw replaces the list id in nodes with its panels. */
  private draw(id: string, scroll: Scroll, nodes: Map<string, Node>): void {
    // The list clips one panel as tall as every row, moved up by the scroll.
    const { node, offset, key } = scroll
    const { row, total, viewport } = metricsOf(scroll)
    const list = node.list!
    const tall = `${id}~`
    scroll.slots = new Map()
    nodes.set(id, {
      ...node,
      kind: Kind.PANEL,
      list: undefined,
      style: {
        ...node.style,
        overflowX: Overflow.CLIP,
        overflowY: Overflow.CLIP,
      },
      children: [tall],
    })

    // The pool holds a panel for every row the viewport can show at once. The
    // row at each place takes the panel its place picks, if the host sent it.
    const pool = Math.ceil(viewport / row) + 1
    const shown = shownRows(scroll)
    for (let at = shown.first; at < shown.end; at++) {
      const each = rowAt(list, at)
      if (!each) continue
      const slot = `${tall}${at % pool}`
      scroll.slots.set(slot, each.key ?? '')
      const look: Style = {
        ...(each.key === key ? list.focusStyle : undefined),
        ...(each.key === list.selected ? list.selectedStyle : undefined),
        y: pixels(at * row),
        height: pixels(row),
      }
      drawRow(slot, each, list.row ?? [], look, nodes)
    }
    nodes.set(tall, {
      id: tall,
      kind: Kind.PANEL,
      style: { width: whole, height: pixels(total * row), y: pixels(-offset) },
      children: [...scroll.slots.keys()],
    })
  }

  /** ask tells the host the rows the screen needs next, and each new focus. */
  private ask(mod: string, id: string, scroll: Scroll): void {
    // Ask once for each window, and otherwise only when the focus changed.
    if (!this.window) return
    const held = heldRows(scroll.node.list)
    const { total } = metricsOf(scroll)
    const next = wantedRows(total, held, scroll.asked, shownRows(scroll))
    if (next) scroll.asked = next
    if (!next && scroll.key === scroll.told) return

    // Name the window last asked for, or the rows held before any was.
    const { first, end } =
      scroll.asked.end > scroll.asked.first
        ? scroll.asked
        : { first: held.first, end: Math.max(held.first + 1, held.end) }
    scroll.told = scroll.key
    this.window(mod, id, first, end - first, scroll.told)
  }
}

/** unscrolled returns the scroll of a list drawn for the first time. */
function unscrolled(): Scroll {
  return {
    node: {},
    offset: 0,
    laid: 0,
    waited: false,
    asked: { first: 0, end: 0 },
    key: '',
    at: -1,
    told: '',
    slots: new Map(),
  }
}

/** within keeps value within [low, high], low winning. */
function within(value: number, low: number, high: number): number {
  return Math.max(low, Math.min(high, value))
}

/** pixels returns a length of n pixels. */
function pixels(n: number) {
  return { value: { case: 'pixels' as const, value: n } }
}

/** whole is the length of a panel's whole parent. */
const whole = { value: { case: 'percent' as const, value: 100 } }

/** metricsOf returns the numbers scroll's list is laid out by. */
function metricsOf({ node, laid }: Scroll): Metrics {
  // A list not laid out yet shows its own pixel height, or a few rows.
  const row = Math.max(1, finite(node.list?.rowHeight))
  const total = node.list?.total ?? 0
  const height = node.style?.height?.value
  const own = height?.case === 'pixels' && height.value > 0 ? height.value : 0
  const viewport = laid || own || fallbackRows * row
  return { row, total, viewport, end: Math.max(0, total * row - viewport) }
}

/** heldRows returns the places of the rows the host sent. */
function heldRows(list: List | undefined): Span {
  const first = list?.first ?? 0
  return { first, end: first + (list?.rows?.length ?? 0) }
}

/** rowAt returns the row at a place, if the host sent it. */
function rowAt(list: List | undefined, at: number): Row | undefined {
  return list?.rows?.[at - (list.first ?? 0)]
}

/** keyAt returns the key of the row at a place, or "" when it is not held. */
function keyAt(list: List | undefined, at: number): string {
  return rowAt(list, at)?.key ?? ''
}

/** placeOf returns the place of the held row with key, or -1. */
function placeOf(list: List | undefined, key: string): number {
  const index = (list?.rows ?? []).findIndex((row) => row.key === key)
  return index < 0 ? -1 : (list?.first ?? 0) + index
}

/** shownRows returns the places a list shows. */
function shownRows(scroll: Scroll): Span {
  const { row, total, viewport } = metricsOf(scroll)
  const first = within(Math.floor(scroll.offset / row), 0, total)
  const end = Math.min(total, Math.ceil((scroll.offset + viewport) / row))
  return { first, end: Math.max(first, end) }
}

/**
 * wantedRows returns the window to ask for once neither the rows held nor the
 * window last asked for covers the rows shown with half a screen on either
 * side: the rows shown with a whole screen on either side. It returns null
 * while they cover that margin, so the next rows arrive before they scroll in,
 * and a scroll waiting on the host asks once.
 */
function wantedRows(
  total: number,
  held: Span,
  asked: Span,
  shown: Span,
): Span | null {
  // Ask for nothing while the rows held or asked for cover the margin.
  const screen = Math.max(1, shown.end - shown.first)
  const margin = Math.ceil(screen / 2)
  const from = Math.max(0, shown.first - margin)
  const to = Math.min(total, shown.end + margin)
  const covered = [held, asked].some(
    ({ first, end }) => first <= from && to <= end,
  )
  if (covered) return null

  // Ask for a screen on either side, at most maxWindow.
  const first = Math.max(0, shown.first - screen)
  return { first, end: Math.min(total, shown.end + screen, first + maxWindow) }
}

/** fill replaces each "{field}" in text with the row's field, or nothing. */
function fill(text: string, row: Row): string {
  return text.replace(
    /\{(\w+)\}/g,
    (_, field: string) => row.fields?.[field] ?? '',
  )
}

/**
 * drawRow adds the nodes of one row drawn from template, its root at slot
 * with look over the root's own style.
 */
function drawRow(
  slot: string,
  row: Row,
  template: readonly Node[],
  look: Style,
  nodes: Map<string, Node>,
): void {
  const name = (part: string) => (part === '' ? slot : `${slot}~${part}`)
  for (const each of template) {
    // Name the part within its row, and fill its text and variables.
    const node: Node = {
      ...each,
      id: name(each.id ?? ''),
      children: (each.children ?? []).map(name),
    }
    if (each.text) node.text = fill(each.text, row)
    for (const [key, value] of Object.entries(each.variables ?? {})) {
      node.variables = { ...node.variables, [key]: fill(value, row) }
    }

    // An image is a whole field or a fixed path.
    if (each.image && isImagePlaceholder(each.image)) {
      node.image = row.fields?.[each.image.slice(1, -1)] ?? ''
    }
    if (!each.id) node.style = { width: whole, ...each.style, ...look }
    nodes.set(node.id!, node)
  }
}
