// Wire writes and reads text as a console command carries it: the unpadded
// base64url of its UTF-8. Panorama has neither TextEncoder nor btoa.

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

/** fromBase64Url reads unpadded base64url, or returns undefined for other text. */
export function fromBase64Url(text: string): number[] | undefined {
  // Four digits hold three bytes, so one digit alone holds none.
  if (!/^[\w-]*$/.test(text) || text.length % 4 === 1) return undefined
  const bytes: number[] = []
  for (let at = 0; at < text.length; at += 4) {
    // Read up to four digits, taking a missing one as zero.
    let chunk = 0
    for (let digit = 0; digit < 4; digit++) {
      const value = base64Digits.indexOf(text.charAt(at + digit) || 'A')
      chunk = (chunk << 6) | value
    }

    // Keep the bytes the digits fill.
    const held = Math.min(4, text.length - at) - 1
    for (let byte = 0; byte < held; byte++) {
      bytes.push((chunk >> (16 - 8 * byte)) & 255)
    }
  }
  return bytes
}

/** fromUtf8 reads UTF-8, or returns undefined for bytes that are not. */
export function fromUtf8(bytes: readonly number[]): string | undefined {
  // The engine's own decoder takes percent escapes and refuses bad UTF-8.
  try {
    return decodeURIComponent(
      bytes.map((byte) => `%${byte.toString(16).padStart(2, '0')}`).join(''),
    )
  } catch {
    return undefined
  }
}
