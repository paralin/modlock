// Parity runs the renderer through random screens and stock HUDs, and compares
// every step with a recording. The first recording matched the renderer this one
// replaced, call for call. After a change meant to alter what a player sees,
// record again and review which runs moved:
//
//     RECORD_PARITY=1 bun test ./panorama/parity/

import { expect, test } from 'bun:test'

import { Interfaces } from '../src/interfaces.js'
import { StockGuard } from '../src/guard.js'
import recording from './recording.json'
import { type Run, runGuard, runScreens } from './runs.js'

/** Recorded is one run's digests, one for each step, and its panel writes. */
interface Recorded {
  readonly steps: string
  readonly writes: number
}

const renderer = { Interfaces, StockGuard }
const kinds = {
  screens: (seed: number) => runScreens(renderer, seed, 40),
  guard: (seed: number) => runGuard(renderer, seed, 40),
}
const seeds = Array.from({ length: 20 }, (_, index) => index + 1)

/** digest names each step in six characters, so a run shows where it parted. */
function digest({ steps, writes }: Run): Recorded {
  const names = steps.map((step) =>
    Bun.hash.xxHash32(step).toString(36).padStart(6, '0').slice(-6),
  )
  return { steps: names.join(' '), writes }
}

/** record writes what every run does now over the recording. */
async function record(): Promise<void> {
  const runs = Object.entries(kinds).map(([kind, run]) => [
    kind,
    seeds.map((seed) => digest(run(seed))),
  ])
  const path = new URL('recording.json', import.meta.url)
  await Bun.write(
    path,
    `${JSON.stringify(Object.fromEntries(runs), null, 2)}\n`,
  )
}

if (process.env.RECORD_PARITY) {
  test('records every run', record)
} else {
  for (const [kind, run] of Object.entries(kinds)) {
    test(`random ${kind} match the recording and write no more`, () => {
      const recorded: readonly Recorded[] =
        recording[kind as keyof typeof kinds]
      for (const seed of seeds) {
        // Name the first step that differs, which a rerun of the seed can show.
        const before = recorded[seed - 1]!
        const now = digest(run(seed))
        const steps = before.steps.split(' ')
        const parted = now.steps
          .split(' ')
          .findIndex((s, at) => s !== steps[at])
        expect({ seed, parted }).toEqual({ seed, parted: -1 })
        expect(now.writes).toBeLessThanOrEqual(before.writes)
      }
    })
  }
}
