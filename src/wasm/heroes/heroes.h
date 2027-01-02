#pragma once

#include <cstdint>
#include <expected>
#include <memory>
#include <optional>
#include <set>
#include <string>
#include <string_view>
#include <variant>
#include <vector>

#include "modlock/gameinterop/ability_charge_limit.h"
#include "modlock/gameinterop/ability_cooldown.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "src/wasm/abilities/abilities.pb.h"
#include "src/wasm/players/players.pb.h"
#include "wasm/core/hook_sources.h"
#include "wasm/core/lifetime.h"
#include "wasm/core/module.h"
#include "wasm/heroes/hero_picks.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/roster.h"

namespace modlock::wasm {

class GameServices;

// Heroes answers a mod's calls on its players' heroes: picking, respawning,
// moving between teams, freezing and killing a hero, its stamina, souls and
// ability points, and its abilities and items. It owns what the mod changed
// that outlives one call, the frozen heroes, the cooldown lengths and charge
// limits, and the players whose items keep their quality, and gives each back
// when the mod stops.
class Heroes final : public Module, public HeroesCalls, public PurchaseSource {
 public:
  // services and players outlive the heroes.
  Heroes(GameServices& services, Roster& players);
  ~Heroes() override;

  Heroes(const Heroes&) = delete;
  Heroes& operator=(const Heroes&) = delete;

  std::expected<players::HeroResponse, std::string> SelectHero(
      const players::SelectHeroRequest& request) override;
  std::expected<void, std::string> Respawn(const players::PlayerRequest& request) override;
  std::expected<void, std::string> ChangeTeam(const players::ChangeTeamRequest& request) override;
  std::expected<void, std::string> ClearItems(const players::PlayerRequest& request) override;
  std::expected<void, std::string> Freeze(const players::FreezeRequest& request) override;
  std::expected<void, std::string> RestoreStamina(const players::PlayerRequest& request) override;
  std::expected<void, std::string> SetStamina(const players::SetStaminaRequest& request) override;
  std::expected<void, std::string> RefreshAbility(
      const abilities::RefreshAbilityRequest& request) override;
  std::expected<abilities::AbilitiesResponse, std::string> Abilities(
      const players::PlayerRequest& request) override;
  std::expected<void, std::string> SetAbility(const abilities::AbilityOptions& request) override;
  std::expected<void, std::string> GiveItem(const abilities::GiveItemRequest& request) override;
  std::expected<void, std::string> TrainAbility(
      const abilities::TrainAbilityRequest& request) override;
  std::expected<void, std::string> BuyItem(const abilities::BuyItemRequest& request) override;
  std::expected<void, std::string> KeepItemQuality(
      const abilities::KeepItemQualityRequest& request) override;
  std::expected<abilities::HeroBuildResponse, std::string> HeroBuild(
      const abilities::HeroBuildRequest& request) override;
  std::expected<void, std::string> ReplaceAbility(
      const abilities::ReplaceAbilityRequest& request) override;
  std::expected<void, std::string> AdjustSouls(const players::AdjustSoulsRequest& request) override;
  std::expected<void, std::string> AdjustUnsecuredSouls(
      const players::AdjustUnsecuredSoulsRequest& request) override;
  std::expected<void, std::string> AdjustAbilityPoints(
      const players::AdjustAbilityPointsRequest& request) override;
  std::expected<void, std::string> StartingSouls(
      const players::StartingSoulsRequest& request) override;
  std::expected<void, std::string> ResetHero(const players::ResetHeroRequest& request) override;
  std::expected<void, std::string> Kill(const players::PlayerRequest& request) override;

  // ClientCommand notes a console command a player sent the game that the
  // host follows: a selecthero pick from the game's Change Hero, which
  // SelectHero leaves to land.
  void ClientCommand(int32_t slot, std::string_view line);

  // Cast describes one executed ability for the mod: the caster's player,
  // and the ability's name and slot when a player's hero cast it.
  abilities::AbilityCastEvent Cast(uint32_t caster, uint32_t ability, uint32_t target);

  // Buying notes what a hero whose items keep their quality holds before the
  // shop sells it an item.
  void Buying(void* pawn) override;

  // Bought gives the item the quality of the components it was built from.
  void Bought(void* pawn, void* item) override;

