import { expect, test } from 'bun:test'

import {
  AliveResponse,
  EntityOptions,
  EntityRequest,
  EntityResponse,
  PickupResponse,
  SetEntityHiddenRequest,
  MoveEntitiesRequest,
  MoveEntitiesResponse,
} from '../../src/wasm/entities/entities.pb.js'
import {
  FieldListResponse,
  ReadFieldsRequest,
  ReadFieldsResponse,
  FieldResponse,
} from '../../src/wasm/fields/fields.pb.js'
import { NpcResponse } from '../../src/wasm/npcs/npcs.pb.js'
import { ObjectResponse } from '../../src/wasm/objects/objects.pb.js'
import {
  PawnResponse,
  PawnsResponse,
  PlayerRequest,
} from '../../src/wasm/players/players.pb.js'
import { Lane, ZiplineRequest } from '../../src/wasm/movement/movement.pb.js'
import { TraceResult } from '../../src/wasm/combat/combat.pb.js'
import { Call, Reply } from '../../src/wasm/wasm.pb.js'
import {
  CCitadel_Ability_Hook,
  CCitadel_BreakableProp,
  create,
} from '../src/entities.js'
import * as generated from '../src/host.gen.js'
import {
  Entity,
  type Pawn,
  Player,
  readField,
  readFieldList,
  moveEntities,
  readFields,
  readModifierField,
  WorldObject,
} from '../src/host.gen.js'
import { bind, call, deliver } from '../src/host.js'
import * as modlock from '../src/index.js'
import { onFrame } from '../src/index.js'
import { setPawnCache } from '../src/pawns.js'

/** answer is what the bound transport replies with next. */
let answer = Reply.toBinary({})

/** sent holds the Calls the transport carried, decoded. */
const sent: { method: string; request: Uint8Array }[] = []
bind((bytes) => {
  const decoded = Call.fromBinary(bytes)
  sent.push({
    method: decoded.method ?? '',
    request: decoded.request ?? new Uint8Array(),
  })
  return answer
})

test('a call frames its method and request as the generated codec reads them', () => {
  // Requests across the one and two byte length boundary, and an empty one.
  for (const size of [0, 1, 127, 128, 300, 20000]) {
    const request = new Uint8Array(size).map((_, i) => i & 0xff)
    sent.length = 0
    call('Pawn', request)
    expect(sent).toEqual([{ method: 'Pawn', request }])
  }
})

test('a method name outside ASCII still reaches the host intact', () => {
  sent.length = 0
  call('Pawné', new Uint8Array([1, 2]))
  expect(sent).toEqual([{ method: 'Pawné', request: new Uint8Array([1, 2]) }])
})

test('a reply returns its response, or undefined when it names an error', () => {
  // A response comes back as its bytes.
  answer = Reply.toBinary({ response: new Uint8Array([9, 8, 7]) })
  expect(Array.from(call('Pawn', new Uint8Array())!)).toEqual([9, 8, 7])

  // A reply without a response is an empty success.
  answer = Reply.toBinary({})
  expect(call('Pawn', new Uint8Array())!.length).toBe(0)

  // An error fails the call even beside a response.
  answer = Reply.toBinary({ error: 'no pawn', response: new Uint8Array([1]) })
  expect(call('Pawn', new Uint8Array())).toBeUndefined()

  // A long response takes a multi-byte length.
  const long = new Uint8Array(1000).fill(5)
  answer = Reply.toBinary({ response: long })
  expect(call('Pawn', new Uint8Array())).toEqual(long)
})

