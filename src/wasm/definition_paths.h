#pragma once

#include <array>
#include <cstddef>
#include <cstdint>
#include <cstring>
#include <expected>
#include <optional>
#include <string>
#include <string_view>
#include <vector>

namespace modlock::wasm {

// ForEachMapNode calls visit with the key and value of each used node of the
// CUtlMap at map, whose key and value together span element_size bytes. It
// reports false when the map is invalid.
template <typename Visit>
bool ForEachMapNode(unsigned char* map, size_t element_size, Visit visit) {
  // A CUtlMap holds its node count and then its node array. A node is its tree
  // links, of which the first is its left child, then the key and value.
  constexpr size_t kCountOffset = 8;
  constexpr size_t kNodesOffset = 16;
  constexpr size_t kLinksSize = 16;
  constexpr int32_t kMaxNodes = 256;

  // Read the node array.
  int32_t count = 0;
  unsigned char* nodes = nullptr;
  std::memcpy(&count, map + kCountOffset, sizeof(count));
  std::memcpy(&nodes, map + kNodesOffset, sizeof(nodes));
  if (!nodes || count <= 0 || count > kMaxNodes) {
    return false;
  }

  // Visit each used node. A free node's left link names itself.
  for (int32_t i = 0; i < count; ++i) {
    auto* node = nodes + i * (kLinksSize + element_size);
    int32_t left = 0;
    std::memcpy(&left, node, sizeof(left));
    if (left != i) {
      visit(node + kLinksSize);
    }
  }
  return true;
}

// DefinitionPlace is where a field path leads in an entry's data: through each
// map in maps, then offset from the last map's value or the entry's start, or
// one entry of a modifier script value list there.
struct DefinitionPlace {
  // Key is the key a path step selects in a map or script value list: an enum
  // value, matched by its bytes at the key's storage size, or a symbol's text,
  // matched against the characters a node's key points to.
  struct Key {
    std::array<unsigned char, sizeof(int64_t)> bytes{};
    size_t size = 0;
    std::optional<std::string> text;

    // Matches reports whether the key stored at storage is this key.
    bool Matches(const unsigned char* storage) const;
  };

  // Map is one map a path passes through: the map's offset from the current
  // base, the key it selects and its node layout. The selected value,
  // value_type spelled as the schema spells it, is the base of the rest of the
  // path.
  struct Map {
    size_t offset = 0;
    Key key;
    size_t value_offset;
    size_t element_size;
    std::string_view value_type;
    size_t value_size;
  };

  // ScriptValue is the layout of ModifierScriptValue_t and the key a path
  // selects in a modifier's script value list.
  struct ScriptValue {
    size_t stride;
    size_t key_offset;
    size_t value_offset;
    Key key;
  };

  std::vector<Map> maps;
  size_t offset = 0;
  size_t size = 0;
  // floats is how many floats the storage holds, or zero when a float change
  // cannot write it.
  size_t floats = 0;
  std::string_view type;
  // leaf is the last step's field, without the fields that hold it.
  std::string leaf;
  std::optional<ScriptValue> script_value;

  // Locate returns the storage the place names in one entry's data, or null
  // when a map or list on its path holds no such key.
  unsigned char* Locate(unsigned char* definition) const;

  // Alike reports whether other holds the same type as this place, so bytes
  // copied from one mean the same in the other. Two script values are one type.
  bool Alike(const DefinitionPlace& other) const;
};

// DefinitionSchema reads the classes that one game module declares, which lay
// out the data of its definitions.
class DefinitionSchema {
 public:
  // schema is the schema system; module names the module and outlives this.
  DefinitionSchema(void* schema, const char* module) : schema_(schema), module_(module) {}

  // IsA reports whether data of class held is also a named: named is held or
  // one of its ancestors through first bases, whose fields sit at the same
  // offsets in a held. A class the module does not declare is nothing.
  bool IsA(std::string_view held, std::string_view named) const;

  // Resolve resolves a path of Class.field steps separated by slashes, such as
  // CitadelAbilityVData.m_projectileInfo/ProjectileInfo_t.m_flSpeed. A step on
  // a map may end in [key], an enum value such as [EStatsType.EMaxHealth] or
  // the name of a symbol key such as [primary], and the next step reads the
  // selected value. A last step on a modifier's m_vecScriptValues list may end
  // in [EModifierValue.Value].
  //
  // root is the class of the entry's data. Each step's class must be the class
  // of the data the step stands on or one of its ancestors: root, then the type
  // of the field or map value the step before selected. So every offset the
  // path adds is one the data's own class declares, and the place stays inside
  // the entry or the map value that holds it.
  std::expected<DefinitionPlace, std::string> Resolve(std::string_view root,
                                                      std::string_view path) const;

  // OwnsMemory reports whether storage of type, or a part of it, points at
  // memory that the game frees with it, so two copies of its bytes would free
  // one allocation twice. It knows strings, buffer strings, containers and
  // curves by name, and looks inside arrays and the classes the module
  // declares.
  bool OwnsMemory(std::string_view type) const;

 private:
  struct Step;
  struct Layout;

  // EnterField moves place to the field step names in data of class held, and
  // reports whether that field is a list.
  std::expected<bool, std::string> EnterField(std::string_view held, const Step& step,
                                              DefinitionPlace& place) const;

  // EnterMap moves place from a map to the value key selects in it.
  std::expected<void, std::string> EnterMap(std::string_view key, DefinitionPlace& place) const;

  // EnterScriptValue moves place from a script value list to the level float
  // of the entry key selects in it.
  std::expected<void, std::string> EnterScriptValue(std::string_view key,
                                                    DefinitionPlace& place) const;

  // KeyOf resolves the text between a step's brackets for a key of key_type: a
  // symbol's text, or an enum value named Value or key_type.Value.
  std::expected<DefinitionPlace::Key, std::string> KeyOf(std::string_view key_type,
                                                         std::string_view text) const;

  // LayoutOf returns the storage of a map's key or value type: a builtin
  // number, a symbol, an enum or a declared class.
  std::expected<Layout, std::string> LayoutOf(std::string_view type) const;

  void* schema_;
  const char* module_;
};

}  // namespace modlock::wasm
