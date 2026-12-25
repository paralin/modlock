// The QuickJS runtime's protobuf codec. A mod's messages are plain objects,
// and the library describes each message type once, so one encoder and one
// decoder here serve every type. The library's own codec does the same in
// JavaScript, field by field, at many times the cost.
//
// The codec handles the field types Modlock's messages use. The library keeps
// its own codec for a type with any other, and for a value this one does not
// expect, which encode and decode answer with undefined.

#pragma once

#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#include "quickjs.h"

// is_plain reports whether value is an object literal.
static int is_plain(JSContext* ctx, JSValueConst value);

// Shape is how a message holds a field, numbered as the library numbers it.
enum Shape { kImplicit = 0, kExplicit = 1, kList = 2, kMap = 3, kOneof = 4 };

// Scalar is a field's type, numbered as in the protobuf descriptor. An enum
// is an int32 here.
enum Scalar {
  kDouble = 1,
  kFloat = 2,
  kInt64 = 3,
  kUint64 = 4,
  kInt32 = 5,
  kFixed64 = 6,
  kFixed32 = 7,
  kBool = 8,
  kString = 9,
  kMessage = 11,
  kBytes = 12,
  kUint32 = 13,
};

// Wire is how a value is laid out on the wire.
enum Wire { kVarint = 0, kEightBytes = 1, kDelimited = 2, kFourBytes = 5 };

// kMessageDepth bounds how deep messages nest here, and kMessageProperties how
// many properties one has, which bound the stack.
enum { kMessageDepth = 64, kMessageProperties = 128 };

// Field describes one field of a message.
typedef struct {
  uint32_t number;
  enum Shape shape;
  enum Scalar type;
  int packed;
  // message is the index in message_types of a message field's type.
  uint32_t message;
  // local is the field's property name, and name the same as a string, which
  // a oneof's case holds.
  JSAtom local;
  JSValue name;
  // oneof is the property that holds the field's oneof.
  JSAtom oneof;
} Field;

// MessageType is a message's fields in the order of their numbers.
typedef struct {
  Field* fields;
  uint32_t count;
  // slots is a hash table from a property name to 1 more than the index of
  // the first field that property holds, which is a oneof's first member. It
  // has slot_mask + 1 slots, at least twice as many as names, and an empty
  // slot is 0.
  uint32_t* slots;
  uint32_t slot_mask;
} MessageType;

// message_types holds every type the library described, which live as long as
// the context.
static MessageType* message_types;
static uint32_t message_type_count;

// The property names the codec reads itself, made by the first definition.
static JSAtom case_atom;
static JSAtom value_atom;

// writer is the message being encoded. Its memory is kept for the next one.
static struct {
  uint8_t* data;
  size_t size;
  size_t capacity;
  // busy is set while a message is being encoded. A getter that encodes
  // another message meanwhile gets undefined.
  int busy;
} writer;

// property_of returns the name of the property that holds field.
static JSAtom property_of(const Field* field) {
  return field->shape == kOneof ? field->oneof : field->local;
}

// slot_of returns the slot of type that holds name, or the empty one where
// it would go.
static uint32_t* slot_of(const MessageType* type, JSAtom name) {
  uint32_t at = name * 0x9e3779b1u;
  for (at ^= at >> 16;; ++at) {
    uint32_t* slot = &type->slots[at & type->slot_mask];
    if (*slot == 0 || property_of(&type->fields[*slot - 1]) == name) return slot;
  }
}

// wire_of returns how a value of type is laid out.
static enum Wire wire_of(enum Scalar type) {
  switch (type) {
    case kDouble:
    case kFixed64:
      return kEightBytes;
    case kFloat:
    case kFixed32:
      return kFourBytes;
    case kString:
    case kBytes:
    case kMessage:
      return kDelimited;
    default:
      return kVarint;
  }
}

// reserve makes room for size more bytes.
static void reserve(size_t size) {
  if (writer.size + size <= writer.capacity) return;
  size_t capacity = writer.capacity ? writer.capacity * 2 : 1024;
  while (capacity < writer.size + size) capacity *= 2;
  writer.data = realloc(writer.data, capacity);
  if (!writer.data) __builtin_trap();
  writer.capacity = capacity;
}

