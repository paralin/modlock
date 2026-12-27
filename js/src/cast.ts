// Cast tracks a mode's active players: one member per connected human, created
// by the mode's join callback and cleaned up by its leave callback. Members are
// keyed by slot and connection generation, so a reconnect is treated as a leave
// followed by a join. Cast updates membership from host player events on the
// next frame and avoids scanning the player list when nothing changed.
//
// Each member can declare a target state (hero, team, and respawn delay), either
// shared across all members or computed per frame from the member's state. If
// the target omits a hero but the game places the player on a team without one,
// Cast assigns a hero so the player is not stuck unseated. On each frame, Cast
// compares the target state with the member's live hero, retries at most once
// per second while they differ, and stops once they match. This is a
// reconciliation loop: dropped or rejected requests are retried automatically
// rather than reported as errors.
//
// Each frame costs one pawn lookup per member, which the mode can read back
// through pawn() instead of querying the game again.

import { heroes, heroNamed } from './heroes.js'
import {
  type Connection,
  type Pawn,
  type Player,
  serverCommand,
} from './host.gen.js'
import { watchPlayers } from './players.js'

/** Want is what a member's hero should be; each field it leaves out is free. */
export interface Want {
  /**
   * hero seats the member on a hero: its name as players know it or as the
   * game does, such as 'Calico' or 'hero_nano', its id, or 'any' for the
   * hero they have or else a random one. 'free' leaves the hero to the player
   * and the game. Without a hero it is free too, but a human who stands on a
   * team without one then gets a random hero.
   */
  readonly hero?: string | number
  /**
   * team is the team, 2 or 3, to seat the member on. Without one a member
   * keeps their hero's team, or else joins the side with fewer members.
   */
  readonly team?: number
  /** respawn is the seconds a fallen hero waits before Cast asks for it back. */
  readonly respawn?: number
}

/** Seating is the hero and team seat gives one player. */
export interface Seating {
  /**
   * hero is the hero's name as players know it or as the game does, such as
   * 'haze' or 'hero_haze', its id, or 'any' for the hero the player has or
   * else a random one. 'any' is the default.
   */
  readonly hero?: string | number
  /**
   * team is the team, 2 or 3. Without one the player keeps their hero's team
   * or joins the side with fewer heroes.
   */
  readonly team?: number
}

/**
 * changeSeconds is how long Cast leaves a member without a hero after they
 * had one, or after they joined when their hero is free. The game's own
 * Change Hero removes the hero before it spawns the new one, and seating the
 * member in that gap would override their pick.
 */
const changeSeconds = 3

/** noWant leaves a member's hero free. */
const noWant: Want = {}

/** CastOptions configures how a Cast manages joining and leaving players. */
export interface CastOptions<M> {
  /** join creates a member state when a human player finishes connecting. */
  join(connection: Connection): M
  /** leave cleans up a member when its connection leaves the slot. */
  leave?(member: M, connection: Connection): void
  /**
   * want specifies the desired state for all members, or a per-member callback.
   * Called every frame per member, so prefer returning a cached Want object.
   */
  want?: Want | ((member: M) => Want)
  /**
   * bots controls bot handling: 'skip' ignores bots (default), 'join' treats
   * them as members, and 'kick' issues a server kick once per bot connection.
   */
  bots?: 'skip' | 'join' | 'kick'
}

/** Seat is one member with what Cast last saw of their hero. */
interface Seat<M> {
  /** connection is the member's connection as the host last reported it. */
  connection: Connection
  readonly member: M
  /** pawn is the member's hero this frame. */
  pawn: Pawn | undefined
  alive: boolean
  /** fellAt is when Cast last saw the hero fall. */
  fellAt: number
  /** hero is the member's hero last frame, or 0 without one. */
  hero: number
  /** heroLostAt is when the member last went from a hero to none. */
  heroLostAt: number
  /** joinedAt is when the member joined, or was last away. */
  joinedAt: number
  /** askedAt is when Cast last asked the game for the want. */
  askedAt: number
  /**
   * refused is the member's hero that the game last would not seat on the team
   * they want, or 0.
   */
  refused: number
}

