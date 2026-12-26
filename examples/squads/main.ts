// Squads: a free-for-all of squads of three. Each player who joins fills the
// smallest squad, and /squad 2 moves the player who types it to squad 2. Allies
// see each other through walls and cannot hurt each other.
import { command, onPlayerJoin, type Player, players, toast } from 'modlock'

const squads = [1, 2, 3, 4]
const squadSize = 3

/** squadOf is the squad each player's slot is in. */
const squadOf = new Map<number, number>()

/** sizeOf counts the players who are in a squad now. */
function sizeOf(squad: number): number {
  return players().filter(({ player }) => squadOf.get(player.slot) === squad)
    .length
}

/** join puts a player in a squad and tells them so. */
function join(player: Player, squad: number): void {
  if (!player.setSquad(squad)) {
    return
  }
  squadOf.set(player.slot, squad)
  toast(player, `You are in squad ${squad}.`)
}

onPlayerJoin(({ connection: { player } }) => {
  // The slot may still name the squad of a player who left.
  squadOf.delete(player.slot)
  player.seat()
  join(
    player,
    squads.reduce((best, squad) =>
      sizeOf(squad) < sizeOf(best) ? squad : best,
    ),
  )
})

command('squad', (player, args) => {
  const squad = Number(args)
  if (!squads.includes(squad)) {
    toast(player, `Choose a squad from 1 to ${squads.length}.`)
  } else if (squadOf.get(player.slot) !== squad && sizeOf(squad) >= squadSize) {
    toast(player, `Squad ${squad} is full.`)
  } else {
    join(player, squad)
  }
})
