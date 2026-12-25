import { expect, test } from 'bun:test'

import {
  EntityOptions,
  EntityResponse,
} from '../../src/wasm/entities/entities.pb.js'
import { Call, Reply } from '../../src/wasm/wasm.pb.js'
import {
  CCitadel_BreakableProp,
  CPointClientUIWorldPanel,
  create,
} from '../src/entities.js'
import { bind } from '../src/host.js'

/** answer is what the bound transport replies with next. */
let answer = Reply.toBinary({})

/** sent holds the requests the transport carried. */
const sent: Uint8Array[] = []
bind((bytes) => {
  sent.push(Call.fromBinary(bytes).request ?? new Uint8Array())
  return answer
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
  const options = EntityOptions.fromBinary(sent[0])
  expect(options.subclass).toBe('citadel_breakable_prop_vase')
  expect(options.keyValues).toEqual([
    { key: 'health', value: { value: { case: 'integer', value: 50 } } },
    { key: 'gravity', value: { value: { case: 'number', value: 0.5 } } },
  ])
})

test('create keeps the keys only its designer name has, each encoded by type', () => {
  sent.length = 0
  answer = Reply.toBinary({ response: EntityResponse.toBinary({ entity: 43 }) })
  const panel = create('point_clientui_world_panel', {
    position: { x: 1, y: 2, z: 3 },
    keyValues: [{ key: 'targetname', value: { text: 'sign' } }],
    keys: {
      panel_dpi: 3,
      dialog_layout_name: 'sign.xml',
      ignore_input: true,
      width: undefined,
      angles: { pitch: 4, yaw: 5, roll: 6 },
    },
  })
  expect(panel).toBeInstanceOf(CPointClientUIWorldPanel)
  expect(panel).not.toBeInstanceOf(CCitadel_BreakableProp)
  expect(panel?.handle).toBe(43)

  // The raw key values come first, and an undefined key is left out.
  const options = EntityOptions.fromBinary(sent[0])
  expect(options.designerName).toBe('point_clientui_world_panel')
  expect(options.keyValues?.map(({ key }) => key)).toEqual([
    'targetname',
    'panel_dpi',
    'dialog_layout_name',
    'ignore_input',
    'angles',
  ])
  expect(options.keyValues?.at(-1)?.value?.value).toEqual({
    case: 'vector',
    value: { x: 4, y: 5, z: 6 },
  })

  // The class reaches its inputs, and a refused creation gives nothing.
  sent.length = 0
  panel?.inputAddCSSClass('lit')
  expect(sent.length).toBe(1)
  answer = Reply.toBinary({ error: 'no such entity' })
  expect(
    create('point_clientui_world_panel', { position: { x: 1, y: 2, z: 3 } }),
  ).toBeUndefined()
})