/** Cast keeps one member of type M per human player. */
export class Cast<M> {
  private readonly seats = new Map<number, Seat<M>>()
  /** kicked holds the connection generation each kicked bot's slot had. */
  private readonly kicked = new Map<number, number>()
  /** reported is the player list the host reported since the last frame. */
  private reported: readonly Connection[] | undefined

  constructor(private readonly options: CastOptions<M>) {
    watchPlayers((players) => {
      this.reported = players
    })
  }

  /** size is the number of members. */
  get size(): number {
    return this.seats.size
  }

  /** members lists the members in the order they joined. */
  members(): M[] {
    return Array.from(this.seats.values(), (seat) => seat.member)
  }

  /** get returns the member in player's slot, if any. */
  get(player: Player): M | undefined {
    return this.seats.get(player.slot)?.member
  }

  /** pawn returns the member's hero as Cast read it this frame. */
  pawn(player: Player): Pawn | undefined {
    return this.seats.get(player.slot)?.pawn
  }

  /**
   * frame settles the joins and leaves reported since the last frame, reads
   * each member's hero, and retries applying any desired state that has not
   * taken effect yet at most once per second. seconds is the game clock.
   */
  frame(seconds: number): void {
    if (this.reported !== undefined) {
      this.settle(this.reported, seconds)
      this.reported = undefined
    }
    for (const seat of this.seats.values()) {
      this.reconcile(seat, seconds)
    }
  }

  /**
   * settle ends the members whose connection left and makes the new ones,
   * joined at now.
   */
  private settle(players: readonly Connection[], now: number): void {
    // A member leaves when their slot empties or a new connection takes it.
    const present = new Map(players.map((c) => [c.player.slot, c]))
    for (const [slot, seat] of this.seats) {
      const connection = present.get(slot)
      if (connection?.generation === seat.connection.generation) {
        seat.connection = connection
        continue
      }
      this.seats.delete(slot)
      this.options.leave?.(seat.member, seat.connection)
    }

    // A human who finished joining becomes a member, and a bot as the
    // policy says.
    const { bots = 'skip' } = this.options
    for (const connection of players) {
      const slot = connection.player.slot
      if (!connection.ready || this.seats.has(slot)) continue
      if (connection.bot && bots !== 'join') {
        if (bots === 'kick') this.kick(connection)
        continue
      }
      this.seats.set(slot, {
        connection,
        member: this.options.join(connection),
        pawn: undefined,
        alive: false,
        fellAt: -Infinity,
        hero: 0,
        heroLostAt: -Infinity,
        joinedAt: now,
        askedAt: -Infinity,
        refused: 0,
      })
    }
  }

  /** kick asks the server to remove a bot, once per connection. */
  private kick(connection: Connection): void {
    const slot = connection.player.slot
    if (this.kicked.get(slot) === connection.generation) return
    this.kicked.set(slot, connection.generation)
    serverCommand(`kick "${connection.name}"`)
  }

  /** reconcile reads a member's hero and asks for the part of the want it lacks. */
  private reconcile(seat: Seat<M>, now: number): void {
    // Note when the hero falls.
    const pawn = seat.connection.player.pawn()
    const alive = pawn !== undefined && pawn.hero !== 0 && pawn.health > 0
    if (seat.alive && !alive) seat.fellAt = now
    seat.pawn = pawn
    seat.alive = alive

    // The game refuses to seat a player who is away, so leave their hero until
    // they return.
    if (seat.connection.away) {
      seat.joinedAt = now
      return
    }

    // Note when a member who had a hero is left without one, so a hero change
    // the game is making finishes before Cast seats them again.
    const had = pawn?.hero ?? 0
    if (had === 0 && seat.hero !== 0) seat.heroLostAt = now
    seat.hero = had
    const changing = had === 0 && now - seat.heroLostAt < changeSeconds

    // Ask at most once a second, first for the seat, then for the hero back.
    if (now - seat.askedAt < 1 || changing) return
    const want = this.wantOf(seat)
    const { respawn } = want
    const hero =
      want.hero === 'free' ? undefined : (want.hero ?? this.stranded(seat, now))
    if (hero !== undefined && !this.seated(seat, want, hero)) {
      seat.askedAt = now
      this.seat(seat, want, hero, now)
    } else if (
      respawn !== undefined &&
      pawn !== undefined &&
      pawn.hero !== 0 &&
      !alive &&
      now - seat.fellAt >= respawn
    ) {
      seat.askedAt = now
      seat.connection.player.respawn()
    }
  }

