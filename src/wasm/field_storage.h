#pragma once

#include <cstddef>
#include <expected>
#include <string>

#include "modlock/gameinterop/entity_abi.h"
#include "src/wasm/fields/fields.pb.h"

// Field storage says how many bytes a field type spans and whether a schema
// field holds it. Both answers come from the type and the schema alone, so
// they hold on any thread.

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

}  // namespace modlock::wasm
