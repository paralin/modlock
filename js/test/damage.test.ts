import { expect, test } from 'bun:test'

import { DamageEvent, DamagedEvent } from '../../src/wasm/combat/combat.pb.js'
import { Call, Reply } from '../../src/wasm/wasm.pb.js'
import { bind, deliver as dispatch } from '../src/host.js'
import { onDamage, onDamaged, type Player } from '../src/index.js'

// The library answers every host call it makes with an empty reply.
bind(() => Reply.toBinary({}))

/** deliver sends the mod one host event and returns its decoded reply. */
function deliver(method: string, request: Uint8Array): Reply {
  return Reply.fromBinary(dispatch(Call.toBinary({ method, request })))
}

test('a hit names the player of each side, before and after it lands', () => {
  // Record the players each handler hears.
  const heard: [string, Player, Player][] = []
  onDamage((hit) => {
    heard.push(['damage', hit.victimPlayer, hit.attackerPlayer])
  })
  onDamaged((hit) => {
    heard.push(['damaged', hit.victimPlayer, hit.attackerPlayer])
  })

  // A hero in slot 3 hits a hero in slot 1, then a unit hits the hero in slot 1.
  deliver(
    'Damage',
    DamageEvent.toBinary({ victimPlayer: 1, attackerPlayer: 3, amount: 10 }),
  )
  deliver(
    'Damaged',
    DamagedEvent.toBinary({ victimPlayer: 1, attackerPlayer: -1, dealt: 10 }),
  )

  // Each side is a Player for its slot, the unit's slot -1.
  expect(
    heard.map(([event, victim, attacker]) => [
      event,
      victim.slot,
      attacker.slot,
    ]),
  ).toEqual([
    ['damage', 1, 3],
    ['damaged', 1, -1],
  ])
})
