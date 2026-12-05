// Entrypoint for worker scripts (imported as `modlock/worker`). A worker runs
// in an isolated interpreter on a host background thread with no game access
// (only logging and reading mod files are permitted). Requests execute
// sequentially in FIFO order and share in-memory state across calls; if a
// request exceeds its time or memory budget, the interpreter resets and
// restarts on the next request.
//
//   import { serve } from 'modlock/worker'
//   import { answer } from './table.js'
//
//   serve(answer)
//
// workers.ts is the mod's side.

import { Call, Reply } from '../../src/wasm/wasm.pb.js'
import {
  bind,
  deliver,
  serveEvents,
  type Dispatch,
  type Transport,
} from './host.js'

export { log, readFile, readFileBytes } from './host.gen.js'

/** Handle answers one request with the bytes the mod receives. */
export type Handle = (request: Uint8Array) => Uint8Array

/** Bridge is what the QuickJS runtime installs as __modlock. */
interface Bridge {
  hostCall: Transport
  event?: Dispatch
}

/**
 * serve answers each request the mod sends this worker with handle. A
 * request whose handle throws ends the mod's call with the error, and the
 * worker answers the next one.
 */
export function serve(handle: Handle): void {
  // Send host calls through the interpreter's bridge, then answer the
  // host's events with handle.
  const bridge = (globalThis as unknown as { __modlock: Bridge }).__modlock
  const host: Transport = (call) => bridge.hostCall(call)
  bind(host)
  serveEvents((encoded) => {
    // The host starts the worker once, then sends each request.
    const call = Call.fromBinary(encoded)
    if (call.method !== 'Request') {
      return Reply.toBinary({})
    }
    try {
      return Reply.toBinary({
        response: handle(call.request ?? new Uint8Array()),
      })
    } catch (error) {
      return Reply.toBinary({ error: String(error) })
    }
  })
  bridge.event = (call) => {
    bind(host)
    return deliver(call)
  }
}
