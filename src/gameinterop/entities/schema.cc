#include <algorithm>
#include <array>
#include <cstring>
#include <optional>
#include <span>
#include <string_view>
#include <utility>

#include "gameinterop/live_memory.h"
#include "gameinterop/schema_layout.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/virtual_slots.h"

namespace modlock::gameinterop {
namespace {

// VtableCall dispatches one recorded vtable slot on instance.
template <typename Fn>
Fn VtableCall(void* instance, size_t slot) {
  void* vtable = ReadAt<void*>(instance, 0);
  return reinterpret_cast<Fn>(static_cast<void**>(vtable)[slot]);
}

// SchemaClassInfoOf borrows the declared class from the module's type scope.
std::expected<const schema::ClassInfo*, std::string> SchemaClassInfoOf(void* schema_system,
                                                                       const char* module_name,
                                                                       const char* class_name) {
  // Find the module's scope and the class declared in it.
  auto scope = FindTypeScopeOf(schema_system, module_name);
  if (!scope) {
    return std::unexpected(scope.error());
  }
  auto info = FindDeclaredClassOf(*scope, class_name);
  if (!info) {
    return std::unexpected(info.error());
  }
  return static_cast<const schema::ClassInfo*>(*info);
}

// SchemaEnumInfoOf finds an enum's declaration in a module's type scope.
std::expected<const schema::EnumInfo*, std::string> SchemaEnumInfoOf(void* schema_system,
                                                                     const char* module_name,
                                                                     const char* enum_name) {
  auto scope = FindTypeScopeOf(schema_system, module_name);
  if (!scope) {
    return std::unexpected(scope.error());
  }
  auto info = FindDeclaredEnumOf(*scope, enum_name);
  if (!info) {
    return std::unexpected(info.error());
  }
  return static_cast<const schema::EnumInfo*>(*info);
}

// IsFieldNetworked reports whether the field may be networked. Game build
// 6711 no longer ships MNetworkEnable metadata in the server schema, so a
// field counts as networked unless it carries MNetworkDisable; notifying an
// unnetworked field is harmless.
bool IsFieldNetworked(const schema::Field& field) {
  for (int32_t i = 0; i < field.metadata_count; ++i) {
    const char* name = field.metadata[i].name;
    if (name != nullptr && std::strcmp(name, "MNetworkDisable") == 0) {
      return false;
    }
  }
  return true;
}

// FirstBaseOf returns the first base class of a class info, or null for a
// root class. A first base shares the derived class's field offsets.
const schema::ClassInfo* FirstBaseOf(const schema::ClassInfo* info) {
  return info->base_count == 0 ? nullptr : info->bases[0].info;
}

// FieldInClassInfo searches one class info's own fields, then its first base
// class (single inheritance). A field's storage runs to the next field or the
// end of its class. type receives the field's schema type.
std::expected<SchemaField, std::string> FieldInClassInfo(const schema::ClassInfo* info,
                                                         const char* field_name,
                                                         const schema::Type** type) {
  for (; info != nullptr; info = FirstBaseOf(info)) {
    const std::span fields(info->fields, info->field_count);
    for (const auto& field : fields) {
      // Size the named field up to the next field's offset.
      if (field.name == nullptr || std::strcmp(field.name, field_name) != 0) {
        continue;
      }
      int32_t boundary = info->size;
      for (const auto& next : fields) {
        if (next.offset > field.offset && (boundary <= field.offset || next.offset < boundary)) {
          boundary = next.offset;
        }
      }
      if (field.offset < 0 || boundary <= field.offset) {
        return std::unexpected("schema field storage span is invalid");
      }
      *type = field.type;
      return SchemaField{static_cast<size_t>(field.offset),
                         static_cast<size_t>(boundary - field.offset), IsFieldNetworked(field)};
    }
  }
  return std::unexpected("schema field '" + std::string(field_name) +
                         "' is not declared on the class chain");
}

}  // namespace

std::string_view SchemaClassNameOf(const void* class_info) {
  const char* name = static_cast<const schema::ClassInfo*>(class_info)->name;
  return name == nullptr ? std::string_view() : std::string_view(name);
}

bool SchemaClassDerivesFrom(const void* class_info, std::string_view class_name) {
  for (auto* info = static_cast<const schema::ClassInfo*>(class_info); info != nullptr;
       info = FirstBaseOf(info)) {
    if (SchemaClassNameOf(info) == class_name) {
      return true;
    }
  }
  return false;
}

std::expected<void*, std::string> ResolveSchemaSystem() {
  return ResolveEngineInterface(L"schemasystem.dll", "SchemaSystem_001");
}

std::expected<void*, std::string> FindTypeScopeOf(void* schema_system, const char* module_name) {
  // Find the scope through the schema system's vtable.
  if (!schema_system) {
    return std::unexpected("the schema system instance is not resolved yet");
  }
  const auto slot = ResolveVirtualSlot("schema-system.find-type-scope");
  if (!slot) {
    return std::unexpected(slot.error());
  }
  using FindTypeScope = void* (*)(void*, const char*, const char**);
  auto* scope =
      VtableCall<FindTypeScope>(schema_system, *slot)(schema_system, module_name, nullptr);
  if (!scope) {
    return std::unexpected("schema type scope '" + std::string(module_name) + "' is not open");
  }
  return scope;
}

namespace {

// FindDeclared calls a type scope lookup with the hidden-return ABI described
// at FindDeclaredClassOf in the header.
std::expected<void*, std::string> FindDeclared(void* type_scope, std::string_view slot_id,
                                               const char* kind, const char* name) {
  // Find the declaration through the scope's vtable.
  if (type_scope == nullptr) {
    return std::unexpected("the schema type scope instance is not resolved yet");
  }
  const auto slot = ResolveVirtualSlot(slot_id);
  if (!slot) {
    return std::unexpected(slot.error());
  }
  using FindFn = void (*)(void* type_scope, void* out_handle, const char* name);
  void* info = nullptr;
  VtableCall<FindFn>(type_scope, *slot)(type_scope, &info, name);
  if (info == nullptr) {
    return std::unexpected(std::string("schema ") + kind + " '" + name + "' is not declared");
  }
  return info;
}

}  // namespace

std::expected<void*, std::string> FindDeclaredClassOf(void* type_scope, const char* class_name) {
  return FindDeclared(type_scope, "schema-type-scope.find-declared-class", "class", class_name);
}

std::expected<void*, std::string> FindDeclaredEnumOf(void* type_scope, const char* enum_name) {
  return FindDeclared(type_scope, "schema-type-scope.find-declared-enum", "enum", enum_name);
}

namespace {

// TemplateArgument returns the argument of a one-argument template type
// spelled as the schema spells it, such as CHandle< CBaseEntity >, or nothing
// when type is not that template.
std::optional<std::string_view> TemplateArgument(std::string_view type, std::string_view name) {
  if (!type.starts_with(name) || !type.substr(name.size()).starts_with("< ") ||
      !type.ends_with(" >")) {
    return std::nullopt;
  }
  return type.substr(name.size() + 2, type.size() - name.size() - 4);
}

// Stored is what one value of a type holds and the bytes it spans. A size of
// zero is a width the schema does not give.
struct Stored {
  SchemaStorage storage = SchemaStorage::kOpaque;
  size_t size = 0;
};

// NamedStorageOf classifies a builtin or engine type by its name, or answers
// nothing for a name it does not know. A fixed array reads as its first
// element and has no width of its own, since no one value spans it. A Color,
// four bytes of red, green, blue and alpha, reads as a uint32.
std::optional<Stored> NamedStorageOf(std::string_view type) {
  static constexpr std::array<std::pair<std::string_view, size_t>, 14> kNumbers{{
      {"bool", 1},
      {"int8", 1},
      {"int16", 2},
      {"int32", 4},
      {"int64", 8},
      {"uint8", 1},
      {"uint16", 2},
      {"uint32", 4},
      {"uint64", 8},
      {"float32", 4},
      {"float64", 8},
      {"CEntityHandle", 4},
      {"CUtlStringToken", 4},
      {"Color", 4},
  }};
  const auto number =
      std::ranges::find(kNumbers, type, &std::pair<std::string_view, size_t>::first);
  if (number != kNumbers.end()) {
    return Stored{SchemaStorage::kNumber, number->second};
  }
  if (TemplateArgument(type, "CHandle")) {
    return Stored{SchemaStorage::kNumber, 4};
  }
  if (type == "Vector" || type == "VectorWS" || type == "QAngle") {
    return Stored{SchemaStorage::kVector, 12};
  }
  if (type == "CUtlString" || type == "CUtlSymbolLarge") {
    return Stored{SchemaStorage::kText, 8};
  }
  if (type.ends_with(']')) {
    auto first = NamedStorageOf(type.substr(0, type.rfind('[')));
    if (first) {
      first->size = 0;
    }
    return first;
  }
  return std::nullopt;
}

// IsBoxed reports whether a class is a boxed number, such as GameTime_t: one
// field the schema marks MIsBoxedFloatType or MIsBoxedIntegerType.
bool IsBoxed(const schema::ClassInfo& info) {
  if (info.field_count != 1) {
    return false;
  }
  for (int32_t i = 0; i < info.metadata_count; ++i) {
    const char* name = info.metadata[i].name;
    if (name != nullptr && std::string_view(name).starts_with("MIsBoxed")) {
      return true;
    }
  }
  return false;
}

// BoxedStorageOf classifies a declared class: a boxed number reads as its
// number, any other class is opaque. The box has a width only when the class
// is exactly as large as the number it wraps.
Stored BoxedStorageOf(const schema::ClassInfo& info) {
  const auto* type = info.fields == nullptr ? nullptr : info.fields->type;
  if (!IsBoxed(info) || type == nullptr || type->name == nullptr) {
    return {};
  }
  auto boxed = NamedStorageOf(type->name).value_or(Stored{});
  if (info.size <= 0 || static_cast<size_t>(info.size) != boxed.size) {
    boxed.size = 0;
  }
  return boxed;
}

// DeclaredStorageOf classifies a type that declares an enum or a class from
// the declaration its record holds. A declaration that does not point back at
// itself under the type's name is a record of another shape, and opaque.
SchemaStorage DeclaredStorageOf(const schema::Type* type) {
  // Find the declaration of a declared class or enum.
  const auto* declared = reinterpret_cast<const schema::DeclaredType*>(type);
  const auto category = declared->category;
  if (category != schema::TypeCategory::kDeclaredClass &&
      category != schema::TypeCategory::kDeclaredEnum) {
    return SchemaStorage::kOpaque;
  }
  const auto* info = static_cast<const schema::ClassInfo*>(declared->declaration);
  if (info == nullptr || info->self != info || info->name == nullptr ||
      std::strcmp(info->name, type->name) != 0) {
    return SchemaStorage::kOpaque;
  }

  // An enum is a number; its record shares the class record's self and name.
  if (category == schema::TypeCategory::kDeclaredEnum) {
    return SchemaStorage::kNumber;
  }
  return BoxedStorageOf(*info).storage;
}

// ElementStorageOf classifies a list's element type, which its list's record
// names but does not declare, by name and then in the module's type scope. A
// type the scope does not declare is opaque. The element's size is the list
// buffer's stride: a named type's own width, a boxed class's, or the storage
// size an enum declares.
Stored ElementStorageOf(void* schema_system, const char* module_name, std::string_view element) {
  if (auto named = NamedStorageOf(element)) {
    return *named;
  }
  if (element.empty() || element.find_first_of("<>*[]: ") != std::string_view::npos) {
    return {};
  }
  auto scope = FindTypeScopeOf(schema_system, module_name);
  if (!scope) {
    return {};
  }
  const std::string name(element);
  if (auto info = FindDeclaredClassOf(*scope, name.c_str())) {
    return BoxedStorageOf(*static_cast<const schema::ClassInfo*>(*info));
  }
  if (auto info = FindDeclaredEnumOf(*scope, name.c_str())) {
    return Stored{SchemaStorage::kNumber, static_cast<const schema::EnumInfo*>(*info)->size};
  }
  return {};
}

// Classify fills field's storage from its schema type.
void Classify(void* schema_system, const char* module_name, const schema::Type* type,
              SchemaField& field) {
  if (type == nullptr || type->name == nullptr) {
    return;
  }
  field.type = type->name;
  for (const auto list : {"CUtlVector", "CNetworkUtlVectorBase"}) {
    if (auto element = TemplateArgument(type->name, list)) {
      const auto stored = ElementStorageOf(schema_system, module_name, *element);
      field.list = true;
      field.storage = stored.storage;
      field.element_size = stored.size;
      return;
    }
  }
  auto named = NamedStorageOf(type->name);
  field.storage = named ? named->storage : DeclaredStorageOf(type);
}

}  // namespace

std::expected<SchemaField, std::string> SchemaFieldOf(void* schema_system, const char* module_name,
                                                      const char* class_name,
                                                      const char* field_name) {
  // Find the class that holds the path's first field.
  auto info = SchemaClassInfoOf(schema_system, module_name, class_name);
  if (!info) {
    return std::unexpected(info.error());
  }

  // A dotted path walks embedded structures: each segment is a field of the
  // class the previous segment holds, and the offsets add up. The last
  // segment's storage stays inside its own structure.
  std::string_view path = field_name;
  size_t base = 0;
  bool networked = true;
  for (;;) {
    // Find the segment's field; the last one ends the walk.
    const auto dot = path.find('.');
    const std::string segment(path.substr(0, dot));
    const schema::Type* type = nullptr;
    auto field = FieldInClassInfo(*info, segment.c_str(), &type);
    if (!field) {
      return std::unexpected(field.error());
    }
    networked = networked && field->networked;
    if (dot == std::string_view::npos) {
      SchemaField found{base + field->offset, field->size, networked};
      Classify(schema_system, module_name, type, found);
      return found;
    }

    // Step into the structure the segment holds.
    if (type == nullptr || type->name == nullptr) {
      return std::unexpected("schema field '" + segment + "' has no type");
    }
    info = SchemaClassInfoOf(schema_system, module_name, type->name);
    if (!info) {
      return std::unexpected("schema field '" + segment +
                             "' does not hold a structure: " + info.error());
    }
    base += field->offset;
    path.remove_prefix(dot + 1);
  }
}

std::expected<void, std::string> ResolveSchemaOffsets(void* schema_system, const char* module_name,
                                                      std::span<const SchemaOffset> fields) {
  for (const auto& wanted : fields) {
    // Find the field; a missing or short one names itself in the error.
    const auto name = std::string(wanted.class_name) + "." + wanted.field_name;
    auto field = SchemaFieldOf(schema_system, module_name, wanted.class_name, wanted.field_name);
    if (!field) {
      return std::unexpected(name + ": " + field.error());
    }
    if (field->size < wanted.minimum_size) {
      return std::unexpected(name + " storage span is too small");
    }
    *wanted.offset = field->offset;
  }
  return {};
}

size_t ResolveOptionalSchemaOffsets(void* schema_system, const char* module_name,
                                    std::span<const OptionalSchemaOffset> fields) {
  size_t filled = 0;
  for (const auto& wanted : fields) {
    auto field = SchemaFieldOf(schema_system, module_name, wanted.class_name, wanted.field_name);
    if (field && field->size >= wanted.minimum_size) {
      *wanted.offset = field->offset;
      ++filled;
    }
  }
  return filled;
}

std::expected<size_t, std::string> SchemaClassSizeOf(void* schema_system, const char* module_name,
                                                     const char* class_name) {
  auto info = SchemaClassInfoOf(schema_system, module_name, class_name);
  if (!info) {
    return std::unexpected(info.error());
  }
  if ((*info)->size <= 0) {
    return std::unexpected("schema class allocation size is invalid");
  }
  return static_cast<size_t>((*info)->size);
}

std::expected<size_t, std::string> SchemaClassAlignmentOf(void* schema_system,
                                                          const char* module_name,
                                                          const char* class_name) {
  auto info = SchemaClassInfoOf(schema_system, module_name, class_name);
  if (!info) {
    return std::unexpected(info.error());
  }
  const size_t alignment = (*info)->alignment;
  if (alignment == 0 || (alignment & (alignment - 1)) != 0) {
    return std::unexpected("schema class alignment is invalid");
  }
  return alignment;
}

std::expected<size_t, std::string> SchemaEnumSizeOf(void* schema_system, const char* module_name,
                                                    const char* enum_name) {
  auto found = SchemaEnumInfoOf(schema_system, module_name, enum_name);
  if (!found) {
    return std::unexpected(found.error());
  }
  if ((*found)->size == 0) {
    return std::unexpected("schema enum storage size is invalid");
  }
  return static_cast<size_t>((*found)->size);
}

std::expected<int64_t, std::string> SchemaEnumValueOf(void* schema_system, const char* module_name,
                                                      const char* enum_name,
                                                      const char* value_name) {
  // Find the enum in the module's scope.
  auto found = SchemaEnumInfoOf(schema_system, module_name, enum_name);
  if (!found) {
    return std::unexpected(found.error());
  }

  // Return the named value.
  for (const auto& enumerator : std::span((*found)->enumerators, (*found)->enumerator_count)) {
    if (std::strcmp(enumerator.name, value_name) == 0) {
      return enumerator.value;
    }
  }
  return std::unexpected("schema enum value '" + std::string(enum_name) + "." + value_name +
                         "' is not declared");
}

}  // namespace modlock::gameinterop
