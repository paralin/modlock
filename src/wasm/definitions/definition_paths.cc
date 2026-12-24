//go:build deps_only

#include "wasm/definitions/definition_paths.h"

#include <algorithm>
#include <span>
#include <utility>

#include "gameinterop/schema_layout.h"
#include "gameinterop/utl_vector.h"
#include "modlock/gameinterop/entity_abi.h"

namespace modlock::wasm {
namespace {

// kLevelFloats is how many floats a level float holds.
constexpr size_t kLevelFloats = 4;

// kRangeFloats is how many floats a range holds.
constexpr size_t kRangeFloats = 2;

// kMaxScriptValues bounds a modifier's script value list.
constexpr int32_t kMaxScriptValues = 256;

// kScriptValue is the class of an entry of a modifier's script value list, and
// kScriptValueList the type of the list.
constexpr char kScriptValue[] = "ModifierScriptValue_t";
constexpr std::string_view kScriptValueList = "CUtlVector< ModifierScriptValue_t >";

// IsSymbol reports whether a type is a pointer to characters, the key type of
// a map keyed by name, such as m_mapWeaponInfos.
bool IsSymbol(std::string_view type) {
  return type == "CGlobalSymbol" || type == "CUtlSymbolLarge" || type == "CUtlString";
}

// IsOwner reports whether a type the schema does not lay out frees memory it
// points to: a buffer string, a curve, a counted reference, and every CUtl type
// but the symbols and tokens, which the game keeps for good.
bool IsOwner(std::string_view type) {
  if (type.starts_with("CUtlSymbol") || type == "CUtlStringToken") {
    return false;
  }
  constexpr auto kOwners = std::to_array<std::string_view>(
      {"CUtl", "CNetworkUtl", "CBufferString", "CSoundEventName", "CPanoramaImageName",
       "CResourceNameTyped<", "CPiecewiseCurve", "CStrongHandle", "CSmartPtr", "KeyValues3"});
  return std::ranges::any_of(kOwners,
                             [&](std::string_view owner) { return type.starts_with(owner); });
}

// AlignUp rounds offset up to a power-of-two alignment.
size_t AlignUp(size_t offset, size_t alignment) {
  return (offset + alignment - 1) & ~(alignment - 1);
}

// FloatCount returns how many floats storage of a scalar, range or level-float
// type holds, or zero when a float change cannot write it.
size_t FloatCount(std::string_view type, size_t size) {
  if (type == "CModifierLevelFloat" || type == "CSkillFloat" || type == "float32[4]") {
    return size >= kLevelFloats * sizeof(float) ? kLevelFloats : 0;
  }
  if (type == "CRangeFloat" || type == "float32[2]") {
    return size >= kRangeFloats * sizeof(float) ? kRangeFloats : 0;
  }
  if (type == "float32") {
    return size >= sizeof(float) ? 1 : 0;
  }
  return type.empty() && size == sizeof(float) ? 1 : 0;
}

// MapTypes returns the key and value types of map_type, a
// CUtlOrderedMap< K, V > or CUtlMap< K, V >, or nullopt for another type.
std::optional<std::pair<std::string_view, std::string_view>> MapTypes(std::string_view map_type) {
  constexpr std::string_view kClose = " >";
  constexpr std::string_view kComma = ", ";
  for (const std::string_view open : {"CUtlOrderedMap< ", "CUtlMap< "}) {
    if (!map_type.starts_with(open) || !map_type.ends_with(kClose)) {
      continue;
    }
    const auto types = map_type.substr(open.size(), map_type.size() - open.size() - kClose.size());
    if (const auto comma = types.find(kComma); comma != std::string_view::npos) {
      return std::pair(types.substr(0, comma), types.substr(comma + kComma.size()));
    }
  }
  return std::nullopt;
}

}  // namespace

bool DefinitionPlace::Key::Matches(const unsigned char* storage) const {
  if (!text) {
    return std::memcmp(storage, bytes.data(), size) == 0;
  }
  const char* chars = nullptr;
  std::memcpy(&chars, storage, sizeof(chars));
  return chars != nullptr && *text == chars;
}

unsigned char* DefinitionPlace::Locate(unsigned char* definition) const {
  // Enter each map's selected value.
  unsigned char* base = definition;
  for (const auto& map : maps) {
    unsigned char* found = nullptr;
    ForEachMapNode(base + map.offset, map.element_size, [&](unsigned char* element) {
      if (!found && map.key.Matches(element)) {
        found = element + map.value_offset;
      }
    });
    if (!found) {
      return nullptr;
    }
    base = found;
  }
  if (!script_value) {
    return base + offset;
  }

  // A modifier script value sits in a CUtlVector of ModifierScriptValue_t.
  const auto list = gameinterop::ReadUtlVector<unsigned char>(base + offset, kMaxScriptValues);
  if (!list) {
    return nullptr;
  }
  for (int32_t i = 0; i < list->count; ++i) {
    auto* element = list->data + static_cast<size_t>(i) * script_value->stride;
    if (script_value->key.Matches(element + script_value->key_offset)) {
      return element + script_value->value_offset;
    }
  }
  return nullptr;
}

bool DefinitionPlace::Alike(const DefinitionPlace& other) const {
  return size == other.size && size != 0 && type == other.type &&
         (!type.empty() || (script_value && other.script_value));
}

// Step is one step of a path: a class, its field, and the key that selects a
// value in a field that is a map or a script value list.
struct DefinitionSchema::Step {
  std::string type;
  std::string name;
  std::optional<std::string_view> key;

