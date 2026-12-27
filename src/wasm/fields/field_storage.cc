//go:build deps_only

#include "wasm/fields/field_storage.h"

#include <array>
#include <cstdint>
#include <cstring>
#include <optional>

#include "modlock/gameinterop/native_memory.h"
#include "wasm/game/game_internal.h"

namespace modlock::wasm {

namespace {

// kMaxString bounds the bytes ReadField copies for a string field.
constexpr size_t kMaxString = 256;

// VisitNumber calls visit with a zero of the C++ type a number field stores,
// and reports whether type is one.
template <typename Visit>
bool VisitNumber(fields::FieldType type, Visit visit) {
  switch (type) {
    case fields::FIELD_TYPE_INT8:
      visit(int8_t{});
      return true;
    case fields::FIELD_TYPE_INT16:
      visit(int16_t{});
      return true;
    case fields::FIELD_TYPE_INT32:
      visit(int32_t{});
      return true;
    case fields::FIELD_TYPE_UINT8:
      visit(uint8_t{});
      return true;
    case fields::FIELD_TYPE_UINT16:
      visit(uint16_t{});
      return true;
    case fields::FIELD_TYPE_UINT32:
    case fields::FIELD_TYPE_HANDLE:
      visit(uint32_t{});
      return true;
    case fields::FIELD_TYPE_FLOAT32:
      visit(float{});
      return true;
    case fields::FIELD_TYPE_FLOAT64:
      visit(double{});
      return true;
    default:
      return false;
  }
}

// ReadText copies the text a string field points to, at most kMaxString bytes
// of it. A cut there never leaves part of a character.
std::string ReadText(const char* text) {
  std::string copy;
  char next = 0;
  while (text != nullptr && copy.size() < kMaxString &&
         gameinterop::ReadNative(text + copy.size(), &next, 1) && next != '\0') {
    copy.push_back(next);
  }
  TrimPartialCharacter(copy, kMaxString);
  return copy;
}

// Wide returns number, cut to a whole one, as the bits of a 64-bit integer, or
// nothing when the integer cannot hold it. An unsigned integer also takes a
// negative number, for the signed integer of the same bits.
std::optional<uint64_t> Wide(double number, bool is_unsigned) {
  // The bounds are powers of two, which a double holds exactly.
  constexpr double kSignedEnd = 0x1p63;
  if (number >= -kSignedEnd && number < kSignedEnd) {
    return static_cast<uint64_t>(static_cast<int64_t>(number));
  }
  if (is_unsigned && number >= kSignedEnd && number < 0x1p64) {
    return static_cast<uint64_t>(number);
  }
  return std::nullopt;
}

}  // namespace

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

std::expected<fields::FieldValue, std::string> Decode(fields::FieldType type,
                                                      const unsigned char* bytes) {
  // Copy a number out of the field's bytes.
  const auto as = [bytes]<typename T>(T value) {
    std::memcpy(&value, bytes, sizeof(value));
    return value;
  };
  fields::FieldValue value;
  if (VisitNumber(type, [&](auto zero) { value.set_number(as(zero)); })) {
    return value;
  }

  // Read the types a number does not hold.
  switch (type) {
    case fields::FIELD_TYPE_BOOL:
      value.set_boolean(bytes[0] != 0);
      break;
    case fields::FIELD_TYPE_INT64:
    case fields::FIELD_TYPE_UINT64:
      // An unsigned value travels as the signed integer of the same bits.
      value.set_integer(as(int64_t{}));
      break;
    case fields::FIELD_TYPE_VECTOR:
      SetVector(value.mutable_vector(), as(std::array<float, 3>{}));
      break;
    case fields::FIELD_TYPE_STRING:
      // The field points to the characters; an empty pointer is empty text.
      value.set_text(ReadText(as(static_cast<const char*>(nullptr))));
      break;
    default:
      return std::unexpected("the field type is unknown");
  }
  return value;
}

std::expected<FieldBytes, std::string> Encode(fields::FieldType type,
                                              const fields::FieldValue& value) {
  // Write the value as the field's type, and note the form the type takes. A
  // number field takes either numeric form.
  FieldBytes bytes{};
  const auto put = [&bytes](const auto& stored) {
    std::memcpy(bytes.data(), &stored, sizeof(stored));
  };
  const bool integer = value.value_case() == fields::FieldValue::kInteger;
  auto form = integer ? fields::FieldValue::kInteger : fields::FieldValue::kNumber;
  if (!VisitNumber(type, [&]<typename T>(T) {
        put(integer ? static_cast<T>(value.integer()) : static_cast<T>(value.number()));
      })) {
    switch (type) {
      case fields::FIELD_TYPE_BOOL:
        form = fields::FieldValue::kBoolean;
        bytes[0] = value.boolean() ? 1 : 0;
        break;
      case fields::FIELD_TYPE_INT64:
      case fields::FIELD_TYPE_UINT64:
        if (integer) {
          put(value.integer());
        } else if (const auto wide = Wide(value.number(), type == fields::FIELD_TYPE_UINT64)) {
          put(*wide);
        } else {
          return std::unexpected("the number does not fit a 64-bit integer");
        }
        break;
      case fields::FIELD_TYPE_VECTOR:
        form = fields::FieldValue::kVector;
        put(Floats(value.vector()));
        break;
      case fields::FIELD_TYPE_STRING:
        return std::unexpected("a list of text cannot be written");
      default:
        return std::unexpected("the field type is unknown");
    }
  }
  if (value.value_case() != form) {
    return std::unexpected("the value does not fit the field type");
  }
  return bytes;
}

void TrimPartialCharacter(std::string& text, size_t limit) {
  if (text.size() < limit) {
    return;
  }

  // Step back over at most three continuation bytes to the character's first.
  size_t first = text.size();
  while (first > 0 && text.size() - first < 4) {
    --first;
    const auto lead = static_cast<unsigned char>(text[first]);
    if ((lead & 0xC0) == 0x80) {
      continue;
    }

    // The first byte says how many the character has.
    const size_t length = lead >= 0xF0 ? 4 : lead >= 0xE0 ? 3 : lead >= 0xC0 ? 2 : 1;
    if (text.size() - first < length) {
      text.resize(first);
    }
    return;
  }
}

void AddValue(fields::FieldType type, const fields::FieldValue* value,
              fields::FieldColumn& column) {
  const auto& held = value != nullptr ? *value : fields::FieldValue::default_instance();
  switch (type) {
    case fields::FIELD_TYPE_STRING:
      column.add_texts(held.text());
      break;
    case fields::FIELD_TYPE_INT64:
    case fields::FIELD_TYPE_UINT64:
      column.add_integers(held.integer());
      break;
    case fields::FIELD_TYPE_VECTOR:
      column.add_numbers(held.vector().x());
      column.add_numbers(held.vector().y());
      column.add_numbers(held.vector().z());
      break;
    case fields::FIELD_TYPE_BOOL:
      column.add_numbers(held.boolean() ? 1 : 0);
      break;
    default:
      column.add_numbers(held.number());
  }
}

}  // namespace modlock::wasm
