// The message types of the QuickJS bundles, which the runtime encodes and
// decodes natively. The library's build puts this module in place of
// protobuf-es-lite/message there, so every generated message gets its type
// from createMessageType below.
//
// The runtime's codec takes a small part of the time the generated one takes
// in QuickJS. It handles the field types Modlock's messages use and answers
// undefined to a message it cannot handle. Then, and in a runtime without it,
// the generated codec does the work.

import {
  createMessageType as createGenerated,
  type FieldInfo,
  FieldKind,
  FieldShape,
  type MessageCodec,
  ScalarType,
} from '@aptre/protobuf-es-lite'

export { newMap } from '@aptre/protobuf-es-lite'
export type * from '@aptre/protobuf-es-lite'

/**
 * NativeField describes a field to the runtime: its number, FieldShape,
 * scalar type or 11 for a message, whether it is packed, the place of its
 * message type in the same call, its property name and its oneof's.
 */
type NativeField = [
  number: number,
  shape: number,
  type: number,
  packed: boolean,
  message: number,
  local: string,
  oneof: string,
]

/** NativeCodec is the runtime's codec, as __modlock holds it. */
interface NativeCodec {
  /** defineMessages adds types and returns the index of the first. */
  defineMessages(types: readonly (readonly NativeField[])[]): number
  /** encodeMessage encodes a message, or returns undefined to decline it. */
  encodeMessage(type: number, message: object): Uint8Array | undefined
  /** decodeMessage decodes a message, or returns undefined to decline it. */
  decodeMessage(type: number, bytes: Uint8Array): object | undefined
}

/** native is the runtime's codec, if it has one. */
const native = (globalThis as { __modlock?: Partial<NativeCodec> }).__modlock

/** messageType is the type number of a message field. */
const messageType = 11

/** scalars holds the scalar types the runtime's codec handles. */
const scalars = new Set<number>([
  ScalarType.DOUBLE,
  ScalarType.FLOAT,
  ScalarType.INT64,
  ScalarType.UINT64,
  ScalarType.INT32,
  ScalarType.FIXED64,
  ScalarType.FIXED32,
  ScalarType.BOOL,
  ScalarType.STRING,
  ScalarType.BYTES,
  ScalarType.UINT32,
])

/** defined holds the index of each type described to the runtime. */
const defined = new Map<MessageCodec, number>()

/** handles reports whether the runtime's codec handles field. */
function handles(field: FieldInfo): boolean {
  if (field.str || field.utf8 || field.group) return false
  if (field.shape === FieldShape.MAP && field.key !== ScalarType.STRING) {
    return false
  }
  if (field.kind === FieldKind.MESSAGE) return true
  return field.kind !== FieldKind.VALUE && scalars.has(field.scalar)
}

/**
 * define describes root and the types its fields hold to the runtime, and
 * returns root's index, or -1 when the runtime cannot handle one of them.
 */
function define(codec: NativeCodec, root: MessageCodec): number {
  // Collect the types it reaches, a type that holds itself once.
  const reached = [root]
  const places = new Map([[root, 0]])
  for (const type of reached) {
    for (const field of type.fields().list) {
      if (!handles(field)) return -1
      if (field.msg !== undefined && !places.has(field.msg)) {
        places.set(field.msg, reached.length)
        reached.push(field.msg)
      }
    }
  }

  // Describe them all in one call.
  const first = codec.defineMessages(
    reached.map((type) =>
      type
        .fields()
        .list.map((field) => [
          field.no,
          field.shape,
          field.kind === FieldKind.MESSAGE ? messageType : field.scalar,
          field.packed,
          field.msg === undefined ? 0 : places.get(field.msg)!,
          field.local,
          field.oneof,
        ]),
    ),
  )
  for (const [type, place] of places) defined.set(type, first + place)
  return first
}

/**
 * createMessageType builds a message type as protobuf-es-lite does, whose
 * toBinary and fromBinary use the runtime's codec.
 */
export const createMessageType: typeof createGenerated = (
  typeName,
  fields,
  overrides,
) => {
  // A runtime without the codec takes the generated type as it is.
  const generated = createGenerated(typeName, fields, overrides)
  if (!native?.defineMessages) return generated
  const codec = native as NativeCodec

  // Describe the type on its first use, when every type is declared, unless a
  // type that holds it was described before.
  let described: number | undefined
  const index = (): number =>
    (described ??=
      defined.get(generated.codec) ?? define(codec, generated.codec))

  // Fall back to the generated codec for what the runtime declines.
  return {
    ...generated,
    toBinary: (message) => {
      const at = index()
      return (
        (message && at >= 0 ? codec.encodeMessage(at, message) : undefined) ??
        generated.toBinary(message)
      )
    },
    fromBinary: (bytes) => {
      const at = index()
      const message =
        bytes && at >= 0 ? codec.decodeMessage(at, bytes) : undefined
      return message === undefined
        ? generated.fromBinary(bytes)
        : (message as ReturnType<typeof generated.fromBinary>)
    },
  }
}
