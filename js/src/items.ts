// Items lists the shop's items, generated from the game's item data, and
// finds one by the class name a mod gives giveItem, such as
// 'upgrade_ability_power_shard'. An element given an item shows the shop's own
// card for it under the pointer: <image src={item.icon} item={item.name} />.

import type { Item } from './item-id.js'
import { itemTable } from './items.gen.js'

export { itemId, type Item, type Slot } from './item-id.js'

/** items are the shop's items, by class name. */
export const items: readonly Item[] = itemTable

/** item returns the shop's item with class name, or undefined. */
export function item(name: string): Item | undefined {
  return byName.get(name)
}

/** byName indexes the items by class name. */
const byName = new Map(items.map((each) => [each.name, each]))
