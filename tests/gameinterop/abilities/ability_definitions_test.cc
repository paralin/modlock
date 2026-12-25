#include "modlock/gameinterop/ability_definitions.h"

#include <array>
#include <cstring>
#include <vector>

#include "gameinterop/schema_layout.h"
#include "gtest/gtest.h"
#include "tests/fake_schema_system.h"

namespace {
using modlock::gameinterop::AbilityDefinitions;
std::array<unsigned char, 0x30> definition;
int32_t expected_scope = 5;
uint32_t requested_id;

void* Lookup(int32_t scope, uint32_t id) {
  EXPECT_EQ(scope, expected_scope);
  requested_id = id;
  return id == 17 ? nullptr : definition.data();
}

TEST(AbilityDefinitions, ResolvesUnsignedIdentityAndPreservesDisabledState) {
  // Lay out a definition with a scope and a name.
  definition.fill(0);
  expected_scope = 5;
  const int32_t scope = 5;
  const char* name = "upgrade_phantom_strike";
  std::memcpy(definition.data() + 8, &scope, sizeof(scope));
  std::memcpy(definition.data() + 16, &name, sizeof(name));

  // An unsigned id resolves to its definition.
  AbilityDefinitions definitions(Lookup, 5);
  auto result = definitions.Find(0xf1234567);
  ASSERT_TRUE(result) << result.error();
  EXPECT_EQ(requested_id, 0xf1234567);
  EXPECT_EQ(result->name, name);
  EXPECT_EQ(result->native_definition_pointer, definition.data());
  EXPECT_FALSE(result->disabled);

  // A disabled flag shows on the next find.
  definition[0x2a] = 1;
  result = definitions.Find(0xf1234567);
  ASSERT_TRUE(result);
  EXPECT_TRUE(result->disabled);

  // Unknown ids are refused.
  EXPECT_FALSE(definitions.Find(17));
  EXPECT_FALSE(definitions.Find(0));

  // Another scope is refused.
  definition[8] = 2;
  EXPECT_FALSE(definitions.Find(123));

  // A name that is not an identifier is refused.
  definition[8] = 5;
  name = "upgrade_item; quit";
  std::memcpy(definition.data() + 16, &name, sizeof(name));
  EXPECT_FALSE(definitions.Find(123));
}

TEST(AbilityDefinitions, ResolvesModifierScopeIncludingEmbeddedModifiers) {
  // Lay out an embedded modifier definition in scope 2.
  definition.fill(0);
  expected_scope = 2;
  const int32_t scope = 2;
  const char* name = "upgrade_colossus/modifier_colossus_active";
  std::memcpy(definition.data() + 8, &scope, sizeof(scope));
  std::memcpy(definition.data() + 16, &name, sizeof(name));

  // Scope 2 accepts both standalone names and <ability>/<modifier> paths.
  AbilityDefinitions modifiers(Lookup, 2);
  auto result = modifiers.Find(0x89abcdef);
  ASSERT_TRUE(result) << result.error();
  EXPECT_EQ(requested_id, 0x89abcdef);
  EXPECT_EQ(result->name, name);
  EXPECT_EQ(result->native_definition_pointer, definition.data());
}

class Image : public modlock::gameinterop::ModuleImage {
 public:
  std::vector<uint8_t> bytes;

  std::uintptr_t base() const override { return reinterpret_cast<std::uintptr_t>(bytes.data()); }

  std::span<const uint8_t> image_bytes() const override { return bytes; }
};

// ScopeSchema declares EntitySubclassScope_t as a game build numbers it.
struct ScopeSchema : modlock::test::FakeSchemaSystem {
  explicit ScopeSchema(int64_t abilities) {
    scopes = {
        {.name = "SUBCLASS_SCOPE_MODIFIERS", .value = 2},
        {.name = "SUBCLASS_SCOPE_NPC_UNITS", .value = 3},
        {.name = "SUBCLASS_SCOPE_ABILITIES", .value = abilities},
    };
    enums.push_back(modlock::gameinterop::schema::EnumInfo{
        .name = "EntitySubclassScope_t",
        .size = 4,
        .enumerator_count = static_cast<uint16_t>(scopes.size()),
        .enumerators = scopes.data(),
    });
    Seal();
  }

  std::vector<modlock::gameinterop::schema::Enumerator> scopes;
};

TEST(AbilityDefinitions, RequiresAUniqueLookupSignature) {
  // An empty image has no lookup.
  ScopeSchema schema(5);
  Image image;
  EXPECT_FALSE(AbilityDefinitions::Resolve(image, &schema.system));

  // Recorded Windows lookup prologue; stack offsets are wildcarded.
  const std::vector<uint8_t> prologue{0x40, 0x53, 0x48, 0x83, 0xec, 0x20,
                                      0x89, 0x54, 0x24, 0x38, 0x8b, 0xd9};
  image.bytes = prologue;
  EXPECT_TRUE(AbilityDefinitions::Resolve(image, &schema.system));

  // A second copy makes the signature ambiguous.
  image.bytes.insert(image.bytes.end(), prologue.begin(), prologue.end());
  EXPECT_FALSE(AbilityDefinitions::Resolve(image, &schema.system));
}

TEST(AbilityDefinitions, ReadsEachScopeNumberFromTheSchema) {
  // Each build's number for a scope is the one the lookup receives.
  for (const int64_t abilities : {4, 5, 9}) {
    ScopeSchema schema(abilities);
    const auto value =
        AbilityDefinitions::ScopeValue(&schema.system, AbilityDefinitions::Scope::kAbilities);
    ASSERT_TRUE(value) << value.error();
    EXPECT_EQ(*value, abilities);
  }

  // A schema without the enumerator disables the scope instead of guessing.
  ScopeSchema schema(5);
  schema.scopes.pop_back();
  schema.enums.front().enumerator_count = static_cast<uint16_t>(schema.scopes.size());
  EXPECT_FALSE(
      AbilityDefinitions::ScopeValue(&schema.system, AbilityDefinitions::Scope::kAbilities));
  EXPECT_TRUE(AbilityDefinitions::ScopeValue(&schema.system, AbilityDefinitions::Scope::kNpcUnits));
}
}  // namespace