// write_varint appends value as a varint.
static void write_varint(uint64_t value) {
  reserve(10);
  while (value > 0x7f) {
    writer.data[writer.size++] = (uint8_t)(value & 0x7f) | 0x80;
    value >>= 7;
  }
  writer.data[writer.size++] = (uint8_t)value;
}

// write_bytes appends size bytes of data.
static void write_bytes(const void* data, size_t size) {
  reserve(size);
  if (size) memcpy(writer.data + writer.size, data, size);
  writer.size += size;
}

// open_delimited starts a length-delimited value, and close_delimited writes
// the length of the one that started at start. Most take one byte of length,
// so a longer one moves its bytes.
static size_t open_delimited(void) {
  reserve(1);
  return ++writer.size;
}

static void close_delimited(size_t start) {
  size_t size = writer.size - start;
  size_t extra = 0;
  for (size_t rest = size >> 7; rest; rest >>= 7) ++extra;
  if (extra) {
    reserve(extra);
    memmove(writer.data + start + extra, writer.data + start, size);
    writer.size += extra;
  }
  uint8_t* at = writer.data + start - 1;
  for (; size > 0x7f; size >>= 7) *at++ = (uint8_t)(size & 0x7f) | 0x80;
  *at = (uint8_t)size;
}

static int write_message(JSContext* ctx, uint32_t type, JSValueConst message, int depth);

// write_value appends one value of field, without its tag, and reports
// whether it could.
static int write_value(JSContext* ctx, const Field* field, JSValueConst value, int depth) {
  switch (field->type) {
    case kDouble: {
      double number;
      if (JS_ToFloat64(ctx, &number, value)) return 0;
      write_bytes(&number, sizeof(number));
      return 1;
    }
    case kFloat: {
      double number;
      if (JS_ToFloat64(ctx, &number, value)) return 0;
      float single = (float)number;
      write_bytes(&single, sizeof(single));
      return 1;
    }
    case kInt64:
    case kUint64:
    case kFixed64: {
      int64_t number;
      if (JS_ToBigInt64(ctx, &number, value)) return 0;
      if (field->type == kFixed64) {
        write_bytes(&number, sizeof(number));
      } else {
        write_varint((uint64_t)number);
      }
      return 1;
    }
    case kInt32: {
      // A negative number takes ten bytes, as a 64-bit one would. One past
      // the range wraps to its low 32 bits.
      double number;
      int32_t low;
      if (JS_ToFloat64(ctx, &number, value) || JS_ToInt32(ctx, &low, value)) return 0;
      write_varint(number < 0 ? 0xffffffff00000000ull | (uint32_t)low : (uint32_t)low);
      return 1;
    }
    case kUint32:
    case kFixed32: {
      uint32_t number;
      if (JS_ToUint32(ctx, &number, value)) return 0;
      if (field->type == kFixed32) {
        write_bytes(&number, sizeof(number));
      } else {
        write_varint(number);
      }
      return 1;
    }
    case kBool: {
      int truth = JS_ToBool(ctx, value);
      if (truth < 0) return 0;
      write_varint((uint64_t)truth);
      return 1;
    }
    case kString: {
      size_t size;
      const char* text = JS_ToCStringLen(ctx, &size, value);
      if (!text) return 0;
      write_varint(size);
      write_bytes(text, size);
      JS_FreeCString(ctx, text);
      return 1;
    }
    case kBytes: {
      size_t size;
      const uint8_t* bytes = JS_GetUint8Array(ctx, &size, value);
      if (!bytes && JS_HasException(ctx)) return 0;
      write_varint(size);
      write_bytes(bytes, size);
      return 1;
    }
    case kMessage: {
      size_t start = open_delimited();
      if (!write_message(ctx, field->message, value, depth + 1)) return 0;
      close_delimited(start);
      return 1;
    }
  }
  return 0;
}