  // HoldLevelSouls gives the slot's hero the souls its restored level needs,
  // so the game's progression keeps the level.
  std::expected<void, std::string> HoldLevelSouls(int32_t slot, int32_t level);

  // AfterLeave forgets the slot's pending Change Hero pick.
  void AfterLeave(int32_t slot) override { picks_.Forget(slot); }

  // AfterClear drops an in-progress item purchase snapshot.
  void AfterClear() override { selling_.reset(); }

 private:
  // LatchTime is the time a hero's stamina latch counts from: the simulation
  // time without the ticks the game spent paused.
  std::expected<float, std::string> LatchTime();

  // SetUpgrades gives the player's ability the upgrade bits in bits.
  std::expected<void, std::string> SetUpgrades(int32_t slot,
                                               const gameinterop::PawnObserver::Ability& ability,
                                               uint32_t bits);

  // WithQuality returns bits with the quality request asks of the item, or why
  // the item cannot have it.
  std::expected<uint32_t, std::string> WithQuality(
      const abilities::AbilityOptions& request, const gameinterop::PawnObserver::Ability& ability,
      uint32_t bits);

  // SetCooldownLength makes seconds the length of the ability's cooldowns,
  // or returns it to the game's own when seconds is negative.
  std::expected<void, std::string> SetCooldownLength(int32_t slot, uint32_t handle, float seconds);

  // LimitCharges makes maximum the most charges the player's ability holds.
  std::expected<void, std::string> LimitCharges(int32_t slot, uint32_t handle, int32_t maximum);

  // SetTimers gives the ability the charges and timer ends request holds.
  std::expected<void, std::string> SetTimers(const abilities::AbilityOptions& request);

  // AbilityIn returns the ability in slot of player's live hero, or none.
  std::expected<std::optional<gameinterop::PawnObserver::Ability>, std::string> AbilityIn(
      int32_t player, uint16_t slot);

  // LiveAbilities are a live hero's abilities, and the table that names them.
  struct LiveAbilities {
    const gameinterop::AbilityDefinitions* definitions;
    std::vector<gameinterop::PawnObserver::Ability> abilities;
  };

  // OwnedAbilities returns the abilities of slot's live hero.
  std::expected<LiveAbilities, std::string> OwnedAbilities(int32_t slot);

  // OwnedAbility returns the ability named name of slot's live hero.
  std::expected<gameinterop::PawnObserver::Ability, std::string> OwnedAbility(
      int32_t slot, std::string_view name);

  // ImbuedAbilities returns the definition ids of the abilities that the
  // ability with handle, owned by slot's hero, imbues; empty for most.
  std::vector<uint32_t> ImbuedAbilities(int32_t slot, uint32_t handle);

  GameServices& services_;
  Roster& players_;
  // picks_ holds each player's own Change Hero pick until it lands.
  HeroPicks picks_;
  // frozen_ is the slots whose heroes the mod froze.
  PerSlot<std::monostate, SlotLife{.leave = kDrop, .world_ending = kDrop, .clear = kUndo}> frozen_{
      *this, [this](int32_t slot, std::monostate&) {
        if (players_.Observer().Observe(slot)) {
          static_cast<void>(players_.Observer().SetPreparationFrozen(slot, false));
        }
      }};
  // kept_ is the slots whose items keep their quality when built into others.
  PerSlot<std::monostate, SlotLife{.leave = kDrop, .world_ending = kKeep, .clear = kDrop}> kept_{
      *this};
  // selling_ is what a hero in kept_ held as the purchase under way began.
  std::optional<std::vector<gameinterop::PawnObserver::Ability>> selling_;
  // cooldown_ holds the cooldown lengths the mod gave abilities, created the
  // first time one is given; it puts the game's own lengths back when the
  // mod stops.
  Single<std::unique_ptr<gameinterop::AbilityCooldown>,
         WorldLife{.world_ending = kKeep, .clear = kDrop}>
      cooldown_{*this};
  // charge_limit_ holds the most charges the mod gave abilities, created the
  // first time one is limited; it puts the game's own maximums back when the
  // mod stops.
  Single<std::unique_ptr<gameinterop::AbilityChargeLimit>,
         WorldLife{.world_ending = kKeep, .clear = kDrop}>
      charge_limit_{*this};
};

}  // namespace modlock::wasm
