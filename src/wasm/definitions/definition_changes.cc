#include "wasm/definitions/definition_changes.h"

#include <algorithm>
#include <array>
#include <cstdint>
#include <cstring>
#include <map>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "modlock/gameinterop/entity_abi.h"
#include "wasm/core/entity_rules.h"
#include "wasm/core/text_values.h"
#include "wasm/definitions/definition_paths.h"

namespace modlock::wasm {
namespace {

using wasm::Definition;

// kAbilityData is the class of an ability's data, the only one with a map of
// named properties, and kAbilityProperty the class of a property.
constexpr char kAbilityData[] = "CitadelAbilityVData";
constexpr char kAbilityProperty[] = "CitadelAbilityProperty_t";

// kNotText refuses a text change to a field that holds something else.
constexpr char kNotText[] = "not a text field";

// kNoKey reports a path whose map or list holds no such key.
constexpr char kNoKey[] = "no such map key";

// kBufferStringInlineEmpty is the allocated word of an empty CBufferString.
constexpr uint32_t kBufferStringInlineEmpty = 0xc0000008u;

// kBufferStringAllowHeap marks a CBufferString whose borrowed characters the
// game may replace with a heap allocation without freeing the borrowed pointer.
constexpr uint32_t kBufferStringAllowHeap = 0x80000000u;

// kBufferStringOwned marks the length of a CBufferString that frees its
// characters.
constexpr uint32_t kBufferStringOwned = 0x80000000u;

// A CBufferString's capacity has 30 bits, which every interned text fits.
static_assert(kMaxInternedText < 0x3fffffffu);

// BufferString is the 16-byte CBufferString header that CSoundEventName and
// CPanoramaImageName hold in parsed VData, and that a CResourceNameTyped starts
// with. Purge frees chars only when kBufferStringOwned is set in length, so
// borrowed characters are never freed when a world unloads.
struct BufferString {
  uint32_t length;
  uint32_t allocated;
  const char* chars;
};

static_assert(sizeof(BufferString) == 16);

// MakeBufferString returns a header that borrows text's characters, interned
// for mod.
std::expected<BufferString, std::string> MakeBufferString(std::string_view text,
                                                          std::string_view mod) {
  if (text.empty()) {
    return BufferString{.length = 0, .allocated = kBufferStringInlineEmpty, .chars = nullptr};
  }
  const auto interned = Interned(text, mod);
  if (!interned) {
    return std::unexpected(interned.error());
  }
  const auto length = static_cast<uint32_t>(interned->size());
  return BufferString{.length = length,
                      .allocated = kBufferStringAllowHeap | (length + 1),
                      .chars = interned->data()};
}

// IsTextPointer reports whether a field of type is a pointer to characters,
// and IsBufferString whether it is a CBufferString.
bool IsTextPointer(std::string_view type) {
  return type == "CUtlSymbolLarge" || type == "CGlobalSymbol" || type == "CUtlString";
}

bool IsBufferString(std::string_view type) {
  return type == "CSoundEventName" || type == "CPanoramaImageName";
}

// StartsWithBufferString reports whether a field of type is a CBufferString or
// starts with one, as a resource name does ahead of its inline characters.
bool StartsWithBufferString(std::string_view type) {
  return IsBufferString(type) || type.starts_with("CResourceNameTyped<");
}

// TextPointer returns the characters a field of type points to for value. The
// game frees a CUtlString and compares a CGlobalSymbol by pointer, so each
// takes the game's own memory; an empty CUtlString is null.
std::expected<const char*, std::string> TextPointer(std::string_view type, std::string value,
                                                    const DefinitionText& text) {
  if (type == "CGlobalSymbol") {
    const char* symbol = text.intern_symbol(value.c_str());
    if (symbol == nullptr) {
      return std::unexpected("the game's symbol table is unavailable");
    }
    return symbol;
  }
  if (type == "CUtlString") {
    if (value.empty()) {
      return nullptr;
    }
    auto* owned = static_cast<char*>(text.allocate(value.size() + 1));
    if (owned == nullptr) {
      return std::unexpected("the game's allocator is unavailable");
    }
    std::memcpy(owned, value.c_str(), value.size() + 1);
    return owned;
  }
  const auto interned = Interned(value, text.mod);
  if (!interned) {
    return std::unexpected(interned.error());
  }
  return interned->data();
}

// EntryChange writes one definition's changes into its entry, keeping what it
// overwrites in the undo and gathering the problems it meets.
class EntryChange {
 public:
  // Everything given outlives the change.
  EntryChange(const Definition& change, const DefinitionEntry& entry, void* schema,
              const char* module, DefinitionUndo& undo, const DefinitionText& text)
      : change_(change),
        entry_(entry),
        schema_(schema),
        module_(module),
        paths_(schema, module),
        undo_(undo),
        text_(text) {}

