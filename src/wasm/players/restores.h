#pragma once

#include <cstdint>
#include <optional>
#include <string>
#include <vector>

#include "src/wasm/npcs/npcs.pb.h"
#include "src/wasm/players/players.pb.h"
#include "try.h"
#include "wasm/combat/modifier_holds.h"
#include "wasm/core/lifetime.h"
#include "wasm/core/module.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/hero_restore.h"
#include "wasm/players/heroes.h"
#include "wasm/players/roster.h"
#include "wasm/world/npc_restore.h"
#include "wasm/world/world.h"

namespace modlock::wasm {

class GameServices;

// Restores gives heroes and units the state a mod saved for them, over
// several frames each, and reports each restore once it ends.
class Restores final : public Module, public RestoresCalls {
 public:
  // Restored is the result of one player's hero restore; an empty error
  // means the target held.
  struct Restored {
    int32_t slot = 0;
    std::string error;
  };

  // services, players, world, modifiers and heroes outlive the restores.
  Restores(GameServices& services, Roster& players, World& world, ModifierHolds& modifiers,
           Heroes& heroes);

  Restores(const Restores&) = delete;
  Restores& operator=(const Restores&) = delete;

  Result<> RestoreHero(const players::RestoreHeroRequest& request) override;
  Result<> RestoreNpcs(const npcs::RestoreNpcsRequest& request) override;

  // TakeRestored returns the hero restores that ended since the last call.
  std::vector<Restored> TakeRestored() {
    return restored_.Take().value_or(std::vector<Restored>{});
  }

  // TakeNpcsRestored returns the result of the unit restore that ended since
  // the last call: an empty string when the units hold their targets.
  std::optional<std::string> TakeNpcsRestored() { return npcs_restored_.Take(); }

  // Frame advances every hero restore and the unit restore by one frame and
  // queues the ones that ended.
  void Frame() override;

 private:
  // Apply performs one stage of a hero restore's writes.
  bool Apply(const HeroRestore::Sample& sample, const RestoreTarget& target,
             HeroRestore::Stage stage);

  GameServices& services_;
  Roster& players_;
  World& world_;
  ModifierHolds& modifiers_;
  Heroes& heroes_;
  // running_ are the running hero restores, ticked once per frame; restored_
  // queues the ones that ended for the mod, which still hears of them after
  // the world ends.
  PerSlot<HeroRestore, SlotLife{.leave = kDrop, .world_ending = kDrop, .clear = kDrop}> running_{
      *this};
  uint64_t frames_ = 0;
  Single<std::vector<Restored>, WorldLife{.world_ending = kKeep, .clear = kDrop}> restored_{*this};
  // npc_restore_ is the running unit restore; npcs_restored_ is the result
  // of the last one that ended, until the mod receives it.
  Single<NpcRestore, WorldLife{.world_ending = kDrop, .clear = kDrop}> npc_restore_{*this};
  Single<std::string, WorldLife{.world_ending = kKeep, .clear = kDrop}> npcs_restored_{*this};
};

}  // namespace modlock::wasm
