// The preview drags panels as Panorama does, from pointer events, so a
// script's drag handlers run in the same order with the same arguments:
//
//   DragStart(panel, settings)  on the pressed draggable panel, once the
//                               pointer moves; its handler sets the panel
//                               that follows the pointer.
//   DragEnter(panel, display)   on the panel the pointer moves onto.
//   DragLeave(panel, display)   on the panel the pointer moves off.
//   DragDrop(panel, display)    on the panel under the pointer at release.
//   DragEnd(panel, display)     on the dragged panel, last, whether or not a
//                               panel took the drop; its handler deletes the
//                               display panel when it made one.
//
// Each event goes to the panel, then to each panel above it, until a handler
// returns true. Each handler gets its own panel first, except for DragEnter,
// DragLeave and DragDrop, which get the innermost panel under the pointer, as
// in the game.

import type { DomPanel } from '../dom.js'

/**
 * DragSettings is the object the game passes a DragStart handler, which takes
 * the drag by setting displayPanel to the panel that follows the pointer, or
 * by returning true. offsetX and offsetY place that panel's top left the
 * given pixels up and left of the pointer; left at unset, the panel keeps the
 * point of the dragged panel the pointer took hold of.
 * removePositionBeforeDrop clears the position the drag gave the display
 * panel before DragDrop, so a drop handler that keeps it lays it out where it
 * puts it.
 */
export interface DragSettings<P> {
  removePositionBeforeDrop: boolean
  offsetX: number
  offsetY: number
  displayPanel: P | null
}

/** unset is the offset the game passes for one the handler leaves to it. */
export const unset = 2147483647

/**
 * DragHost is what a drag needs of a tree of panels. Positions are in the
 * units of the panel tree's top panel, which the display panel rides in.
 */
export interface DragHost<P> {
  /**
   * source returns the panel a press on panel drags: the nearest draggable
   * panel at or above it, if that one is enabled.
   */
  source(panel: P): P | null
  /**
   * fire runs panel's handler for event, then each handler above it, until
   * one returns true, and reports whether a handler returned true. Each
   * handler gets its own panel and value, except for DragEnter, DragLeave
   * and DragDrop, which get panel, the innermost panel under the pointer, as
   * in the game.
   */
  fire(panel: P, event: string, value: unknown): boolean
  /** origin is the panel's top left. */
  origin(panel: P): { x: number; y: number }
  /** lift shows display above every panel, where it takes no pointer. */
  lift(display: P): void
  /** place puts the lifted display's top left at x, y. */
  place(display: P, x: number, y: number): void
  /** settle clears the position place gave display. */
  settle(display: P): void
}

/** Dragging is a drag a DragStart handler took. */
interface Dragging<P> {
  readonly kind: 'dragging'
  readonly source: P
  readonly display: P | null
  readonly offsetX: number
  readonly offsetY: number
  readonly remove: boolean
  /** over is the panel under the pointer, which heard DragEnter last. */
  over: P | null
}

/**
 * DragState is a drag's progress: idle; pressed on a draggable panel but not
 * yet moved far enough to drag it; or dragging the display panel the source's
 * DragStart handler gave.
 */
export type DragState<P> =
  | { readonly kind: 'idle' }
  | { readonly kind: 'pressed'; readonly source: P; x: number; y: number }
  | Dragging<P>

/**
 * Drag follows one pointer's presses over a tree of panels and sends them
 * Panorama's drag events. It knows panels only through a DragHost, so it runs
 * on any tree, the page's or a test's.
 */
export class Drag<P> {
  private current: DragState<P> = { kind: 'idle' }

  /**
   * slop is how far the pointer moves before a press on a draggable panel
   * becomes a drag, so a click on one still activates it.
   */
  constructor(
    private readonly host: DragHost<P>,
    private readonly slop = 4,
  ) {}

  /** state is the drag's progress. */
  get state(): DragState<P> {
    return this.current
  }

