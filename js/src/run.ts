// A mod's handlers for one event run in turn, and one that throws must not
// keep the event from the others.

import { log } from './host.gen.js'

/**
 * run calls one handler of event through call and returns its answer. A
 * handler that throws logs its error under the mod's name and answers
 * undefined, so one failing handler never stops the event's other handlers.
 */
export function run<R>(event: string, call: () => R): R | undefined {
  try {
    return call()
  } catch (error) {
    log(`${event} handler failed: ${String(error)}`)
    return undefined
  }
}

/**
 * each calls every handler of event in registration order through call, each
 * as run does.
 */
export function each<H>(
  event: string,
  handlers: readonly H[],
  call: (handler: H) => void,
): void {
  for (const handler of handlers) {
    run(event, () => call(handler))
  }
}
