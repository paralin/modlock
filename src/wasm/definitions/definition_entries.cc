//go:build deps_only

#include "wasm/definitions/definition_entries.h"

#include <utility>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/virtual_slots.h"

namespace modlock::wasm {
namespace {

using Missing = DefinitionEntries::Missing;

// Never returns that an entry can never be found, because of error.
std::unexpected<Missing> Never(std::string error) {
  return std::unexpected(Missing{.error = std::move(error), .later = false});
}

// NotYet returns that an entry may be found later: its data is still loading.
std::unexpected<Missing> NotYet(std::string error) {
  return std::unexpected(Missing{.error = std::move(error), .later = true});
}

}  // namespace

std::expected<DefinitionEntry, Missing> DefinitionEntries::Find(const wasm::Definition& change) {
  using Scope = gameinterop::AbilityDefinitions::Scope;
  switch (change.file()) {
    case Definition::FILE_HEROES:
      return FindHero(change.entry());
    case Definition::FILE_BOT_DIFFICULTY:
      return FindBotDifficulty(change.entry());
    case Definition::FILE_NPC_UNITS:
      return FindSubclass(units_, Scope::kNpcUnits, change.entry());
    case Definition::FILE_MODIFIERS:
      return FindSubclass(modifiers_, Scope::kModifiers, change.entry());
    default:
      return FindSubclass(abilities_, Scope::kAbilities, change.entry());
  }
}

std::expected<DefinitionEntry, Missing> DefinitionEntries::FindHero(const std::string& entry) {
  if (!heroes_) {
    heroes_ = gameinterop::HeroDefinitions::Resolve(module_);
  }
  if (!*heroes_) {
    return Never(heroes_->error());
  }
  auto hero = (*heroes_)->Find(entry);
  if (!hero) {
    return NotYet(hero.error());
  }
  return DefinitionEntry{static_cast<unsigned char*>(hero->native_definition_pointer),
                         "CitadelHeroData_t"};
}

std::expected<DefinitionEntry, Missing> DefinitionEntries::FindBotDifficulty(
    const std::string& entry) {
  if (!bots_) {
    bots_ = gameinterop::BotDifficultyDefinitions::Resolve(module_);
  }
  if (!*bots_) {
    return Never(bots_->error());
  }
  auto difficulty =
      gameinterop::SchemaEnumValueOf(schema_, module_name_, "ECitadelBotDifficulty", entry.c_str());
  if (!difficulty) {
    return Never(difficulty.error());
  }
  auto record = (*bots_)->Find(static_cast<int>(*difficulty));
  if (!record) {
    return NotYet(record.error());
  }
  if (!*record) {
    return Never("the file has no such record");
  }
  return DefinitionEntry{static_cast<unsigned char*>(*record), "CBotDifficultyDefinition"};
}

std::expected<DefinitionEntry, Missing> DefinitionEntries::FindSubclass(
    Subclasses& subclasses, gameinterop::AbilityDefinitions::Scope scope,
    const std::string& entry) {
  if (!subclasses) {
    subclasses = gameinterop::AbilityDefinitions::Resolve(module_, schema_, scope);
  }
  if (!*subclasses) {
    return Never(subclasses->error());
  }
  auto found = (*subclasses)->Find(gameinterop::MakeMemberName(entry).hash);
  if (!found) {
    return NotYet(found.error());
  }
  auto type = gameinterop::ObjectClassName(found->native_definition_pointer);
  if (type.empty()) {
    return Never("the entry's class is unreadable");
  }
  return DefinitionEntry{static_cast<unsigned char*>(found->native_definition_pointer),
                         std::move(type)};
}

}  // namespace modlock::wasm