// is_unset returns 1 when value is the zero value of field, which a field
// without presence leaves off the wire, 0 when it is not and -1 when the
// value is not of the field's type.
static int is_unset(JSContext* ctx, const Field* field, JSValueConst value) {
  if (field->type == kDouble || field->type == kFloat) {
    double number;
    return JS_ToFloat64(ctx, &number, value) ? -1 : number == 0;
  }
  if (field->type == kBytes) {
    size_t size;
    if (!JS_GetUint8Array(ctx, &size, value) && JS_HasException(ctx)) return -1;
    return size == 0;
  }
  int truth = JS_ToBool(ctx, value);
  return truth < 0 ? -1 : !truth;
}

// write_list appends each entry of list.
static int write_list(JSContext* ctx, const Field* field, JSValueConst list, int depth) {
  int64_t count;
  if (!JS_IsArray(list) || JS_GetLength(ctx, list, &count)) return 0;
  if (count == 0) return 1;

  // A packed list has one tag and length for all its values.
  uint32_t tag = field->number << 3 | wire_of(field->type);
  size_t start = 0;
  if (field->packed) {
    write_varint(field->number << 3 | kDelimited);
    start = open_delimited();
  }
  for (int64_t i = 0; i < count; ++i) {
    if (!field->packed) write_varint(tag);
    JSValue entry = JS_GetPropertyUint32(ctx, list, (uint32_t)i);
    int written = !JS_IsException(entry) && write_value(ctx, field, entry, depth);
    JS_FreeValue(ctx, entry);
    if (!written) return 0;
  }
  if (field->packed) close_delimited(start);
  return 1;
}

// write_map appends each entry of map, whose keys are strings.
static int write_map(JSContext* ctx, const Field* field, JSValueConst map, int depth) {
  JSPropertyEnum* keys;
  uint32_t count;
  if (!JS_IsObject(map) ||
      JS_GetOwnPropertyNames(ctx, &keys, &count, map, JS_GPN_STRING_MASK | JS_GPN_ENUM_ONLY)) {
    return 0;
  }
  int written = 1;
  for (uint32_t i = 0; written && i < count; ++i) {
    // An entry is a message with the key as field 1 and the value as field 2.
    write_varint(field->number << 3 | kDelimited);
    size_t start = open_delimited();
    size_t size;
    const char* key = JS_AtomToCStringLen(ctx, &size, keys[i].atom);
    if (!key) {
      written = 0;
      break;
    }
    write_varint(1 << 3 | kDelimited);
    write_varint(size);
    write_bytes(key, size);
    JS_FreeCString(ctx, key);
    write_varint(2 << 3 | wire_of(field->type));
    JSValue value = JS_GetProperty(ctx, map, keys[i].atom);
    written = !JS_IsException(value) && write_value(ctx, field, value, depth);
    JS_FreeValue(ctx, value);
    close_delimited(start);
  }
  JS_FreePropertyEnum(ctx, keys, count);
  return written;
}

// oneof_member returns the index of the member that message's oneof holds,
// where first is the oneof's first member, or type's field count when it
// holds none. It clears read when it could not tell.
static uint32_t oneof_member(JSContext* ctx, const MessageType* type, uint32_t first,
                             JSValueConst message, int* read) {
  JSAtom oneof = type->fields[first].oneof;
  uint32_t member = type->count;
  JSValue held = JS_GetProperty(ctx, message, oneof);
  if (JS_IsObject(held)) {
    JSValue which = JS_GetProperty(ctx, held, case_atom);
    if (JS_IsString(which)) {
      JSAtom name = JS_ValueToAtom(ctx, which);
      for (member = first; member < type->count; ++member) {
        const Field* field = &type->fields[member];
        if (field->shape == kOneof && field->oneof == oneof && field->local == name) break;
      }
      JS_FreeAtom(ctx, name);
    }
    if (JS_IsException(which)) *read = 0;
    JS_FreeValue(ctx, which);
  }
  if (JS_IsException(held)) *read = 0;
  JS_FreeValue(ctx, held);
  return member;
}

