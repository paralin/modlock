// The preview drags panels as Panorama does, from pointer events, so a
// script's drag handlers run in the same order with the same arguments:
//
//   DragStart(id, callbacks)  on the pressed draggable panel, once the
//                             pointer moves; its handler sets the panel
//                             that follows the pointer and returns true.
//   DragEnter(id, display)    on the panel the pointer moves onto.
//   DragLeave(id, display)    on the panel the pointer moves off.
//   DragDrop(id, display)     on the panel under the pointer at release.
//   DragEnd(id, display)      on the dragged panel, last, whether or not a
//                             panel took the drop; its handler deletes the
//                             display panel when it made one.
//
// Each event goes to the panel, then to each panel above it, until a handler
// returns true.

import type { DomPanel } from './dom.js'

/**
 * DragCallbacks is what DragStart hands its handler: the panel that follows
 * the pointer, and the pointer's offset from that panel's top left corner.
 */
export interface DragCallbacks {
  displayPanel: DomPanel | null
  offsetX: number
  offsetY: number
}

/** Drag is the page's one drag, by state. */
type Drag =
  | { readonly state: 'idle' }
  // The pointer went down on a draggable panel and has not moved far yet.
  | {
      readonly state: 'pressed'
      readonly source: DomPanel
      readonly pointer: number
      readonly x: number
      readonly y: number
    }
  // DragStart took the drag; target is the panel under the pointer.
  | {
      readonly state: 'dragging'
      readonly source: DomPanel
      readonly pointer: number
      readonly callbacks: DragCallbacks
      target: DomPanel | null
    }

// slop is how far, in window pixels, the pointer moves before a press on a
// draggable panel becomes a drag, so a click on one still activates it.
const slop = 4

/**
 * Drags turns the page's pointer events into Panorama's drag events. It
 * keeps mouse at the pointer's position in window pixels, as Panorama's
 * MousePosition reports it, which a script reads while it drags.
 */
export class Drags {
  private drag: Drag = { state: 'idle' }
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