  /**
   * press takes the pointer's press on panel at x, y with button, and
   * reports whether it landed in a draggable panel, which a drag may start
   * from. The primary and right buttons can. A right press that never
   * moves past the slop is a context menu on release, not a drag.
   */
  press(panel: P | null, x: number, y: number, button = 0): boolean {
    // Hold the nearest draggable panel, while no drag runs.
    if (
      (button !== 0 && button !== 2) ||
      this.current.kind !== 'idle' ||
      panel === null
    )
      return false
    const source = this.host.source(panel)
    if (source === null) return false
    this.current = { kind: 'pressed', source, x, y }
    return true
  }

  /** move takes the pointer's move to x, y, over panel. */
  move(panel: P | null, x: number, y: number): void {
    // A press becomes a drag past the slop; a drag carries its panel.
    const state = this.current
    if (state.kind === 'pressed') {
      if (Math.hypot(x - state.x, y - state.y) >= this.slop)
        this.start(state, panel, x, y)
      return
    }
    if (state.kind !== 'dragging') return
    if (state.display !== null)
      this.host.place(state.display, x - state.offsetX, y - state.offsetY)
    this.hover(state, panel)
  }

  /**
   * release takes the pointer's release over panel, and reports whether it
   * ended a drag, so the press is not also a click.
   */
  release(panel: P | null): boolean {
    // A press that never became a drag is a click; a drag drops where the
    // pointer is, then ends.
    const state = this.current
    if (state.kind !== 'dragging') {
      this.current = { kind: 'idle' }
      return false
    }
    this.hover(state, panel)
    if (state.remove && state.display !== null) this.host.settle(state.display)
    if (state.over !== null)
      this.host.fire(state.over, 'DragDrop', state.display)
    this.end(state)
    return true
  }

  /** cancel ends a drag with no drop, as when the pointer is lost. */
  cancel(): void {
    const state = this.current
    this.current = { kind: 'idle' }
    if (state.kind === 'dragging') this.end(state)
  }

  // start asks the pressed source's handlers to take the drag, and lifts the
  // display panel they give at the pointer's x, y, over panel.
  private start(
    pressed: Extract<DragState<P>, { kind: 'pressed' }>,
    panel: P | null,
    x: number,
    y: number,
  ): void {
    // Without a handler that takes it, the press stays a press.
    const { source } = pressed
    const settings: DragSettings<P> = {
      removePositionBeforeDrop: true,
      offsetX: unset,
      offsetY: unset,
      displayPanel: null,
    }
    this.current = { kind: 'idle' }
    const took = this.host.fire(source, 'DragStart', settings)
    const display = settings.displayPanel ?? null
    if (!took && display === null) return

    // Hold the display panel where the press took hold of the source,
    // unless the handler gave an offset.
    const origin = this.host.origin(source)
    const offset = (given: number, from: number) =>
      given === unset ? from : Number(given)
    const state: Dragging<P> = {
      kind: 'dragging',
      source,
      display,
      offsetX: offset(settings.offsetX, pressed.x - origin.x),
      offsetY: offset(settings.offsetY, pressed.y - origin.y),
      remove: Boolean(settings.removePositionBeforeDrop),
      over: null,
    }
    this.current = state
    if (display !== null) {
      this.host.lift(display)
      this.host.place(display, x - state.offsetX, y - state.offsetY)
    }
    this.hover(state, panel)
  }

  // end leaves the panel under the drag, then tells the source it is over.
  private end(state: Dragging<P>): void {
    this.current = { kind: 'idle' }
    this.hover(state, null)
    this.host.fire(state.source, 'DragEnd', state.display)
  }

  // hover moves the drag onto panel, leaving the panel it was over first.
  private hover(state: Dragging<P>, panel: P | null): void {
    // Leave the old panel before entering the new one.
    if (panel === state.over) return
    const left = state.over
    state.over = panel
    if (left !== null) this.host.fire(left, 'DragLeave', state.display)
    if (panel !== null) this.host.fire(panel, 'DragEnter', state.display)
  }
}