// present_fields fills present with the indexes of the fields that message has
// a property for, in the order of their numbers, and returns how many, or -1
// when it could not. A message type may have a hundred fields of which a
// message sets five, so this asks the message for its properties rather than
// for each field.
static int present_fields(JSContext* ctx, const MessageType* type, JSValueConst message,
                          uint32_t* present) {
  JSPropertyEnum* names;
  uint32_t count;
  if (JS_GetOwnPropertyNames(ctx, &names, &count, message, JS_GPN_STRING_MASK)) return -1;
  int found = 0;
  int read = count <= kMessageProperties;
  for (uint32_t i = 0; read && i < count; ++i) {
    // Find the property's field.
    uint32_t slot = *slot_of(type, names[i].atom);
    if (slot == 0) continue;
    uint32_t index = slot - 1;
    if (type->fields[index].shape == kOneof) {
      index = oneof_member(ctx, type, index, message, &read);
      if (index == type->count) continue;
    }

    // Put it in its place among those before it.
    int at = found++;
    for (; at > 0 && present[at - 1] > index; --at) present[at] = present[at - 1];
    present[at] = index;
  }
  JS_FreePropertyEnum(ctx, names, count);
  return read ? found : -1;
}

// field_value returns message's value for field, or undefined when it has none.
static JSValue field_value(JSContext* ctx, const Field* field, JSValueConst message) {
  if (field->shape != kOneof) return JS_GetProperty(ctx, message, field->local);
  JSValue held = JS_GetProperty(ctx, message, field->oneof);
  if (!JS_IsObject(held)) return held;
  JSValue value = JS_GetProperty(ctx, held, value_atom);
  JS_FreeValue(ctx, held);
  return value;
}

// write_message appends message's set fields in the order of their numbers,
// and reports whether it could. It leaves an object that is not plain data to
// the library, since its properties may come from its class.
static int write_message(JSContext* ctx, uint32_t index, JSValueConst message, int depth) {
  if (!JS_IsObject(message) || !is_plain(ctx, message) || depth == kMessageDepth) return 0;
  MessageType type = message_types[index];
  uint32_t present[kMessageProperties];
  int count = present_fields(ctx, &type, message, present);
  for (int i = 0; i < count; ++i) {
    // Leave out a field set to nothing.
    const Field* field = &type.fields[present[i]];
    JSValue value = field_value(ctx, field, message);
    if (JS_IsNull(value) || JS_IsUndefined(value)) continue;

    // Write the rest by their shapes.
    int written = !JS_IsException(value);
    if (written && field->shape == kList) {
      written = write_list(ctx, field, value, depth);
    } else if (written && field->shape == kMap) {
      written = write_map(ctx, field, value, depth);
    } else if (written) {
      int unset = field->shape == kImplicit ? is_unset(ctx, field, value) : 0;
      written = unset >= 0;
      if (unset == 0) {
        write_varint(field->number << 3 | wire_of(field->type));
        written = write_value(ctx, field, value, depth);
      }
    }
    JS_FreeValue(ctx, value);
    if (!written) return 0;
  }
  return count >= 0;
}

// Reader walks an encoded message.
typedef struct {
  const uint8_t* data;
  size_t at;
  size_t size;
  // buffer and offset are the ArrayBuffer that data views and where, for the
  // bytes fields, which view it too.
  JSValue buffer;
  size_t offset;
} Reader;

// read_varint reads a varint before end into value, and reports whether it
// could.
static int read_varint(Reader* reader, size_t end, uint64_t* value) {
  *value = 0;
  for (int shift = 0; shift < 70 && reader->at < end; shift += 7) {
    uint8_t byte = reader->data[reader->at++];
    if (shift < 64) *value |= (uint64_t)(byte & 0x7f) << shift;
    if (byte < 0x80) return 1;
  }
  return 0;
}

// read_size reads a length and sets stop to where the value of that length
// ends.
static int read_size(Reader* reader, size_t end, size_t* stop) {
  uint64_t size;
  if (!read_varint(reader, end, &size) || size > end - reader->at) return 0;
  *stop = reader->at + (size_t)size;
  return 1;
}