test('create types each key by its own table or a base, and fills the subclass', () => {
  // The host answers with the new entity's handle.
  sent.length = 0
  answer = Reply.toBinary({ response: EntityResponse.toBinary({ entity: 42 }) })
  const prop = create('citadel_breakable_prop', {
    position: { x: 1, y: 2, z: 3 },
    keys: { health: 50, gravity: 0.5 },
  })
  expect(prop).toBeInstanceOf(CCitadel_BreakableProp)
  expect(prop?.handle).toBe(42)

  // health and gravity come from CBaseEntity's table, at the root of the
  // prop's bases.
  const options = EntityOptions.fromBinary(sent[0]!.request)
  expect(options.subclass).toBe('citadel_breakable_prop_vase')
  expect(options.keyValues).toEqual([
    { key: 'health', value: { value: { case: 'integer', value: 50 } } },
    { key: 'gravity', value: { value: { case: 'number', value: 0.5 } } },
  ])
  answer = Reply.toBinary({})
})

test('a pawn read keeps what its event read until the game may change', () => {
  // The stand-in game holds each slot's hero health and answers Pawn and
  // Pawns from it; SetStamina stands for any call that may write.
  const health = new Map([
    [1, 100],
    [2, 200],
  ])
  let pawnsFails = false
  const pawn = (slot: number) => {
    const h = health.get(slot)
    return h === undefined ? undefined : { entity: 10 + slot, health: h }
  }
  bind((bytes) => {
    const c = Call.fromBinary(bytes)
    sent.push({
      method: c.method ?? '',
      request: c.request ?? new Uint8Array(),
    })
    switch (c.method) {
      case 'Pawn': {
        const slot =
          PlayerRequest.fromBinary(c.request ?? new Uint8Array()).player ?? 0
        return Reply.toBinary({
          response: PawnResponse.toBinary({ pawn: pawn(slot) }),
        })
      }
      case 'Pawns':
        if (pawnsFails) return Reply.toBinary({ error: 'busy' })
        return Reply.toBinary({
          response: PawnsResponse.toBinary({
            pawns: [...health.keys()].map((player) => ({
              player,
              pawn: pawn(player),
            })),
          }),
        })
    }
    return Reply.toBinary({})
  })
  const methods = () => sent.splice(0).map((s) => s.method)
  const one = Player.of(1)
  const two = Player.of(2)
  const three = Player.of(3)
  let inside: () => void = () => {}
  onFrame(() => inside())
  const event = (body: () => void, cached = true) => {
    // The library catches what a handler throws, so a failed check is thrown
    // again out here.
    let failed: { error: unknown } | undefined
    inside = () => {
      // Another test file's frame handler may have read a pawn before this one,
      // so forget what it read.
      setPawnCache(cached)
      sent.length = 0
      try {
        body()
      } catch (error) {
        failed = { error }
      }
    }
    deliver(Call.toBinary({ method: 'Frame' }))
    inside = () => {}
    if (failed) throw failed.error
  }
  sent.length = 0

  // Outside an event every read reaches the host.
  one.pawn()
  one.pawn()
  expect(methods()).toEqual(['Pawn', 'Pawn'])

  let first: Pawn | undefined
  event(() => {
    // The first slot takes its own call and is answered again after it.
    first = one.pawn()
    expect(one.pawn()).toBe(first)
    expect(methods()).toEqual(['Pawn'])

    // A second slot reads every slot at once, and the batch answers the rest,
    // a slot with no pawn included.
    expect(two.pawn()?.health).toBe(200)
    expect(three.pawn()).toBeUndefined()
    expect(one.pawn()).toBe(first)
    expect(methods()).toEqual(['Pawns'])

    // Non-pawn calls (Log, CenterText, BlockInput) keep the cached pawns intact.
    call('Log', new Uint8Array())
    call('CenterText', new Uint8Array())
    call('BlockInput', new Uint8Array())
    expect(one.pawn()).toBe(first)
    expect(two.pawn()?.health).toBe(200)
    expect(methods()).toEqual(['Log', 'CenterText', 'BlockInput'])

    // Driving a bot tells it what to do in the next step, and moves nothing yet.
    three.drive({
      facing: { pitch: 0, yaw: 0, roll: 0 },
      forward: 1,
      left: 0,
      held: 0n,
      pressed: 0n,
    })
    expect(one.pawn()).toBe(first)
    expect(two.pawn()?.health).toBe(200)
    expect(methods()).toEqual(['Drive'])

    // A text or model is no player's hero, so moving one keeps them too.
    const sign = new WorldObject(50)
    sign.move({ x: 1, y: 2, z: 3 })
    sign.remove()
    expect(one.pawn()).toBe(first)
    expect(methods()).toEqual(['MoveEntity', 'RemoveEntity'])

    // Any other entity may be a hero, so moving it drops the reads.
    new Entity(11).move(undefined, undefined, { x: 0, y: 0, z: 9 })
    expect(one.pawn()).toBe(first)
    expect(two.pawn()?.health).toBe(200)
    expect(methods()).toEqual(['MoveEntity', 'Pawn', 'Pawns'])

    // A call that may write drops the reads; unchanged bytes keep their Pawn,
    // and changed ones decode anew.
    health.set(2, 150)
    one.setStamina(50)
    expect(one.pawn()).toBe(first)
    expect(two.pawn()?.health).toBe(150)
    expect(methods()).toEqual(['SetStamina', 'Pawn', 'Pawns'])
  })

  // The next event reads again, since the game ran between them.
  health.set(1, 90)
  event(() => {
    expect(one.pawn()?.health).toBe(90)
    expect(one.pawn()).not.toBe(first)
    expect(methods()).toEqual(['Pawn'])
  })

  // A failed Pawns leaves the rest of its event to single reads, and the
  // next event batches again.
  pawnsFails = true
  event(() => {
    one.pawn()
    two.pawn()
    one.setStamina(50)
    one.pawn()
    two.pawn()
    expect(methods()).toEqual([
      'Pawn',
      'Pawns',
      'Pawn',
      'SetStamina',
      'Pawn',
      'Pawn',
    ])
  })
  pawnsFails = false
  event(() => {
    one.pawn()
    two.pawn()
    expect(methods()).toEqual(['Pawn', 'Pawns'])
  })

  // With the cache off, every read in an event reaches the host.
  event(() => {
    one.pawn()
    one.pawn()
    expect(methods()).toEqual(['Pawn', 'Pawn'])
  }, false)
  setPawnCache(true)
})

