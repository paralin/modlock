// Heroes matches the names players type to the released heroes.

import { heroes } from './heroes.gen.js'

export { heroes }

/** Titled is something players pick by name: the game's name and the one players read. */
export interface Titled {
  readonly name: string
  readonly title: string
}

/** Hero is one released hero: its game name, such as 'hero_atlas', its title and its fixed id. */
export interface Hero extends Titled {
  readonly id: number
  /** portrait is the hero's small stock portrait, as an image's src. */
  readonly portrait: string
}

/**
 * heroesByName holds each released hero under every name heroNamed accepts,
 * reduced as plain reduces them. Game names go in last, so a title that
 * equals another hero's game name could never take it.
 */
const heroesByName = new Map<string, Hero>([
  ...heroes.map((hero) => [plain(hero.title), hero] as const),
  ...heroes.map((hero) => [hero.name.replace(/^hero_/, ''), hero] as const),
  ...heroes.map((hero) => [hero.name, hero] as const),
])

/**
 * heroNamed returns the released hero that name names exactly: its game
 * name, such as 'hero_nano', that name without 'hero_', such as 'nano', or
 * its title in any case, with or without spaces and punctuation, such as
 * 'Calico' or 'ladygeist'. Unlike findHero it matches no part of a name, so
 * a misspelled name finds no hero rather than another one.
 */
export function heroNamed(name: string): Hero | undefined {
  return heroesByName.get(plain(name))
}

/** plain reduces text to its lower-case letters, digits and underscores. */
function plain(text: string): string {
  return text.toLowerCase().replace(/[^a-z0-9_]/g, '')
}

/** findHero matches what a player typed to a hero, as findTitled does. */
export function findHero(typed: string): Hero | undefined {
  return findTitled(heroes, typed)
}

/**
 * findTitled matches what a player typed, such as 'geist', 'Lady Geist' or
 * 'hero_ghost', to an entry of list: an exact name first, then the first
 * title that starts with or contains it.
 */
export function findTitled<T extends Titled>(
  list: readonly T[],
  typed: string,
): T | undefined {
  // Reduce what was typed to letters, digits and underscores.
  const key = plain(typed)
  if (key === '') {
    return undefined
  }

  // Compare it with each name and plain title.
  const title = (entry: T) =>
    entry.title.toLowerCase().replace(/[^a-z0-9]/g, '')
  return (
    list.find((entry) => entry.name === key || title(entry) === key) ??
    list.find((entry) => title(entry).startsWith(key)) ??
    list.find((entry) => title(entry).includes(key))
  )
}
