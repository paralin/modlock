import { expect, test } from 'bun:test'

import {
  type Connection as ConnectionMessage,
  HeroResponse,
  PawnResponse,
  PlayerRequest,
  PlayersChangedEvent,
  SelectHeroRequest,
} from '../../src/wasm/players/players.pb.js'
import {
  Call,
  FrameEvent,
  Reply,
  ServerCommandRequest,
} from '../../src/wasm/wasm.pb.js'
import { bind, deliver } from '../src/host.js'
import {
  Cast,
  type Connection,
  onFrame,
  players,
  setRespawnDelay,
  type Want,
} from '../src/index.js'

/** Hero is the stand-in game's hero for one slot. */
interface Hero {
  hero: number
  team: number
  health: number
}

/** heroes holds each slot's hero in the stand-in game. */
const heroes = new Map<number, Hero>()

/** refusedHero is a hero the stand-in game gives to nobody, or 0. */
let refusedHero = 0

/** refusedSpectator is the slot of a player the game keeps from spectating. */
let refusedSpectator: number | undefined

/** named lists the hero names Cast picked, in order. */
const named: string[] = []

/** asks counts the seats each slot asked for, so the first can be lost. */
const asks = new Map<number, number>()

/** sent lists the calls that change the game, as Method slot. */
const sent: string[] = []

// The stand-in game answers pawn reads from heroes, loses each player's first
// hero selection, and records every call that changes the game.
bind((bytes) => {
  const call = Call.fromBinary(bytes)
  const request = call.request ?? new Uint8Array()
  switch (call.method) {
    case 'Pawn': {
      const slot = PlayerRequest.fromBinary(request).player ?? 0
      const hero = heroes.get(slot)
      return Reply.toBinary({
        response: PawnResponse.toBinary({
          pawn: hero && { entity: 100 + slot, ...hero },
        }),
      })
    }
    case 'SelectHero': {
      const {
        player = 0,
        hero,
        team = 0,
      } = SelectHeroRequest.fromBinary(request)
      const id = hero?.case === 'heroId' ? hero.value : 6
      if (hero?.case === 'heroName') named.push(hero.value)
      if (hero?.case === 'heroId' && id === refusedHero) {
        return Reply.toBinary({ error: 'the game refused that hero' })
      }
      sent.push(`SelectHero ${player} ${id} ${team}`)
      asks.set(player, (asks.get(player) ?? 0) + 1)
      if (asks.get(player) !== 1) {
        heroes.set(player, { hero: id, team, health: 600 })
      }
      return Reply.toBinary({ response: HeroResponse.toBinary({ hero: id }) })
    }
    case 'Spectate': {
      const { player = 0 } = PlayerRequest.fromBinary(request)
      if (player === refusedSpectator) return Reply.toBinary({ error: 'no' })
      heroes.delete(player)
      return Reply.toBinary({})
    }
    case 'Respawn': {
      const slot = PlayerRequest.fromBinary(request).player ?? 0
      sent.push(`Respawn ${slot}`)
      heroes.get(slot)!.health = 600
      return Reply.toBinary({})
    }
    case 'ServerCommand':
      sent.push(ServerCommandRequest.fromBinary(request).command ?? '')
      return Reply.toBinary({})
  }
  return Reply.toBinary({})
})

/** play runs the cast of the test that runs now. */
let play: (seconds: number) => void = () => {}
onFrame(({ timeSeconds }) => play(timeSeconds))

/** report delivers the host's player report. */
function report(players: ConnectionMessage[]): void {
  deliver(
    Call.toBinary({
      method: 'PlayersChanged',
      request: PlayersChangedEvent.toBinary({ players }),
    }),
  )
}

/** frame delivers a frame at seconds and returns the calls it made. */
function frame(seconds: number): string[] {
  sent.length = 0
  deliver(
    Call.toBinary({
      method: 'Frame',
      request: FrameEvent.toBinary({ timeSeconds: seconds }),
    }),
  )
  return sent.slice()
}