test('one set of methods serves every kind the mod places', () => {
  // The stand-in host makes a new entity for each creation and answers the
  // rest as done.
  let next = 100
  bind((bytes) => {
    const c = Call.fromBinary(bytes)
    sent.push({
      method: c.method ?? '',
      request: c.request ?? new Uint8Array(),
    })
    switch (c.method) {
      case 'CreateEntity':
        return Reply.toBinary({
          response: EntityResponse.toBinary({ entity: next++ }),
        })
      case 'CreateText':
        return Reply.toBinary({
          response: ObjectResponse.toBinary({ object: next++ }),
        })
      case 'SpawnNpc':
        return Reply.toBinary({
          response: NpcResponse.toBinary({ npc: next++ }),
        })
      case 'CreatePickup':
        return Reply.toBinary({
          response: PickupResponse.toBinary({ pickup: next++ }),
        })
      case 'RemoveEntity':
        return Reply.toBinary({
          response: AliveResponse.toBinary({ alive: true }),
        })
    }
    return Reply.toBinary({})
  })

  // Each creation call returns its kind, and every kind is an Entity.
  const position = { x: 0, y: 0, z: 0 }
  const placed: (Entity | undefined)[] = [
    modlock.createEntity({
      designerName: 'prop_dynamic',
      subclass: '',
      team: 0,
      position,
    }),
    modlock.createText({ text: 'one', position }),
    modlock.spawnNpc({
      className: 'npc_trooper',
      unit: 'trooper_melee',
      team: 4,
      position,
    }),
    modlock.createPickup('urn', position),
  ]
  expect(placed.every((each) => each instanceof Entity)).toBe(true)
  expect(placed.map((each) => each?.entity)).toEqual([100, 101, 102, 103])
  expect((placed[1] as WorldObject).id).toBe(101)

  // The shared methods name every kind by its handle.
  for (const each of placed) {
    sent.length = 0
    expect(each?.move(position)).toBe(true)
    expect(each?.setHidden(Player.of(3), true)).toBe(true)
    expect(each?.showOnlyTo([3])).toBe(true)
    expect(each?.showToAll()).toBe(true)
    expect(each?.remove()).toBe(true)
    expect(sent.map((c) => c.method)).toEqual([
      'MoveEntity',
      'SetEntityHidden',
      'ShowEntityOnlyTo',
      'ShowEntityToAll',
      'RemoveEntity',
    ])
    const named = sent.map((c) => EntityRequest.fromBinary(c.request).entity)
    expect(new Set(named)).toEqual(new Set([each?.entity]))
    expect(SetEntityHiddenRequest.fromBinary(sent[1]!.request)).toEqual({
      entity: each!.entity,
      player: 3,
      hidden: true,
    })
  }
})