/**
 * Drags runs the page's drags from its pointer events. It keeps mouse at the
 * pointer's position in window pixels, as Panorama's MousePosition reports
 * it, which a script reads while it drags.
 */
export class Drags {
  private readonly drag = new Drag<DomPanel>({
    source: (panel) => {
      let source: DomPanel | null = panel
      while (source && !source.IsDraggable()) source = source.GetParent()
      return source?.enabled ? source : null
    },
    fire: (panel, event, value) => panel.fire(event, value),
    origin: (panel) => {
      const bounds = panel.element.getBoundingClientRect()
      return stage(top(panel), bounds.left, bounds.top)
    },
    lift: (display) => {
      // The display panel rides above every panel and takes no pointer, so
      // the panel under it hears the drag.
      display.keepSheets()
      top(display).element.append(display.element)
      display.element.style.pointerEvents = 'none'
      display.applyStyle({ zIndex: '1001' })
    },
    place: (display, x, y) => {
      if (!display.IsValid()) return
      display.applyStyle({ x: `${Math.round(x)}px`, y: `${Math.round(y)}px` })
    },
    settle: (display) => {
      if (!display.IsValid()) return
      display.applyStyle({ x: '', y: '' })
    },
  })

  /** pointer is the pointer that pressed, while a press or drag runs. */
  private pointer = -1
  /** root is the top panel the press is on, whose units the drag uses. */
  private root: DomPanel | null = null
  /** pressed is the panel the press landed on, whose text a drag clears. */
  private pressed: DomPanel | null = null
  private watching = false

  /**
   * panelAt returns the panel an element belongs to, or the nearest panel
   * above it.
   */
  constructor(
    private readonly mouse: { x: number; y: number },
    private readonly panelAt: (element: Element | null) => DomPanel | null,
  ) {}

  /** watch starts listening to the page's pointer, once. */
  watch(): void {
    // Listen once, and only on a page.
    if (this.watching || typeof document === 'undefined') return
    this.watching = true

    // Follow the pointer.
    document.addEventListener('pointerdown', (event) => this.down(event), true)
    document.addEventListener('pointermove', (event) => this.move(event), true)
    document.addEventListener('pointerup', (event) => this.up(event), true)
    document.addEventListener('pointercancel', () => this.cancel(), true)

    // The browser drags selected text, or an image, on its own, with its own
    // ghost and no-drop cursor, instead of the panel drag. Stop that, so a
    // press that moves drags the panel.
    document.addEventListener(
      'dragstart',
      (event) => event.preventDefault(),
      true,
    )

    // Let Escape end a drag.
    document.addEventListener('keydown', (event) => {
      if (event.key === 'Escape') this.cancel()
    })
  }

  // down presses the nearest enabled draggable panel under the pointer.
  private down(event: PointerEvent): void {
    // The primary and right buttons can drag, and only when no drag runs.
    // A right press that stays inside the slop is a context menu instead.
    this.point(event)
    if (
      (event.button !== 0 && event.button !== 2) ||
      this.drag.state.kind !== 'idle'
    )
      return

    // A press on a number entry's + or - button steps it, and starts no drag.
    const target = event.target as Element | null
    if (target?.closest?.('.p-NumberEntryStep')) return

    // Press the panel under the pointer.
    const panel = this.panelAt(target)
    if (!panel) return
    const root = top(panel)
    const { x, y } = stage(root, event.clientX, event.clientY)
    if (!this.drag.press(panel, x, y, event.button)) return
    this.pressed = panel
    this.pointer = event.pointerId
    this.root = root

    // Keep the browser from selecting text or dragging an image instead. A
    // text field keeps its own press, so it takes focus and places the caret.
    // A right press is left alone here: preventing it would also swallow the
    // context menu when the pointer never moves far enough to drag.
    if (event.button === 2) return
    if (
      !(target instanceof HTMLInputElement) &&
      !(target instanceof HTMLTextAreaElement)
    )
      event.preventDefault()
  }

