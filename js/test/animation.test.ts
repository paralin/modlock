import {
  AliveResponse,
  FireInputRequest,
} from '../../src/wasm/entities/entities.pb.js'
import { expect, test } from 'bun:test'
import { animationTrack, playModelAnimation } from '../src/animation.js'
import { WorldObject } from '../src/host.gen.js'
import { bind } from '../src/host.js'
import { Call, Reply } from '../../src/wasm/wasm.pb.js'
test('custom motion holds endpoints and eases through asymmetric keys', () => {
  const sample = animationTrack([
    [-35, -4],
    [0, 0],
    [20, 8],
  ])
  expect([-40, -17.5, 0, 5, 10, 25].map(sample)).toEqual([
    -4, -2, 0, 1.25, 4, 8,
  ])
  expect(() =>
    animationTrack([
      [0, 0],
      [0, 1],
    ]),
  ).toThrow()
  expect(animationTrack([[1, 42]])(2)).toBe(42)
})
test('a model plays a custom sequence only while live', () => {
  const calls: string[] = []
  let alive = true
  bind((bytes) => {
    const call = Call.fromBinary(bytes)
    calls.push(call.method ?? '')
    const request = FireInputRequest.fromBinary(
      call.request ?? new Uint8Array(),
    )
    expect(request.input).toBe('SetAnimationLooping')
    expect(request.entity).toBe(7)
    return Reply.toBinary({ response: AliveResponse.toBinary({ alive }) })
  })
  const model = new WorldObject(7)
  expect(playModelAnimation(model, ' ', 'loop')).toBe(false)
  expect(playModelAnimation(model, 'helm', 'loop')).toBe(true)
  alive = false
  expect(playModelAnimation(model, 'helm', 'loop')).toBe(false)
  expect(calls).toEqual(['FireInput', 'FireInput'])
})
