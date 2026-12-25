// The page a mod's interface draws on in a browser: the $ a Drawing and a
// layout's scripts see, made of DomPanels, and what those panels share, which
// is the pointer's drags, the tooltips, the context menus and the layouts.

import type { Panorama } from '../src/draw.js'
import { LayoutLoader } from './layout/loader.js'
import { control } from './panel/controls.js'
import { Drags } from './panel/drag.js'
import { DomPanel, mouse, setPage } from './panel/panel.js'
import {
  contextContents,
  dismissAllContextMenus,
  mountContextMenu,
} from './popup/context-menu.js'
import { tooltipEvents, Tooltips } from './popup/tooltips.js'
import { backgroundSize } from './style/image.js'

export { DomPanel }

/** Listener is a layout script's handler for an event nothing handled. */
interface Listener {
  readonly event: string
  readonly handler: (...values: unknown[]) => void
  readonly context: DomPanel
}

/**
 * listeners holds the layout scripts' handlers in registration order. One
 * whose layout left the page hears nothing more.
 */
const listeners = new Set<Listener>()

/** command passes on the console commands the scripts dispatch. */
let command: (line: string) => void = () => {}

/**
 * onCommand passes each console command a layout's script dispatches, such
 * as a press for its mod, to handler.
 */
export function onCommand(handler: (line: string) => void): void {
  command = handler
}

/**
 * domPanorama is the part of Panorama a Drawing uses, on DomPanels. Debug
 * messages go to the console; a button's press reaches the page through the
 * Drawing's Press, and a layout's through onCommand.
 */
export const domPanorama = {
  MousePosition: () => mouse,
  RegisterEventHandler(
    event: string,
    panel: DomPanel,
    handler: () => boolean | void,
  ) {
    panel.SetPanelEvent(event, handler)
  },
  CreatePanel(
    type: string,
    parent: DomPanel,
    id: string,
    properties?: Record<string, string>,
  ): DomPanel {
    // Make the panel, on a form element for an input, then show its scaling,
    // hero and account as the page can.
    const panel = new DomPanel(type, id, control(type, properties ?? {}))
    panel.SetParent(parent)

    // A context menu is built for whatever asked, then lifted out of the
    // anchor. oncontextmenu does not do this itself.
    if (type === 'ContextMenuScript') mountContextMenu(panel, parent)
    if (properties?.allowtextselection === 'true') {
      panel.element.style.userSelect = 'text'
    }
    if (properties?.scaling) {
      panel.element.style.backgroundSize = backgroundSize(properties.scaling)
    }
    if (properties?.heroid) {
      panel.SetHeroID(Number(properties.heroid))
    }
    if (properties?.accountid) {
      panel.element.dataset.account = properties.accountid
    }
    return panel
  },
  Localize: (token: string, panel: DomPanel) => panel.localize(token),
  // A console command goes to the page, a tooltip event shows or hides a
  // tooltip, and other events reach the layout scripts listening for them.
  DispatchEvent(event: string, ...values: unknown[]) {
    // A console command, such as a layout's press, is the page's alone.
    if (event === 'CitadelConCommand') {
      command(typeof values[0] === 'string' ? values[0] : '')
      return
    }

    // Close every context menu. The event is not a right click; a script
    // dispatches it when its menus should go.
    if (event === 'DismissAllContextMenus') dismissAllContextMenus()

    // Each live layout listening hears the event, and one that throws does
    // not keep it from the rest.
    for (const listener of listeners) {
      const { context } = listener
      if (!context.IsValid() || !context.element.isConnected) {
        listeners.delete(listener)
      } else if (listener.event === event) {
        try {
          listener.handler(...values)
        } catch (error: unknown) {
          console.debug(`layout script ${event}:`, error)
        }
      }
    }

    // A tooltip shows beside the panel it names, by panel or by id.
    if (!tooltipEvents.has(event)) return
    const [named, ...rest] = values
    const panel =
      named instanceof DomPanel
        ? named
        : typeof named === 'string' && named
          ? DomPanel.of(
              document.querySelector(`[data-id="${CSS.escape(named)}"]`),
            )
          : null
    if (panel) tooltips.dispatch(event, panel, rest)
  },
  Msg(...values: unknown[]) {
    console.debug(...values)
  },
  Schedule(seconds: number, callback: () => void) {
    // The game runs a callback for the next frame after it draws this one, so
    // wait for the page to paint, or a style set now never eases to the next.
    if (seconds > 0) setTimeout(callback, seconds * 1000)
    else requestAnimationFrame(() => requestAnimationFrame(callback))
  },
} satisfies Panorama

/** drags runs the page's drags from its pointer events. */
const drags = new Drags(mouse, (element) => DomPanel.at(element))

/** tooltips shows the tooltips the page's panel events ask for. */
const tooltips = new Tooltips()

/** loader loads the layouts the page's panels ask for. */
const loader = new LayoutLoader(
  (event, panel, values) => domPanorama.DispatchEvent(event, panel, ...values),
  (panel) => layoutPanorama(panel),
)

/**
 * layoutPanorama is the $ a layout's scripts see: domPanorama with context as
 * the panel the layout loaded into, timers it can cancel, and handlers for
 * the events nothing else handles. Called with a selector #id, it finds that
 * panel in context's subtree.
 */
export function layoutPanorama(context: DomPanel) {
  const find = (selector: string) =>
    selector.startsWith('#')
      ? context.FindChildTraverse(selector.slice(1))
      : null
  return Object.assign(find, domPanorama, {
    GetContextPanel: () => context,
    Schedule: (seconds: number, callback: () => void) =>
      setTimeout(callback, seconds * 1000),
    CancelScheduled: (handle: ReturnType<typeof setTimeout>) =>
      clearTimeout(handle),
    RegisterForUnhandledEvent(
      event: string,
      handler: (...values: unknown[]) => void,
    ) {
      const listener = { event, handler, context }
      listeners.add(listener)
      return listener
    },
    UnregisterForUnhandledEvent(_event: string, listener: Listener) {
      listeners.delete(listener)
    },
  })
}

/**
 * cancel runs oncancel, on Escape, on the focused panel or the nearest one
 * above it that has it, once. A context menu is not special: it goes only when
 * a focused descendant reaches an oncancel that deletes it.
 */
function cancel(event: KeyboardEvent): void {
  if (event.key !== 'Escape') return
  DomPanel.at(document.activeElement)?.bubble('oncancel', () => {
    event.preventDefault()
    event.stopPropagation()
  })
}

/** watching is true once the page listens to its own input. */
let watching = false

setPage({
  watch() {
    if (watching) return
    watching = true
    drags.watch()
    document.addEventListener('keydown', cancel)
  },
  dismissMenus: dismissAllContextMenus,
  menuContents: contextContents,
  loadLayout: (panel, url) => loader.load(panel, url),
  loadSnippet: (panel, name) => loader.loadSnippet(panel, name),
})
