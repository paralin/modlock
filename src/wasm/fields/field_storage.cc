//go:build deps_only

#include "wasm/fields/field_storage.h"

#include <array>

#include "wasm/game/game_internal.h"

namespace modlock::wasm {

size_t Size(fields::FieldType type) {
  switch (type) {
    case fields::FIELD_TYPE_BOOL:
    case fields::FIELD_TYPE_INT8:
    case fields::FIELD_TYPE_UINT8:
      return 1;
    case fields::FIELD_TYPE_INT16:
    case fields::FIELD_TYPE_UINT16:
      return 2;
    case fields::FIELD_TYPE_INT32:
    case fields::FIELD_TYPE_UINT32:
    case fields::FIELD_TYPE_FLOAT32:
    case fields::FIELD_TYPE_HANDLE:
      return 4;
    case fields::FIELD_TYPE_INT64:
    case fields::FIELD_TYPE_UINT64:
    case fields::FIELD_TYPE_FLOAT64:
    case fields::FIELD_TYPE_STRING:
      return 8;
    case fields::FIELD_TYPE_VECTOR:
      return 12;
    default:
      return 0;
  }
}

std::expected<void, std::string> Holds(const gameinterop::SchemaField& field,
                                       fields::FieldType type, bool list,
                                       const std::string& class_name,
                                       const std::string& field_name) {
  // Accept a field that spans the type and holds the storage it reads. A
  // list's buffer is stepped by the type's size, so the type must be exactly
  // as wide as the element the schema declares; a list whose element width
  // the schema does not give is refused.
  using gameinterop::SchemaStorage;
  const bool spans = field.size >= (list ? sizeof(ListHeader) : Size(type));
  const bool steps = !list || (Size(type) != 0 && field.element_size == Size(type));
  const auto wanted = type == fields::FIELD_TYPE_VECTOR   ? SchemaStorage::kVector
                      : type == fields::FIELD_TYPE_STRING ? SchemaStorage::kText
                                                          : SchemaStorage::kNumber;
  if (spans && steps && field.storage == wanted && field.list == list) {
    return {};
  }

  // Say what the field holds.
  const auto name = class_name + "." + field_name;
  if (!spans) {
    return std::unexpected(name + " is smaller than its requested type");
  }
  const std::string declared = field.type != nullptr ? field.type : "type the schema does not name";
  if (field.storage == SchemaStorage::kOpaque) {
    return std::unexpected(name + " is a " + declared +
                           ", which holds no value a mod can read or write");
  }
  if (field.storage == wanted && field.list == list) {
    if (field.element_size == 0) {
      return std::unexpected(name + " is a " + declared +
                             ", whose element size the schema does not give");
    }
    return std::unexpected(name + " is a " + declared + ", whose elements are " +
                           std::to_string(field.element_size) + " bytes, not " +
                           std::to_string(Size(type)));
  }
  static constexpr std::array<const char*, 4> kOne{"", "a number", "a vector", "text"};
  static constexpr std::array<const char*, 4> kMany{"", "numbers", "vectors", "text"};
  const auto storage = static_cast<size_t>(field.storage);
  return std::unexpected(name + " is a " + declared + ", which reads as " +
                         (field.list ? std::string("a list of ") + kMany[storage] : kOne[storage]));
}

}  // namespace modlock::wasm
