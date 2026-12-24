#include <gtest/gtest.h>

#include "wasm/fields/field_storage.h"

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

}  // namespace
}  // namespace modlock::wasm