test('a cast keeps one member per human and gets them the hero they want', () => {
  // A mode keeps a member per human, each carrying its want: hero 7 for
  // team 3, back 3 seconds after a fall. It kicks bots.
  const events: string[] = []
  let joining: Want = { hero: 7, team: 3 }
  const cast = new Cast({
    join: (c: Connection) => {
      events.push(`join ${c.name}`)
      const want: Want = joining
      return { name: c.name, player: c.player, want }
    },
    leave: (member) => events.push(`leave ${member.name}`),
    want: (member) => member.want,
    bots: 'kick',
  })
  play = (seconds) => cast.frame(seconds)

  // A human still joining is no member; a bot is kicked once.
  const ada = {
    player: 1,
    steamId: 11n,
    name: 'Ada',
    ready: false,
    generation: 1,
  }
  const bot = { player: 2, name: 'Bot', bot: true, ready: true, generation: 1 }
  report([ada, bot])
  expect(frame(1)).toEqual(['kick "Bot"'])
  expect(cast.size).toBe(0)
  report([ada, bot])
  expect(frame(1.1)).toEqual([])

  // Ada joins and is asked for her seat on the same frame. The first seat is
  // lost, so Cast asks again a second later, not sooner.
  report([{ ...ada, ready: true }, bot])
  expect(frame(2)).toEqual(['SelectHero 1 7 3'])
  expect(events).toEqual(['join Ada'])
  expect(frame(2.5)).toEqual([])
  expect(frame(3.1)).toEqual(['SelectHero 1 7 3'])

  // A seated hero settles: frames ask the game for nothing.
  expect(frame(3.2)).toEqual([])
  expect(frame(10)).toEqual([])
  const [member] = cast.members()
  expect(cast.pawn(member!.player)?.hero).toBe(7)

  // Each report hands the same connection the same Player, so === tells two
  // values for one player apart from values for another.
  const adaPlayer = member!.player
  report([{ ...ada, ready: true }, bot])
  expect(players()[0]!.player).toBe(adaPlayer)
  expect(players()[1]!.player).not.toBe(adaPlayer)

  // Her want changes to come back 3 seconds after a fall, read on the next
  // frame. A fallen hero is asked back once its delay passes, once a second.
  member!.want = { hero: 7, team: 3, respawn: 3 }
  heroes.get(1)!.health = 0
  expect(frame(11)).toEqual([])
  expect(frame(13.9)).toEqual([])
  expect(frame(14)).toEqual(['Respawn 1'])
  expect(frame(14.5)).toEqual([])

  // With any hero, the game's own Change Hero leaves her without one for a
  // moment; Cast waits for the game's pick rather than seating her on another.
  member!.want = { hero: 'any', respawn: 3 }
  heroes.set(1, { hero: 0, team: 3, health: 0 })
  expect(frame(15)).toEqual([])
  heroes.set(1, { hero: 9, team: 3, health: 600 })
  expect(frame(16)).toEqual([])
  expect(cast.pawn(member!.player)?.hero).toBe(9)

  // A hero still missing once the change should have finished gets a seat,
  // on the side with fewer heroes rather than the team the game left her on.
  heroes.set(1, { hero: 0, team: 3, health: 0 })
  expect(frame(17)).toEqual([])
  expect(frame(19.9)).toEqual([])
  expect(frame(20)).toEqual(['SelectHero 1 6 2'])
  // The pick comes from the slot and the clock rather than Math.random, so
  // the QuickJS and WebAssembly builds of a mod pick the same hero.
  expect(named).toEqual(['hero_ratking'])

  // The game refuses to move her hero to the other team, as when another
  // player has the same one, so any hero then means another.
  heroes.set(1, { hero: 9, team: 2, health: 600 })
  refusedHero = 9
  member!.want = { hero: 'any', team: 3 }
  named.length = 0
  expect(frame(22)).toEqual([])
  expect(named).toEqual([])
  expect(frame(23)).toEqual(['SelectHero 1 6 3'])
  expect(named).toHaveLength(1)
  refusedHero = 0

  // A reconnect is a leave and a join. She comes back with her hero free,
  // and the game's own spawn on joining leaves her on a team without one,
  // which no pick will fill: Cast seats her on any hero once the change
  // window passes.
  events.length = 0
  joining = {}
  heroes.set(1, { hero: 0, team: 3, health: 0 })
  report([{ ...ada, ready: true, generation: 2 }])
  expect(frame(30)).toEqual([])
  expect(events).toEqual(['leave Ada', 'join Ada'])
  expect(cast.members()[0]!.player).not.toBe(adaPlayer)
  expect(cast.members()[0]!.player).toBe(players()[0]!.player)
  expect(frame(32.9)).toEqual([])
  expect(frame(33)).toEqual(['SelectHero 1 6 2'])
  expect(frame(34)).toEqual([])

  // Her client drops. The game refuses to seat a player who is away, so Cast
  // asks for nothing until she returns, and then waits out the change window.
  heroes.set(1, { hero: 0, team: 3, health: 0 })
  report([{ ...ada, ready: false, away: true, generation: 2 }])
  expect(frame(40)).toEqual([])
  expect(frame(50)).toEqual([])
  report([{ ...ada, ready: true, generation: 2 }])
  expect(frame(51)).toEqual([])
  expect(events).toEqual(['leave Ada', 'join Ada'])
  expect(frame(53.9)).toEqual([])
  expect(frame(54)).toEqual(['SelectHero 1 6 2'])

  // A leave ends the member.
  report([])
  frame(55)
  expect(events).toEqual(['leave Ada', 'join Ada', 'leave Ada'])
  expect(cast.size).toBe(0)
})

