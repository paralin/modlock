import { expect, test } from 'bun:test'

import {
  Call,
  FrameEvent,
  Reply,
  ServiceFailure,
  ServiceRepliedEvent,
} from '../../src/wasm/wasm.pb.js'
import {
  ConvarAnsweredEvent,
  ConvarMiss,
} from '../../src/wasm/players/players.pb.js'
import { Player } from '../src/host.gen.js'
import { bind, deliver } from '../src/host.js'
import {
  type ConvarAnswer,
  preferredHero,
  queryConvar,
  task,
  worker,
} from '../src/index.js'

// The library answers every host call it makes with an empty reply.
bind(() => Reply.toBinary({}))

/** clock is the game time of the next frame. */
let clock = 0

/**
 * frame delivers a frame with budget microseconds, then lets the resumed
 * tasks run, as the runtime drains its jobs before the event returns.
 */
async function frame(budget: number): Promise<void> {
  clock += 1 / 64
  deliver(
    Call.toBinary({
      method: 'Frame',
      request: FrameEvent.toBinary({
        timeSeconds: clock,
        budgetMicroseconds: budget,
      }),
    }),
  )
  // The tests also run compiled, with no timers, so let queued jobs run by
  // awaiting: each resumed task and its continuation are a few jobs deep.
  for (let job = 0; job < 32; job++) await Promise.resolve()
}

/** spin holds the thread for ms milliseconds. */
function spin(ms: number): void {
  const until = performance.now() + ms
  while (performance.now() < until) {
    // Spend the time.
  }
}

test('without a budget a task runs to its end in the frame it starts', async () => {
  // Pace between ten steps; with no budget pace never waits.
  let steps = 0
  const work = task(async (t) => {
    for (let i = 0; i < 10; i++) {
      steps++
      await t.pace()
    }
  })
  await frame(0)
  expect(steps).toBe(10)
  expect(work.finished).toBe(true)
})

test('every task takes a step in each frame however costly the others', async () => {
  // A 1 ms step against a 100 us budget: the first task is late at once.
  const steps = [0, 0]
  const works = [0, 1].map((index) =>
    task(async (t) => {
      for (;;) {
        spin(1)
        steps[index]!++
        await t.pace()
      }
    }),
  )
  await frame(100)
  await frame(100)
  await frame(100)
  expect(steps).toEqual([3, 3])

  // Bun runs every test file in one process with one task list, and a frame
  // without a budget runs each task to its end, so end these endless tasks
  // before a later frame meets them.
  for (const work of works) work.cancel()
  await frame(100)
  expect(works.every((work) => work.finished)).toBe(true)
})

test('a cancelled task runs no further step and unwinds', async () => {
  let steps = 0
  let unwound = false
  const work = task(async (t) => {
    try {
      for (;;) {
        steps++
        await t.frame()
      }
    } finally {
      unwound = true
    }
  })
  await frame(100)
  work.cancel()
  await frame(100)
  await frame(100)
  expect(steps).toBe(1)
  expect(unwound).toBe(true)
  expect(work.finished).toBe(true)
})

test('a worker the host does not run answers inline in a later frame', async () => {
  // The bound host starts the call as number 0; a host that runs no worker
  // for the mod then ends it as unavailable, and the worker falls back to
  // its handle.
  const double = worker('double.worker.js', (request) =>
    request.map((b) => b * 2),
  )
  let answer: Uint8Array | undefined
  void double.call(new Uint8Array([1, 2, 3])).then((a) => {
    answer = a
  })
  deliver(
    Call.toBinary({
      method: 'ServiceReplied',
      request: ServiceRepliedEvent.toBinary({
        call: 0n,
        failure: ServiceFailure.UNAVAILABLE,
      }),
    }),
  )
  expect(answer).toBeUndefined()
  await frame(100)
  expect(answer).toEqual(new Uint8Array([2, 4, 6]))
})

test('a console variable query resolves once with its answer or its miss', async () => {
  // The bound host starts every query as number 0, so each query here ends
  // before the next starts.
  const player = new Player(2)
  const answer = (event: { value?: string; miss?: ConvarMiss }) =>
    deliver(
      Call.toBinary({
        method: 'ConvarAnswered',
        request: ConvarAnsweredEvent.toBinary({
          query: 0n,
          player: 2,
          ...event,
        }),
      }),
    )

  // The hideout's hero is the one the game's picker starts on.
  let hero: number | undefined = -1
  void preferredHero(player).then((h) => {
    hero = h
  })
  answer({ value: '13' })
  answer({ value: '14' })
  await frame(100)
  expect(hero).toBe(13)

  // A refused or garbled answer gives no hero, and a miss says why.
  hero = -1
  void preferredHero(player).then((h) => {
    hero = h
  })
  answer({ value: '13 ' })
  await frame(100)
  expect(hero).toBeUndefined()

  let missed: ConvarAnswer | undefined
  void queryConvar(player, 'sv_cheats', { timeoutMs: 1000 }).then((a) => {
    missed = a
  })
  answer({ miss: ConvarMiss.LEFT })
  await frame(100)
  expect(missed).toEqual({ miss: 'left' })
})
