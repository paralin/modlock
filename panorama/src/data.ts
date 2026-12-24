// The data contract between the renderer and a mod's layout scripts: the
// attributes of a layout's panel that hold its data, the mod's routes, its
// unload flag and the names a press goes back with, the event that announces
// a change, and the console command a layout's press runs. The renderer
// writes them and the layout library reads them, so only these two change
// when the contract does.

import { base64Url, utf8 } from './wire.js'

export { base64Url, utf8 }

/** layoutDataAttribute names the attribute holding a layout node's data. */
export const layoutDataAttribute = 'modlock_data'

/**
 * layoutUnloadingAttribute names the attribute set on a layout's panel right
 * before the renderer deletes it or releases the screen.
 */
export const layoutUnloadingAttribute = 'modlock_unloading'

/**
 * routeAttribute names the attribute of each layout's panel that holds the
 * route name's value, empty when the mod sends none.
 */
export function routeAttribute(name: string): string {
  return `modlock_route_${name}`
}

/**
 * layoutDataChanged is the sound event the drawing plays after a draw that
 * changes a layout's data or a route, or before a layout leaves. The game
 * refuses custom events and delivers the stock PlaySoundEffect to every
 * script; no sound has this name, so none plays.
 */
export const layoutDataChanged = 'modlock_data_changed'

/**
 * isRouteName reports whether name names a route: one or more letters,
 * digits, '_', '-' and '.', so it fits in an attribute's name.
 */
export function isRouteName(name: string): boolean {
  return /^[\w.-]+$/.test(name)
}

/**
 * isSlug reports whether name can be a mod's slug: lowercase letters and
 * digits joined by single hyphens.
 */
export function isSlug(name: string): boolean {
  return /^[a-z0-9]+(-[a-z0-9]+)*$/.test(name)
}

/**
 * isNodeId reports whether id can be a node's: up to 64 letters, digits, '_',
 * '-', '.' and ':'.
 */
export function isNodeId(id: string): boolean {
  return /^[\w.:-]{1,64}$/.test(id)
}

/**
 * layoutModAttribute names the attribute holding the name of the running mod
 * instance whose tree shows the layout. That name is the mod's slug unless
 * the host loaded the mod under another name.
 */
export const layoutModAttribute = 'modlock_mod'

/** layoutNodeAttribute names the attribute holding a layout node's id. */
export const layoutNodeAttribute = 'modlock_node'

/**
 * maxActionPayload is the most bytes of UTF-8 a layout's press carries, so
 * its console command stays inside the engine's line.
 */
export const maxActionPayload = 180

/**
 * actionCommand is the console command that sends a layout's press to its
 * mod: the action's name and payload's text, as unpadded base64url of its
 * UTF-8, which an empty payload leaves off. The game server hears it with the sending player, as it hears a
 * button's press, and the host refuses it unless that player's tree shows the
 * layout. It is empty for a name, a node or a mod the host would refuse, and
 * for a payload over maxActionPayload bytes.
 */
export function actionCommand(
  mod: string,
  node: string,
  action: string,
  payload: string,
): string {
  // Encoding past the limit by a character's most bytes shows an overflow.
  const bytes = utf8(payload, maxActionPayload + 4)
  if (
    !isSlug(mod) ||
    !isNodeId(node) ||
    !/^[\w.-]{1,64}$/.test(action) ||
    bytes.length > maxActionPayload
  ) {
    return ''
  }
  const command = `modlockaction ${mod} ${node} ${action}`
  return bytes.length === 0 ? command : `${command} ${base64Url(bytes)}`
}
