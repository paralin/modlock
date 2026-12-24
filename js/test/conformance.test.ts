import { expect, test } from 'bun:test'

import { Node, TimelineStep, UiRequest } from '../../src/wasm/ui/ui.pb.js'
import { Call, Reply } from '../../src/wasm/wasm.pb.js'
import { Player } from '../src/host.gen.js'
import { bind } from '../src/host.js'
import {
  hide,
  hideHud,
  playTimeline,
  show,
  useDenseUiRecords,
} from '../src/ui.js'
import { elements, hud, parts, steps } from './conformance.gen.js'

// The library sends each interface change through the transport, which
// records it.
let sent: UiRequest | undefined
bind((encoded) => {
  const call = Call.fromBinary(encoded)
  if (call.method === 'Ui') sent = UiRequest.fromBinary(call.request)
  return Reply.toBinary({})
})

const player = new Player(9)

/** drawn returns the node with id that draw sends for a player with no screen. */
function drawn(id: string, draw: () => void): Node {
  hide(player)
  draw()
  return sent!.change!.set!.find((node) => (node.id ?? '') === id)!
}

/** hex writes bytes as hex digits. */
function hex(bytes: Uint8Array): string {
  return Array.from(bytes, (each) => each.toString(16).padStart(2, '0')).join(
    '',
  )
}

for (const dense of [false, true]) {
  test(`every element and property sends the schema's bytes, dense ${dense}`, () => {
    useDenseUiRecords(dense)
    const wrong = elements.filter(({ draw, want }) => {
      const node = drawn('0', () => show(player, draw()))
      return hex(Node.toBinary(node)) !== want
    })
    useDenseUiRecords(false)
    expect(wrong.map(({ name }) => name)).toEqual([])
  })
}

test("every timeline step sends the schema's bytes", () => {
  const root = drawn('', () => {
    playTimeline(player, 'a', { steps: steps.map(({ step }) => step) })
  })
  const got = root.timelines![0]!.steps!
  expect(got.map((step) => hex(TimelineStep.toBinary(step)))).toEqual(
    steps.map(({ want }) => want),
  )
})

test("hiding every part of the HUD sends the schema's bytes", () => {
  // The root also holds what other tests share, such as their style sheets.
  const { hideHud: hidden } = drawn('', () => hideHud(player, parts))
  expect(hex(Node.toBinary({ hideHud: hidden }))).toBe(hud)
})
