// Contract tests for the live schema ABI: the type scope's FindDeclaredClass
// consumes (type_scope, out handle, class name) because SchemaMetaInfoHandle_t
// carries user-provided constructors and cannot return whole in RAX - the
// host9 access violation wrote through a name pointer passed in its place.
// A second fixture pins the SchemaClassInfoData_t field-walk offsets with an
// independently encoded layout.
#include <array>
#include <cstring>
#include <iterator>
#include <string>
#include <utility>
#include <vector>

#include "gtest/gtest.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/virtual_slots.h"

namespace {

using modlock::gameinterop::FindVirtualSlot;
using modlock::gameinterop::SchemaField;

const size_t kNetworkStateChanged = FindVirtualSlot("entity.network-state-changed")->index;
const size_t kFindDeclaredClass = FindVirtualSlot("schema-type-scope.find-declared-class")->index;
const size_t kFindDeclaredEnum = FindVirtualSlot("schema-type-scope.find-declared-enum")->index;
const size_t kFindTypeScope = FindVirtualSlot("schema-system.find-type-scope")->index;

TEST(NotifyEntityStateChanged, PublishesFullChangeThroughTheCurrentEntityAbi) {
  // An entity is its vtable and whether it was notified.
  struct Entity {
    void** vtable;
    bool notified = false;
  };

  // The table reaches the current slot.
  std::vector<void*> table(kNetworkStateChanged + 1);

  // The installed server's old slot returns RequiredEdictIndex through RDX.
  table[27] = reinterpret_cast<void*>(+[](void*, void* result) {
    const int32_t invalid_index = -1;
    std::memcpy(result, &invalid_index, sizeof(invalid_index));
  });
  Entity entity{table.data()};
  EXPECT_FALSE(modlock::gameinterop::CanNotifyEntityStateChanged(&entity));
  EXPECT_FALSE(modlock::gameinterop::NotifyEntityStateChanged(&entity));

  // The current slot publishes a full change.
  table[kNetworkStateChanged] = reinterpret_cast<void*>(+[](void* self, const void* changed) {
    uint32_t change_type = 1;
    std::memcpy(&change_type, changed, sizeof(change_type));
    EXPECT_EQ(change_type, 0u);
    static_cast<Entity*>(self)->notified = true;
  });
  EXPECT_TRUE(modlock::gameinterop::CanNotifyEntityStateChanged(&entity));
  EXPECT_TRUE(modlock::gameinterop::NotifyEntityStateChanged(&entity));
  EXPECT_TRUE(entity.notified);
}

struct FakeTypeScope {
  void* vtable;
};

// RecordedFindDeclaredClass is the live-ABI stand-in: it receives
// (this, out, name) and stores what it was handed before writing the result.
struct FindCall {
  void* this_ptr = nullptr;
  void* out = nullptr;
  const char* name = nullptr;
  void* result = nullptr;