  // Apply writes the properties, numeric fields, copied fields and text fields
  // in turn, and returns the problems.
  std::vector<std::string> Apply() {
    WriteProperties();
    WriteFields();
    CopyFields();
    WriteTextFields();
    return std::move(problems_);
  }

 private:
  // WriteProperties replaces named values in an ability's parsed property map,
  // the cache the game reads property values through. The schema supplies the
  // property record's size, which follows each node's key pointer.
  void WriteProperties() {
    // Only an ability has the property map.
    std::map<std::string, float> values(change_.properties().begin(), change_.properties().end());
    if (values.empty()) {
      return;
    }
    if (!paths_.IsA(entry_.type, kAbilityData)) {
      problems_.emplace_back("only an ability has properties");
      return;
    }

    // Find the property map and the property layout.
    auto properties =
        gameinterop::SchemaFieldOf(schema_, module_, kAbilityData, "m_mapAbilityProperties");
    auto size = gameinterop::SchemaClassSizeOf(schema_, module_, kAbilityProperty);
    auto cache =
        gameinterop::SchemaFieldOf(schema_, module_, kAbilityProperty, "m_strStreetBrawlValue");
    if (!properties || !size || !cache) {
      problems_.emplace_back("ability properties are unavailable");
      return;
    }

    // Set each requested property that the map holds. The parsed cache follows
    // the value string's pointer: the value and its street brawl variant.
    const bool valid = ForEachMapNode(
        entry_.data + properties->offset, sizeof(char*) + *size, [&](unsigned char* element) {
          const char* key = nullptr;
          std::memcpy(&key, element, sizeof(key));
          auto found = key ? values.find(key) : values.end();
          if (found == values.end()) {
            return;
          }
          const std::array<float, 2> parsed{found->second, found->second};
          auto* storage = element + sizeof(key) + cache->offset + sizeof(void*);
          undo_.Save(storage, sizeof(parsed), false);
          std::memcpy(storage, parsed.data(), sizeof(parsed));
          values.erase(found);
        });
    if (!valid) {
      problems_.emplace_back("ability property map is invalid");
      return;
    }

    // Report the properties the map lacks.
    for (const auto& [name, value] : values) {
      problems_.push_back("no ability property " + name);
    }
  }

  // WriteFields writes each numeric field, the same number into every float a
  // range or a level float holds.
  void WriteFields() {
    for (const auto& [path, value] : change_.fields()) {
      const auto place = paths_.Resolve(entry_.type, path);
      if (!place) {
        problems_.push_back(path + ": " + place.error());
        continue;
      }
      if (place->floats == 0) {
        problems_.push_back(path + ": not a float");
        continue;
      }
      auto* storage = place->Locate(entry_.data);
      if (!storage) {
        problems_.push_back(path + ": " + kNoKey);
        continue;
      }
      const std::vector<float> values(place->floats, value);
      Write(storage, values.data(), values.size() * sizeof(value));
    }
  }

  // CopyFields copies each field from another field of its type.
  void CopyFields() {
    for (const auto& [target, source] : change_.copy_fields()) {
      const auto to = paths_.Resolve(entry_.type, target);
      const auto from = paths_.Resolve(entry_.type, source);
      const bool alike = to && from && to->Alike(*from);
      auto* to_storage = alike ? to->Locate(entry_.data) : nullptr;
      auto* from_storage = alike ? from->Locate(entry_.data) : nullptr;
      if (!to_storage || !from_storage) {
        problems_.push_back(target + ": cannot copy " + source);
        continue;
      }
      if (auto copied = CopyField(*to, to_storage, from_storage); !copied) {
        problems_.push_back(target + ": cannot copy " + source + ": " + copied.error());
      }
    }
  }

  // CopyField copies the field at source over the one at place, which is at
  // storage, so that the game frees each allocation once.
  std::expected<void, std::string> CopyField(const DefinitionPlace& place, unsigned char* storage,
                                             const unsigned char* source) {
    // A CUtlString frees its characters, so the copy gets its own.
    if (place.type == "CUtlString") {
      const char* chars = nullptr;
      std::memcpy(&chars, source, sizeof(chars));
      const auto copy = TextPointer(place.type, chars != nullptr ? chars : "", text_);
      if (!copy) {
        return std::unexpected(copy.error());
      }
      Write(storage, &*copy, sizeof(*copy));
      return {};
    }

    // A buffer string borrows the characters of the field it copies, which is
    // in the same entry and lasts as long.
    if (StartsWithBufferString(place.type) && place.size >= sizeof(BufferString)) {
      std::vector<unsigned char> copy(source, source + place.size);
      uint32_t length = 0;
      std::memcpy(&length, copy.data(), sizeof(length));
      length &= ~kBufferStringOwned;
      std::memcpy(copy.data(), &length, sizeof(length));
      Write(storage, copy.data(), copy.size());
      return {};
    }

    // Nothing here can duplicate a container or a class that holds one.
    if (paths_.OwnsMemory(place.type)) {
      return std::unexpected(std::string(place.type) + " owns memory");
    }
    Write(storage, source, place.size);
    return {};
  }