// skip_value passes over a value of an unknown field.
static int skip_value(Reader* reader, size_t end, uint32_t wire) {
  uint64_t ignored;
  size_t stop;
  switch (wire) {
    case kVarint:
      return read_varint(reader, end, &ignored);
    case kDelimited:
      if (!read_size(reader, end, &stop)) return 0;
      reader->at = stop;
      return 1;
    case kEightBytes:
    case kFourBytes:
      stop = reader->at + (wire == kEightBytes ? 8 : 4);
      if (stop > end) return 0;
      reader->at = stop;
      return 1;
    default:
      return 0;
  }
}

static int read_message(JSContext* ctx, uint32_t type, Reader* reader, size_t end,
                        JSValueConst message, int depth);

// read_value reads one value of field, merging a message into previous when
// that is an object. It returns JS_EXCEPTION, with or without an exception
// pending, when it cannot.
static JSValue read_value(JSContext* ctx, const Field* field, Reader* reader, size_t end,
                          JSValueConst previous, int depth) {
  uint64_t number;
  size_t stop;
  switch (field->type) {
    case kDouble: {
      double value;
      if (end - reader->at < sizeof(value)) return JS_EXCEPTION;
      memcpy(&value, reader->data + reader->at, sizeof(value));
      reader->at += sizeof(value);
      return JS_NewFloat64(ctx, value);
    }
    case kFloat: {
      float value;
      if (end - reader->at < sizeof(value)) return JS_EXCEPTION;
      memcpy(&value, reader->data + reader->at, sizeof(value));
      reader->at += sizeof(value);
      return JS_NewFloat64(ctx, value);
    }
    case kFixed64:
      if (end - reader->at < sizeof(number)) return JS_EXCEPTION;
      memcpy(&number, reader->data + reader->at, sizeof(number));
      reader->at += sizeof(number);
      return JS_NewBigUint64(ctx, number);
    case kFixed32: {
      uint32_t value;
      if (end - reader->at < sizeof(value)) return JS_EXCEPTION;
      memcpy(&value, reader->data + reader->at, sizeof(value));
      reader->at += sizeof(value);
      return JS_NewUint32(ctx, value);
    }
    case kInt64:
    case kUint64:
    case kInt32:
    case kUint32:
    case kBool:
      if (!read_varint(reader, end, &number)) return JS_EXCEPTION;
      if (field->type == kInt64) return JS_NewBigInt64(ctx, (int64_t)number);
      if (field->type == kUint64) return JS_NewBigUint64(ctx, number);
      if (field->type == kInt32) return JS_NewInt32(ctx, (int32_t)number);
      if (field->type == kUint32) return JS_NewUint32(ctx, (uint32_t)number);
      return JS_NewBool(ctx, number != 0);
    case kString: {
      if (!read_size(reader, end, &stop)) return JS_EXCEPTION;
      const char* text = (const char*)reader->data + reader->at;
      size_t size = stop - reader->at;
      reader->at = stop;
      return JS_NewStringLen(ctx, text, size);
    }
    case kBytes: {
      if (!read_size(reader, end, &stop)) return JS_EXCEPTION;
      JSValue view[] = {reader->buffer, JS_NewInt64(ctx, (int64_t)(reader->offset + reader->at)),
                        JS_NewInt64(ctx, (int64_t)(stop - reader->at))};
      reader->at = stop;
      return JS_NewTypedArray(ctx, 3, view, JS_TYPED_ARRAY_UINT8);
    }
    case kMessage: {
      if (!read_size(reader, end, &stop)) return JS_EXCEPTION;
      JSValue message = JS_IsObject(previous) ? JS_DupValue(ctx, previous) : JS_NewObject(ctx);
      if (!read_message(ctx, field->message, reader, stop, message, depth + 1)) {
        JS_FreeValue(ctx, message);
        return JS_EXCEPTION;
      }
      return message;
    }
  }
  return JS_EXCEPTION;
}