  // move carries the drag with the pointer that pressed.
  private move(event: PointerEvent): void {
    // Follow only the pointer that pressed.
    this.point(event)
    if (!this.root || event.pointerId !== this.pointer) return

    // Move the drag, and keep the browser from selecting text under it.
    const { x, y } = stage(this.root, event.clientX, event.clientY)
    this.drag.move(this.under(event), x, y)
    if (this.drag.state.kind === 'dragging') clearTextSelection(this.pressed)
  }

  // up drops where the pointer is, and keeps the release from clicking
  // there after a drag.
  private up(event: PointerEvent): void {
    // Follow only the pointer that pressed.
    this.point(event)
    if (!this.root || event.pointerId !== this.pointer) return

    // Drop, and forget the press. A right drag is not also a context menu.
    this.root = null
    if (this.drag.release(this.under(event))) {
      swallowClick()
      if (event.button === 2) swallowContextMenu()
      // The browser can select a text field's text while the drag runs, so
      // clear it again once the drag is over.
      clearTextSelection(this.pressed)
    }
    this.pressed = null
  }

  // cancel ends a drag with no drop, as when the pointer is lost or the
  // player presses Escape.
  private cancel(): void {
    // End the drag, clear its text selection, and forget the press.
    const wasDragging = this.drag.state.kind === 'dragging'
    this.root = null
    this.drag.cancel()
    if (wasDragging) clearTextSelection(this.pressed)
    this.pressed = null
  }

  // under returns the panel under the pointer, past the display panel.
  private under(event: PointerEvent): DomPanel | null {
    return this.panelAt(document.elementFromPoint(event.clientX, event.clientY))
  }

  // point keeps mouse at the pointer.
  private point(event: PointerEvent): void {
    this.mouse.x = event.clientX
    this.mouse.y = event.clientY
  }
}

// stage converts a window position to the units of root, the page's top
// panel, which may be scaled on the page.
function stage(root: DomPanel, x: number, y: number): { x: number; y: number } {
  const bounds = root.element.getBoundingClientRect()
  const scale = bounds.width / (root.element.offsetWidth || 1)
  return { x: (x - bounds.left) / scale, y: (y - bounds.top) / scale }
}

// top returns the page's top panel above panel.
export function top(panel: DomPanel): DomPanel {
  let each = panel
  for (let parent = each.GetParent(); parent; parent = parent.GetParent()) {
    each = parent
  }
  return each
}

// clearTextSelection drops any text the browser selected in a text field of
// the dragged panel, so it does not stay highlighted and the next press does
// not drag the text itself. The field keeps focus, so typing still works.
function clearTextSelection(pressed: DomPanel | null): void {
  // Find the dragged panel and the focused field.
  if (typeof document === 'undefined') return
  const active = document.activeElement
  let source: DomPanel | null = pressed
  while (source && !source.IsDraggable()) source = source.GetParent()
  if (
    source &&
    (active instanceof HTMLInputElement ||
      active instanceof HTMLTextAreaElement) &&
    source.element.contains(active)
  ) {
    // Collapse the field's own selection, which getSelection does not reach.
    try {
      active.setSelectionRange(active.value.length, active.value.length)
    } catch {
      // Some input types have no text selection.
    }
  }
  document.getSelection()?.removeAllRanges()
}

// swallowClick drops the click the browser sends after a drag's release.
function swallowClick(): void {
  const swallow = (event: Event) => event.stopPropagation()
  document.addEventListener('click', swallow, { capture: true, once: true })
  // A release with no click leaves nothing to swallow.
  setTimeout(() => document.removeEventListener('click', swallow, true), 0)
}

// swallowContextMenu drops the context menu the browser sends after a right
// drag's release, so the drag is not also an oncontextmenu.
function swallowContextMenu(): void {
  const swallow = (event: Event) => {
    event.preventDefault()
    event.stopPropagation()
  }
  document.addEventListener('contextmenu', swallow, {
    capture: true,
    once: true,
  })
  setTimeout(
    () => document.removeEventListener('contextmenu', swallow, true),
    0,
  )
}