    // Follow the pointer, and let Escape end a drag.
    document.addEventListener('pointerdown', (event) => this.down(event), true)
    document.addEventListener('pointermove', (event) => this.move(event), true)
    document.addEventListener('pointerup', (event) => this.up(event), true)
    document.addEventListener('pointercancel', () => this.cancel(), true)
    document.addEventListener('keydown', (event) => {
      if (event.key === 'Escape') this.cancel()
    })
  }

  // down presses the nearest enabled draggable panel under the pointer.
  private down(event: PointerEvent): void {
    // Take only the primary button, and only when no drag runs.
    this.point(event)
    if (event.button !== 0 || this.drag.state !== 'idle') return
    let source = this.panelAt(event.target as Element | null)
    while (source && !source.IsDraggable()) source = source.GetParent()
    if (!source?.enabled) return

    // Keep the browser from selecting text or dragging an image instead.
    event.preventDefault()
    this.drag = {
      state: 'pressed',
      source,
      pointer: event.pointerId,
      x: event.clientX,
      y: event.clientY,
    }
  }

  // move starts the drag past the slop, then carries its display panel and
  // tells the panels the pointer crosses.
  private move(event: PointerEvent): void {
    // Follow only the pointer that pressed.
    this.point(event)
    const drag = this.drag
    if (drag.state === 'idle' || drag.pointer !== event.pointerId) return

    // A press becomes a drag past the slop; a drag carries its panel.
    if (drag.state === 'pressed') {
      const moved = Math.hypot(event.clientX - drag.x, event.clientY - drag.y)
      if (moved >= slop) this.start(drag.source, drag.pointer)
      return
    }
    this.carry(drag.callbacks)
    this.over(drag, this.under(event))
  }

  // start asks the pressed panel's handlers to take the drag, and lifts the
  // display panel they give above the page.
  private start(source: DomPanel, pointer: number): void {
    // Without a handler that takes it, the press stays a press.
    const callbacks: DragCallbacks = {
      displayPanel: null,
      offsetX: 0,
      offsetY: 0,
    }
    if (!source.fire('DragStart', callbacks)) {
      this.drag = { state: 'idle' }
      return
    }

    // The display panel rides above every panel and takes no pointer, so
    // the panel under it hears the drag.
    const display = callbacks.displayPanel
    if (display) {
      top(source).element.append(display.element)
      display.element.style.pointerEvents = 'none'
      display.style.zIndex = '1001'
    }
    this.drag = { state: 'dragging', source, pointer, callbacks, target: null }
    this.carry(callbacks)
  }

  // up drops on the panel under the pointer and ends the drag.
  private up(event: PointerEvent): void {
    // A release of a press that never moved is a click.
    this.point(event)
    const drag = this.drag
    if (drag.state === 'idle' || drag.pointer !== event.pointerId) return
    if (drag.state === 'pressed') {
      this.drag = { state: 'idle' }
      return
    }

    // Drop where the pointer is, and keep the release from clicking there.
    this.over(drag, this.under(event))
    const display = drag.callbacks.displayPanel
    drag.target?.fire('DragDrop', display)
    this.end(drag)
    swallowClick()
  }

  // cancel ends a drag with no drop, as when the pointer is lost or the
  // player presses Escape.
  private cancel(): void {
    // A press just ends; a drag leaves its target and ends.
    const drag = this.drag
    if (drag.state === 'pressed') this.drag = { state: 'idle' }
    if (drag.state !== 'dragging') return
    this.over(drag, null)
    this.end(drag)
  }

  // end leaves the target and tells the dragged panel the drag is over.
  private end(drag: Extract<Drag, { state: 'dragging' }>): void {
    // Leave the target, then end on the dragged panel once idle.
    const display = drag.callbacks.displayPanel
    drag.target?.fire('DragLeave', display)
    drag.target = null
    this.drag = { state: 'idle' }
    drag.source.fire('DragEnd', display)
  }

  // over moves the drag's target to panel, leaving the last one first.
  private over(
    drag: Extract<Drag, { state: 'dragging' }>,
    panel: DomPanel | null,
  ): void {
    // Leave the old target before entering the new one.
    if (panel === drag.target) return
    const display = drag.callbacks.displayPanel
    drag.target?.fire('DragLeave', display)
    drag.target = panel
    panel?.fire('DragEnter', display)
  }

  // under returns the panel under the pointer, past the display panel.
  private under(event: PointerEvent): DomPanel | null {
    const element = document.elementFromPoint(event.clientX, event.clientY)
    return this.panelAt(element)
  }

  // carry puts the display panel at the pointer, less the offsets, in the
  // units of the page's top panel.
  private carry(callbacks: DragCallbacks): void {
    // Measure the top panel's scale on the page.
    const display = callbacks.displayPanel
    if (!display?.IsValid()) return
    const screen = top(display).element
    const bounds = screen.getBoundingClientRect()
    const scale = bounds.width / (screen.offsetWidth || 1)

    // Put the display panel's corner the offsets from the pointer.
    const x = (this.mouse.x - bounds.left) / scale - callbacks.offsetX
    const y = (this.mouse.y - bounds.top) / scale - callbacks.offsetY
    display.style.x = `${Math.round(x)}px`
    display.style.y = `${Math.round(y)}px`
  }

  // point keeps mouse at the pointer.
  private point(event: PointerEvent): void {
    this.mouse.x = event.clientX
    this.mouse.y = event.clientY
  }
}

// top returns the page's top panel above panel.
export function top(panel: DomPanel): DomPanel {
  let each = panel
  for (let parent = each.GetParent(); parent; parent = parent.GetParent()) {
    each = parent
  }
  return each
}

// swallowClick drops the click the browser sends after a drag's release.
function swallowClick(): void {
  const swallow = (event: Event) => event.stopPropagation()
  document.addEventListener('click', swallow, { capture: true, once: true })
  // A release with no click leaves nothing to swallow.
  setTimeout(() => document.removeEventListener('click', swallow, true), 0)
}
