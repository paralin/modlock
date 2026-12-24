//go:build deps_only

#include "wasm/restores.h"

#include <iostream>
#include <optional>
#include <span>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "modlock/gameinterop/native_memory.h"
#include "wasm/entity_rules.h"
#include "wasm/game.h"
#include "wasm/game_internal.h"

namespace modlock::wasm {

namespace {

// Refuse logs why one step of a hero restore failed, and returns false.
bool Refuse(std::string_view step, const std::string& error) {
  std::cerr << "[modlock] hero restore: " << step << ": " << error << "\n";
  return false;
}

// SlotOf returns an ability or item slot a mod named, or nothing when no slot
// has that number.
std::optional<uint16_t> SlotOf(int32_t slot) {
  if (slot < 0 || slot > UINT16_MAX) {
    return std::nullopt;
  }
  return static_cast<uint16_t>(slot);
}

// ReadTarget reads the state a mod asks a hero to be given.
std::expected<RestoreTarget, std::string> ReadTarget(const players::HeroTarget& source) {
  RestoreTarget target{
      .position = Floats(source.position()),
      .angles = Floats(source.facing()),
      .fresh = source.fresh(),
      .health = source.health(),
      .max_health = source.max_health(),
  };
  if (source.has_level()) {
    target.level = source.level();
  }
  if (!source.upgrade_bonuses().empty()) {
    if (source.upgrade_bonuses_size() != 3) {
      return std::unexpected("upgrade bonuses hold exactly three values");
    }
    target.upgrade_bonuses = {source.upgrade_bonuses(0), source.upgrade_bonuses(1),
                              source.upgrade_bonuses(2)};
  }

  // Read the abilities, and the items when they replace the hero's own.
  for (const auto& ability : source.abilities()) {
    const auto slot = ability.has_slot() ? SlotOf(ability.slot()) : std::nullopt;
    if (!slot) {
      return std::unexpected("each ability needs its slot");
    }
    target.abilities.push_back(
        {.subclass_id = ability.id(), .slot = *slot, .upgrade_info = ability.state()});
  }
  if (source.replace_items()) {
    auto& items = target.items.emplace();
    for (const auto& item : source.items()) {
      const auto slot = item.has_slot() ? SlotOf(item.slot()) : std::nullopt;
      if (item.has_slot() && !slot) {
        return std::unexpected("an item slot is out of range");
      }
      items.push_back({.subclass_id = item.id(), .upgrade_info = item.state(), .slot = slot});
    }
  }
  for (const auto& timer : source.timers()) {
    target.timers.push_back({.subclass_id = timer.id(),
                             .charges = timer.charges(),
                             .cooldown = {timer.cooldown_start(), timer.cooldown_end()},
                             .recharge = {timer.recharge_start(), timer.recharge_end()}});
  }
  return target;
}

}  // namespace

Restores::Restores(GameServices& services, Roster& players, World& world, ModifierHolds& modifiers,
                   Heroes& heroes)
    : services_(services),
      players_(players),
      world_(world),
      modifiers_(modifiers),
      heroes_(heroes) {}

void Restores::WorldEnding() {
  running_.clear();
  npc_restore_.reset();
}

void Restores::Leave(int32_t slot) {
  running_.erase(slot);
}

void Restores::Clear() {
  running_.clear();
  restored_.clear();
  npc_restore_.reset();
  npcs_restored_.reset();
}

std::expected<void, std::string> Restores::RestoreHero(const players::RestoreHeroRequest& request) {
  auto target = ReadTarget(request.target());
  if (!target) {
    return std::unexpected(target.error());
  }

  // Resolve the live pawn and the engine services.
  auto sample = players_.Live(request.player());
  if (!sample) {
    return std::unexpected(sample.error());
  }
  auto definitions = services_.Abilities();
  if (!definitions) {
    return std::unexpected(definitions.error());
  }
  auto server = services_.Server();
  if (!server) {
    return std::unexpected(server.error());
  }
  const auto slots = players_.Observer().SlotNumbers();
  if (!slots) {
    return std::unexpected(slots.error());
  }

  // Bind the restore to the engine and start it.
  const auto* abilities = *definitions;
  const auto* engine = *server;
  HeroRestore::Engine access{
      .apply = [this](const HeroRestore::Sample& pawn, const RestoreTarget& target,
                      HeroRestore::Stage stage) { return Apply(pawn, target, stage); },
      .abilities =
          [this](int32_t slot) { return players_.Observer().CurrentAbilitiesForSlot(slot); },
      .definition = [abilities](uint32_t id) { return abilities->Find(id); },
      .clock = [engine] { return engine->ReadClock(); },
      .set_timers =
          [this](int32_t slot, std::span<const HeroRestore::Ability> timers) {
            return players_.Observer().ApplyAbilityTimers(slot, timers);
          },
      .ready_timers =
          [this](int32_t slot) { return players_.Observer().FreshAbilityTargets(slot); },
      .slots = *slots,
  };
  auto restore = HeroRestore::Create(*sample, std::move(*target), std::move(access));
  if (!restore) {
    return std::unexpected(restore.error());
  }
  running_.insert_or_assign(request.player(), std::move(*restore));
  return {};
}

bool Restores::Apply(const HeroRestore::Sample& sample, const RestoreTarget& target,
                     HeroRestore::Stage stage) {
  switch (stage) {
    case HeroRestore::Stage::kBuild:
      return ApplyBuild(sample.slot, target);
    case HeroRestore::Stage::kPawn:
      return ApplyVitals(sample, target) && ApplyPose(sample, target);
    case HeroRestore::Stage::kPose:
      return ApplyPose(sample, target);
  }
  return false;
}

bool Restores::ApplyBuild(int32_t slot, const RestoreTarget& target) {
  // Restore the level, items and abilities.
  auto& observer = players_.Observer();
  if (target.level && !gameinterop::RestorePawnLevel(observer.PawnForSlot(slot), *target.level)) {
    return false;
  }
  const auto definitions = services_.Abilities();
  if (!definitions) {
    return Refuse("abilities", definitions.error());
  }
  const auto items = services_.Items();
  if (!items) {
    return Refuse("items", items.error());
  }
  if (target.items) {
    if (auto done = observer.ReconcileItems(slot, *target.items, **definitions, **items); !done) {
      return Refuse("items", done.error());
    }
  }
  if (!target.abilities.empty()) {
    const auto create = services_.CreateAbility();
    if (!create) {
      return Refuse("abilities", create.error());
    }
    if (auto done = observer.ReconcileAbilities(slot, target.abilities, **definitions, *create,
                                                (*items)->set_bits);
        !done) {
      return Refuse("abilities", done.error());
    }
  }

  // Item and ability calls can replace the pawn, so it must still be whole.
  if (!observer.CurrentAbilitiesForSlot(slot)) {
    return false;
  }

  // The game raises a level its souls pass and never lowers one, so the
  // restored level holds only with souls inside its band. A hero whose
  // thresholds cannot be read keeps the level written; the settle reports it.
  if (target.level) {
    if (auto held = heroes_.HoldLevelSouls(slot, *target.level); !held) {
      Refuse("level souls", held.error());
    }
  }
  if (!target.fresh && target.upgrade_bonuses) {
    if (auto done = gameinterop::RestorePawnUpgradeBonuses(observer.PawnForSlot(slot),
                                                           *target.upgrade_bonuses);
        !done) {
      return Refuse("upgrade bonuses", done.error());
    }
  }
  return true;
}

bool Restores::ApplyVitals(const HeroRestore::Sample& sample, const RestoreTarget& target) {
  // An exact target has its own health.
  auto& observer = players_.Observer();
  const auto slot = sample.slot;
  if (!target.fresh) {
    return gameinterop::RestorePawnHealth(observer.PawnForSlot(slot), target.health,
                                          target.max_health);
  }

  // A fresh hero starts with full stamina once its health is live.
  if (!sample.effective_max_health || *sample.effective_max_health <= 0) {
    return false;
  }
  const auto server = services_.Server();
  if (!server) {
    return Refuse("stamina", server.error());
  }
  const auto clock = (*server)->ReadClock();
  if (!clock) {
    return Refuse("stamina", clock.error());
  }
  if (auto done = observer.SetPracticeStamina(slot, clock->current_time); !done) {
    return Refuse("stamina", done.error());
  }
  return gameinterop::RestorePawnHealth(observer.PawnForSlot(slot), *sample.effective_max_health,
                                        sample.max_health);
}

bool Restores::ApplyPose(const HeroRestore::Sample& sample, const RestoreTarget& target) {
  // A bot has no camera to turn; its hero faces the angles and its AI aims.
  const auto teleport = services_.Teleport();
  if (!teleport) {
    return Refuse("pose", teleport.error());
  }
  void* pawn = players_.Observer().PawnForSlot(sample.slot);
  if (pawn == nullptr) {
    return false;
  }
  if (sample.is_bot) {
    gameinterop::TeleportEntity(pawn, target.position, target.angles, {});
  } else {
    (*teleport)(nullptr, pawn, target.position.data(), target.angles.data());
  }

  // A teleport recomputes the hero's modifier states, dropping held ones.
  modifiers_.Apply();
  return true;
}

void Restores::Frame() {
  if (npc_restore_) {
    if (auto result = npc_restore_->Tick()) {
      npcs_restored_ = *result ? std::string() : result->error();
      npc_restore_.reset();
    }
  }
  if (running_.empty()) {
    return;
  }
  ++frames_;
  for (auto it = running_.begin(); it != running_.end();) {
    auto result = it->second.Tick(players_.Observer().Observe(it->first), frames_);
    if (!result) {
      ++it;
      continue;
    }
    if (restored_.size() < kMaxChanges) {
      restored_.push_back({it->first, *result ? std::string() : result->error()});
    }
    it = running_.erase(it);
  }
}

std::expected<void, std::string> Restores::RestoreNpcs(const npcs::RestoreNpcsRequest& request) {
  // Describe each NPC to restore, refusing a class that runs console lines.
  std::vector<NpcRestore::Target> targets;
  for (const auto& npc : request.npcs()) {
    if (auto refused = RefuseEntityClass(npc.class_name()); !refused.empty()) {
      return std::unexpected(std::move(refused));
    }
    targets.push_back({
        .designer_name = npc.class_name(),
        .subclass_id = npc.id(),
        .team = npc.team(),
        .position = Floats(npc.position()),
        .facing = Floats(npc.facing()),
        .velocity = Floats(npc.velocity()),
        .health = npc.health(),
        .max_health = npc.max_health(),
        .lane = npc.has_lane() ? std::optional(npc.lane()) : std::nullopt,
    });
  }

  // Restore the NPCs into the world over the coming frames.
  auto world = world_.Entities();
  if (!world) {
    return std::unexpected(world.error());
  }
  auto* entities = *world;
  auto restore = NpcRestore::Create(
      std::move(targets), {
                              .restore =
                                  [entities](std::span<const NpcRestore::Target> targets) {
                                    return entities->Restore(targets);
                                  },
                              .finish = [entities] { return entities->FinishRestore(); },
                              .read = [entities] { return entities->Read(); },
                          });
  if (!restore) {
    return std::unexpected(restore.error());
  }
  npc_restore_ = std::move(*restore);
  return {};
}

}  // namespace modlock::wasm