test('every generated constructor is reachable from the package root', () => {
  // An explicit export in index.ts silently shadows a star export of the
  // same name, so a handwritten export must never reuse a message's name.
  const root = modlock as Record<string, unknown>
  const constructors = Object.entries(generated).filter(
    ([, value]) => typeof (value as { of?: unknown }).of === 'function',
  )
  expect(constructors.length).toBeGreaterThan(0)
  const shadowed = constructors.filter(([name, value]) => root[name] !== value)
  expect(shadowed.map(([name]) => name)).toEqual([])
})

test('a zipline without a facing leaves the ride direction to the game', () => {
  // Without the optional arguments the request holds only the player and
  // lane, so the host warps with a zero forward as before.
  answer = Reply.toBinary({})
  sent.length = 0
  expect(new Player(3).zipline('yellow')).toBe(true)
  const plain = ZiplineRequest.fromBinary(sent[0]!.request)
  expect(plain).toEqual({ player: 3, lane: Lane.YELLOW })

  // A facing, a point to get on near and a longer intro reach the host.
  sent.length = 0
  const facing = { pitch: 0, yaw: 90, roll: 0 }
  const near = { x: 1, y: 2, z: 3 }
  expect(new Player(3).zipline('blue', facing, near, 0.5)).toBe(true)
  const chosen = ZiplineRequest.fromBinary(sent[0]!.request)
  expect(chosen.lane).toBe(Lane.BLUE)
  expect(chosen.facing).toEqual({ yaw: 90 })
  expect(chosen.near).toEqual(near)
  expect(chosen.extraIntro).toBe(0.5)
})

test('a trace the host cannot run never reads as a miss', () => {
  // reply answers the next call with result.
  let next = Reply.toBinary({})
  bind(() => next)
  const reply = (result: TraceResult) => {
    next = Reply.toBinary({ response: TraceResult.toBinary(result) })
  }
  const line = { start: { x: 0, y: 0, z: 64 }, end: { x: 0, y: 0, z: -64 } }

  // A hit, a miss and an unavailable trace each come back as their own case.
  reply({
    result: {
      case: 'hit',
      value: { position: { x: 0, y: 0, z: 0 }, normal: { z: 1 }, entity: 7 },
    },
  })
  expect(modlock.trace(line)).toEqual({
    hit: {
      position: { x: 0, y: 0, z: 0 },
      normal: { x: 0, y: 0, z: 1 },
      startSolid: false,
      entity: 7,
    },
  })
  reply({ result: { case: 'miss', value: {} } })
  const miss = modlock.trace(line)
  expect(miss).toEqual({ miss: {} })
  reply({
    result: { case: 'unavailable', value: { reason: 'collision not ready' } },
  })
  const unavailable = modlock.trace(line)
  expect(unavailable).toEqual({
    unavailable: { reason: 'collision not ready' },
  })
  expect(unavailable).not.toEqual(miss)

  // ground finds no floor without a hit, whichever way the trace ended.
  expect(modlock.ground({ x: 0, y: 0, z: 0 })).toBeUndefined()

  // Only invalid options fail the call.
  next = Reply.toBinary({ error: 'a trace ignores at most two entities' })
  expect(modlock.trace({ ...line, ignore: [1, 2, 3] })).toBeUndefined()
})

