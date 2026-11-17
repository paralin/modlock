import { expect, test } from 'bun:test'

import { DamageEvent, DamageResult } from '../../src/wasm/combat/combat.pb.js'
import { Call, FrameEvent, LogRequest, Reply } from '../../src/wasm/wasm.pb.js'
import { bind, deliver as dispatch } from '../src/host.js'
import { onDamage, onFrame } from '../src/index.js'

/** lines holds the log lines the mod sent the host. */
const lines: string[] = []

// The library answers every host call it makes with an empty reply.
bind((bytes) => {
  const sent = Call.fromBinary(bytes)
  if (sent.method === 'Log') {
    lines.push(
      LogRequest.fromBinary(sent.request ?? new Uint8Array()).message ?? '',
    )
  }
  return Reply.toBinary({})
})

/** deliver sends the mod one host event and returns its decoded reply. */
function deliver(method: string, request: Uint8Array): Reply {
  return Reply.fromBinary(dispatch(Call.toBinary({ method, request })))
}

test('a throwing frame handler leaves the next one to run', () => {
  // The first handler throws and the second records that it ran.
  const ran: string[] = []
  onFrame(() => {
    throw new Error('boom')
  })
  onFrame(() => {
    ran.push('frame')
  })

  // The frame succeeds, the second handler runs and the failure is logged.
  const reply = deliver('Frame', FrameEvent.toBinary({ timeSeconds: 1 }))
  expect(reply.error ?? '').toBe('')
  expect(ran).toEqual(['frame'])
  expect(
    lines.some(
      (line) =>
        line.startsWith('frame handler failed: ') && line.includes('boom'),
    ),
  ).toBe(true)
})

test("a throwing damage handler's edits are discarded", () => {
  // The first handler edits its copy of the hit past the read-only type and
  // throws; the second halves the hit.
  const seen: number[] = []
  onDamage((hit) => {
    ;(hit as { amount: number }).amount = 999
    throw new Error('half done')
  })
  onDamage((hit) => {
    seen.push(hit.amount)
    return { amount: hit.amount / 2 }
  })

  // The second handler sees the hit as the host sent it and its answer applies.
  const reply = deliver('Damage', DamageEvent.toBinary({ amount: 40 }))
  expect(reply.error ?? '').toBe('')
  expect(seen).toEqual([40])
  expect(
    DamageResult.fromBinary(reply.response ?? new Uint8Array()).amount,
  ).toBe(20)
  expect(lines.some((line) => line.startsWith('damage handler failed: '))).toBe(
    true,
  )
})