  void Invoke(void* self, void* out_handle, const char* class_name) {
    this_ptr = self;
    out = out_handle;
    name = class_name;
    *static_cast<void**>(out_handle) = result;
  }
};

FindCall g_find_call;

void FindDeclaredClassEntry(void* self, void* out_handle, const char* class_name) {
  g_find_call.Invoke(self, out_handle, class_name);
}

TEST(FindDeclaredClassOf, UsesTheHiddenReturnAbiAndReturnsTheOutSlot) {
  // Install the find entry in a type scope's table.
  alignas(16) void* table[3];
  std::memset(table, 0, sizeof(table));
  table[kFindDeclaredClass] = reinterpret_cast<void*>(&FindDeclaredClassEntry);
  FakeTypeScope type_scope{table};

  // Resolve a class through it.
  void* class_info = reinterpret_cast<void*>(0x12345678);
  g_find_call.result = class_info;
  auto resolved = modlock::gameinterop::FindDeclaredClassOf(&type_scope, "CBasePlayerController");

  // It returns the out slot's class.
  ASSERT_TRUE(resolved.has_value());
  EXPECT_EQ(resolved.value(), class_info);

  // The hidden-return ABI: out slot in argument two, class name in argument
  // three. The pre-fix call shape passed (this, name, null), so these
  // assertions fail against it.
  EXPECT_EQ(g_find_call.this_ptr, &type_scope);
  ASSERT_NE(g_find_call.out, nullptr);
  EXPECT_STREQ(g_find_call.name, "CBasePlayerController");
}

TEST(FindDeclaredClassOf, NullHandleReportsANamedErrorWithoutDereference) {
  // Install the find entry in a type scope's table.
  alignas(16) void* table[3];
  std::memset(table, 0, sizeof(table));
  table[kFindDeclaredClass] = reinterpret_cast<void*>(&FindDeclaredClassEntry);
  FakeTypeScope type_scope{table};

  // A null class reports the name it looked for.
  g_find_call.result = nullptr;
  auto resolved = modlock::gameinterop::FindDeclaredClassOf(&type_scope, "CBasePlayerWeapon");
  ASSERT_FALSE(resolved.has_value());
  EXPECT_NE(resolved.error().find("CBasePlayerWeapon"), std::string::npos);
}

TEST(FindDeclaredClassOf, RejectsAnUnresolvedTypeScope) {
  auto resolved = modlock::gameinterop::FindDeclaredClassOf(nullptr, "any");
  ASSERT_FALSE(resolved.has_value());
  EXPECT_FALSE(resolved.error().empty());
}

// Independently encoded SchemaClassInfoData_t / SchemaClassFieldData_t layout
// (sourcesdk public/schemasystem/schematypes.h:330-397). Drift between these
// constants and the production mirror fails resolution here.
constexpr size_t kInfoFields = 0x30;
constexpr size_t kFieldStride = 32;
constexpr size_t kFieldNameOffset = 0x00;
constexpr size_t kFieldOffsetField = 0x10;
constexpr size_t kFieldMetadataCount = 0x14;
constexpr size_t kFieldMetadata = 0x18;
constexpr size_t kMetadataStride = 16;

struct LayoutBuffers {
  std::array<unsigned char, 0x40> info{};
  std::array<unsigned char, 2 * kFieldStride> fields{};
  std::array<unsigned char, kMetadataStride> metadata{};
};

FakeTypeScope* g_persistent_scope = nullptr;
void* g_class_info = nullptr;

void ScopeFindDeclaredClassEntry(void* self, void* out_handle, const char* class_name) {
  (void)self;
  (void)class_name;
  *static_cast<void**>(out_handle) = g_class_info;
}

void* SystemFindTypeScopeEntry(void* /*self*/, const char* /*module*/, const char** /*binding*/) {
  return g_persistent_scope;
}

TEST(SchemaLayout, FieldWalkResolvesOffsetAndNetworkedFlag) {
  // Name the class and the field.
  LayoutBuffers buffers;
  const char* class_name = "CBasePlayerController";
  const char* field_name = "m_hPawn";

  // Two fields: an unnetworked decoy first, then the networked target.
  const char* decoy_name = "m_decoy";
  std::memcpy(buffers.fields.data() + 0 * kFieldStride + kFieldNameOffset, &decoy_name,
              sizeof(decoy_name));
  const int decoy_offset = 0x99;
  std::memcpy(buffers.fields.data() + 0 * kFieldStride + kFieldOffsetField, &decoy_offset,
              sizeof(decoy_offset));

  // Second, the target, at its offset.
  std::memcpy(buffers.fields.data() + 1 * kFieldStride + kFieldNameOffset, &field_name,
              sizeof(field_name));
  const int pawn_offset = 0x5d8;
  std::memcpy(buffers.fields.data() + 1 * kFieldStride + kFieldOffsetField, &pawn_offset,
              sizeof(pawn_offset));

  // It carries MNetworkEnable metadata.
  const int networked_count = 1;
  std::memcpy(buffers.fields.data() + 1 * kFieldStride + kFieldMetadataCount, &networked_count,
              sizeof(networked_count));
  const char* metadata_name = "MNetworkEnable";
  void* metadata_name_ptr = const_cast<char*>(metadata_name);
  std::memcpy(buffers.metadata.data(), &metadata_name_ptr, sizeof(metadata_name_ptr));
  unsigned char* metadata_base = buffers.metadata.data();
  std::memcpy(buffers.fields.data() + 1 * kFieldStride + kFieldMetadata, &metadata_base,
              sizeof(metadata_base));

  // The class has its size and both fields.
  const int class_size = 0x600;
  constexpr size_t kInfoSize = 0x20;  // SchemaClassInfoData_t::m_nSize
  std::memcpy(buffers.info.data() + kInfoSize, &class_size, sizeof(class_size));
  uint16_t field_count = 2;
  constexpr size_t kInfoFieldCount = 0x24;  // SchemaClassInfoData_t::m_nFieldCount
  std::memcpy(buffers.info.data() + kInfoFieldCount, &field_count, sizeof(field_count));
  unsigned char* fields_base = buffers.fields.data();
  std::memcpy(buffers.info.data() + kInfoFields, &fields_base, sizeof(fields_base));

  // A type scope finds the class, and a schema system finds the scope.
  alignas(16) void* scope_table[3];
  std::memset(scope_table, 0, sizeof(scope_table));
  scope_table[kFindDeclaredClass] = reinterpret_cast<void*>(&ScopeFindDeclaredClassEntry);
  FakeTypeScope type_scope{scope_table};
  alignas(16) void* system_table[16];
  std::memset(system_table, 0, sizeof(system_table));
  system_table[kFindTypeScope] = reinterpret_cast<void*>(&SystemFindTypeScopeEntry);
  FakeTypeScope system{system_table};

  // Resolve the field through the walk.
  g_persistent_scope = &type_scope;
  g_class_info = buffers.info.data();
  auto field = modlock::gameinterop::SchemaFieldOf(&system, "server.dll", class_name, field_name);

  // It reads its offset, its span to the class end and the networked flag.
  ASSERT_TRUE(field.has_value()) << field.error();
  EXPECT_EQ(field->offset, static_cast<size_t>(pawn_offset));
  EXPECT_EQ(field->size, static_cast<size_t>(class_size - pawn_offset));
  EXPECT_TRUE(field->networked);

  // The class size reads too.
  auto size = modlock::gameinterop::SchemaClassSizeOf(&system, "server.dll", class_name);
  ASSERT_TRUE(size) << size.error();
  EXPECT_EQ(*size, static_cast<size_t>(class_size));

  // An invalid size is refused.
  const int invalid_size = -1;
  std::memcpy(buffers.info.data() + kInfoSize, &invalid_size, sizeof(invalid_size));
  EXPECT_FALSE(modlock::gameinterop::SchemaClassSizeOf(&system, "server.dll", class_name));

  // Clear the globals.
  g_persistent_scope = nullptr;
  g_class_info = nullptr;
}

// ---- Fake-schema paths through SchemaFieldOf: exact class, exact field,
// base-class walk, storage span, and named errors. ----

// BuildClassInfo encodes one SchemaClassInfoData_t mirror: size at 0x20,
// field count at 0x24, base-class count at 0x29, fields pointer at 0x30,
// base-classes pointer at 0x38.
struct ClassInfoBuffers {
  std::array<unsigned char, 0x40> info{};
  std::array<unsigned char, 2 * kFieldStride> fields{};
  std::array<unsigned char, 16> bases{};

