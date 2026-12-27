#pragma once

#include <array>
#include <cstddef>
#include <expected>
#include <string>

#include "modlock/gameinterop/entity_abi.h"
#include "src/wasm/fields/fields.pb.h"

// Field storage says how many bytes a field type spans and whether a schema
// field holds it, and converts a value to and from those bytes. None of it
// needs an entity, so it works on any thread.

namespace modlock::wasm {

// Size returns the bytes a field type occupies in the entity.
size_t Size(fields::FieldType type);

// Holds checks that field's storage holds a value of type, or a list of them
// when list is set, as the schema declares it, so a mod reads and writes only
// the values the game keeps there and never a pointer or a structure. A list
// holds type only when its elements are exactly as wide as type, since the
// caller steps the list's buffer by that width. A refusal names the field as
// class_name.field_name.
std::expected<void, std::string> Holds(const gameinterop::SchemaField& field,
                                       fields::FieldType type, bool list,
                                       const std::string& class_name,
                                       const std::string& field_name);

// FieldBytes holds the bytes of the widest field type, a vector.
using FieldBytes = std::array<unsigned char, 3 * sizeof(float)>;

// Decode converts the bytes of one field to its value.
std::expected<fields::FieldValue, std::string> Decode(fields::FieldType type,
                                                      const unsigned char* bytes);

// Encode converts a value to the bytes of one field of type. A number field
// takes a number or an integer, and refuses a number too large for its 64-bit
// integer; any other field takes only the form it reads as. Text is not
// encoded here, since its field points to the characters; CheckStore encodes a
// symbol field itself.
std::expected<FieldBytes, std::string> Encode(fields::FieldType type,
                                              const fields::FieldValue& value);

// TrimPartialCharacter removes the start of a UTF-8 character that a cut at
// limit bytes left without its last bytes. A shorter text was not cut and stays
// as it is, even when it is not UTF-8.
void TrimPartialCharacter(std::string& text, size_t limit);

// AddValue appends value, a field read as type, to the list of column that holds
// the type. A null value appends zeros or an empty text, which keep the place of
// an entity that has no value.
void AddValue(fields::FieldType type, const fields::FieldValue* value, fields::FieldColumn& column);

}  // namespace modlock::wasm
