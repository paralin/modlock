// What an item of the shop is, and the id the game gives it. scripts/gen-items.ts
// writes the table of items in items.gen.ts from both.

/** Slot is the shop tab an item sits on. */
export type Slot = 'weapon' | 'vitality' | 'spirit'

/** Item is one of the shop's items. */
export interface Item {
  /** name is the item's class name, which giveItem takes. */
  readonly name: string
  /** id is the game's id of the item. */
  readonly id: number
  /** slot is the shop tab the item sits on. */
  readonly slot: Slot
  /** tier is the item's tier, 1 to 4. */
  readonly tier: number
  /** active is true for an item the player casts. */
  readonly active: boolean
  /** imbue is true for an item that strengthens an ability it is put on. */
  readonly imbue: boolean
  /** icon is the item's shop icon, as an image's src. */
  readonly icon: string
  /** cssClass is the item's Panorama CSS class from abilities.vdata, or '' when none. */
  readonly cssClass: string
}

/**
 * itemId returns the game's id of the item with class name, such as
 * 'upgrade_ability_power_shard': the string token of the name, which is its
 * MurmurHash2 as written with the token seed 0x31415926.
 */
export function itemId(name: string): number {
  // Seed the hash with the name's length.
  const m = 0x5bd1e995
  const data = new TextEncoder().encode(name)
  const byte = (at: number) => data[at] ?? 0
  let h = (0x31415926 ^ data.length) >>> 0
  let i = 0

  // Mix in every whole four bytes.
  for (; data.length - i >= 4; i += 4) {
    let k =
      (byte(i) |
        (byte(i + 1) << 8) |
        (byte(i + 2) << 16) |
        (byte(i + 3) << 24)) >>>
      0
    k = Math.imul(k, m) >>> 0
    k = (k ^ (k >>> 24)) >>> 0
    k = Math.imul(k, m) >>> 0
    h = Math.imul(h, m) >>> 0
    h = (h ^ k) >>> 0
  }

  // Mix in the last one to three bytes, then finish.
  const rest = data.length - i
  if (rest >= 3) h = (h ^ (byte(i + 2) << 16)) >>> 0
  if (rest >= 2) h = (h ^ (byte(i + 1) << 8)) >>> 0
  if (rest >= 1) {
    h = (h ^ byte(i)) >>> 0
    h = Math.imul(h, m) >>> 0
  }
  h = (h ^ (h >>> 13)) >>> 0
  h = Math.imul(h, m) >>> 0
  return (h ^ (h >>> 15)) >>> 0
}