  void set_class_size(int size) { std::memcpy(info.data() + 0x20, &size, sizeof(size)); }

  void set_field_count(uint16_t count) { std::memcpy(info.data() + 0x24, &count, sizeof(count)); }

  void set_base_count(uint8_t count) { std::memcpy(info.data() + 0x29, &count, sizeof(count)); }

  void set_fields_pointer(unsigned char* fields_base) {
    std::memcpy(info.data() + kInfoFields, &fields_base, sizeof(fields_base));
  }

  void set_bases_pointer(std::array<unsigned char, 16>* bases_base) {
    auto* pointer = bases_base->data();
    std::memcpy(info.data() + 0x38, &pointer, sizeof(pointer));
  }

  void set_field(size_t index, const char* name, int offset) {
    std::memcpy(fields.data() + index * kFieldStride + kFieldNameOffset, &name, sizeof(name));
    std::memcpy(fields.data() + index * kFieldStride + kFieldOffsetField, &offset, sizeof(offset));
  }
};

// ScopeEntry returns g_class_info for every FindDeclaredClass call.
void ScopeEntry(void* /*self*/, void* out_handle, const char* /*class_name*/) {
  *static_cast<void**>(out_handle) = g_class_info;
}

// MissingScopeEntry returns no type scope, the live shape when server.dll's
// schemas are not open yet.
void* MissingScopeEntry(void* /*self*/, const char* /*module*/, const char** /*binding*/) {
  return nullptr;
}

// MakeMissingScopeSystem builds a schema system whose FindTypeScopeForModule
// always refuses; table must hold 16 slots.
void MakeMissingScopeSystem(void** table) {
  std::memset(table, 0, 16 * sizeof(void*));
  table[kFindTypeScope] = reinterpret_cast<void*>(&MissingScopeEntry);
}

TEST(SchemaFieldOfPaths, ClosedTypeScopeNamesTheModule) {
  // A schema system whose type scope is missing.
  alignas(16) void* system_table[16];
  MakeMissingScopeSystem(system_table);
  FakeTypeScope system{system_table};

  // The error names the module.
  auto field = modlock::gameinterop::SchemaFieldOf(&system, "server.dll", "CCitadelPlayerPawn",
                                                   "m_nSolidType");
  ASSERT_FALSE(field.has_value());
  EXPECT_NE(field.error().find("server.dll"), std::string::npos) << field.error();
}

TEST(SchemaFieldOfPaths, MissingClassNamesTheClass) {
  // A schema system finds a type scope whose class lookup finds nothing.
  alignas(16) void* system_table[16];
  std::memset(system_table, 0, sizeof(system_table));
  system_table[kFindTypeScope] = reinterpret_cast<void*>(&SystemFindTypeScopeEntry);
  FakeTypeScope system{system_table};
  alignas(16) void* scope_table[3];
  std::memset(scope_table, 0, sizeof(scope_table));
  scope_table[kFindDeclaredClass] = reinterpret_cast<void*>(&ScopeEntry);
  FakeTypeScope type_scope{scope_table};

  // The error names the class.
  g_persistent_scope = &type_scope;
  g_class_info = nullptr;  // FindDeclaredClass finds nothing.
  auto field = modlock::gameinterop::SchemaFieldOf(&system, "server.dll", "CCitadelPlayerPawn",
                                                   "m_nSolidType");
  g_persistent_scope = nullptr;
  ASSERT_FALSE(field.has_value());
  EXPECT_NE(field.error().find("CCitadelPlayerPawn"), std::string::npos) << field.error();
}

TEST(SchemaFieldOfPaths, MissingFieldNamesTheField) {
  // A class with only a decoy field.
  ClassInfoBuffers buffers;
  buffers.set_class_size(0x7F0);
  buffers.set_field_count(1);
  const char* decoy = "m_decoy";
  buffers.set_field(0, decoy, 0x10);
  unsigned char* fields_base = buffers.fields.data();
  buffers.set_fields_pointer(fields_base);

  // A schema system finds the class's scope.
  alignas(16) void* system_table[16];
  std::memset(system_table, 0, sizeof(system_table));
  system_table[kFindTypeScope] = reinterpret_cast<void*>(&SystemFindTypeScopeEntry);
  FakeTypeScope system{system_table};
  alignas(16) void* scope_table[3];
  std::memset(scope_table, 0, sizeof(scope_table));
  scope_table[kFindDeclaredClass] = reinterpret_cast<void*>(&ScopeEntry);
  FakeTypeScope type_scope{scope_table};

  // The error names the missing field.
  g_persistent_scope = &type_scope;
  g_class_info = buffers.info.data();
  auto field = modlock::gameinterop::SchemaFieldOf(&system, "server.dll", "CCitadelPlayerPawn",
                                                   "m_takedamage");
  g_persistent_scope = nullptr;
  g_class_info = nullptr;
  ASSERT_FALSE(field.has_value());
  EXPECT_NE(field.error().find("m_takedamage"), std::string::npos) << field.error();
}

TEST(SchemaFieldOfPaths, FieldOnTheBaseClassResolvesThroughTheWalk) {
  // A derived class with one base.
  ClassInfoBuffers derived;
  ClassInfoBuffers base;
  std::array<unsigned char, 16> bases{};

  // Derived: one own decoy field, one base class.
  derived.set_class_size(0x800);
  derived.set_field_count(1);
  const char* decoy = "m_decoy";
  derived.set_field(0, decoy, 0x10);
  derived.set_base_count(1);
  unsigned char* derived_fields = derived.fields.data();
  derived.set_fields_pointer(derived_fields);

  // SchemaBaseClasses[i] = { unsigned offset; CSchemaClassInfo* class; }.
  auto* base_info = base.info.data();
  std::memcpy(bases.data() + sizeof(void*), &base_info, sizeof(base_info));
  derived.set_bases_pointer(&bases);

  // Base: the target field lives here, not on the derived class.
  base.set_class_size(0x7F0);
  base.set_field_count(1);
  const char* takedamage = "m_takedamage";
  base.set_field(0, takedamage, 0x7EC);
  unsigned char* base_fields = base.fields.data();
  base.set_fields_pointer(base_fields);

  // A schema system finds the derived class's scope.
  alignas(16) void* system_table[16];
  std::memset(system_table, 0, sizeof(system_table));
  system_table[kFindTypeScope] = reinterpret_cast<void*>(&SystemFindTypeScopeEntry);
  FakeTypeScope system{system_table};
  alignas(16) void* scope_table[3];
  std::memset(scope_table, 0, sizeof(scope_table));
  scope_table[kFindDeclaredClass] = reinterpret_cast<void*>(&ScopeEntry);
  FakeTypeScope type_scope{scope_table};

  // Resolve the field.
  g_persistent_scope = &type_scope;
  g_class_info = derived.info.data();
  auto field = modlock::gameinterop::SchemaFieldOf(&system, "server.dll", "CCitadelPlayerPawn",
                                                   "m_takedamage");
  g_persistent_scope = nullptr;
  g_class_info = nullptr;

  // It resolves on the base class.
  ASSERT_TRUE(field.has_value()) << field.error();
  EXPECT_EQ(field->offset, static_cast<size_t>(0x7EC));
  EXPECT_EQ(field->size, static_cast<size_t>(0x7F0 - 0x7EC));

  // Without MNetworkDisable a field may be networked.
  EXPECT_TRUE(field->networked);
}

// g_classes maps each class name to its info for NamedScopeEntry.
std::vector<std::pair<std::string, void*>> g_classes;

// NamedScopeEntry finds a class by name in g_classes, or nothing.
void NamedScopeEntry(void* /*self*/, void* out_handle, const char* class_name) {
  void* found = nullptr;
  for (const auto& [name, info] : g_classes) {
    if (name == class_name) {
      found = info;
    }
  }
  *static_cast<void**>(out_handle) = found;
}

// g_enums maps each enum name to its info for NamedEnumEntry.
std::vector<std::pair<std::string, void*>> g_enums;

// NamedEnumEntry finds an enum by name in g_enums, or nothing.
void NamedEnumEntry(void* /*self*/, void* out_handle, const char* enum_name) {
  void* found = nullptr;
  for (const auto& [name, info] : g_enums) {
    if (name == enum_name) {
      found = info;
    }
  }
  *static_cast<void**>(out_handle) = found;
}

TEST(SchemaFieldOfPaths, DottedPathReachesInsideAnEmbeddedStructure) {
  // A schema type is a vtable, then its name.
  struct Type {
    const void* vtable;
    const char* name;
  };

  const Type collision_type{nullptr, "CCollisionProperty"};
  const Type group_type{nullptr, "uint8"};
  constexpr size_t kFieldType = 0x08;

  // The entity embeds a CCollisionProperty at 0x610.
  ClassInfoBuffers entity;
  entity.set_class_size(0x878);
  entity.set_field_count(1);
  entity.set_field(0, "m_Collision", 0x610);
  const Type* collision_pointer = &collision_type;
  std::memcpy(entity.fields.data() + kFieldType, &collision_pointer, sizeof(collision_pointer));
  entity.set_fields_pointer(entity.fields.data());

  // CCollisionProperty holds a one-byte group at 94, before m_flBoundingRadius.
  ClassInfoBuffers collision;
  collision.set_class_size(0xB8);
  collision.set_field_count(2);
  collision.set_field(0, "m_CollisionGroup", 94);
  collision.set_field(1, "m_flBoundingRadius", 96);
  const Type* group_pointer = &group_type;
  std::memcpy(collision.fields.data() + kFieldType, &group_pointer, sizeof(group_pointer));
  collision.set_fields_pointer(collision.fields.data());

  // A schema system finds both classes by name.
  alignas(16) void* system_table[16];
  std::memset(system_table, 0, sizeof(system_table));
  system_table[kFindTypeScope] = reinterpret_cast<void*>(&SystemFindTypeScopeEntry);
  FakeTypeScope system{system_table};
  alignas(16) void* scope_table[3];
  std::memset(scope_table, 0, sizeof(scope_table));
  scope_table[kFindDeclaredClass] = reinterpret_cast<void*>(&NamedScopeEntry);
  FakeTypeScope type_scope{scope_table};
  g_persistent_scope = &type_scope;
  g_classes = {{"CBaseModelEntity", entity.info.data()},
               {"CCollisionProperty", collision.info.data()}};

  // The path's offsets add up, and the span stops at the next nested field.
  auto field = modlock::gameinterop::SchemaFieldOf(&system, "server.dll", "CBaseModelEntity",
                                                   "m_Collision.m_CollisionGroup");
  ASSERT_TRUE(field.has_value()) << field.error();
  EXPECT_EQ(field->offset, static_cast<size_t>(0x610 + 94));
  EXPECT_EQ(field->size, static_cast<size_t>(2));

  // A path through a field that holds no structure names that field.
  auto scalar = modlock::gameinterop::SchemaFieldOf(&system, "server.dll", "CBaseModelEntity",
                                                    "m_Collision.m_CollisionGroup.m_x");
  ASSERT_FALSE(scalar.has_value());
  EXPECT_NE(scalar.error().find("m_CollisionGroup"), std::string::npos) << scalar.error();

  g_persistent_scope = nullptr;
  g_classes.clear();
}

TEST(SchemaFieldOfPaths, StorageFollowsTheFieldsSchemaType) {
  using modlock::gameinterop::SchemaStorage;

  // A schema type is a vtable, its name and scope, its category at 0x18 and,
  // for a declared class or enum, the declaration at 0x20.
  struct Type {
    const void* vtable;
    const char* name;
    const void* scope;
    uint8_t category;
    const void* declaration;
  };

  // A boxed time wraps one float32 and is as large as it; an enum record
  // points at itself and stores one byte.
  const Type float_type{nullptr, "float32", nullptr, 0, nullptr};
  std::array<unsigned char, 0x68> boxed{};
  std::array<unsigned char, kFieldStride> boxed_field{};
  const char* boxed_metadata[2] = {"MIsBoxedFloatType", nullptr};
  const Type* float_pointer = &float_type;
  std::memcpy(boxed_field.data() + 0x08, &float_pointer, sizeof(float_pointer));
  void* boxed_self = boxed.data();
  const char* boxed_name = "GameTime_t";
  std::memcpy(boxed.data(), &boxed_self, sizeof(boxed_self));
  std::memcpy(boxed.data() + 0x08, &boxed_name, sizeof(boxed_name));
  const int32_t boxed_size = 4;
  std::memcpy(boxed.data() + 0x20, &boxed_size, sizeof(boxed_size));
  const uint16_t one = 1;
  std::memcpy(boxed.data() + 0x24, &one, sizeof(one));
  std::memcpy(boxed.data() + 0x26, &one, sizeof(one));
  unsigned char* boxed_fields = boxed_field.data();
  std::memcpy(boxed.data() + kInfoFields, &boxed_fields, sizeof(boxed_fields));
  const char** metadata = boxed_metadata;
  std::memcpy(boxed.data() + 0x48, &metadata, sizeof(metadata));
  std::array<const void*, 4> state_enum{};
  state_enum[0] = state_enum.data();
  state_enum[1] = "EGameState";
  const uint8_t enum_size = 1;
  std::memcpy(&state_enum[3], &enum_size, sizeof(enum_size));

  // An embedded structure is a declared class that is not boxed.
  std::array<unsigned char, 0x68> collision{};
  void* collision_self = collision.data();
  const char* collision_name = "CCollisionProperty";
  std::memcpy(collision.data(), &collision_self, sizeof(collision_self));
  std::memcpy(collision.data() + 0x08, &collision_name, sizeof(collision_name));

  // One field of each kind, 0x20 bytes apart.
  const std::array<Type, 15> types{{
      {nullptr, "CHandle< CBaseEntity >", nullptr, 4, nullptr},
      {nullptr, "CBaseEntity*", nullptr, 1, nullptr},
      {nullptr, "VectorWS", nullptr, 4, nullptr},
      {nullptr, "CNetworkUtlVectorBase< CHandle< CBaseEntity > >", nullptr, 4, nullptr},
      {nullptr, "GameTime_t", nullptr, 5, boxed.data()},
      {nullptr, "EGameState", nullptr, 6, state_enum.data()},
      {nullptr, "CCollisionProperty", nullptr, 5, collision.data()},
      {nullptr, "CUtlVector< CUtlVector< int32 > >", nullptr, 4, nullptr},
      {nullptr, "CUtlVector< GameTime_t >", nullptr, 4, nullptr},
      {nullptr, "CUtlVector< uint8 >", nullptr, 4, nullptr},
      {nullptr, "CUtlVector< uint64 >", nullptr, 4, nullptr},
      {nullptr, "CUtlVector< Vector >", nullptr, 4, nullptr},
      {nullptr, "CUtlVector< EGameState >", nullptr, 4, nullptr},
      {nullptr, "CUtlVector< float32[2] >", nullptr, 4, nullptr},
      {nullptr, "CUtlVector< CCollisionProperty >", nullptr, 4, nullptr},
  }};
  const std::array<const char*, 15> names{"m_hOwner", "m_pOwner",     "m_vecOrigin", "m_hList",
                                          "m_flTime", "m_eGameState", "m_Collision", "m_nested",
                                          "m_times",  "m_bytes",      "m_ids",       "m_points",
                                          "m_states", "m_pairs",      "m_parts"};
  std::array<unsigned char, 15 * kFieldStride> fields{};
  for (size_t i = 0; i < names.size(); ++i) {
    const Type* type = &types[i];
    const int offset = static_cast<int>(0x10 + 0x20 * i);
    std::memcpy(fields.data() + i * kFieldStride + kFieldNameOffset, &names[i], sizeof(names[i]));
    std::memcpy(fields.data() + i * kFieldStride + 0x08, &type, sizeof(type));
    std::memcpy(fields.data() + i * kFieldStride + kFieldOffsetField, &offset, sizeof(offset));
  }
  ClassInfoBuffers entity;
  entity.set_class_size(0x200);
  entity.set_field_count(static_cast<uint16_t>(names.size()));
  entity.set_fields_pointer(fields.data());

  // A schema system finds the class, and for a list its element by name: the
  // boxed time and the embedded structure as classes, the state as an enum.
  alignas(16) void* system_table[16];
  std::memset(system_table, 0, sizeof(system_table));
  system_table[kFindTypeScope] = reinterpret_cast<void*>(&SystemFindTypeScopeEntry);
  FakeTypeScope system{system_table};
  alignas(16) void* scope_table[16];
  std::memset(scope_table, 0, sizeof(scope_table));
  ASSERT_LT(kFindDeclaredClass, std::size(scope_table));
  ASSERT_LT(kFindDeclaredEnum, std::size(scope_table));
  scope_table[kFindDeclaredClass] = reinterpret_cast<void*>(&NamedScopeEntry);
  scope_table[kFindDeclaredEnum] = reinterpret_cast<void*>(&NamedEnumEntry);
  FakeTypeScope type_scope{scope_table};
  g_persistent_scope = &type_scope;
  g_classes = {{"CBaseEntity", entity.info.data()},
               {"GameTime_t", boxed.data()},
               {"CCollisionProperty", collision.data()}};
  g_enums = {{"EGameState", state_enum.data()}};

  // Each field's storage and list form follow its type. A list also gives the
  // width of one element, or zero when no single value spans the element.
  struct Want {
    SchemaStorage storage;
    bool list;
    size_t element_size;
  };

  const std::array<Want, 15> want{{
      {SchemaStorage::kNumber, false, 0},
      {SchemaStorage::kOpaque, false, 0},
      {SchemaStorage::kVector, false, 0},
      {SchemaStorage::kNumber, true, 4},
      {SchemaStorage::kNumber, false, 0},
      {SchemaStorage::kNumber, false, 0},
      {SchemaStorage::kOpaque, false, 0},
      {SchemaStorage::kOpaque, true, 0},
      {SchemaStorage::kNumber, true, 4},
      {SchemaStorage::kNumber, true, 1},
      {SchemaStorage::kNumber, true, 8},
      {SchemaStorage::kVector, true, 12},
      {SchemaStorage::kNumber, true, 1},
      {SchemaStorage::kNumber, true, 0},
      {SchemaStorage::kOpaque, true, 0},
  }};
  for (size_t i = 0; i < names.size(); ++i) {
    auto field =
        modlock::gameinterop::SchemaFieldOf(&system, "server.dll", "CBaseEntity", names[i]);
    ASSERT_TRUE(field.has_value()) << names[i] << ": " << field.error();
    EXPECT_EQ(field->storage, want[i].storage) << names[i];
    EXPECT_EQ(field->list, want[i].list) << names[i];
    EXPECT_EQ(field->element_size, want[i].element_size) << names[i];
    EXPECT_STREQ(field->type, types[i].name);
  }

  // A boxed class larger than the number it wraps has no element width.
  const int32_t padded_size = 8;
  std::memcpy(boxed.data() + 0x20, &padded_size, sizeof(padded_size));
  auto padded =
      modlock::gameinterop::SchemaFieldOf(&system, "server.dll", "CBaseEntity", "m_times");
  ASSERT_TRUE(padded.has_value()) << padded.error();
  EXPECT_EQ(padded->storage, SchemaStorage::kNumber);
  EXPECT_EQ(padded->element_size, 0U);

  g_persistent_scope = nullptr;
  g_classes.clear();
  g_enums.clear();
}

TEST(SchemaFieldOfPaths, ZeroSizedStorageSpanIsAnError) {
  // A class whose only field sits at its end.
  ClassInfoBuffers buffers;

  // The field offset sits at the class size, so the computed storage span is
  // empty and resolution must refuse rather than return a zero-width write.
  buffers.set_class_size(0x200);
  buffers.set_field_count(1);
  const char* solid = "m_nSolidType";
  buffers.set_field(0, solid, 0x200);
  unsigned char* fields_base = buffers.fields.data();
  buffers.set_fields_pointer(fields_base);

  // A schema system finds the class's scope.
  alignas(16) void* system_table[16];
  std::memset(system_table, 0, sizeof(system_table));
  system_table[kFindTypeScope] = reinterpret_cast<void*>(&SystemFindTypeScopeEntry);
  FakeTypeScope system{system_table};
  alignas(16) void* scope_table[3];
  std::memset(scope_table, 0, sizeof(scope_table));
  scope_table[kFindDeclaredClass] = reinterpret_cast<void*>(&ScopeEntry);
  FakeTypeScope type_scope{scope_table};

  // Resolution refuses the empty span.
  g_persistent_scope = &type_scope;
  g_class_info = buffers.info.data();
  auto field = modlock::gameinterop::SchemaFieldOf(&system, "server.dll", "CCitadelPlayerPawn",
                                                   "m_nSolidType");
  g_persistent_scope = nullptr;
  g_class_info = nullptr;
  ASSERT_FALSE(field.has_value());
  EXPECT_NE(field.error().find("storage span"), std::string::npos) << field.error();
}

// SchemaClass is an independently encoded SchemaClassInfoData_t holding its
// self binding, name and first base, the parts the class check reads.
struct SchemaClass {
  std::array<unsigned char, 0x40> info{};
  std::array<void*, 2> bases{};

