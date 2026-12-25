// What may travel in a console command: the names of mods and nodes, as the
// host checks them, and text and bytes as unpadded base64url.

/**
 * isSlug reports whether name can be a mod's slug: lowercase letters and digits
 * joined by single hyphens.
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
 * utf8 returns text's UTF-8 bytes, cut at a character to at most limit bytes.
 * A lone surrogate becomes the replacement character.
 */
export function utf8(text: string, limit: number): number[] {
  const bytes: number[] = []
  for (const character of text) {
    // Encode one character in one to four bytes.
    let point = character.codePointAt(0) ?? 0xfffd
    if (point >= 0xd800 && point <= 0xdfff) {
      point = 0xfffd
    }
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
    if (bytes.length + encoded.length > limit) {
      break
    }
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
 * characters. The game server chooses the names of mods and measured boxes,
 * and the console ends a command at a semicolon or a line break, so a builder
 * asks here before such a name joins a line.
 */
export function isCommandWord(text: string): boolean {
  // oxlint-disable-next-line no-control-regex
  return /^[^\s"';\u0000-\u001f\u007f]+$/.test(text)
}
