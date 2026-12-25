// Compares the runtime's protobuf codec with the generated one on every message
// type of the library. native_message_test.go bundles this file as the library's
// QuickJS bundles are, runs it on the runtime and fails on each line it logs
// before the last.

import { BinaryReader, BinaryWriter } from '@aptre/protobuf-es-lite'
import type {
  FieldInfo,
  MessageCodec,
  MessageType,
} from '@aptre/protobuf-es-lite'

import { modules } from 'library-messages'

/** Bridge is the part of __modlock the test reads and watches. */
interface Bridge {
  log: (line: string) => void
  encodeMessage: (type: number, message: object) => Uint8Array | undefined
  decodeMessage: (type: number, bytes: Uint8Array) => object | undefined
  event?: () => Uint8Array
}
const bridge = (globalThis as unknown as { __modlock: Bridge }).__modlock

/** Obj is a message as a record of its fields. */
type Obj = Record<string, unknown>

/** seed drives random, so each run makes the same messages. */
let seed = 1
function random(): number {
  seed = (seed + 0x6d2b79f5) | 0
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296
}
function pick<T>(from: readonly T[]): T {
  return from[Math.floor(random() * from.length)]!
}

// The values each kind of field takes, the odd ones a mod could pass included.
const numbers = [
  0,
  -0,
  1,
  -1,
  127,
  128,
  300,
  1.5,
  -2.75,
  65535,
  2147483647,
  -2147483648,
  2147483648,
  4294967295,
  4294967296,
  -4294967297,
  1e21,
  Number.NaN,
  Number.POSITIVE_INFINITY,
]
const bigints = [
  0n,
  1n,
  -1n,
  127n,
  128n,
  76561198000000000n,
  -(2n ** 63n),
  2n ** 63n - 1n,
  2n ** 64n - 1n,
]
const strings = [
  '',
  'a',
  'Hero name',
  'é漢🎮',
  '\ud800',
  'nul\0nul',
  '__proto__',
  '7',
  'x'.repeat(200),
]
const byteses = [
  new Uint8Array(),
  new Uint8Array([0]),
  new Uint8Array(200).fill(7),
  new Uint8Array([1, 2, 3, 4]).subarray(1, 3),
]

/** value makes one value of field. */
function value(field: FieldInfo, depth: number): unknown {
  if (field.msg !== undefined) return message(field.msg, depth + 1)
  switch (field.scalar) {
    case 3:
    case 4:
    case 6:
      return pick(bigints)
    case 8:
      return random() < 0.5
    case 9:
      return pick(strings)
    case 12:
      return pick(byteses)
    default:
      return pick(numbers)
  }
}

/** message makes a message of type with some of its fields set. */
function message(type: MessageCodec, depth: number): Obj {
  const made: Obj = {}
  const chance = depth > 3 ? 0.05 : pick([0.1, 0.5, 1])
  for (const field of type.fields().list) {
    if (random() > chance) continue
    if (random() < 0.05) {
      made[field.shape === 4 ? field.oneof : field.local] = pick([
        undefined,
        null,
      ])
      continue
    }
    switch (field.shape) {
      case 2:
        made[field.local] = Array.from({ length: pick([0, 1, 3, 40]) }, () =>
          value(field, depth),
        )
        break
      case 3: {
        const map: Obj = {}
        for (let i = pick([0, 1, 3]); i > 0; i--) {
          const key = field.key === 9 ? pick(strings) : String(i)
          Object.defineProperty(map, key, {
            value: value(field, depth),
            configurable: true,
            enumerable: true,
            writable: true,
          })
        }
        made[field.local] = map
        break
      }
      case 4:
        made[field.oneof] = pick([
          { case: field.local, value: value(field, depth) },
          { case: field.local, value: undefined },
          { case: undefined },
        ])
        break
      default:
        made[field.local] = value(field, depth)
    }
  }
  return made
}

