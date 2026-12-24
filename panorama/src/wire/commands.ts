// The console commands that carry what a player does in a mod's interface to
// the server. The game server hears each with the player who sent it. A
// command for a mod or a node the host would refuse is empty.

import { ActionPhase, type UiInputEvent } from '../../../src/wasm/ui/ui.pb.js'
import { clamp, finite } from '../draw/number.js'
import { base64Url, isNodeId, isSlug, utf8 } from './text.js'

/** maxKey is the most bytes a list row's key holds. */
export const maxKey = 64

/** maxInput is the most text the host takes from an entry, in bytes. */
const maxInput = 240

/** InputValue is the value a player gives one of a mod's inputs. */
export type InputValue = Exclude<
  UiInputEvent['value'],
  { case: undefined } | undefined
>

/**
 * pressCommand is the console command that presses node in mod's interface.
 * The game server hears it with the sending player, so any player's game can
 * press by running it.
 */
export function pressCommand(mod: string, node: string): string {
  if (isSlug(mod) && isNodeId(node)) {
    return `modlockpress ${mod} ${node}`
  }
  return ''
}

/**
 * inputCommand is the console command that sends value to the input node in
 * mod's interface, as pressCommand sends a press: text as unpadded base64url
 * of its UTF-8, cut to the 240 bytes the host takes, a number in decimal, a
 * toggle's state as 1 or 0, a choice as its index, a wheel step as
 * wheel:direction:fraction, a hold on a range's handle as
 * range:phase:handle, which a move or release follows with every handle's
 * value, and a list's chosen row as row: and its key in unpadded base64url.
 */
export function inputCommand(
  mod: string,
  node: string,
  value: InputValue,
): string {
  if (isSlug(mod) && isNodeId(node)) {
    return `modlockinput ${mod} ${node} ${encodeInput(value)}`
  }
  return ''
}

/**
 * windowCommand is the console command that asks for the run of rows of the
 * list node in mod's interface that starts at first and is count long, and
 * names the focused row's key, if any, in unpadded base64url.
 */
export function windowCommand(
  mod: string,
  node: string,
  first: number,
  count: number,
  focus: string,
): string {
  if (!isSlug(mod) || !isNodeId(node)) return ''
  const window = `modlockwindow ${mod} ${node} ${first} ${count}`
  return focus === '' ? window : `${window} ${base64Url(utf8(focus, maxKey))}`
}

/** encodeInput writes an input's value as inputCommand sends it. */
export function encodeInput(value: InputValue): string {
  switch (value.case) {
    case 'text':
      return base64Url(utf8(value.value, maxInput))
    case 'number':
      return String(finite(value.value))
    case 'on':
      return value.value ? '1' : '0'
    case 'choice':
      return String(Math.trunc(finite(value.value)))
    case 'wheel':
      return `wheel:${finite(value.value.delta)}:${clamp(finite(value.value.fraction), 0, 1)}`
    case 'row':
      return `row:${base64Url(utf8(value.value, maxKey))}`
    case 'range': {
      const { phase, handle, values } = value.value
      const held = `range:${phase ?? 0}:${handle ?? ''}`
      return phase === ActionPhase.RELEASED || phase === ActionPhase.MOVED
        ? `${held}:${(values ?? []).map(finite).join(',')}`
        : held
    }
  }
}
