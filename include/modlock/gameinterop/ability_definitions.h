#pragma once

#include <cstdint>
#include <expected>
#include <string>

#include "modlock/export.h"
#include "modlock/gameinterop/game_symbols.h"

namespace modlock::gameinterop {

// Resolves subclass IDs through the engine's current subclass registry, in
// one scope: abilities and items by default, modifiers, or NPC units such as
// the bot brain. The mapped server module owns the function and returned
// definition storage; callers discard borrowed definitions on world shutdown.
class MODLOCK_API AbilityDefinitions {
 public:
  using Lookup = void* (*)(int32_t scope, uint32_t subclass_id);

  // Scope names an EntitySubclassScope_t enumerator: the vdata file a
  // subclass comes from. Game updates renumber the enum, so ScopeValue reads
  // each scope's number from the server's schema.
  enum class Scope {
    kModifiers,  // SUBCLASS_SCOPE_MODIFIERS, scripts/modifiers.vdata
    kNpcUnits,   // SUBCLASS_SCOPE_NPC_UNITS, scripts/npc_units.vdata
    kAbilities,  // SUBCLASS_SCOPE_ABILITIES, scripts/abilities.vdata
  };

  // ScopeValue returns scope's EntitySubclassScope_t number from the server
  // schema. A failure, which disables every feature of that scope, is logged
  // once per scope for the life of the process.
  static std::expected<int32_t, std::string> ScopeValue(void* schema, Scope scope);

  // scope is the native number ScopeValue returned.
  AbilityDefinitions(Lookup lookup, int32_t scope) : lookup_(lookup), scope_(scope) {}

  static std::expected<AbilityDefinitions, std::string> Resolve(const ModuleImage& server,
                                                                void* schema,
                                                                Scope scope = Scope::kAbilities);

  struct Definition {
    std::string name;
    bool disabled;
    // native_definition_pointer is borrowed from the mapped engine registry.
    void* native_definition_pointer;

    // IsItem reports whether this is an item rather than a hero ability.
    bool IsItem() const { return name.starts_with("upgrade_"); }
  };

  // Missing, disabled and enabled definitions remain distinct. This lookup
  // grants neither ownership nor permission to claim an item was restored.
  std::expected<Definition, std::string> Find(uint32_t subclass_id) const;

 private:
  Lookup lookup_;
  int32_t scope_;
};

}  // namespace modlock::gameinterop
