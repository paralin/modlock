// The host reports the occupied player slots before an event whenever they
// changed, so players answers from memory instead of a call each frame.

import {
  ModRole as ModRolePb,
  PlayersResponse,
} from '../../src/wasm/players/players.pb.js'
import { type Connection, type ModRole, Player } from './host.gen.js'
import { callRead } from './host.js'

/** roster is the player list the host last reported, if any. */
let roster: Connection[] | undefined = undefined

/**
 * generations holds each slot's connection generation in the last player
 * list, so a new connection in a slot gets a new Player.
 */
const generations = new Map<number, number>()

/** watchers hear each player list the host reports. */
const watchers: ((players: readonly Connection[]) => void)[] = []

/** keepPlayers keeps the player list the host reported and tells the watchers. */
export function keepPlayers(players: Connection[]): void {
  roster = adopt(players)
  for (const watcher of watchers) {
    watcher(roster)
  }
}

/**
 * adopt gives each connection in a player list its slot's Player. A slot whose
 * connection changed since the last list gets a new Player, so a player who
 * takes a slot another left is never === the one who left. Its contract
 * rests on the host reporting the list before any event once it changed.
 */
function adopt(players: readonly Connection[]): Connection[] {
  // Forget the Player of each slot whose connection left or was replaced.
  const current = new Map(players.map((c) => [c.player.slot, c.generation]))
  for (const [slot, generation] of generations) {
    if (current.get(slot) !== generation) Player.release(slot)
  }
  generations.clear()

  // Hand each connection its slot's Player, made anew where it was released.
  return players.map((c) => {
    generations.set(c.player.slot, c.generation)
    const player = Player.of(c.player.slot)
    return player === c.player ? c : { ...c, player }
  })
}

/**
 * watchPlayers calls watcher with each player list the host reports, and at
 * once with the last one when a report already arrived.
 */
export function watchPlayers(
  watcher: (players: readonly Connection[]) => void,
): void {
  watchers.push(watcher)
  if (roster !== undefined) watcher(roster)
}

/**
 * connection returns the connection of one player, given the player, their
 * slot as a number or their Steam ID as a bigint: their name, Steam ID,
 * whether they are a bot and whether they finished joining. It returns
 * undefined when nobody holds the slot or the account is not connected. Its
 * player field is the Player to call.
 */
export function connection(
  player: Player | number | bigint,
): Connection | undefined {
  const held = roster ?? players()
  if (typeof player === 'bigint') {
    return held.find((c) => c.steamId === player)
  }
  const slot = typeof player === 'number' ? player : player.slot
  return held.find((c) => c.player.slot === slot)
}

/**
 * players lists the occupied player slots in slot order. It answers from the
 * roster the host last reported, and asks the host until a report arrives.
 */
export function players(): Connection[] {
  if (roster !== undefined) return roster.slice()
  const reply = callRead('Players', new Uint8Array())
  if (reply === undefined) return []
  return adopt(
    (PlayersResponse.fromBinary(reply).players ?? []).map((c) => ({
      player: Player.of(c.player ?? 0),
      steamId: c.steamId ?? 0n,
      name: c.name ?? '',
      bot: c.bot ?? false,
      ready: c.ready ?? false,
      generation: c.generation ?? 0,
      away: c.away ?? false,
      language: c.language ?? 'en',
      roles: (c.roles ?? []).flatMap((role) => roleNames[role] ?? []),
    })),
  )
}

/** roleNames names each role a player can hold. */
const roleNames: Partial<Record<ModRolePb, ModRole>> = {
  [ModRolePb.DEVELOPER]: 'developer',
  [ModRolePb.TESTER]: 'tester',
}