  SchemaClass(const char* name, SchemaClass* base) {
    // The info names itself and the class.
    void* self = info.data();
    std::memcpy(info.data(), &self, sizeof(self));
    std::memcpy(info.data() + 0x08, &name, sizeof(name));
    if (base == nullptr) {
      return;
    }

    // A derived class lists its one base.
    info[0x29] = 1;
    bases[1] = base->info.data();
    void* table = bases.data();
    std::memcpy(info.data() + 0x38, &table, sizeof(table));
  }
};

// ClassedEntity lays out an entity whose identity reaches a schema class
// through CEntityIdentity::m_pClass, CEntityClass::m_pClassInfo and
// CEntityClassInfo::m_pSchemaBinding.
struct ClassedEntity {
  std::array<void*, 4> entity{};
  std::array<void*, 2> identity{};
  std::array<void*, 12> entity_class{};
  std::array<void*, 6> class_info{};

  explicit ClassedEntity(SchemaClass& schema) {
    // Link the entity through its identity and class to the schema.
    entity[2] = identity.data();
    identity[0] = entity.data();
    identity[1] = entity_class.data();
    entity_class[11] = class_info.data();
    class_info[5] = schema.info.data();
  }
};

// CopyMemory reads test memory in place of the operating system's copy.
bool CopyMemory(const void* source, void* out, size_t size) {
  std::memcpy(out, source, size);
  return true;
}

TEST(SchemaClassOfEntity, ReadsTheBoundClassAndItsFirstBaseChain) {
  // A pawn and a trooper both derive from the base entity.
  SchemaClass base("CBaseEntity", nullptr);
  SchemaClass pawn("CCitadelPlayerPawn", &base);
  SchemaClass trooper("CNPC_Trooper", &base);
  ClassedEntity entity(pawn);

  // The pawn's class and its base chain read back.
  auto schema = modlock::gameinterop::SchemaClassOfEntity(entity.entity.data(), CopyMemory);
  ASSERT_TRUE(schema) << schema.error();
  EXPECT_EQ(modlock::gameinterop::SchemaClassNameOf(*schema), "CCitadelPlayerPawn");
  EXPECT_TRUE(modlock::gameinterop::SchemaClassDerivesFrom(*schema, "CCitadelPlayerPawn"));
  EXPECT_TRUE(modlock::gameinterop::SchemaClassDerivesFrom(*schema, "CBaseEntity"));
  EXPECT_FALSE(modlock::gameinterop::SchemaClassDerivesFrom(*schema, "CNPC_Trooper"));
  EXPECT_FALSE(
      modlock::gameinterop::SchemaClassDerivesFrom(trooper.info.data(), "CCitadelPlayerPawn"));
}

TEST(SchemaClassOfEntity, RefusesALinkThatIsNotAClassBinding) {
  // Bind an entity to a pawn class.
  SchemaClass pawn("CCitadelPlayerPawn", nullptr);
  ClassedEntity entity(pawn);

  // A moved CEntityClass layout lands on memory that does not bind itself.
  void* elsewhere = nullptr;
  std::memcpy(pawn.info.data(), &elsewhere, sizeof(elsewhere));
  auto schema = modlock::gameinterop::SchemaClassOfEntity(entity.entity.data(), CopyMemory);
  ASSERT_FALSE(schema);
  EXPECT_NE(schema.error().find("unreadable"), std::string::npos) << schema.error();

  // A failed copy reports the same instead of faulting.
  auto refused = modlock::gameinterop::SchemaClassOfEntity(
      entity.entity.data(), [](const void*, void*, size_t) { return false; });
  EXPECT_FALSE(refused);
}

}  // namespace
