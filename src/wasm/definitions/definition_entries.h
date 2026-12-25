#pragma once

#include <expected>
#include <optional>
#include <string>

#include "modlock/gameinterop/ability_definitions.h"
#include "modlock/gameinterop/bot_difficulty_definitions.h"
#include "modlock/gameinterop/game_symbols.h"
#include "modlock/gameinterop/hero_definitions.h"
#include "src/wasm/manifest.pb.h"

namespace modlock::wasm {

// DefinitionEntry is one entry's parsed data and the schema class that data
// is, such as CitadelHeroData_t or CCitadelPlayerBotNPCBrainVData. The class
// bounds every change: a field path starts at it, so a change reaches only
// storage the data really has.
struct DefinitionEntry {
  unsigned char* data = nullptr;
  std::string type;
};

// DefinitionEntries finds each definition file's entries in one game module.
class DefinitionEntries {
 public:
  // Missing is why an entry was not found: later while its data is still
  // loading, or never when the module has no lookup for its file.
  struct Missing {
    std::string error;
    bool later;
  };

  // module, schema and module_name outlive the entries.
  DefinitionEntries(const gameinterop::ModuleImage& module, void* schema, const char* module_name)
      : module_(module), schema_(schema), module_name_(module_name) {}

  // Find returns the parsed data and the class of the entry change names. A
  // hero and a bot difficulty have one class each; an ability, modifier or
  // unit entry names its own.
  std::expected<DefinitionEntry, Missing> Find(const wasm::Definition& change);

 private:
  using Subclasses = std::optional<std::expected<gameinterop::AbilityDefinitions, std::string>>;

  std::expected<DefinitionEntry, Missing> FindHero(const std::string& entry);
  std::expected<DefinitionEntry, Missing> FindBotDifficulty(const std::string& entry);

  // FindSubclass returns a subclass entry of one scope. The entry's class is
  // the one its type information names, since a scope holds many classes; an
  // entry that names none takes no change.
  std::expected<DefinitionEntry, Missing> FindSubclass(Subclasses& subclasses,
                                                       gameinterop::AbilityDefinitions::Scope scope,
                                                       const std::string& entry);

  const gameinterop::ModuleImage& module_;
  void* schema_;
  const char* module_name_;

  // Each lookup is resolved on first use.
  Subclasses abilities_;
  Subclasses units_;
  Subclasses modifiers_;
  std::optional<std::expected<gameinterop::HeroDefinitions, std::string>> heroes_;
  std::optional<std::expected<gameinterop::BotDifficultyDefinitions, std::string>> bots_;
};

}  // namespace modlock::wasm
