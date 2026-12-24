// Heroes lists every released hero alphabetically by the name players read,
// with the game's name, fixed id and small portrait for each, and matches the
// names players type. The table follows the game's hero data; a hero the game
// adds or releases joins it in a Modlock release.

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
 * hero is the row of heroes for the hero whose game name follows 'hero_' and
 * whose portrait file is named art, which often differ.
 */
function hero(name: string, id: number, title: string, art: string): Hero {
  const portrait = `file://{images}/heroes/${art}_sm.psd`
  return { name: `hero_${name}`, id, title, portrait }
}

/** heroes are the released heroes, by title. */
export const heroes: readonly Hero[] = [
  hero('atlas', 6, 'Abrams', 'bull'),
  hero('fencer', 77, 'Apollo', 'fencer'),
  hero('baba', 88, 'Baba', 'baba'),
  hero('bebop', 15, 'Bebop', 'bebop'),
  hero('punkgoat', 72, 'Billy', 'punkgoat'),
  hero('nano', 16, 'Calico', 'nano'),
  hero('unicorn', 81, 'Celeste', 'unicorn'),
  hero('deadpack', 78, 'Deadman Danny', 'deadpack'),
  hero('drifter', 64, 'Drifter', 'drifter'),
  hero('dynamo', 11, 'Dynamo', 'sumo'),
  hero('necro', 76, 'Graves', 'necro'),
  hero('orion', 17, 'Grey Talon', 'archer'),
  hero('haze', 13, 'Haze', 'haze'),
  hero('astro', 14, 'Holliday', 'astro'),
  hero('inferno', 1, 'Infernus', 'inferno'),
  hero('tengu', 20, 'Ivy', 'tengu'),
  hero('kelvin', 12, 'Kelvin', 'kelvin'),
  hero('ghost', 4, 'Lady Geist', 'spectre'),
  hero('lash', 31, 'Lash', 'lash'),
  hero('forge', 8, 'McGinnis', 'engineer'),
  hero('vampirebat', 63, 'Mina', 'vampirebat'),
  hero('mirage', 52, 'Mirage', 'mirage'),
  hero('krill', 18, 'Mo & Krill', 'digger'),
  hero('nurse', 87, 'Nurse Harrow', 'nurse'),
  hero('bookworm', 67, 'Paige', 'bookworm'),
  hero('chrono', 10, 'Paradox', 'chrono'),
  hero('synth', 50, 'Pocket', 'synth'),
  hero('ratking', 84, 'Rat King', 'ratking'),
  hero('familiar', 79, 'Rem', 'familiar'),
  hero('gigawatt', 2, 'Seven', 'gigawatt'),
  hero('shiv', 19, 'Shiv', 'shiv'),
  hero('werewolf', 80, 'Silver', 'werewolf'),
  hero('magician', 60, 'Sinclair', 'magician'),
  hero('chessmaster', 85, 'Solomon', 'chessmaster'),
  hero('doorman', 69, 'The Doorman', 'doorman'),
  hero('priest', 65, 'Venator', 'priest'),
  hero('frank', 66, 'Victor', 'frank'),
  {
    name: 'hero_hornet',
    id: 3,
    title: 'Vindicta',
    portrait: 'file://{images}/heroes/hornet_sm.png',
  },
  hero('artist', 86, 'Violet', 'artist'),
  hero('viscous', 35, 'Viscous', 'viscous'),
  hero('viper', 58, 'Vyper', 'kali'),
  hero('warden', 25, 'Warden', 'warden'),
  hero('wraith', 7, 'Wraith', 'wraith'),
  hero('yamato', 27, 'Yamato', 'yamato'),
]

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
