// A panel event such as oncontextmenu or oncancel bubbles. The innermost
// enabled panel with a handler for it runs that handler, with no arguments,
// and the panels above it do not. A layout attribute and a script's
// SetPanelEvent or RegisterEventHandler store the same handler.

/** BubbleHost is what a bubbling event needs of a tree of panels. */
export interface BubbleHost<P> {
  /** parent is the panel above panel, if any. */
  parent(panel: P): P | null
  /** enabled is whether panel takes the event. */
  enabled(panel: P): boolean
  /** handler is panel's handler for the event, if it has one. */
  handler(panel: P): ((...args: unknown[]) => boolean | void) | undefined
}

/**
 * bubble runs the handler of the innermost enabled panel at or above panel
 * that has one, and reports whether one ran. claim runs just before it, so
 * the page can keep the browser's own action, such as its menu, from
 * happening. A handler that returns false still keeps the panels above it
 * from running.
 */
export function bubble<P>(
  panel: P | null,
  host: BubbleHost<P>,
  claim?: () => void,
): boolean {
  for (let at: P | null = panel; at; at = host.parent(at)) {
    const handler = host.enabled(at) ? host.handler(at) : undefined
    if (!handler) continue
    claim?.()
    handler()
    return true
  }
  return false
}
