import { expect, spyOn, test } from 'bun:test'

import {
  Call,
  CommandEvent,
  FrameEvent,
  Reply,
  ServiceCall,
  ServiceReply,
  WorldEvent,
} from '../../src/wasm/wasm.pb.js'
import { ModifierFiredEvent } from '../../src/wasm/combat/combat.pb.js'
import { bind, deliver as dispatch } from '../src/host.js'
import {
  after,
  command,
  every,
  onFrame,
  onModifierEvent,
  onWorld,
  sequence,
} from '../src/index.js'
import {
  caller,
  methodOf,
  nameBytes,
  siteAt,
  siteCount,
  sitesKept,
} from '../src/profile.js'

// The library answers every host call it makes with an empty reply.
bind(() => Reply.toBinary({}))

/** deliver sends the mod one host event and returns its decoded reply. */
function deliver(method: string, request: Uint8Array): Reply {
  return Reply.fromBinary(dispatch(Call.toBinary({ method, request })))
}

/** frame delivers a frame at seconds on the game clock. */
function frame(seconds: number): void {
  deliver('Frame', FrameEvent.toBinary({ timeSeconds: seconds }))
}

/** Row is one handler's timings in the profiler's answer. */
interface Row {
  kind: string
  at: string
  calls: number
  ms: number
  max: number
  over: number
}

/** Slow is one event the mod took more than 4 ms to serve. */
interface Slow {
  event: string
  ms: number
  kind: string
  at: string
  siteMs: number
}

/** Timings is the profiler's answer. */
interface Timings {
  frames: Row
  sites: Row[]
  slow: Slow[]
  slowMore: number
}

/** lastText is the profiler's last answer as the library wrote it. */
let lastText = ''

/** profileCall calls the profiler's service with method and decodes its answer. */
function profileCall(method: string): Timings | undefined {
  const reply = deliver(
    'Serve',
    ServiceCall.toBinary({ service: 'modlock.profile', method }),
  )
  expect(reply.error ?? '').toBe('')
  const payload = ServiceReply.fromBinary(
    reply.response ?? new Uint8Array(),
  ).payload
  if (!payload || payload.length === 0) {
    return undefined
  }
  lastText = new TextDecoder().decode(payload)
  return JSON.parse(lastText) as Timings
}

/** registeredAt matches the location of the line of this file that starts with code. */
function registeredAt(code: string): RegExp {
  const line = source.split('\n').findIndex((text) => text.startsWith(code)) + 1
  return new RegExp(`profile\\.test\\.ts:${line}:\\d+$`)
}
const source = await Bun.file(import.meta.path).text()

// The mod's handlers, each registered on its own line of this file.
let frames = 0
let ticks = 0
let commands = 0
onFrame(() => frames++)
every(0.01, () => ticks++)
command('go', () => commands++)

// A slow handler for a frame and one for a world, which spend the fake
// clock's time when the test asks.
let fake = 0
let spend = 0
onFrame(() => {
  fake += spend
})
onWorld(() => {
  fake += spend
})
onModifierEvent('PARRY_SUCCESS', () => {
  fake += spend
})

test('without the profiler the library reads no clock', () => {
  const now = spyOn(performance, 'now')
  try {
    for (let i = 1; i <= 5; i++) {
      deliver('Command', CommandEvent.toBinary({ player: 0, line: 'go' }))
      frame(i)
    }
  } finally {
    now.mockRestore()
  }
  expect(frames).toBe(5)
  expect(ticks).toBeGreaterThan(0)
  expect(commands).toBe(5)
  expect(now).toHaveBeenCalledTimes(0)
})

test('without the profiler a timer made after loading reads no stack and finds no site', () => {
  // Count the stacks made and the maps searched while the loaded mod makes
  // timers.
  frame(6)
  const made = Error
  let stacks = 0
  globalThis.Error = new Proxy(made, {
    // The library's build may call Error without new.
    apply(target, self, args) {
      stacks++
      return Reflect.apply(target, self, args) as Error
    },
    construct(target, args) {
      stacks++
      return Reflect.construct(target, args) as Error
    },
  })
  const spy = spyOn(Map.prototype, 'get')
  const timers = []
  let lookups = 0
  try {
    for (let i = 0; i < 3; i++) {
      timers.push(after(60, () => {}))
      timers.push(every(60, () => {}))
      timers.push(sequence(() => 60))
    }
  } finally {
    globalThis.Error = made
    lookups = spy.mock.calls.length
    spy.mockRestore()
  }

  // End the timers so that later tests count none of them.
  for (const timer of timers) {
    timer.cancel()
  }
  expect({ stacks, lookups }).toEqual({ stacks: 0, lookups: 0 })
})

