#pragma once

// Helpers WorldEntities shares across its files.

#include <cstdint>
#include <string_view>

#include "live_memory.h"
#include "modlock/gameinterop/entity_abi.h"

namespace modlock::gameinterop {

// kEveryScope is SUBCLASS_SCOPE_NONE, which looks a game data entry up in
// every scope.
inline constexpr int32_t kEveryScope = -1;

// IsStructure reports whether name is a lane structure: a guardian, a walker,
// a base guardian or a base sentry.
inline bool IsStructure(std::string_view name) {
  return name.starts_with("npc_boss_tier") || name == "npc_barrack_boss" ||
         name == "npc_base_defense_sentry";
}

// IsRestoredNpc reports whether name is an NPC that Restore places: a
// structure, a trooper or a neutral.
inline bool IsRestoredNpc(std::string_view name) {
  return IsStructure(name) || name == "npc_trooper" || name == "npc_trooper_neutral" ||
         name == "npc_super_neutral" || name == "npc_neutral_sinners_sacrifice";
}

// IsPickup reports whether name is an item pickup or an idol.
inline bool IsPickup(std::string_view name) {
  return name == "citadel_item_pickup" || name == "citadel_item_pickup_idol";
}

// IsRoundObjective reports whether name is an objective a round leaves in
// the world: a pickup, a cash-in point or a powerup spawner.
inline bool IsRoundObjective(std::string_view name) {
  return IsPickup(name) || name == "citadel_koth_cashin" || name == "citadel_item_powerup_spawner";
}

}  // namespace modlock::gameinterop
