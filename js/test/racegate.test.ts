import { expect, test } from 'bun:test'

import {
  EntityOptions,
  EntityResponse,
} from '../../src/wasm/entities/entities.pb.js'
import { ObjectResponse } from '../../src/wasm/objects/objects.pb.js'
import { Call, Reply } from '../../src/wasm/wasm.pb.js'
import { bind } from '../src/host.js'
import { RaceGate } from '../src/kit/racegate.js'
import { advance } from '../src/timer.js'

/** points lists the names of the points the gates spawned. */
const points: string[] = []

/** handle numbers the entities the host makes. */
let handle = 1

bind((bytes) => {
  const call = Call.fromBinary(bytes)
  if (call.method === 'CreateEntity') {
    // Note a named point, and give each entity a handle of its own.
    const { keyValues } = EntityOptions.fromBinary(call.request)
    const name = keyValues?.find(({ key }) => key === 'targetname')?.value
    if (name?.value?.case === 'text') points.push(name.value.value)
    return Reply.toBinary({
      response: EntityResponse.toBinary({ entity: handle++ }),
    })
  }
  if (call.method === 'CreateParticle' || call.method === 'CreateText') {
    return Reply.toBinary({
      response: ObjectResponse.toBinary({ object: handle++ }),
    })
  }
  return Reply.toBinary({})
})

/** stand stands a gate and returns it with its points' names. */
function stand(): { gate: RaceGate; names: string[] } {
  points.length = 0
  const gate = RaceGate.stand({ foot: { x: 0, y: 0, z: 0 }, yaw: 0 })
  return { gate, names: points.toSorted() }
}

test('a gate takes the names of a removed gate, but not at once', () => {
  advance(0)
  const first = stand()
  expect(new Set(first.names).size).toBe(8)

  // The engine may still hold the old points right after the removal.
  first.gate.remove()
  const second = stand()
  expect(new Set([...first.names, ...second.names]).size).toBe(16)

  // Later the names are free, and a second removal does not free them twice.
  first.gate.remove()
  advance(2)
  const third = stand()
  expect(third.names).toEqual(first.names)
  const fourth = stand()
  const used = [...second.names, ...third.names, ...fourth.names]
  expect(new Set(used).size).toBe(24)
})
