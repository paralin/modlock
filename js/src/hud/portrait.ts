// A hero's portrait, as the roster, the chat lines and the speaking stack draw
// one beside a player's name.

import { heroes } from '../heroes.js'
import type { UiElement } from '../ui/element-types.js'

/** portraits maps each hero's id to its small portrait. */
export const portraits = new Map(heroes.map((hero) => [hero.id, hero.portrait]))

/**
 * portraitImage is a hero's portrait filling its square. It is built in a
 * function with a declared result: a literal element with a nested style,
 * held as a UiElement | false through &&, is not representable in a scriptc
 * build's Child union.
 */
export function portraitImage(src: string): UiElement {
  return {
    type: 'image',
    props: { src, style: { width: '100%', height: '100%' } },
  }
}