/** show writes a message or an error so that two that differ look different. */
function show(from: unknown): string {
  // Mark bytes, and a map, which has no prototype.
  if (from instanceof Uint8Array) return `bytes(${from.join()})`
  if (Array.isArray(from)) return `[${from.map(show).join()}]`
  if (typeof from === 'object' && from !== null) {
    const kind = Object.getPrototypeOf(from) === null ? 'map' : ''
    return `${kind}{${Object.entries(from)
      .map(([key, held]) => `${JSON.stringify(key)}:${show(held)}`)
      .join()}}`
  }

  // Tell a string from a number, a big integer from both, and -0 from 0.
  if (typeof from === 'string') return JSON.stringify(from)
  if (typeof from === 'bigint') return `${from}n`
  return Object.is(from, -0) ? '-0' : String(from)
}

/** outcome shows what run returned, or that it threw. */
function outcome(run: () => unknown): string {
  try {
    return show(run())
  } catch {
    return 'threw'
  }
}

/** encode encodes with the generated codec. */
function encode(type: MessageType<Obj>, from: Obj): Uint8Array {
  const writer = new BinaryWriter()
  type.encode(from, writer)
  return writer.finish()
}

/** decode decodes with the generated codec. */
function decode(type: MessageType<Obj>, bytes: Uint8Array): Obj {
  const reader = new BinaryReader(bytes)
  return type.decode(reader, reader.len, {})
}

/** damaged returns bytes cut short, or with one byte changed. */
function damaged(bytes: Uint8Array): Uint8Array {
  // Cut a third of them, and change a byte of the others.
  const at = Math.floor(random() * bytes.length)
  if (random() < 0.3) return bytes.slice(0, at)
  const copy = bytes.slice()
  copy[at] = Math.floor(random() * 256)
  return copy
}

// Count the calls the runtime's codec answers and declines.
let answered = 0
let declined = 0
const { encodeMessage, decodeMessage } = bridge
function counted<T>(result: T): T {
  if (result === undefined) declined++
  else answered++
  return result
}
bridge.encodeMessage = (type, from) => counted(encodeMessage(type, from))
bridge.decodeMessage = (type, bytes) => counted(decodeMessage(type, bytes))

/** generatedOnly names the types whose fields the runtime does not handle. */
const generatedOnly = new Set<string>([
  'modlock.studio.Placement',
  'modlock.studio.World',
  'modlock.wasm.TeamAssignments',
])

let types = 0
for (const module of modules) {
  for (const type of Object.values(module) as MessageType<Obj>[]) {
    if (typeof type !== 'object' || type.codec === undefined) continue
    types++

    // An empty message is no reason to decline, so a type that does is one
    // the runtime cannot handle.
    declined = answered = 0
    type.toBinary({})
    if ((answered === 0) !== generatedOnly.has(type.typeName)) {
      bridge.log(`${type.typeName}: the runtime answered ${answered} calls`)
    }

    for (let round = 0; round < 12; round++) {
      const from = message(type.codec, 0)
      const want = outcome(() => encode(type, from))
      const got = outcome(() => type.toBinary(from))
      if (got !== want) {
        bridge.log(`${type.typeName}: encoded ${show(from)}\n ${got}\n ${want}`)
        break
      }
      if (want === 'threw') continue

      // Decode the message, then damaged copies of it.
      const bytes = encode(type, from)
      declined = 0
      const samples = [bytes]
      if (bytes.length > 0) samples.push(damaged(bytes), damaged(bytes))
      for (const [i, sample] of samples.entries()) {
        const read = outcome(() => type.fromBinary(sample))
        const wanted = outcome(() => decode(type, sample))
        if (read !== wanted) {
          bridge.log(
            `${type.typeName}: decoded ${show(sample)}\n ${read}\n ${wanted}`,
          )
          break
        }
        if (i === 0 && declined > 0) {
          bridge.log(`${type.typeName}: declined to decode ${show(from)}`)
        }
      }
    }
  }
}
bridge.log(`compared ${types} types`)
bridge.event = () => new Uint8Array()
