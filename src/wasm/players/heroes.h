#pragma once

#include <cstdint>
#include <memory>
#include <optional>
#include <string>
#include <string_view>
#include <variant>
#include <vector>

#include "modlock/gameinterop/ability_charge_limit.h"
#include "modlock/gameinterop/ability_cooldown.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "src/wasm/abilities/abilities.pb.h"
#include "src/wasm/players/players.pb.h"
#include "try.h"
#include "wasm/core/lifetime.h"
#include "wasm/core/module.h"
#include "wasm/core/services.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/hero_picks.h"
#include "wasm/players/roster.h"

namespace modlock::wasm {

class GameServices;

// Heroes answers a mod's calls on its players' heroes: picking, respawning,
// moving between teams, freezing and killing a hero, its stamina, souls and
// ability points, and its abilities and items. It owns what the mod changed
// that outlives one call, the frozen heroes and the cooldown lengths and
// charge limits, and gives each back when the mod stops.
class Heroes final : public Module, public HeroesCalls, private GameServices::PurchaseSource {
 public:
  // services and players outlive the heroes.
  Heroes(GameServices& services, Roster& players) : services_(services), players_(players) {
    services_.AddPurchaseSource(this);
  }
  ~Heroes() override { services_.RemovePurchaseSource(this); }

  Heroes(const Heroes&) = delete;
  Heroes& operator=(const Heroes&) = delete;

  Result<players::HeroResponse> SelectHero(const players::SelectHeroRequest& request) override;
  Result<> Respawn(const players::PlayerRequest& request) override;
  Result<> ChangeTeam(const players::ChangeTeamRequest& request) override;
  Result<> ClearItems(const players::PlayerRequest& request) override;
  Result<> Freeze(const players::FreezeRequest& request) override;
  Result<> RestoreStamina(const players::PlayerRequest& request) override;
  Result<> SetStamina(const players::SetStaminaRequest& request) override;
  Result<> RefreshAbility(const abilities::RefreshAbilityRequest& request) override;
  Result<abilities::AbilitiesResponse> Abilities(const players::PlayerRequest& request) override;
  Result<> SetAbility(const abilities::AbilityOptions& request) override;
  Result<> GiveItem(const abilities::GiveItemRequest& request) override;
  Result<> TrainAbility(const abilities::TrainAbilityRequest& request) override;
  Result<> BuyItem(const abilities::BuyItemRequest& request) override;
  Result<> KeepItemQuality(const abilities::KeepItemQualityRequest& request) override;
  Result<abilities::HeroBuildResponse> HeroBuild(
      const abilities::HeroBuildRequest& request) override;
  Result<> ReplaceAbility(const abilities::ReplaceAbilityRequest& request) override;
  Result<> AdjustSouls(const players::AdjustSoulsRequest& request) override;
  Result<> AdjustAbilityPoints(const players::AdjustAbilityPointsRequest& request) override;
  Result<> StartingSouls(const players::StartingSoulsRequest& request) override;
  Result<> ResetHero(const players::ResetHeroRequest& request) override;
  Result<> Kill(const players::PlayerRequest& request) override;

  // ClientCommand notes a console command a player sent the game that the
  // host follows: a selecthero pick from the game's Change Hero, which
  // SelectHero leaves to land.
  void ClientCommand(int32_t slot, std::string_view line);

  // Cast describes one executed ability for the mod: the caster's player,
  // and the ability's name and slot when a player's hero cast it.
  abilities::AbilityCastEvent Cast(uint32_t caster, uint32_t ability, uint32_t target);

  // HoldLevelSouls gives the slot's hero the souls its restored level needs,
  // so the game's progression keeps the level.
  Result<> HoldLevelSouls(int32_t slot, int32_t level);

 private:
  // AfterLeave forgets the slot's pending Change Hero pick.
  void AfterLeave(int32_t slot) override { picks_.Forget(slot); }

  void AfterClear() override { selling_.reset(); }

  void Buying(void* pawn) override;
  void Bought(void* pawn, void* item) override;

  Result<uint32_t> WithQuality(const abilities::AbilityOptions& request,
                               const gameinterop::PawnObserver::Ability& ability, uint32_t bits);
  Result<> SetUpgrades(int32_t slot, const gameinterop::PawnObserver::Ability& ability,
                       uint32_t bits);

  // LatchTime is the time a hero's stamina latch counts from: the simulation
  // time without the ticks the game spent paused.
  Result<float> LatchTime();

  // SetCooldownLength makes seconds the length of the ability's cooldowns,
  // or returns it to the game's own when seconds is negative.
  Result<> SetCooldownLength(int32_t slot, uint32_t handle, float seconds);

  // LimitCharges makes maximum the most charges the player's ability holds.
  Result<> LimitCharges(int32_t slot, uint32_t handle, int32_t maximum);

  // OwnedAbility returns the ability named name of slot's live hero.
  Result<gameinterop::PawnObserver::Ability> OwnedAbility(int32_t slot, std::string_view name);

  // ImbuedAbilities returns the definition ids of the abilities that the
  // ability with handle, owned by slot's hero, imbues; empty for most.
  std::vector<uint32_t> ImbuedAbilities(int32_t slot, uint32_t handle);

  GameServices& services_;
  Roster& players_;
  // picks_ holds each player's own Change Hero pick until it lands.
  HeroPicks picks_;
  // charge_limit_ holds the most charges the mod gave abilities, created the
  // first time one is limited; destroying it puts the game's own maximums
  // back.
  Single<std::unique_ptr<gameinterop::AbilityChargeLimit>,
         WorldLife{.world_ending = kKeep, .clear = kDrop}>
      charge_limit_{*this};
  // cooldown_ holds the cooldown lengths the mod gave abilities, created the
  // first time one is given; destroying it puts the game's own lengths back.
  Single<std::unique_ptr<gameinterop::AbilityCooldown>,
         WorldLife{.world_ending = kKeep, .clear = kDrop}>
      cooldown_{*this};
  // frozen_ is the slots whose heroes the mod froze. They go with the world,
  // and a stop unfreezes them.
  PerSlot<std::monostate, SlotLife{.leave = kDrop, .world_ending = kDrop, .clear = kUndo}> frozen_{
      *this, [this](int32_t slot, auto&) {
        if (players_.Observer().Observe(slot)) {
          static_cast<void>(players_.Observer().SetPreparationFrozen(slot, false));
        }
      }};
  // kept_ is the slots whose shop purchases keep component item quality.
  PerSlot<std::monostate, SlotLife{.leave = kDrop, .world_ending = kDrop, .clear = kDrop}> kept_{
      *this};
  std::optional<std::vector<gameinterop::PawnObserver::Ability>> selling_;
};

}  // namespace modlock::wasm