test("a free hero stays the player's to pick", () => {
  const cast = new Cast({
    join: (c: Connection) => c.player,
    want: { hero: 'free', respawn: 3 },
  })
  play = (seconds) => cast.frame(seconds)

  // Grace stands on a team without a hero, as a spectator who joins one does
  // while they choose. Neither the cast nor the respawn delay picks for her.
  setRespawnDelay(3)
  const grace = { player: 5, name: 'Grace', ready: true, generation: 1 }
  heroes.set(5, { hero: 0, team: 2, health: 0 })
  report([grace])
  for (const seconds of [100, 104, 120]) expect(frame(seconds)).toEqual([])

  // She picks a hero, falls and comes back as she would with any other want.
  heroes.set(5, { hero: 9, team: 2, health: 600 })
  expect(frame(121)).toEqual([])
  heroes.get(5)!.health = 0
  expect(frame(122)).toEqual([])
  expect(frame(125)).toEqual(['Respawn 5'])
  setRespawnDelay()
  report([])
  frame(126)
})

test('a player answers their connection and takes a seat', () => {
  // Joan joins. The game loses her first seat, so she is asked for again.
  report([{ player: 7, name: 'Joan', ready: true, generation: 1 }])
  const { player } = players()[0]!
  expect(player.connection()?.name).toBe('Joan')
  expect(player.seat({ hero: 7, team: 3 })).toBe(true)
  expect(frame(200)).toEqual(['SelectHero 7 7 3'])
  expect(frame(201.1)).toEqual(['SelectHero 7 7 3'])
  expect(frame(210)).toEqual([])

  // The mod selects another hero and side for her, which takes a moment to
  // load. Her seat follows and waits a second before it asks for that one.
  expect(player.selectHero(13, 2)).toBe(13)
  heroes.set(7, { hero: 7, team: 3, health: 600 })
  expect(frame(210.5)).toEqual([])
  expect(frame(211.5)).toEqual(['SelectHero 7 13 2'])
  expect(frame(220)).toEqual([])

  // A selection the game refuses leaves her seat as it was.
  refusedHero = 7
  expect(player.selectHero(7, 3)).toBe(undefined)
  refusedHero = 0
  expect(frame(230)).toEqual([])

  // A seat for any hero, on no team, stays open to both after a selection.
  expect(player.seat()).toBe(true)
  expect(player.selectHero(7, 3)).toBe(7)
  heroes.set(7, { hero: 6, team: 2, health: 600 })
  expect(frame(240)).toEqual([])

  // The mod sends her to the spectators, and she stays there.
  expect(player.seat({ hero: 7, team: 3 })).toBe(true)
  heroes.set(7, { hero: 7, team: 3, health: 600 })
  expect(frame(250)).toEqual([])
  expect(player.spectate()).toBe(true)
  expect(frame(251)).toEqual([])
  expect(frame(290)).toEqual([])

  // A selection or a new seat brings her back, and so does a spectate that the
  // game refused.
  expect(player.selectHero(13, 2)).toBe(13)
  heroes.delete(7)
  expect(frame(292)).toEqual(['SelectHero 7 13 2'])
  expect(player.spectate()).toBe(true)
  expect(player.seat({ hero: 7, team: 3 })).toBe(true)
  expect(frame(299)).toEqual(['SelectHero 7 7 3'])
  refusedSpectator = 7
  expect(player.spectate()).toBe(false)
  refusedSpectator = undefined
  heroes.set(7, { hero: 6, team: 3, health: 600 })
  expect(frame(301)).toEqual(['SelectHero 7 7 3'])

  report([])
  expect(player.connection()).toBe(undefined)
  expect(player.seat()).toBe(false)
  frame(302)
})
