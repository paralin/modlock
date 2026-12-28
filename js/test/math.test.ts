// A release build runs a mod's script on QuickJS beside its compiled build and
// refuses the compiled one when their calls differ by one bit. The two run
// different engines, so each group below logs a digest of its results: the
// check of this file's own release build then compares both engines' math.

import { expect, test } from 'bun:test'

import {
  aimAt,
  distance,
  flatDistance,
  forward,
  length,
  normalize,
} from '../src/vector.js'
import type { Vector } from '../src/index.js'

/** rounds is how many inputs a digest covers. */
const rounds = 400

/** state is the generator's, which starts each group from the same inputs. */
let state = 0

/** between returns the next input from low to high. */
function between(low: number, high: number): number {
  state ^= state << 13
  state ^= state >>> 17
  state ^= state << 5
  return low + ((state >>> 0) / 4294967296) * (high - low)
}

/** point returns a position on a map. */
function point(): Vector {
  return {
    x: between(-9000, 9000),
    y: between(-9000, 9000),
    z: between(-500, 2000),
  }
}

/** digest folds every bit of rounds results of each function into one number. */
function digest(...functions: (() => number)[]): number {
  const bits = new DataView(new ArrayBuffer(8))
  let hash = 0x811c9dc5
  for (const of of functions) {
    state = 0x12345678
    for (let round = 0; round < rounds; round++) {
      bits.setFloat64(0, of())
      hash = Math.imul(hash ^ bits.getUint32(0), 0x01000193)
      hash = Math.imul(hash ^ bits.getUint32(4), 0x01000193)
    }
  }
  return hash >>> 0
}

/** groups holds the functions a mod can reach, by the name their digest logs. */
const groups: Record<string, () => number> = {
  sin: () => digest(() => Math.sin(between(-9000, 9000))),
  cos: () => digest(() => Math.cos(between(-9000, 9000))),
  tan: () => digest(() => Math.tan(between(-7, 7))),
  inverses: () =>
    digest(
      () => Math.asin(between(-1, 1)),
      () => Math.acos(between(-1, 1)),
      () => Math.atan(between(-9, 9)),
      () => Math.atan2(between(-9, 9), between(-9, 9)),
    ),
  hyperbolic: () =>
    digest(
      () => Math.sinh(between(-9, 9)),
      () => Math.cosh(between(-9, 9)),
      () => Math.tanh(between(-3, 3)),
      () => Math.asinh(between(-9000, 9000)),
      () => Math.acosh(between(1, 100)),
      () => Math.atanh(between(-1, 1)),
    ),
  logarithms: () =>
    digest(
      () => Math.log(between(0, 1000)),
      () => Math.log2(between(0, 1000)),
      () => Math.log10(between(0, 1000)),
      () => Math.log1p(between(0, 1)),
      () => Math.exp(between(-20, 20)),
      () => Math.expm1(between(-1, 1)),
    ),
  powers: () =>
    digest(
      () => between(-9000, 9000) ** 2,
      () => between(-9000, 9000) ** 3,
      () => between(0, 1000) ** 0.5,
      () => between(0, 1000) ** between(-5, 5),
      () => Math.cbrt(between(-9000, 9000)),
    ),
  hypot: () =>
    digest(
      () => Math.hypot(between(-9000, 9000), between(-9000, 9000)),
      () => length(point()),
    ),
  vectors: () =>
    digest(
      () => distance(point(), point()),
      () => flatDistance(point(), point()),
      () => normalize(point()).x,
      () => aimAt(point(), point()).pitch,
      () =>
        forward({ pitch: between(-90, 90), yaw: between(-180, 180), roll: 0 })
          .y,
    ),
}

for (const name of Object.keys(groups)) {
  test(`${name} logs its digest for the check of both builds`, () => {
    const first = groups[name]!()
    console.log(`${name} ${first}`)
    expect(groups[name]!()).toBe(first)
  })
}