/** counting counts the Error stacks fn makes and the keys it looks up in maps. */
function counting(fn: () => void): { stacks: number; keys: unknown[] } {
  const made = Error
  let stacks = 0
  globalThis.Error = new Proxy(made, {
    // The library's build may call Error without new.
    apply(target, self, args) {
      stacks++
      return Reflect.apply(target, self, args) as Error
    },
    construct(target, args) {
      stacks++
      return Reflect.construct(target, args) as Error
    },
  })
  const spy = spyOn(Map.prototype, 'get')
  const keys: unknown[] = []
  try {
    fn()
  } finally {
    globalThis.Error = made
    for (const call of spy.mock.calls) {
      keys.push(call[0] as unknown)
    }
    spy.mockRestore()
  }
  return { stacks, keys }
}

test('without the profiler a modifier event looks up no sites', () => {
  // An event no handler takes, and one a handler takes, are each looked up
  // once, for their handlers.
  const looked = counting(() => {
    for (const name of ['PLAYER_RESPAWNED', 'PARRY_SUCCESS']) {
      deliver('ModifierFired', ModifierFiredEvent.toBinary({ name }))
    }
  })
  expect(
    looked.keys.filter(
      (key) => key === 'PLAYER_RESPAWNED' || key === 'PARRY_SUCCESS',
    ),
  ).toEqual(['PLAYER_RESPAWNED', 'PARRY_SUCCESS'])
})

test('without the profiler a command registered again reads no stack', () => {
  // The first registration records its line; replacing it, as a mod may each
  // frame, reads no stack.
  command('again', () => {})
  const replaced = counting(() => {
    for (let i = 0; i < 3; i++) {
      command('again', () => {})
    }
  })
  expect(replaced.stacks).toBe(0)
})

test('the profiler times each handler by where it was registered', () => {
  // The first read turns timing on and reports nothing yet, starting with the
  // library's mark, which the host looks for.
  expect(profileCall('read')?.sites).toEqual([])
  expect(lastText.startsWith('{"modlock":1,"frames":')).toBe(true)
  for (let i = 10; i <= 13; i++) {
    deliver('Command', CommandEvent.toBinary({ player: 0, line: 'go' }))
    frame(i)
  }

  // The next read has each handler's calls, located at its registration.
  const read = profileCall('read')
  expect(read?.frames.calls).toBe(4)
  const sites = new Map<string, Row>()
  for (const row of read?.sites ?? []) {
    if (!sites.has(row.kind)) {
      sites.set(row.kind, row)
    }
  }
  expect(sites.get('onFrame')?.calls).toBe(4)
  expect(sites.get('every')?.calls).toBe(4)
  expect(sites.get('command /go')?.calls).toBe(4)
  expect(sites.get('onFrame')?.at).toMatch(
    registeredAt('onFrame(() => frames++)'),
  )
  expect(sites.get('every')?.at).toMatch(registeredAt('every(0.01'))
  expect(sites.get('command /go')?.at).toMatch(registeredAt("command('go'"))

  // A read resets the counts, and stop turns timing off again.
  frame(14)
  expect(profileCall('read')?.frames.calls).toBe(1)
  expect(profileCall('stop')).toBeUndefined()
  const now = spyOn(performance, 'now')
  try {
    frame(15)
  } finally {
    now.mockRestore()
  }
  expect(now).toHaveBeenCalledTimes(0)
})