// set_property gives object the property name with value, which it takes over.
static int set_property(JSContext* ctx, JSValueConst object, JSAtom name, JSValue value) {
  if (JS_IsException(value)) return 0;
  return JS_DefinePropertyValue(ctx, object, name, value, JS_PROP_C_W_E) >= 0;
}

// read_list appends to message's list the value, or the run of packed
// values, at reader.
static int read_list(JSContext* ctx, const Field* field, uint32_t wire, Reader* reader, size_t end,
                     JSValueConst message, int depth) {
  // Find the list, or start it.
  JSValue list = JS_GetProperty(ctx, message, field->local);
  if (JS_IsUndefined(list)) {
    list = JS_NewArray(ctx);
    if (!set_property(ctx, message, field->local, JS_DupValue(ctx, list))) {
      JS_FreeValue(ctx, list);
      return 0;
    }
  }
  int64_t count;
  int read = JS_IsArray(list) && !JS_GetLength(ctx, list, &count);

  // Values that are not delimited themselves may come in a delimited run,
  // whether the field is declared packed or not.
  size_t stop = reader->at + 1;
  if (read && wire == kDelimited && wire_of(field->type) != kDelimited) {
    read = read_size(reader, end, &stop);
    end = stop;
  } else if (read) {
    read = wire == wire_of(field->type);
  }
  while (read && reader->at < stop) {
    JSValue value = read_value(ctx, field, reader, end, JS_UNDEFINED, depth);
    read = !JS_IsException(value) &&
           JS_SetPropertyUint32(ctx, list, (uint32_t)count++, value) >= 0;
  }
  JS_FreeValue(ctx, list);
  return read;
}

// read_map adds the entry at reader to message's map, whose keys are strings.
static int read_map(JSContext* ctx, const Field* field, uint32_t wire, Reader* reader, size_t end,
                    JSValueConst message, int depth) {
  size_t stop;
  if (wire != kDelimited || !read_size(reader, end, &stop)) return 0;

  // Read the entry's key and value. One without either is left to the
  // library.
  JSAtom key = JS_ATOM_NULL;
  JSValue value = JS_UNDEFINED;
  int read = 1;
  while (read && reader->at < stop) {
    uint64_t tag;
    read = read_varint(reader, stop, &tag);
    if (read && tag == (1 << 3 | kDelimited) && key == JS_ATOM_NULL) {
      size_t key_end;
      read = read_size(reader, stop, &key_end);
      if (read) {
        key = JS_NewAtomLen(ctx, (const char*)reader->data + reader->at, key_end - reader->at);
        reader->at = key_end;
      }
    } else if (read && tag == (2u << 3 | wire_of(field->type)) && JS_IsUndefined(value)) {
      value = read_value(ctx, field, reader, stop, JS_UNDEFINED, depth);
      read = !JS_IsException(value);
    } else {
      read = 0;
    }
  }
  read = read && key != JS_ATOM_NULL && !JS_IsUndefined(value);

  // Find the map, or start it, without a prototype so that any key is an
  // ordinary entry.
  JSValue map = read ? JS_GetProperty(ctx, message, field->local) : JS_UNDEFINED;
  if (read && JS_IsUndefined(map)) {
    map = JS_NewObjectProto(ctx, JS_NULL);
    read = set_property(ctx, message, field->local, JS_DupValue(ctx, map));
  }
  if (read && JS_IsObject(map)) {
    read = set_property(ctx, map, key, value);
  } else {
    JS_FreeValue(ctx, value);
    read = 0;
  }
  JS_FreeValue(ctx, map);
  JS_FreeAtom(ctx, key);
  return read;
}