  // Take reads the first step off path.
  static std::expected<Step, std::string> Take(std::string_view& path) {
    // Split off the step.
    const auto slash = path.find('/');
    auto text = path.substr(0, slash);
    path = slash == std::string_view::npos ? std::string_view{} : path.substr(slash + 1);

    // Split off its key.
    Step step;
    if (text.ends_with(']')) {
      const auto open = text.rfind('[');
      if (open == std::string_view::npos) {
        return std::unexpected("a map key lacks its [");
      }
      step.key = text.substr(open + 1, text.size() - open - 2);
      text = text.substr(0, open);
    }

    // The rest is Class.field.
    const auto dot = text.find('.');
    if (dot == std::string_view::npos) {
      return std::unexpected("field path step lacks a class");
    }
    step.type = text.substr(0, dot);
    step.name = text.substr(dot + 1);
    return step;
  }
};

// Layout is a schema type's storage size and alignment.
struct DefinitionSchema::Layout {
  size_t size;
  size_t alignment;
};

bool DefinitionSchema::IsA(std::string_view held, std::string_view named) const {
  if (held.empty()) {
    return false;
  }
  auto scope = gameinterop::FindTypeScopeOf(schema_, module_);
  if (!scope) {
    return false;
  }
  const std::string name(held);
  auto info = gameinterop::FindDeclaredClassOf(*scope, name.c_str());
  return info && gameinterop::SchemaClassDerivesFrom(*info, named);
}

bool DefinitionSchema::OwnsMemory(std::string_view type) const {
  // A script value, which has no type, and a pointer own nothing. An array owns
  // what its elements do.
  if (type.empty() || type.ends_with('*')) {
    return false;
  }
  const std::string name(type.substr(0, type.find('[')));
  if (IsOwner(name)) {
    return true;
  }

  // A declared class owns what its bases and fields do. Another type, such as
  // a number or an enum, owns nothing.
  auto scope = gameinterop::FindTypeScopeOf(schema_, module_);
  if (!scope) {
    return false;
  }
  auto found = gameinterop::FindDeclaredClassOf(*scope, name.c_str());
  if (!found) {
    return false;
  }
  const auto* info = static_cast<const gameinterop::schema::ClassInfo*>(*found);
  const std::span bases(info->bases, info->base_count);
  const std::span fields(info->fields, info->field_count);
  return std::ranges::any_of(bases,
                             [&](const auto& base) { return OwnsMemory(base.info->name); }) ||
         std::ranges::any_of(fields, [&](const auto& field) {
           return field.type != nullptr && field.type->name != nullptr &&
                  OwnsMemory(field.type->name);
         });
}

std::expected<DefinitionPlace, std::string> DefinitionSchema::Resolve(std::string_view root,
                                                                      std::string_view path) const {
  if (path.empty()) {
    return std::unexpected("field path is empty");
  }

  // Each step stands on the data the one before it selected.
  DefinitionPlace place;
  std::string_view held = root;
  while (!path.empty()) {
    const auto step = Step::Take(path);
    if (!step) {
      return std::unexpected(step.error());
    }
    const auto list = EnterField(held, *step, place);
    if (!list) {
      return std::unexpected(list.error());
    }

    // A key selects one entry of a script value list, which ends the path, or
    // one value of a map, the base of the rest of the path.
    if (step->key && *list && place.type == kScriptValueList) {
      if (!path.empty()) {
        return std::unexpected("a script value has no fields");
      }
      if (auto entered = EnterScriptValue(*step->key, place); !entered) {
        return std::unexpected(entered.error());
      }
    } else if (step->key) {
      if (auto entered = EnterMap(*step->key, place); !entered) {
        return std::unexpected(step->name + "[" + std::string(*step->key) +
                               "]: " + entered.error());
      }
    }
    held = place.type;
  }
  return place;
}

std::expected<bool, std::string> DefinitionSchema::EnterField(std::string_view held,
                                                              const Step& step,
                                                              DefinitionPlace& place) const {
  // The step's class must be a class of the data.
  const std::string holder(held);
  if (!IsA(held, step.type)) {
    return std::unexpected(held.empty() ? "the data before " + step.type + " has no class"
                                        : "the data is a " + holder + ", not a " + step.type);
  }
  auto field = gameinterop::SchemaFieldOf(schema_, module_, step.type.c_str(), step.name.c_str());
  if (!field) {
    return std::unexpected(field.error());
  }

  // The field must lie inside the data that holds it.
  auto room = gameinterop::SchemaClassSizeOf(schema_, module_, holder.c_str());
  if (!room || field->offset > *room || field->size > *room - field->offset) {
    return std::unexpected(step.name + " lies outside " + holder);
  }
  place.offset += field->offset;
  place.size = field->size;
  place.type = field->type ? field->type : "";
  place.floats = FloatCount(place.type, place.size);
  const auto last_dot = step.name.rfind('.');
  place.leaf = last_dot == std::string::npos ? step.name : step.name.substr(last_dot + 1);
  return field->list;
}

std::expected<void, std::string> DefinitionSchema::EnterMap(std::string_view key,
                                                            DefinitionPlace& place) const {
  const auto types = MapTypes(place.type);
  if (!types) {
    return std::unexpected("not a map");
  }

  // A node's element is the key, then the value at its own alignment.
  const auto [key_type, value_type] = *types;
  auto selected = KeyOf(key_type, key);
  if (!selected) {
    return std::unexpected(selected.error());
  }
  const auto key_layout = LayoutOf(key_type);
  if (!key_layout) {
    return std::unexpected(key_layout.error());
  }
  const auto value_layout = LayoutOf(value_type);
  if (!value_layout) {
    return std::unexpected(value_layout.error());
  }
  const size_t value_offset = AlignUp(key_layout->size, value_layout->alignment);
  place.maps.push_back({
      .offset = place.offset,
      .key = std::move(*selected),
      .value_offset = value_offset,
      .element_size = AlignUp(value_offset + value_layout->size,
                              std::max(key_layout->alignment, value_layout->alignment)),
      .value_type = value_type,
      .value_size = value_layout->size,
  });

  // The selected value is the new base.
  place.offset = 0;
  place.size = value_layout->size;
  place.type = value_type;
  place.floats = FloatCount(place.type, place.size);
  return {};
}

std::expected<void, std::string> DefinitionSchema::EnterScriptValue(std::string_view key,
                                                                    DefinitionPlace& place) const {
  // Resolve the entry's size, its key and its value.
  constexpr size_t kValueSize = kLevelFloats * sizeof(float);
  auto stride = gameinterop::SchemaClassSizeOf(schema_, module_, kScriptValue);
  if (!stride) {
    return std::unexpected(stride.error());
  }
  auto key_field = gameinterop::SchemaFieldOf(schema_, module_, kScriptValue, "m_eModifierValue");
  if (!key_field) {
    return std::unexpected(key_field.error());
  }
  if (!key_field->type) {
    return std::unexpected("modifier script value key has no type");
  }
  auto selected = KeyOf(key_field->type, key);
  if (!selected) {
    return std::unexpected(selected.error());
  }
  auto value = gameinterop::SchemaFieldOf(schema_, module_, kScriptValue, "m_value");
  if (!value) {
    return std::unexpected(value.error());
  }

  // Both must lie inside the entry.
  if (key_field->size < selected->size || value->size < kValueSize ||
      key_field->offset + selected->size > *stride || value->offset + kValueSize > *stride) {
    return std::unexpected("modifier script value layout is invalid");
  }
  place.script_value = DefinitionPlace::ScriptValue{.stride = *stride,
                                                    .key_offset = key_field->offset,
                                                    .value_offset = value->offset,
                                                    .key = std::move(*selected)};
  place.type = {};
  place.floats = kLevelFloats;
  place.size = kValueSize;
  return {};
}

std::expected<DefinitionPlace::Key, std::string> DefinitionSchema::KeyOf(
    std::string_view key_type, std::string_view text) const {
  // A symbol key is its text.
  if (IsSymbol(key_type)) {
    return DefinitionPlace::Key{.size = sizeof(char*), .text = std::string(text)};
  }

  // An enum key is its value, stored in the enum's size.
  std::string_view value = text;
  if (const auto dot = text.find('.'); dot != std::string_view::npos) {
    if (text.substr(0, dot) != key_type) {
      return std::unexpected("the key is a " + std::string(key_type));
    }
    value = text.substr(dot + 1);
  }
  const std::string type(key_type);
  const std::string name(value);
  auto size = gameinterop::SchemaEnumSizeOf(schema_, module_, type.c_str());
  if (!size) {
    return std::unexpected("cannot key by " + type);
  }
  if (*size != 1 && *size != 2 && *size != 4 && *size != 8) {
    return std::unexpected(type + " has an invalid size");
  }
  auto resolved = gameinterop::SchemaEnumValueOf(schema_, module_, type.c_str(), name.c_str());
  if (!resolved) {
    return std::unexpected(resolved.error());
  }
  DefinitionPlace::Key key{.size = *size};
  std::memcpy(key.bytes.data(), &*resolved, *size);
  return key;
}

std::expected<DefinitionSchema::Layout, std::string> DefinitionSchema::LayoutOf(
    std::string_view type) const {
  static constexpr std::array<std::pair<std::string_view, size_t>, 11> kBuiltins{{
      {"bool", 1},
      {"int8", 1},
      {"uint8", 1},
      {"int16", 2},
      {"uint16", 2},
      {"int32", 4},
      {"uint32", 4},
      {"float32", 4},
      {"int64", 8},
      {"uint64", 8},
      {"float64", 8},
  }};
  for (const auto& [name, size] : kBuiltins) {
    if (type == name) {
      return Layout{size, size};
    }
  }
  if (IsSymbol(type)) {
    return Layout{sizeof(char*), alignof(char*)};
  }
  const std::string name(type);
  if (auto size = gameinterop::SchemaEnumSizeOf(schema_, module_, name.c_str())) {
    return Layout{*size, *size};
  }
  auto size = gameinterop::SchemaClassSizeOf(schema_, module_, name.c_str());
  auto alignment = gameinterop::SchemaClassAlignmentOf(schema_, module_, name.c_str());
  if (!size || !alignment) {
    return std::unexpected("type " + name + " has no known layout");
  }
  return Layout{*size, *alignment};
}

}  // namespace modlock::wasm
