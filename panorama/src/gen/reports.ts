// The reports a player's game sends the host, one console command each. This
// file stands in for the generated one, which has the same exports. Each
// writer is a function of its own, so a layout script bundles only the one
// it calls. A writer that checks names returns an empty line for a bad one.

import {
  ActionPhase,
  type GameAction,
  type Overlay,
  type UiInputEvent,
} from '../../../src/wasm/ui/ui.pb.js'
import { base64Url, utf8 } from '../wire.js'
import { isActionName, isModSlug, isNodeId } from './names.js'

/** maxActionPayload is the most UTF-8 bytes a layout's press carries. */
export const maxActionPayload = 180

/** maxDocumentChunk is the most bytes one part of a document carries. */
export const maxDocumentChunk = 180

/** maxPlacementLine is the most characters of one placement report. */
export const maxPlacementLine = 480

/** maxInputText is the most UTF-8 bytes of an entry's text, which is cut to it. */
const maxInputText = 240

/** maxRowKey is the most UTF-8 bytes of a list row's key, which is cut to it. */
const maxRowKey = 64

/** InputValue is the value a player gives one of a mod's inputs. */
export type InputValue = Exclude<
  UiInputEvent['value'],
  { case: undefined } | undefined
>

/** DocumentPiece is one step of sending a document's bytes. */
export type DocumentPiece =
  | { case: 'begin'; value: { length: number } }
  | { case: 'part'; value: { offset: number; bytes: readonly number[] } }
  | { case: 'end' }
  | { case: 'cancel' }

/** Bounds is a box in whole layout units: x, y, width and height. */
type Bounds = readonly [number, number, number, number]

/** Report is everything a player's game tells the host. */
export type Report =
  | { case: 'press'; value: { mod: string; node: string } }
  | {
      case: 'action'
      value: { mod: string; node: string; action: string; payload: string }
    }
  | { case: 'input'; value: { mod: string; node: string; value: InputValue } }
  | {
      case: 'window'
      value: {
        mod: string
        node: string
        first: number
        count: number
        focus: string
      }
    }
  | {
      case: 'gameAction'
      value: { mod: string; action: GameAction; phase: ActionPhase }
    }
  | { case: 'overlay'; value: { mod: string; overlay: Overlay } }
  | {
      case: 'placement'
      value: {
        mod: string
        screen: readonly [number, number]
        hud: Bounds
        boxes: readonly (readonly [string, Bounds])[]
      }
    }
  | { case: 'language'; value: { tag: string } }
  | { case: 'leave' }

/** writePress writes a press on node in mod's interface. */
export function writePress(mod: string, node: string): string {
  return isModSlug(mod) && isNodeId(node) ? `modlockpress ${mod} ${node}` : ''
}

/**
 * writeAction writes a layout's press, or nothing for a payload over
 * maxActionPayload bytes.
 */
export function writeAction(
  mod: string,
  node: string,
  action: string,
  payload: string,
): string {
  // Encoding past the limit by a character's most bytes shows an overflow.
  const bytes = utf8(payload, maxActionPayload + 4)
  if (
    !isModSlug(mod) ||
    !isNodeId(node) ||
    !isActionName(action) ||
    bytes.length > maxActionPayload
  ) {
    return ''
  }
  const line = `modlockaction ${mod} ${node} ${action}`
  return bytes.length === 0 ? line : `${line} ${base64Url(bytes)}`
}

/** writeInput writes the player's change to an input. */
export function writeInput(
  mod: string,
  node: string,
  value: InputValue,
): string {
  return isModSlug(mod) && isNodeId(node)
    ? `modlockinput ${mod} ${node} ${writeInputValue(value)}`
    : ''
}