test('caller reads both QuickJS and JavaScriptCore stacks', () => {
  const quickjs =
    '    at site (mod.js:10:5)\n    at onFrame (mod.js:20:3)\n    at <anonymous> (mod.js:300:12)\n'
  expect(caller(quickjs, 2)).toBe('mod.js:300:12')
  const jsc =
    'site@/a/mod.js:1:2\nonFrame@/a/mod.js:3:4\nmodule code@/a/mod.js:5:6'
  expect(caller(jsc, 2)).toBe('/a/mod.js:5:6')
  expect(caller('', 2)).toBe('')
})

test('the profiler lists each event over 4 ms with its busiest handler', () => {
  // Read the fake clock, which moves only when a handler spends it.
  const now = spyOn(performance, 'now').mockImplementation(() => fake)
  try {
    profileCall('read')

    // A fast frame, a 6 ms frame, a 5 ms world and twenty more slow frames.
    frame(20)
    spend = 6
    frame(21)
    spend = 5
    deliver('World', WorldEvent.toBinary({ map: 'street_test' }))
    spend = 7
    for (let i = 22; i < 42; i++) {
      frame(i)
    }
    spend = 0

    // The read keeps 16 events and counts the rest.
    const read = profileCall('read')
    const slow = read?.slow ?? []
    expect(slow.length).toBe(16)
    expect(read?.slowMore).toBe(6)
    expect(slow[0]).toMatchObject({
      event: 'Frame',
      ms: 6,
      kind: 'onFrame',
      siteMs: 6,
    })
    expect(slow[0]?.at).toMatch(registeredAt('onFrame(() => {'))
    expect(slow[1]).toMatchObject({
      event: 'World',
      ms: 5,
      kind: 'onWorld',
      siteMs: 5,
    })
    expect(slow[1]?.at).toMatch(registeredAt('onWorld('))
    expect(read?.frames.over).toBe(21)

    // The next read starts afresh.
    expect(profileCall('read')?.slow).toEqual([])
  } finally {
    now.mockRestore()
    profileCall('stop')
  }
})

test('the profiler times a modifier event handler where it was registered', () => {
  const now = spyOn(performance, 'now').mockImplementation(() => fake)
  try {
    profileCall('read')
    spend = 5
    deliver(
      'ModifierFired',
      ModifierFiredEvent.toBinary({ name: 'PARRY_SUCCESS' }),
    )
    spend = 0

    // The handler has its own row, and the slow event names it.
    const read = profileCall('read')
    const row = read?.sites.find(
      (site) => site.kind === 'onModifierEvent PARRY_SUCCESS',
    )
    expect(row).toMatchObject({ calls: 1, ms: 5 })
    expect(row?.at).toMatch(registeredAt("onModifierEvent('PARRY_SUCCESS'"))
    expect(read?.slow[0]).toMatchObject({
      event: 'ModifierFired',
      ms: 5,
      kind: 'onModifierEvent PARRY_SUCCESS',
      siteMs: 5,
    })
  } finally {
    now.mockRestore()
    profileCall('stop')
  }
})

test('methodOf reads the method of an encoded call', () => {
  expect(methodOf(Call.toBinary({ method: 'Frame' }))).toBe('Frame')
  expect(methodOf(new Uint8Array())).toBe('')
  expect(methodOf(new Uint8Array([0x0a, 9, 0x46]))).toBe('')
})

// This test fills the site table, so it runs last.
test('the site table holds at most sitesKept sites and nameBytes of each name', () => {
  // A long name keeps its first nameBytes bytes, in whole characters.
  const long = 'é'.repeat(200)
  const first = siteAt('x'.repeat(500), long)
  expect(first.kind).toBe('x'.repeat(nameBytes))
  expect(first.at).toBe('é'.repeat(nameBytes / 2))

  // A thousand commands of distinct names and a thousand distinct sites
  // leave the table at its limit and one overflow site, which every site
  // past the limit shares.
  for (let i = 0; i < 1000; i++) {
    command(`${i}${long}`, () => {})
  }
  expect(siteCount()).toBe(sitesKept + 1)
  for (let i = 0; i < 1000; i++) {
    siteAt(`kind ${i}`, `${long}:${i}`)
  }
  expect(siteCount()).toBe(sitesKept + 1)
  expect(siteAt('new kind', 'new place')).toBe(siteAt('another kind', ''))
  expect(siteAt('x'.repeat(500), long)).toBe(first)
})
