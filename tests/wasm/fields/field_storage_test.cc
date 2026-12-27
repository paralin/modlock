#include "wasm/fields/field_storage.h"

#include <gtest/gtest.h>

#include <cstdint>
#include <cstring>
#include <limits>
#include <string>
#include <vector>

namespace modlock::wasm {
namespace {

using gameinterop::SchemaField;
using gameinterop::SchemaStorage;

// List returns a list field whose elements hold storage in element_size
// bytes each, as the schema classifies a field of type.
SchemaField List(SchemaStorage storage, size_t element_size, const char* type) {
  return SchemaField{.offset = 0x40,
                     .size = 24,
                     .networked = true,
                     .storage = storage,
                     .list = true,
                     .element_size = element_size,
                     .type = type};
}

// Number and Integer return a value in one of the two numeric forms.
fields::FieldValue Number(double number) {
  fields::FieldValue value;
  value.set_number(number);
  return value;
}

fields::FieldValue Integer(int64_t integer) {
  fields::FieldValue value;
  value.set_integer(integer);
  return value;
}

// Stored returns the T that a field of type holds after a write of value.
template <typename T>
T Stored(fields::FieldType type, const fields::FieldValue& value) {
  T stored{};
  const auto bytes = Encode(type, value);
  EXPECT_TRUE(bytes.has_value()) << bytes.error();
  if (bytes) {
    std::memcpy(&stored, bytes->data(), sizeof(stored));
  }
  return stored;
}

TEST(FieldStorage, ANumberFieldTakesEitherNumericForm) {
  // A language whose numbers are doubles writes a 64-bit field with one.
  EXPECT_EQ(Stored<uint64_t>(fields::FIELD_TYPE_UINT64, Number(5)), 5u);
  EXPECT_EQ(Stored<int64_t>(fields::FIELD_TYPE_INT64, Number(-5)), -5);
  EXPECT_EQ(Stored<uint64_t>(fields::FIELD_TYPE_UINT64, Number(0x1p63)), uint64_t{1} << 63);
  EXPECT_EQ(Stored<int64_t>(fields::FIELD_TYPE_INT64, Number(-0x1p63)),
            std::numeric_limits<int64_t>::min());

  // An integer keeps every bit, and an unsigned one travels as the signed
  // integer of the same bits.
  EXPECT_EQ(Stored<int64_t>(fields::FIELD_TYPE_INT64, Integer((int64_t{1} << 53) + 1)),
            (int64_t{1} << 53) + 1);
  EXPECT_EQ(Stored<uint64_t>(fields::FIELD_TYPE_UINT64, Integer(-1)),
            std::numeric_limits<uint64_t>::max());

  // A smaller field takes an integer as well as a number.
  EXPECT_EQ(Stored<int32_t>(fields::FIELD_TYPE_INT32, Integer(-7)), -7);
  EXPECT_EQ(Stored<uint8_t>(fields::FIELD_TYPE_UINT8, Number(200)), 200);
  EXPECT_EQ(Stored<float>(fields::FIELD_TYPE_FLOAT32, Integer(3)), 3.0f);
}

TEST(FieldStorage, ANumberFieldRefusesWhatItCannotHold) {
  // A number past the end of a 64-bit integer, or none at all, is refused.
  for (const double number : {0x1p64, -0x1p64, std::numeric_limits<double>::infinity(),
                              std::numeric_limits<double>::quiet_NaN()}) {
    EXPECT_FALSE(Encode(fields::FIELD_TYPE_UINT64, Number(number)).has_value()) << number;
    EXPECT_FALSE(Encode(fields::FIELD_TYPE_INT64, Number(number)).has_value()) << number;
  }
  EXPECT_FALSE(Encode(fields::FIELD_TYPE_INT64, Number(0x1p63)).has_value());

  // Another form is refused by a number field, and a number by another field.
  fields::FieldValue boolean;
  boolean.set_boolean(true);
  for (const auto type :
       {fields::FIELD_TYPE_UINT64, fields::FIELD_TYPE_INT32, fields::FIELD_TYPE_FLOAT32}) {
    EXPECT_FALSE(Encode(type, boolean).has_value()) << static_cast<int>(type);
    EXPECT_FALSE(Encode(type, fields::FieldValue{}).has_value()) << static_cast<int>(type);
  }
  EXPECT_FALSE(Encode(fields::FIELD_TYPE_BOOL, Number(1)).has_value());
  EXPECT_FALSE(Encode(fields::FIELD_TYPE_VECTOR, Integer(1)).has_value());
}

TEST(FieldStorage, AListHoldsOnlyATypeAsWideAsItsElements) {
  // A list of handles holds every number type that is four bytes wide.
  const auto handles = List(SchemaStorage::kNumber, 4, "CUtlVector< CHandle< CBaseEntity > >");
  for (const auto type : {fields::FIELD_TYPE_HANDLE, fields::FIELD_TYPE_UINT32,
                          fields::FIELD_TYPE_INT32, fields::FIELD_TYPE_FLOAT32}) {
    auto held = Holds(handles, type, true, "CBaseEntity", "m_hList");
    EXPECT_TRUE(held.has_value()) << static_cast<int>(type) << ": " << held.error();
  }

  // A wider or a narrower number would step the list's buffer by a width the
  // game did not allocate it for, so the list holds neither.
  for (const auto type :
       {fields::FIELD_TYPE_UINT64, fields::FIELD_TYPE_INT64, fields::FIELD_TYPE_FLOAT64,
        fields::FIELD_TYPE_UINT16, fields::FIELD_TYPE_INT8, fields::FIELD_TYPE_BOOL}) {
    EXPECT_FALSE(Holds(handles, type, true, "CBaseEntity", "m_hList").has_value())
        << static_cast<int>(type);
  }
  auto wide = Holds(handles, fields::FIELD_TYPE_UINT64, true, "CBaseEntity", "m_hList");
  ASSERT_FALSE(wide.has_value());
  EXPECT_EQ(wide.error(),
            "CBaseEntity.m_hList is a CUtlVector< CHandle< CBaseEntity > >, whose elements are 4 "
            "bytes, not 8");

  // A list of bytes holds a byte and no wider number.
  const auto bytes = List(SchemaStorage::kNumber, 1, "CUtlVector< uint8 >");
  EXPECT_TRUE(Holds(bytes, fields::FIELD_TYPE_UINT8, true, "CBarnLight", "m_bytes").has_value());
  EXPECT_TRUE(Holds(bytes, fields::FIELD_TYPE_BOOL, true, "CBarnLight", "m_bytes").has_value());
  EXPECT_FALSE(Holds(bytes, fields::FIELD_TYPE_UINT32, true, "CBarnLight", "m_bytes").has_value());
  EXPECT_FALSE(Holds(bytes, fields::FIELD_TYPE_UINT64, true, "CBarnLight", "m_bytes").has_value());

  // Vectors and text keep their own widths.
  const auto points = List(SchemaStorage::kVector, 12, "CUtlVector< Vector >");
  EXPECT_TRUE(Holds(points, fields::FIELD_TYPE_VECTOR, true, "CPath", "m_points").has_value());
  const auto names = List(SchemaStorage::kText, 8, "CUtlVector< CUtlSymbolLarge >");
  EXPECT_TRUE(Holds(names, fields::FIELD_TYPE_STRING, true, "CPath", "m_names").has_value());
  auto text = Holds(names, fields::FIELD_TYPE_UINT64, true, "CPath", "m_names");
  ASSERT_FALSE(text.has_value());
  EXPECT_EQ(text.error(),
            "CPath.m_names is a CUtlVector< CUtlSymbolLarge >, which reads as a list of text");
}

TEST(FieldStorage, AListWithoutAnElementWidthHoldsNothing) {
  // The schema gives no width for a list of fixed arrays, so no type may step
  // its buffer.
  const auto pairs = List(SchemaStorage::kNumber, 0, "CUtlVector< float32[2] >");
  for (const auto type : {fields::FIELD_TYPE_FLOAT32, fields::FIELD_TYPE_UINT8,
                          fields::FIELD_TYPE_UINT64, fields::FIELD_TYPE_UNKNOWN}) {
    EXPECT_FALSE(Holds(pairs, type, true, "CPath", "m_pairs").has_value())
        << static_cast<int>(type);
  }
  auto refused = Holds(pairs, fields::FIELD_TYPE_FLOAT32, true, "CPath", "m_pairs");
  ASSERT_FALSE(refused.has_value());
  EXPECT_EQ(refused.error(),
            "CPath.m_pairs is a CUtlVector< float32[2] >, whose element size the schema does not "
            "give");
}

TEST(FieldStorage, ASingleValueIsBoundedByItsFieldsSpan) {
  // A single field holds a type its span covers and refuses a wider one; it
  // has no elements, and it is not a list.
  const SchemaField number{.offset = 8,
                           .size = 4,
                           .networked = true,
                           .storage = SchemaStorage::kNumber,
                           .type = "int32"};
  EXPECT_TRUE(
      Holds(number, fields::FIELD_TYPE_INT32, false, "CBaseEntity", "m_iHealth").has_value());
  auto wide = Holds(number, fields::FIELD_TYPE_UINT64, false, "CBaseEntity", "m_iHealth");
  ASSERT_FALSE(wide.has_value());
  EXPECT_EQ(wide.error(), "CBaseEntity.m_iHealth is smaller than its requested type");
  SchemaField spanning = number;
  spanning.size = 24;
  auto single = Holds(spanning, fields::FIELD_TYPE_INT32, true, "CBaseEntity", "m_iHealth");
  ASSERT_FALSE(single.has_value());
  EXPECT_EQ(single.error(), "CBaseEntity.m_iHealth is a int32, which reads as a number");
}

TEST(FieldStorage, ACutTextKeepsOnlyWholeCharacters) {
  // Each text ends in a character of one to four bytes. Whole, it stays; cut
  // short, the rest of its last character goes.
  for (const std::string last : {"a", "\xC3\xA9", "\xE2\x82\xAC", "\xF0\x9F\x8E\xB2"}) {
    for (size_t kept = 0; kept <= last.size(); ++kept) {
      std::string text = "caf\xC3\xA9" + last.substr(0, kept);
      TrimPartialCharacter(text, text.size());
      EXPECT_EQ(text, kept == last.size() ? "caf\xC3\xA9" + last : "caf\xC3\xA9");
    }
  }
  std::string empty;
  TrimPartialCharacter(empty, 0);
  EXPECT_EQ(empty, "");

  // A complete text in another encoding keeps its last letter.
  std::string latin = "Jos\xE9";
  TrimPartialCharacter(latin, latin.size() + 1);
  EXPECT_EQ(latin, "Jos\xE9");
}

// Listed copies a message's repeated field for a comparison.
template <typename Repeated>
auto Listed(const Repeated& values) {
  return std::vector<typename Repeated::value_type>(values.begin(), values.end());
}

TEST(FieldStorage, AColumnKeepsThePlaceOfAMissingValue) {
  // Each type fills one list, and a missing value takes as much of it as a
  // present one.
  fields::FieldValue value;
  value.mutable_vector()->set_y(2);
  fields::FieldColumn vectors;
  AddValue(fields::FIELD_TYPE_VECTOR, nullptr, vectors);
  AddValue(fields::FIELD_TYPE_VECTOR, &value, vectors);
  EXPECT_EQ(Listed(vectors.numbers()), (std::vector<double>{0, 0, 0, 0, 2, 0}));

  value.set_boolean(true);
  fields::FieldColumn numbers;
  AddValue(fields::FIELD_TYPE_BOOL, &value, numbers);
  AddValue(fields::FIELD_TYPE_BOOL, nullptr, numbers);
  value.set_number(4294967295);
  AddValue(fields::FIELD_TYPE_HANDLE, &value, numbers);
  EXPECT_EQ(Listed(numbers.numbers()), (std::vector<double>{1, 0, 4294967295}));

  value.set_integer(-1);
  fields::FieldColumn integers;
  AddValue(fields::FIELD_TYPE_UINT64, &value, integers);
  AddValue(fields::FIELD_TYPE_INT64, nullptr, integers);
  EXPECT_EQ(Listed(integers.integers()), (std::vector<int64_t>{-1, 0}));

  value.set_text("crate");
  fields::FieldColumn texts;
  AddValue(fields::FIELD_TYPE_STRING, nullptr, texts);
  AddValue(fields::FIELD_TYPE_STRING, &value, texts);
  EXPECT_EQ(Listed(texts.texts()), (std::vector<std::string>{"", "crate"}));
}

}  // namespace
}  // namespace modlock::wasm