/** writeInputValue writes the last word of an input's report. */
export function writeInputValue(input: InputValue): string {
  switch (input.case) {
    case 'text':
      return base64Url(utf8(input.value, maxInputText))
    case 'number':
      return String(finite(input.value))
    case 'on':
      return input.value ? '1' : '0'
    case 'choice':
      return String(Math.trunc(finite(input.value)))
    case 'wheel': {
      const fraction = Math.min(1, Math.max(0, finite(input.value.fraction)))
      return `wheel:${finite(input.value.delta)}:${fraction}`
    }
    case 'row':
      return `row:${base64Url(utf8(input.value, maxRowKey))}`
    case 'range': {
      // A move or a release carries every handle's value.
      const { phase, handle, values } = input.value
      const held = `range:${phase ?? 0}:${handle ?? ''}`
      return phase === ActionPhase.RELEASED || phase === ActionPhase.MOVED
        ? `${held}:${(values ?? []).map(finite).join(',')}`
        : held
    }
  }
}

/** writeDocument writes one piece of the document control sends as serial. */
export function writeDocument(
  mod: string,
  node: string,
  control: bigint,
  serial: number,
  piece: DocumentPiece,
): string {
  // Only the control the host stamped can send a document.
  if (!isModSlug(mod) || !isNodeId(node) || control === 0n) return ''
  const head = `modlockinput ${mod} ${node} d:${control}:${serial}:`
  switch (piece.case) {
    case 'begin':
      return `${head}b:${piece.value.length}`
    case 'part':
      return `${head}p:${piece.value.offset}:${base64Url(piece.value.bytes)}`
    case 'end':
      return `${head}e`
    case 'cancel':
      return `${head}x`
  }
}

/** writeWindow writes the run of a list's rows the player's screen needs. */
export function writeWindow(
  mod: string,
  node: string,
  first: number,
  count: number,
  focus: string,
): string {
  if (!isModSlug(mod) || !isNodeId(node)) return ''
  const line = `modlockwindow ${mod} ${node} ${first} ${count}`
  return focus === '' ? line : `${line} ${base64Url(utf8(focus, maxRowKey))}`
}

/** writeGameAction writes a phase of one of the game's bound actions. */
export function writeGameAction(
  mod: string,
  action: GameAction,
  phase: ActionPhase,
): string {
  return `modlockgame ${mod} ${action} ${phase}`
}

/** writeOverlay writes which stock overlay holds the player's input. */
export function writeOverlay(mod: string, overlay: Overlay): string {
  return `modlockoverlay ${mod} ${overlay}`
}

/** writePlacement writes the screen, the HUD's frame and some measured boxes. */
export function writePlacement(
  mod: string,
  screen: readonly [number, number],
  hud: Bounds,
  boxes: readonly (readonly [string, Bounds])[],
): string {
  const head = `modlockplacement ${mod} ${screen.join(' ')} ${hud.join(' ')}`
  return head + boxes.map(([name, box]) => ` ${name} ${box.join(' ')}`).join('')
}

/** writeLanguage writes the player's language, which every mod hears. */
export function writeLanguage(tag: string): string {
  return `modlocklang ${tag}`
}

/** writeLeave asks the host to release the player. */
export function writeLeave(): string {
  return 'modlockleave'
}

/**
 * readAction reads what writeAction wrote, or returns undefined for any other
 * line and for a payload that is not base64url of UTF-8.
 */
export function readAction(
  line: string,
): Extract<Report, { case: 'action' }>['value'] | undefined {
  // Split the command into its words.
  const [name, mod, node, action, encoded, ...rest] = line.split(' ')
  if (name !== 'modlockaction' || !mod || !node || !action || rest.length) {
    return undefined
  }
  if (encoded === undefined) return { mod, node, action, payload: '' }

  // Decode the payload's base64url, then its UTF-8.
  if (!/^[\w-]+$/.test(encoded)) return undefined
  try {
    const binary = atob(encoded.replace(/-/g, '+').replace(/_/g, '/'))
    const bytes = Uint8Array.from(binary, (each) => each.charCodeAt(0))
    const payload = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
    return { mod, node, action, payload }
  } catch {
    return undefined
  }
}

/** finite returns value, or zero when it is unset or not a finite number. */
function finite(value: number | undefined): number {
  return value !== undefined && Number.isFinite(value) ? value : 0
}
