// The names and encodings the renderer shares with a mod's layout scripts and
// with the game server. The renderer writes the attributes and the layout
// library reads them. Panorama lacks TextEncoder, so utf8 stands in for it.

/** layoutDataAttribute names the attribute holding a layout node's data. */
export const layoutDataAttribute = 'modlock_data'

/**
 * layoutUnloadingAttribute names the attribute set on a layout's panel right
 * before the renderer deletes it or releases the screen.
 */
export const layoutUnloadingAttribute = 'modlock_unloading'

/**
 * layoutModAttribute names the attribute holding the name of the running mod
 * instance whose tree shows the layout. That name is the mod's slug unless
 * the host loaded the mod under another name.
 */
export const layoutModAttribute = 'modlock_mod'

/** layoutNodeAttribute names the attribute holding a layout node's id. */
export const layoutNodeAttribute = 'modlock_node'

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
 * utf8 returns text's UTF-8 bytes, cut at a character to at most limit bytes.
 * A lone surrogate becomes the replacement character.
 */
export function utf8(text: string, limit: number): number[] {
  const bytes: number[] = []
  for (const character of text) {
    // Encode one character in one to four bytes.
    let point = character.codePointAt(0) ?? 0xfffd
    if (point >= 0xd800 && point <= 0xdfff) point = 0xfffd
    const tail = (shift: number) => 0x80 | ((point >> shift) & 63)
    const encoded =
      point < 0x80
        ? [point]
        : point < 0x800
          ? [0xc0 | (point >> 6), tail(0)]
          : point < 0x10000
            ? [0xe0 | (point >> 12), tail(6), tail(0)]
            : [0xf0 | (point >> 18), tail(12), tail(6), tail(0)]

    // Stop before the character that would pass the limit.
    if (bytes.length + encoded.length > limit) break
    bytes.push(...encoded)
  }
  return bytes
}

/** base64Digits are the digits of base64url in order. */
const base64Digits =
  'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_'

/** base64Url writes bytes in unpadded base64url. */
export function base64Url(bytes: readonly number[]): string {
  let written = ''
  for (let at = 0; at < bytes.length; at += 3) {
    // Each three bytes make four digits; a short end makes one per byte and one.
    const chunk =
      (bytes[at]! << 16) | ((bytes[at + 1] ?? 0) << 8) | (bytes[at + 2] ?? 0)
    const digits = Math.min(3, bytes.length - at) + 1
    for (let digit = 0; digit < digits; digit++) {
      written += base64Digits[(chunk >> (18 - 6 * digit)) & 63]
    }
  }
  return written
}

/**
 * isCommandWord reports whether text is one plain argument of a console
 * command: not empty, and free of spaces, quotes, semicolons and control
 * characters.
 */
export function isCommandWord(text: string): boolean {
  // oxlint-disable-next-line no-control-regex
  return /^[^\s"';\u0000-\u001f\u007f]+$/.test(text)
}
