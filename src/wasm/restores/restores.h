#pragma once

#include <cstdint>
#include <expected>
#include <map>
#include <optional>
#include <string>
#include <utility>
#include <vector>

#include "src/wasm/npcs/npcs.pb.h"
#include "src/wasm/players/players.pb.h"
#include "wasm/heroes/heroes.h"
#include "wasm/host_service.gen.h"
#include "wasm/modifiers/modifier_holds.h"
#include "wasm/module.h"
#include "wasm/players/roster.h"
#include "wasm/restores/hero_restore.h"
#include "wasm/restores/npc_restore.h"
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

  std::expected<void, std::string> RestoreHero(const players::RestoreHeroRequest& request) override;
  std::expected<void, std::string> RestoreNpcs(const npcs::RestoreNpcsRequest& request) override;

  // TakeRestored returns the hero restores that ended since the last call.
  std::vector<Restored> TakeRestored() { return std::exchange(restored_, {}); }

  // TakeNpcsRestored returns the result of the unit restore that ended since
  // the last call: an empty string when the units hold their targets.
  std::optional<std::string> TakeNpcsRestored() { return std::exchange(npcs_restored_, {}); }

  // Frame advances every hero restore and the unit restore by one frame and
  // queues the ones that ended.
  void Frame() override;

  // WorldEnding drops the running restores; the results stay for the mod.
  void WorldEnding() override;

  // Leave drops the slot's running hero restore.
  void Leave(int32_t slot) override;

  // Clear drops the running restores and their unread results.
  void Clear() override;

 private:
  // Apply performs one stage of a hero restore's writes.
  bool Apply(const HeroRestore::Sample& sample, const RestoreTarget& target,
             HeroRestore::Stage stage);

  // ApplyBuild writes the level, items, abilities and upgrade bonuses,
  // ApplyVitals the health, and full stamina for a fresh hero, and ApplyPose
  // the position and camera. Each logs why it could not.
  bool ApplyBuild(int32_t slot, const RestoreTarget& target);
  bool ApplyVitals(const HeroRestore::Sample& sample, const RestoreTarget& target);
  bool ApplyPose(const HeroRestore::Sample& sample, const RestoreTarget& target);

  // Refuse logs why one step of a hero restore failed, and returns false.
  bool Refuse(std::string_view step, const std::string& error);

  GameServices& services_;
  Roster& players_;
  World& world_;
  ModifierHolds& modifiers_;
  Heroes& heroes_;
  // running_ are the running hero restores by player slot, ticked once per
  // frame; restored_ queues the ones that ended for the mod.
  std::map<int32_t, HeroRestore> running_;
  uint64_t frames_ = 0;
  std::vector<Restored> restored_;
  // npc_restore_ is the running unit restore; npcs_restored_ is the result
  // of the last one that ended, until the mod receives it.
  std::optional<NpcRestore> npc_restore_;
  std::optional<std::string> npcs_restored_;
};

}  // namespace modlock::wasm