  // WriteTextFields writes each text, symbol, sound event, Panorama image or
  // resource name field.
  void WriteTextFields() {
    for (const auto& [path, value] : change_.text_fields()) {
      const auto place = paths_.Resolve(entry_.type, path);
      if (!place) {
        problems_.push_back(path + ": " + place.error());
        continue;
      }
      if (auto written = WriteText(*place, value); !written) {
        problems_.push_back(path + ": " + written.error());
      }
    }
  }

  // WriteText writes value into the field at place.
  std::expected<void, std::string> WriteText(const DefinitionPlace& place, std::string_view value) {
    // Refuse console and script fields.
    if (place.type.empty()) {
      return std::unexpected(kNotText);
    }
    if (auto refused = RefuseField(place.leaf); !refused.empty()) {
      return std::unexpected(std::move(refused));
    }
    auto* storage = place.Locate(entry_.data);
    if (storage == nullptr) {
      return std::unexpected(kNoKey);
    }
    std::string expanded = WithAddon(std::string(value), text_.addon);

    // Write the pointer or the header the field's type holds. A header that
    // points to characters leaves a resource name's inline ones unread.
    if (IsTextPointer(place.type) && place.size >= sizeof(const char*)) {
      const auto chars = TextPointer(place.type, std::move(expanded), text_);
      if (!chars) {
        return std::unexpected(chars.error());
      }
      Write(storage, &*chars, sizeof(*chars));
      return {};
    }
    if (StartsWithBufferString(place.type) && place.size >= sizeof(BufferString)) {
      const auto header = MakeBufferString(expanded, text_.mod);
      if (!header) {
        return std::unexpected(header.error());
      }
      Write(storage, &*header, sizeof(*header));
      return {};
    }
    return std::unexpected(kNotText);
  }

  // Write stores size bytes of value, which may overlap storage, and keeps
  // what they replace.
  void Write(unsigned char* storage, const void* value, size_t size) {
    // Hero data belongs to the current world.
    undo_.Save(storage, size, change_.file() == Definition::FILE_HEROES);
    std::memmove(storage, value, size);
  }

  const Definition& change_;
  const DefinitionEntry& entry_;
  void* schema_;
  const char* module_;
  DefinitionSchema paths_;
  DefinitionUndo& undo_;
  const DefinitionText& text_;
  std::vector<std::string> problems_;
};

}  // namespace

void DefinitionUndo::Save(unsigned char* storage, size_t size, bool world) {
  if (std::ranges::any_of(saved_, [&](const Saved& saved) { return saved.storage == storage; })) {
    return;
  }
  saved_.push_back(Saved{.storage = storage, .value = {storage, storage + size}, .world = world});
}

void DefinitionUndo::Restore() {
  // Write back newest first, so a place saved twice through overlapping
  // changes ends at its oldest value.
  for (auto saved = saved_.rbegin(); saved != saved_.rend(); ++saved) {
    std::memcpy(saved->storage, saved->value.data(), saved->value.size());
  }
  saved_.clear();
}

void DefinitionUndo::ForgetWorld() {
  std::erase_if(saved_, [](const Saved& saved) { return saved.world; });
}

std::vector<std::string> ChangeDefinition(const Definition& change, const DefinitionEntry& entry,
                                          void* schema, const char* module_name,
                                          DefinitionUndo& undo, const DefinitionText& text) {
  return EntryChange(change, entry, schema, module_name, undo, text).Apply();
}

std::expected<std::vector<std::string>, std::string> ChangeDefinitions(
    const gameinterop::ModuleImage& module, void* schema, const char* module_name,
    const google::protobuf::RepeatedPtrField<Definition>& definitions, DefinitionUndo& undo,
    const DefinitionText& text) {
  // Find every entry first, so a module still loading its data takes no
  // partial change. An entry the module can never find is reported and
  // skipped.
  DefinitionEntries entries(module, schema, module_name);
  std::vector<DefinitionEntry> found;
  std::vector<std::string> problems;
  for (const auto& change : definitions) {
    auto definition = entries.Find(change);
    if (!definition && definition.error().later) {
      return std::unexpected(change.entry() + ": " + definition.error().error);
    }
    if (!definition) {
      problems.push_back(change.entry() + ": " + definition.error().error);
    }
    found.push_back(definition ? std::move(*definition) : DefinitionEntry{});
  }

  // Change each entry, naming it in its problems.
  for (int index = 0; index < definitions.size(); ++index) {
    if (!found[index].data) {
      continue;
    }
    for (auto& problem :
         ChangeDefinition(definitions[index], found[index], schema, module_name, undo, text)) {
      problems.push_back(definitions[index].entry() + ": " + problem);
    }
  }
  return problems;
}

}  // namespace modlock::wasm