// read_oneof gives message's oneof the member field with the value at reader.
static int read_oneof(JSContext* ctx, const Field* field, Reader* reader, size_t end,
                      JSValueConst message, int depth) {
  // A message sent again merges into the one the oneof holds.
  JSValue previous = JS_UNDEFINED;
  if (field->type == kMessage) {
    JSValue held = JS_GetProperty(ctx, message, field->oneof);
    if (JS_IsObject(held)) {
      JSValue which = JS_GetProperty(ctx, held, case_atom);
      if (JS_IsStrictEqual(ctx, which, field->name)) {
        previous = JS_GetProperty(ctx, held, value_atom);
      }
      JS_FreeValue(ctx, which);
    }
    JS_FreeValue(ctx, held);
  }
  JSValue value = read_value(ctx, field, reader, end, previous, depth);
  JS_FreeValue(ctx, previous);
  if (JS_IsException(value)) return 0;

  JSValue held = JS_NewObject(ctx);
  int read = set_property(ctx, held, case_atom, JS_DupValue(ctx, field->name));
  if (read) {
    read = set_property(ctx, held, value_atom, value);
  } else {
    JS_FreeValue(ctx, value);
  }
  if (read) return set_property(ctx, message, field->oneof, held);
  JS_FreeValue(ctx, held);
  return 0;
}

// read_message reads the fields before end into message, and reports whether
// it could.
static int read_message(JSContext* ctx, uint32_t type, Reader* reader, size_t end,
                        JSValueConst message, int depth) {
  if (depth == kMessageDepth) return 0;
  const MessageType* known = &message_types[type];
  uint32_t next = 0;
  while (reader->at < end) {
    // Fields mostly come in the order of their numbers, so look on from the
    // last one before looking from the start.
    uint64_t tag;
    if (!read_varint(reader, end, &tag)) return 0;
    uint32_t number = (uint32_t)tag >> 3;
    uint32_t wire = (uint32_t)tag & 7;
    if (tag > UINT32_MAX || number == 0) return 0;
    uint32_t found = next;
    while (found < known->count && known->fields[found].number != number) ++found;
    if (found == known->count) {
      for (found = 0; found < next && known->fields[found].number != number;) ++found;
      if (found == next) found = known->count;
    }
    if (found == known->count) {
      if (!skip_value(reader, end, wire)) return 0;
      continue;
    }
    next = found;

    // Read the field by its shape.
    const Field* field = &known->fields[found];
    int read;
    if (field->shape == kList) {
      read = read_list(ctx, field, wire, reader, end, message, depth);
    } else if (field->shape == kMap) {
      read = read_map(ctx, field, wire, reader, end, message, depth);
    } else if (wire != (uint32_t)wire_of(field->type)) {
      read = 0;
    } else if (field->shape == kOneof) {
      read = read_oneof(ctx, field, reader, end, message, depth);
    } else {
      JSValue previous =
          field->type == kMessage ? JS_GetProperty(ctx, message, field->local) : JS_UNDEFINED;
      read = set_property(ctx, message, field->local,
                          read_value(ctx, field, reader, end, previous, depth));
      JS_FreeValue(ctx, previous);
    }
    if (!read) return 0;
  }
  return 1;
}

// decline answers a message the codec cannot handle with undefined, dropping
// the exception that stopped it: the library's codec meets it again, and
// throws the error a mod knows.
static JSValue decline(JSContext* ctx) {
  JS_FreeValue(ctx, JS_GetException(ctx));
  return JS_UNDEFINED;
}

// type_argument reads the index of a defined type from value, or returns
// message_type_count.
static uint32_t type_argument(JSContext* ctx, JSValueConst value) {
  uint32_t type;
  if (JS_ToUint32(ctx, &type, value) || type > message_type_count) return message_type_count;
  return type;
}

// js_encode_message is __modlock.encodeMessage(type: number, message: object):
// Uint8Array | undefined.
static JSValue js_encode_message(JSContext* ctx, JSValueConst self, int argc, JSValueConst* argv) {
  uint32_t type = type_argument(ctx, argv[0]);
  if (type == message_type_count || writer.busy) return decline(ctx);
  writer.busy = 1;
  writer.size = 0;
  int written = write_message(ctx, type, argv[1], 0);
  writer.busy = 0;
  return written ? JS_NewUint8ArrayCopy(ctx, writer.data, writer.size) : decline(ctx);
}

