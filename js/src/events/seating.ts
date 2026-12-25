// The hero and team seat gives each player, and the respawn delay
// setRespawnDelay sets, which one Cast keeps for every player of the mod.

import { Cast, type Seating, type Want } from '../cast.js'
import type { Connection, Player } from '../host.gen.js'
import { connection } from '../players.js'
import { frames } from './registry.js'

/**
 * seated holds what each seated player wants by slot, with the generation of
 * the connection it was asked for, so a wish never passes to the next player
 * in the slot.
 */
const seated = new Map<number, { generation: number; want: Want }>()

/**
 * respawnDelay is the seconds a fallen hero waits, or undefined for the game's
 * own time.
 */
let respawnDelay: number | undefined

/**
 * unseated is the want of a player the mod did not seat: only the respawn
 * delay. Their hero is their own, or another Cast's, to pick.
 */
let unseated: Want = { hero: 'free' }

/** seating is the Cast that seats players, once the mod uses seating. */
let seating: Cast<Connection> | undefined

/**
 * startSeating makes the seating Cast and runs it with the mod's frames. Bots
 * are members, so the mod can seat one and the respawn delay brings theirs
 * back too. It starts with the first seat or respawn delay, so a mod that uses
 * neither pays nothing.
 */
function startSeating(): void {
  if (seating) {
    return
  }
  const cast = new Cast<Connection>({
    join: (connection) => connection,
    leave(member) {
      if (seated.get(member.player.slot)?.generation === member.generation) {
        seated.delete(member.player.slot)
      }
    },
    want(member) {
      const held = seated.get(member.player.slot)
      return held?.generation === member.generation ? held.want : unseated
    },
    bots: 'join',
  })
  seating = cast
  frames.push(({ timeSeconds }) => cast.frame(timeSeconds))
}

/** wantOf returns a seating with the respawn delay as the seating Cast's want. */
function wantOf(seating: Seating): Want {
  return {
    hero: seating.hero ?? 'any',
    ...(seating.team === undefined ? {} : { team: seating.team }),
    ...(respawnDelay === undefined ? {} : { respawn: respawnDelay }),
  }
}

/** seat is Player.seat: it asks the seating Cast for a hero and team for player. */
export function seat(player: Player, seating: Seating): boolean {
  // Find the connection the seat is for.
  const held = connection(player)
  if (!held) {
    return false
  }

  // Keep the seat for the seating Cast to ask for.
  seated.set(player.slot, {
    generation: held.generation,
    want: wantOf(seating),
  })
  startSeating()
  return true
}

/** delayRespawns is setRespawnDelay: it puts seconds in every player's want. */
export function delayRespawns(seconds: number | undefined): void {
  // Leave the hero of a player the mod did not seat to them.
  respawnDelay = seconds
  const delay = seconds === undefined ? {} : { respawn: seconds }
  unseated = { hero: 'free', ...delay }

  // Keep the hero and team of each player it seated.
  for (const held of seated.values()) {
    const { respawn: _, ...want } = held.want
    held.want = { ...want, ...delay }
  }
  startSeating()
}
