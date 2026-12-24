// A fake $ that records what the renderer asks of the game.

import type { JsonObject } from '@aptre/protobuf-es-lite'

import { Screen } from '../../../src/wasm/ui/ui.pb.js'
import { FakePanel } from './panel.js'

/** handlers holds each panel's event handlers, as $.RegisterEventHandler keeps them. */
export const handlers = new Map<
  FakePanel,
  Map<string, (...args: unknown[]) => unknown>
>()

/** scheduled holds the callbacks $.Schedule holds. */
export const scheduled = new Map<number, () => void>()

/**
 * dispatched holds each event $.DispatchEvent sent, with its arguments, and
 * each sound played as a 'sound' event.
 */
export const dispatched: string[][] = []

/** messages holds each line $.Msg logged. */
export const messages: string[] = []

/** mouse is where $.MousePosition puts the pointer across the window. */
export const mouse = { x: 200 }

/** installPanorama forgets the last test's calls and installs a fake $. */
export function installPanorama() {
  // Forget the last test's calls.
  handlers.clear()
  scheduled.clear()
  dispatched.length = 0
  messages.length = 0
  mouse.x = 200

  // Hold what is scheduled until a test runs it.
  let handles = 0
  Object.assign(globalThis, {
    $: {
      Msg(...values: unknown[]) {
        messages.push(values.join(' '))
      },
      MousePosition() {
        return { x: mouse.x, y: 0 }
      },
      CreatePanel(
        ...args: [string, FakePanel, string, Record<string, string>?]
      ) {
        // The game's $.CreatePanel throws on a properties argument that is
        // not an object.
        const [type, parent, id, properties] = args
        if (args.length > 3 && !properties)
          throw new Error('CreatePanel() properties argument is not an object')

        // Attach the panel to its parent.
        const panel = new FakePanel(type, id, properties)
        panel.parent = parent
        parent.children.push(panel)

        // A text entry holds its placeholder in a child label.
        if (type === 'TextEntry') {
          const placeholder = new FakePanel('Label', 'PlaceholderText')
          placeholder.parent = panel
          panel.children.push(placeholder)
        }
        return panel
      },
      RegisterEventHandler(
        event: string,
        panel: FakePanel,
        handler: (...args: unknown[]) => unknown,
      ) {
        handlers.set(
          panel,
          (
            handlers.get(panel) ??
            new Map<string, (...args: unknown[]) => unknown>()
          ).set(event, handler),
        )
      },
      Schedule(_: number, callback: () => void) {
        scheduled.set(++handles, callback)
        return handles
      },
      CancelScheduled(handle: number) {
        scheduled.delete(handle)
      },
      DispatchEvent(...args: string[]) {
        dispatched.push(args)
      },
      PlaySound(sound: string) {
        dispatched.push(['sound', sound])
      },
      Localize(token: string, panel: FakePanel) {
        return `${token} ${JSON.stringify(panel.dialog)}`
      },
    },
  })
}

/** runScheduled runs each callback $.Schedule holds now, once. */
export function runScheduled() {
  const callbacks = [...scheduled.values()]
  scheduled.clear()
  for (const callback of callbacks) {
    callback()
  }
}

/** screen builds a screen with one mod's tree. */
export function screen(...nodes: JsonObject[]): Screen {
  return Screen.fromJson({ trees: [{ mod: 'arena', nodes }] })
}