// js_decode_message is __modlock.decodeMessage(type: number, bytes: Uint8Array):
// object | undefined.
static JSValue js_decode_message(JSContext* ctx, JSValueConst self, int argc, JSValueConst* argv) {
  Reader reader = {0};
  uint32_t type = type_argument(ctx, argv[0]);
  if (type == message_type_count) return decline(ctx);
  reader.data = JS_GetUint8Array(ctx, &reader.size, argv[1]);
  if (!reader.data) return decline(ctx);
  reader.buffer = JS_GetTypedArrayBuffer(ctx, argv[1], &reader.offset, NULL, NULL);
  if (JS_IsException(reader.buffer)) return decline(ctx);
  JSValue message = JS_NewObject(ctx);
  int read = read_message(ctx, type, &reader, reader.size, message, 0);
  JS_FreeValue(ctx, reader.buffer);
  if (read) return message;
  JS_FreeValue(ctx, message);
  return decline(ctx);
}

// field_number reads the integer at index of a field's description.
static uint32_t field_number(JSContext* ctx, JSValueConst description, uint32_t index) {
  JSValue value = JS_GetPropertyUint32(ctx, description, index);
  uint32_t number = 0;
  JS_ToUint32(ctx, &number, value);
  JS_FreeValue(ctx, value);
  return number;
}

// field_atom reads the property name at index of a field's description.
static JSAtom field_atom(JSContext* ctx, JSValueConst description, uint32_t index) {
  JSValue value = JS_GetPropertyUint32(ctx, description, index);
  JSAtom atom = JS_ValueToAtom(ctx, value);
  JS_FreeValue(ctx, value);
  return atom;
}

// js_define_messages is __modlock.defineMessages(types: Field[][]): number. It
// adds each type, a list of fields in the order of their numbers, and returns
// the index of the first. A field is [number, shape, type, packed, message,
// local, oneof], where message counts from the first type of this call.
static JSValue js_define_messages(JSContext* ctx, JSValueConst self, int argc, JSValueConst* argv) {
  // Make room for the types.
  int64_t count;
  if (JS_GetLength(ctx, argv[0], &count)) return JS_EXCEPTION;
  uint32_t first = message_type_count;
  message_types = realloc(message_types, (first + (size_t)count) * sizeof(MessageType));
  if (count && !message_types) __builtin_trap();
  if (first == 0) {
    case_atom = JS_NewAtom(ctx, "case");
    value_atom = JS_NewAtom(ctx, "value");
  }

  // Copy each type's fields.
  for (int64_t i = 0; i < count; ++i) {
    JSValue described = JS_GetPropertyUint32(ctx, argv[0], (uint32_t)i);
    int64_t field_count = 0;
    JS_GetLength(ctx, described, &field_count);
    Field* fields = calloc(field_count ? (size_t)field_count : 1, sizeof(Field));
    if (!fields) __builtin_trap();
    for (int64_t j = 0; j < field_count; ++j) {
      JSValue description = JS_GetPropertyUint32(ctx, described, (uint32_t)j);
      fields[j] = (Field){
          .number = field_number(ctx, description, 0),
          .shape = field_number(ctx, description, 1),
          .type = field_number(ctx, description, 2),
          .packed = (int)field_number(ctx, description, 3),
          .message = first + field_number(ctx, description, 4),
          .local = field_atom(ctx, description, 5),
          .name = JS_GetPropertyUint32(ctx, description, 5),
          .oneof = field_atom(ctx, description, 6),
      };
      JS_FreeValue(ctx, description);
    }
    JS_FreeValue(ctx, described);

    // Index them by property name.
    MessageType type = {.fields = fields, .count = (uint32_t)field_count, .slot_mask = 1};
    while (type.slot_mask < 2 * type.count) type.slot_mask = type.slot_mask * 2 + 1;
    type.slots = calloc(type.slot_mask + 1, sizeof(uint32_t));
    if (!type.slots) __builtin_trap();
    for (uint32_t j = 0; j < type.count; ++j) {
      uint32_t* slot = slot_of(&type, property_of(&fields[j]));
      if (*slot == 0) *slot = j + 1;
    }
    message_types[first + i] = type;
  }
  message_type_count = first + (uint32_t)count;
  return JS_NewUint32(ctx, first);
}
