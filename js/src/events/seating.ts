// The hero and team seat gives each player, and the respawn delay
// setRespawnDelay sets, which one Cast keeps for every player of the mod.

import { Cast, type Seating, type Want } from '../cast.js'
import type { Connection, Player } from '../host.gen.js'
import { connection } from '../players.js'
import { frames } from './registry.js'

/** Seated is what one seated player wants. */
interface Seated {
  /**
   * generation is the connection's when the mod seated the player, so a wish
   * never passes to the next player in the slot.
   */
  generation: number
  want: Want
  /**
   * quietUntil is the game clock until which the seat asks for nothing: while a
   * hero just selected may load, or with no end once the player spectates.
   */
  quietUntil: number
}

/** seated holds what each seated player wants, by slot. */
const seated = new Map<number, Seated>()

/** clock is the game clock of the seating Cast's last frame. */
let clock = 0

/** quiet is the want of a seat that asks for nothing. */
const quiet: Want = { hero: 'free' }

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
      if (held?.generation !== member.generation) return unseated
      return clock < held.quietUntil ? quiet : held.want
    },
    bots: 'join',
  })
  seating = cast
  frames.push(({ timeSeconds }) => {
    clock = timeSeconds
    cast.frame(timeSeconds)
  })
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
    quietUntil: -Infinity,
  })
  startSeating()
  return true
}

/** seatOf returns the player's seat, unless it was another connection's. */
function seatOf(player: Player): Seated | undefined {
  const held = seated.get(player.slot)
  return held && held.generation === connection(player)?.generation
    ? held
    : undefined
}

/**
 * selected keeps a seated player on the hero and team selectHero just gave
 * them, so the last call to name a hero decides it. A part the seat left open
 * stays open: 'any' hero, or no team. The Cast then waits a second, as it does
 * after a selection of its own, before it asks for a hero that has not spawned.
 */
export function selected(player: Player, hero: number, team: number): void {
  // Change what the seat names.
  const held = seatOf(player)
  if (!held) return
  const { want } = held
  held.want = {
    ...want,
    ...(want.hero === 'any' ? {} : { hero }),
    ...(want.team === undefined ? {} : { team }),
  }
  held.quietUntil = clock + 1
}

/**
 * spectated leaves a seated player with the spectators spectate just moved
 * them to, until the mod calls seat or selectHero for them.
 */
export function spectated(player: Player): void {
  const held = seatOf(player)
  if (held) held.quietUntil = Infinity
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
