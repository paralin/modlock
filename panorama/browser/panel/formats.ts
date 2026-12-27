// The words the game puts in a label's {g:kind:name} places.

import { gameText, heroName } from './game-text.js'
import { fillPlaces, type Value } from './places.js'

/**
 * format returns what the game shows for a value in a {g:kind:name} place, or
 * undefined for a kind the page has no words for. Each kind reads a whole
 * number, and takes text as 0. Words that come later run changed.
 */
export function format(
  kind: string,
  value: Value,
  changed?: () => void,
): string | undefined {
  const number = typeof value === 'number' ? Math.trunc(value) : 0
  switch (kind) {
    case 'citadel_hero_name':
      return number ? (heroName(number, changed) ?? `hero ${number}`) : ''
    case 'citadel_thousands':
      return thousands(number, changed)
    case 'citadel_packed_rank_name':
      return rank(number, true, changed)
    case 'citadel_packed_rank_rank_name':
      return rank(number, false, changed)
    case 'citadel_packed_rank_subrank_name':
      return gameText(`#Citadel_subranks_${number % 10}`, changed)
  }
  return undefined
}

/**
 * thousands shortens a number of a thousand or more to its thousands, with a
 * tenth where that rounds to less than ten.
 */
function thousands(number: number, changed?: () => void): string {
  // Write a small number whole.
  const size = Math.abs(number)
  if (size < 1000) return String(number)

  // Put the thousands in the game's own words for them.
  const digits = size < 9950 ? 1 : 0
  const shown = (number / 1000).toLocaleString('en-US', {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  })
  const words =
    gameText('#Citadel_ThousandsNumber', changed) ?? '{s:number_value}k'
  return fillPlaces(words, () => shown)
}

/**
 * rank names a rank from its badge number, the rank's number followed by one
 * digit for its step, or returns undefined while the page has no words for it.
 */
function rank(
  badge: number,
  step: boolean,
  changed?: () => void,
): string | undefined {
  const name = gameText(`#Citadel_ranks_${Math.trunc(badge / 10)}`, changed)
  if (!step || !name || badge < 10) return name
  const steps = gameText(`#Citadel_subranks_${badge % 10}`, changed)
  return steps && `${name} ${steps}`
}
