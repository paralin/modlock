// A right click runs oncontextmenu as a click runs onactivate. The handler
// belongs to the innermost enabled panel that has one, and it is called
// with no arguments. A layout attribute and a script's SetPanelEvent or
// RegisterEventHandler store that same handler. The page hides the
// browser's menu before the handler runs.

/**
 * ContextHost is what a right click needs of a tree of panels.
 */
export interface ContextHost<P> {
  /** parent is the panel above panel, if any. */
  parent(panel: P): P | null
  /** enabled is whether panel takes a right click. */
  enabled(panel: P): boolean
  /**
   * handler is panel's oncontextmenu, if it has one. The layout attribute
   * and a script's SetPanelEvent or RegisterEventHandler are that handler.
   */
  handler(panel: P): ((...args: unknown[]) => boolean | void) | undefined
}

/**
 * contextMenu runs the oncontextmenu a right click on panel triggers, and
 * reports whether a handler ran. hide runs first when one will, so the page
 * can keep the browser's menu from showing. The handler is called with no
 * arguments, as onactivate is, and a handler that returns false still keeps
 * the panels above it from running.
 */
export function contextMenu<P>(
  panel: P | null,
  host: ContextHost<P>,
  hide?: () => void,
): boolean {
  // Walk up from the panel under the pointer. A disabled panel, and one
  // with no handler, lets the panel above it hear the click.
  for (let at: P | null = panel; at; at = host.parent(at)) {
    if (!host.enabled(at)) continue
    const handler = host.handler(at)
    if (!handler) continue

    // Hide the browser menu before the handler, and call it with no
    // arguments, as onactivate is. Returning false still keeps the panels
    // above it from running.
    hide?.()
    handler()
    return true
  }
  return false
}
