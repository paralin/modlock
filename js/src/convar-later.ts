// A client console variable query ends in a later frame, with the
// ConvarAnswered event carrying its number. This module holds no promise, so
// a mod that only reads console variables through callbacks still compiles
// with scriptc; convar.ts wraps it in promises.

import {
  type ConvarAnsweredEvent,
  type ConvarMiss,
  type Player,
} from './host.gen.js'
import { after } from './timer.js'

/**
 * ConvarAnswer ends one console variable query: with the variable's value as
 * text, or with the miss that says why there is none. A miss is timeout (no
 * answer in time, or one the host could not read), left (the player
 * disconnected or another player took the slot), refused (the client has no
 * such variable, or will not tell) or unavailable (the host could not ask,
 * as for a bot or a player still joining).
 */
export type ConvarAnswer =
  | { readonly value: string; readonly miss?: undefined }
  | { readonly value?: undefined; readonly miss: Exclude<ConvarMiss, 'none'> }

/** ConvarDone receives one query's answer. */
export type ConvarDone = (answer: ConvarAnswer) => void

/** waiting maps each started query's number to the function its end runs. */
const waiting = new Map<bigint, ConvarDone>()

/**
 * queryConvarLater asks player's client for the value of its console
 * variable name and returns at once; done runs in a later frame with the
 * answer, once, while the mod runs. The query waits timeoutMilliseconds, at
 * most 30 seconds, which zero also means.
 */
export function queryConvarLater(
  player: Player,
  name: string,
  done: ConvarDone,
  timeoutMilliseconds = 0,
): void {
  // A query the host refuses to start ends in the next frame as well, so
  // done never runs before this returns.
  const query = player.startConvarQuery(
    name,
    Math.max(0, Math.floor(timeoutMilliseconds)),
  )
  if (query === undefined) {
    after(0, () => done({ miss: 'unavailable' }))
    return
  }
  waiting.set(query, done)
}

/** endConvarQuery ends the query event names, once. */
export function endConvarQuery(event: ConvarAnsweredEvent): void {
  // A number the mod no longer waits for is ignored.
  const done = waiting.get(event.query)
  if (!done) {
    return
  }
  waiting.delete(event.query)
  done(
    event.miss && event.miss !== 'none'
      ? { miss: event.miss }
      : { value: event.value },
  )
}