  /**
   * stranded returns 'any' if a human player has been on team 2 or 3 without a
   * hero for at least changeSeconds after joining; otherwise returns undefined.
   * Players still in hero select after joining have no pawn, spectators are on
   * team 1, and bots are assigned heroes by the game. A spectator who joins a
   * team has a pawn while they pick, so a mode that lets them wants 'free'.
   */
  private stranded(seat: Seat<M>, now: number): 'any' | undefined {
    const { pawn } = seat
    const team = pawn?.team
    const heroless = pawn?.hero === 0 && (team === 2 || team === 3)
    return heroless &&
      !seat.connection.bot &&
      now - seat.joinedAt >= changeSeconds
      ? 'any'
      : undefined
  }

  /** wantOf is what the member in seat wants now. */
  private wantOf(seat: Seat<M>): Want {
    const { want = noWant } = this.options
    return typeof want === 'function' ? want(seat.member) : want
  }

  /** seated reports whether the member's hero shows the hero and team they want. */
  private seated(seat: Seat<M>, want: Want, hero: string | number): boolean {
    // A member needs a hero on the team they want before the hero counts.
    const { pawn } = seat
    if (pawn === undefined || pawn.hero === 0) return false
    if (want.team !== undefined && pawn.team !== want.team) return false
    if (hero === 'any') return true

    // A name outside the released heroes, such as one the game added since,
    // is met by whatever hero the game gave for it.
    const id = typeof hero === 'number' ? hero : heroNamed(hero)?.id
    return id === undefined || pawn.hero === id
  }

  /** seat assigns the member to the given hero and team at game clock now. */
  private seat(
    seat: Seat<M>,
    want: Want,
    hero: string | number,
    now: number,
  ): void {
    // Any hero keeps the one the member has, unless the game refused to seat
    // it, or else takes a random one.
    const had = seat.pawn?.hero ?? 0
    let pick: string | number | undefined = hero
    if (hero === 'any') {
      pick =
        had !== 0 && had !== seat.refused
          ? had
          : heroes[anyHero(seat.connection.player.slot, now, heroes.length)]
              ?.name
    }
    if (pick === undefined) return
    const { player } = seat.connection
    if (player.selectHero(pick, want.team ?? this.side(seat)) !== undefined) {
      seat.refused = 0
    } else if (pick === had) {
      seat.refused = had
    }
  }

  /** side is the team a member joins: their hero's, or the one with fewer heroes. */
  private side(seat: Seat<M>): number {
    // A hero keeps its team. The game puts each connecting player on a team
    // before they have a hero, so a member without one is counted afresh.
    const { pawn } = seat
    if (
      pawn !== undefined &&
      pawn.hero !== 0 &&
      (pawn.team === 2 || pawn.team === 3)
    ) {
      return pawn.team
    }
    let amber = 0
    let sapphire = 0
    for (const other of this.seats.values()) {
      if (other === seat || other.pawn === undefined || other.pawn.hero === 0)
        continue
      if (other.pawn.team === 2) amber++
      if (other.pawn.team === 3) sapphire++
    }
    return sapphire < amber ? 3 : 2
  }
}

/**
 * anyHero returns an index below count for a member in slot who takes any
 * hero at game clock now. It mixes the slot and the clock's milliseconds
 * instead of reading Math.random, because QuickJS and WebAssembly derive
 * different Math.random streams from the same seed, and every build of a mod
 * reads the same slot and clock, so the twin check sees both pick one hero.
 */
function anyHero(slot: number, now: number, count: number): number {
  let h =
    Math.imul(slot + 1, 0x9e3779b1) ^
    Math.imul(Math.floor(now * 1000), 0x85ebca6b)
  h = Math.imul(h ^ (h >>> 15), 0x2c1b3c6d)
  h ^= h >>> 12
  return (h >>> 0) % count
}
