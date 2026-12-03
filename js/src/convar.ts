// Promise forms of the client console variable queries, and the hero a
// player last chose in their hideout.

import { type Player } from './host.gen.js'
import { type ConvarAnswer, queryConvarLater } from './convar-later.js'

/** ConvarOptions bounds one query. */
export interface ConvarOptions {
  /** timeoutMs is how long the query waits, at most and by default 30000. */
  timeoutMs?: number
}

/**
 * queryConvar asks player's client for the value of its console variable
 * name, and resolves with the answer in a later frame. It never rejects: a
 * query that ends without a value resolves with the miss that says why.
 *
 *     const answer = await queryConvar(player, 'citadel_hideout_hero_id', { timeoutMs: 5000 })
 *     if (answer.miss) log(`no answer: ${answer.miss}`)
 */
export function queryConvar(
  player: Player,
  name: string,
  options: ConvarOptions = {},
): Promise<ConvarAnswer> {
  return new Promise((resolve) =>
    queryConvarLater(player, name, resolve, options.timeoutMs ?? 0),
  )
}

/** hideoutHeroConvar is the client variable that holds the hideout's hero. */
export const hideoutHeroConvar = 'citadel_hideout_hero_id'

/**
 * preferredHero resolves with the hero player last chose in their hideout,
 * the one the game's own hero picker starts on, as the identifier selectHero
 * takes. It resolves with undefined when the client gives no hero in time,
 * so the mod leaves the player to choose. Select only for a player who
 * picked no hero while the client answered:
 *
 *     const hero = await preferredHero(player)
 *     if (hero !== undefined && player.pawn() === undefined) player.selectHero(hero, team)
 *
 * Call it from onPlayerReturn as well as onPlayerJoin, because a player who
 * reconnects returns through onPlayerReturn.
 *
 * The query waits timeoutMs, 10000 when it is zero or left out.
 */
export async function preferredHero(
  player: Player,
  options: ConvarOptions = {},
): Promise<number | undefined> {
  const answer = await queryConvar(player, hideoutHeroConvar, {
    timeoutMs: options.timeoutMs || 10_000,
  })
  return answer.value === undefined ? undefined : heroOf(answer.value)
}

/**
 * heroOf reads a positive hero identifier written in plain decimal, or
 * returns undefined for anything else.
 */
export function heroOf(value: string): number | undefined {
  const hero = Number(value)
  return Number.isInteger(hero) &&
    hero > 0 &&
    hero <= 0xffffffff &&
    `${hero}` === value
    ? hero
    : undefined
}