test('a handle that names no entity reads as undefined', () => {
  // Every field holds the same number.
  const noEntity = 0xffffffff
  let held = noEntity
  bind((bytes) => {
    const value = { value: { case: 'number' as const, value: held } }
    const list = Call.fromBinary(bytes).method === 'ReadFieldList'
    return Reply.toBinary({
      response: list
        ? FieldListResponse.toBinary({ values: [value] })
        : FieldResponse.toBinary({ value }),
    })
  })
  const victim = [1, 'CCitadel_Ability_Hook', 'm_hHookVictim'] as const
  expect(readField(...victim, 'handle')).toBeUndefined()
  expect(
    readModifierField(1, 'modifier', 'CBaseModifier', 'm_hCaster', 'handle'),
  ).toBeUndefined()
  expect(new CCitadel_Ability_Hook(1).m_hHookVictim).toBeUndefined()

  // In a field of another type, or in a list, it is only a number.
  expect(readField(1, 'CBaseEntity', 'm_spawnflags', 'uint32')).toBe(noEntity)
  expect(readFieldList(...victim, 'handle')).toEqual([noEntity])

  // Another handle reads as it is, 0 too.
  for (held of [0, 42]) {
    expect(readField(...victim, 'handle')).toBe(held)
    expect(new CCitadel_Ability_Hook(1).m_hHookVictim?.handle).toBe(held)
  }
})

test('readFields answers columns in step with the live entities', () => {
  // The host reports one entity gone and one that refuses the second field.
  bind((bytes) => {
    const call = Call.fromBinary(bytes)
    expect(call.method).toBe('ReadFields')
    const request = ReadFieldsRequest.fromBinary(call.request)
    expect(request.entities).toEqual([7, 8, 9])
    expect(request.fields?.map((f) => f.field)).toEqual(['m_flScale', 'm_id'])
    return Reply.toBinary({
      response: ReadFieldsResponse.toBinary({
        read: {
          entities: [7, 9],
          gone: [8],
          columns: [
            { numbers: [1, 0.5] },
            { integers: [0n, 5n], refused: [7], error: 'not a prop' },
          ],
        },
      }),
    })
  })
  const read = readFields(
    [7, 8, 9],
    [
      { className: 'CGameSceneNode', field: 'm_flScale', type: 'float32' },
      { className: 'CProp', field: 'm_id', type: 'uint64' },
    ],
  )
  expect(read).toEqual({
    entities: [7, 9],
    gone: [8],
    columns: [
      { numbers: [1, 0.5], integers: [], texts: [], refused: [], error: '' },
      {
        numbers: [],
        integers: [0n, 5n],
        texts: [],
        refused: [7],
        error: 'not a prop',
      },
    ],
  })
})

test('moveEntities sends plain lists and names what did not move', () => {
  let sent: MoveEntitiesRequest = {}
  bind((bytes) => {
    sent = MoveEntitiesRequest.fromBinary(Call.fromBinary(bytes).request)
    return Reply.toBinary({
      response: MoveEntitiesResponse.toBinary({
        result: { unmoved: [8], error: 'gone' },
      }),
    })
  })
  const result = moveEntities(
    [7, 8],
    [1, 2, 3, 4, 5, 6],
    undefined,
    [0, 0, 9, 0, 0, 9],
  )
  expect(result).toEqual({ unmoved: [8], error: 'gone' })
  expect(sent.entities).toEqual([7, 8])
  expect(sent.positions).toEqual([1, 2, 3, 4, 5, 6])
  expect(sent.facings ?? []).toEqual([])
  expect(sent.velocities).toEqual([0, 0, 9, 0, 0, 9])
})
