//go:build deps_only

#include "wasm/players/heroes.h"

#include <algorithm>
#include <array>
#include <chrono>
#include <optional>
#include <span>
#include <utility>
#include <vector>

#include "modlock/gameinterop/console_variables.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/keyvalues.h"
#include "modlock/gameinterop/native_memory.h"
#include "try.h"
#include "wasm/core/services.h"
#include "wasm/core/values.h"

namespace modlock::wasm {

namespace {

// SteadySeconds is the time on a clock that never pauses or steps, in seconds.
double SteadySeconds() {
  return std::chrono::duration<double>(std::chrono::steady_clock::now().time_since_epoch()).count();
}

}  // namespace

void Heroes::ClientCommand(int32_t slot, std::string_view line) {
  // Read the hero a selecthero pick names, as the client sends it.
  constexpr std::string_view kSelectHero = "selecthero ";
  if (!line.starts_with(kSelectHero)) {
    return;
  }
  auto name = line.substr(kSelectHero.size());
  while (!name.empty() && (name.front() == ' ' || name.front() == '"')) {
    name.remove_prefix(1);
  }
  while (!name.empty() && (name.back() == ' ' || name.back() == '"')) {
    name.remove_suffix(1);
  }

  // Note the pick for the player's connection.
  auto heroes = services_.heroes();
  if (!heroes) {
    return;
  }
  const auto hero = (*heroes)->Find(name);
  const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
  if (!hero || hero->id <= 0 || !state.occupied || state.is_bot) {
    return;
  }
  picks_.Picked(slot, state.generation, static_cast<uint32_t>(hero->id), SteadySeconds());
}

Result<players::HeroResponse> Heroes::SelectHero(const players::SelectHeroRequest& request) {
  // Resolve the hero and the selection service.
  MODLOCK_TRY(heroes, services_.heroes());
  MODLOCK_TRY(hero, FindHero(**heroes, request));
  MODLOCK_TRY(selection, services_.selection());

  // Select the hero for the player in that slot.
  const auto state = gameinterop::ConnectionTracker::StateForSlot(request.player());
  if (!state.occupied) {
    return std::unexpected("no player is in that slot");
  }
  if (state.is_bot) {
    return std::unexpected("a bot keeps the hero AddBot gave it");
  }

  // The game's Change Hero removes the player's hero before it spawns the
  // one they picked. Their pick wins over a seat asked for in that gap.
  const auto live = players_.Live(request.player());
  const uint32_t current = live ? live->hero_id : 0;
  if (const auto arriving =
          picks_.Arriving(request.player(), state.generation, current, SteadySeconds())) {
    if (*arriving != static_cast<uint32_t>(hero->id)) {
      return std::unexpected("the player is changing to a hero they picked");
    }
    players::HeroResponse response;
    response.set_hero(*arriving);
    return response;
  }
  MODLOCK_TRY(selected,
              players_.Observer().SelectPlayer(
                  request.player(), state.xuid, state.generation, request.team(),
                  {.definition = hero->native_definition_pointer,
                   .id = static_cast<uint32_t>(hero->id)},
                  **selection));

  // Answer the hero selected.
  players::HeroResponse response;
  response.set_hero(static_cast<uint32_t>(hero->id));
  return response;
}

Result<> Heroes::Respawn(const players::PlayerRequest& request) {
  // Resolve the respawn call and the player's live pawn.
  MODLOCK_TRY(respawn, services_.respawn());
  MODLOCK_TRY(sample, players_.Live(request.player()));
  // Without the team change a hero on its player's team still respawns.
  const auto change_team = services_.change_team();
  return players_.Observer().RespawnPlayer(
      request.player(), sample->session_generation, *respawn,
      change_team ? **change_team : gameinterop::ChangeTeamKeepingHero{});
}

Result<> Heroes::ChangeTeam(const players::ChangeTeamRequest& request) {
  // Resolve the team change and the player's connection.
  MODLOCK_TRY(change_team, services_.change_team());
  const auto state = gameinterop::ConnectionTracker::StateForSlot(request.player());
  if (!state.occupied) {
    return std::unexpected("no player is in that slot");
  }
  return players_.Observer().MovePlayer(request.player(), state.generation, request.team(),
                                        **change_team);
}

Result<> Heroes::ClearItems(const players::PlayerRequest& request) {
  // Resolve the item tables and the player's live pawn.
  MODLOCK_TRY(abilities, services_.abilities());
  MODLOCK_TRY(items, services_.items());
  MODLOCK_CHECK(players_.LivePawn(request.player()));
  return players_.Observer().ReconcileItems(request.player(), {}, **abilities, **items);
}

Result<> Heroes::Freeze(const players::FreezeRequest& request) {
  // Check the player's hero is live, then freeze or release it.
  const auto slot = request.player();
  const bool frozen = !request.has_frozen() || request.frozen();
  MODLOCK_CHECK(players_.LivePawn(slot));
  MODLOCK_CHECK(players_.Observer().SetPreparationFrozen(slot, frozen));

  // Remember the frozen heroes, so a stop can release them.
  if (frozen) {
    frozen_.Hold(slot);
  } else {
    frozen_.Forget(slot);
  }
  return {};
}

Result<> Heroes::RestoreStamina(const players::PlayerRequest& request) {
  MODLOCK_TRY(now, LatchTime());
  MODLOCK_CHECK(players_.LivePawn(request.player()));
  return players_.Observer().SetPracticeStamina(request.player(), *now);
}

Result<> Heroes::SetStamina(const players::SetStaminaRequest& request) {
  MODLOCK_TRY(now, LatchTime());
  MODLOCK_CHECK(players_.LivePawn(request.player()));
  return players_.Observer().SetPracticeStamina(request.player(), *now, request.stamina());
}

Result<float> Heroes::LatchTime() {
  // The simulation time keeps running through a pause, so a latch written
  // with it after a pause sits in the future of a clock without the paused
  // ticks, and the hero shows empty stamina until that clock catches up. A
  // latch without the paused ticks fills the hero under either clock. Without
  // game rules no pause has happened, and the two clocks agree.
  MODLOCK_TRY(server, services_.server());

  // Read the server clock.
  MODLOCK_TRY(now, (*server)->ReadClock());

  // Without a match clock, the server time is the game time.
  auto clock = services_.clock();
  if (!clock) {
    return now->current_time;
  }
  return (*clock)->GameTime(now->current_time, now->interval).value_or(now->current_time);
}

Result<> Heroes::RefreshAbility(const abilities::RefreshAbilityRequest& request) {
  // Find the player's ability and clear its cooldown.
  MODLOCK_TRY(ability, OwnedAbility(request.player(), request.ability()));
  ability->cooldown_start = 0;
  ability->cooldown_end = 0;
  return players_.Observer().ApplyAbilityTimers(request.player(), std::span(&*ability, 1));
}

abilities::AbilityCastEvent Heroes::Cast(uint32_t caster, uint32_t ability, uint32_t target) {
  // Name the caster, its player and the target.
  abilities::AbilityCastEvent event;
  const auto slot = players_.Observer().SlotOfPawn(caster);
  event.set_caster(caster);
  event.set_player(slot.value_or(-1));
  event.set_ability(ability);
  event.set_slot(-1);
  event.set_target(target == gameinterop::kInvalidEHandleIndex ? 0 : target);

  // Name a hero's ability and its place on the hero.
  if (!slot) {
    return event;
  }
  const auto owned = players_.Observer().CurrentAbilitiesForSlot(*slot);
  if (!owned) {
    return event;
  }
  const auto definitions = services_.abilities();
  for (const auto& candidate : *owned) {
    if (candidate.handle != ability) {
      continue;
    }
    event.set_slot(candidate.slot);
    if (definitions) {
      if (auto definition = (*definitions)->Find(candidate.subclass_id)) {
        event.set_name(definition->name);
      }
    }
    break;
  }
  return event;
}

Result<abilities::AbilitiesResponse> Heroes::Abilities(const players::PlayerRequest& request) {
  // Resolve the ability table and the player's live abilities.
  const auto slot = request.player();
  MODLOCK_TRY(definitions, services_.abilities());
  MODLOCK_CHECK(players_.LivePawn(slot));
  MODLOCK_TRY(abilities, players_.Observer().CurrentAbilitiesForSlot(slot));

  // Answer each ability's name, slot and timers. A game without qualities has
  // reported it, and its items read standard.
  abilities::AbilitiesResponse response;
  const auto qualities = services_.Qualities();
  for (const auto& ability : *abilities) {
    // Name the ability, its slot and its entity.
    auto* out = response.add_abilities();
    if (auto definition = (*definitions)->Find(ability.subclass_id)) {
      out->set_name(definition->name);
      if (qualities && definition->IsItem()) {
        const auto quality = (*qualities)->Of(gameinterop::UpgradeBits(ability.upgrade_info));
        out->set_enhanced(quality.enhanced);
        out->set_corrupted(quality.corrupted);
      }
    }
    out->set_slot(ability.slot);
    out->set_entity(ability.handle);

    // Then its upgrades, charges and timers.
    out->set_upgrades(ability.upgrade_info >> 16);
    out->set_charges(ability.charges);
    out->set_cooldown_end(ability.cooldown_end);
    out->set_id(ability.subclass_id);
    out->set_state(ability.upgrade_info);
    out->set_cooldown_start(ability.cooldown_start);
    out->set_recharge_start(ability.charge_recharge_start);
    out->set_recharge_end(ability.charge_recharge_end);

    // An imbuing item names the abilities it strengthens.
    for (const auto token : ImbuedAbilities(slot, ability.handle)) {
      if (auto definition = (*definitions)->Find(token)) {
        out->add_imbues(definition->name);
      }
    }
  }
  return response;
}

std::vector<uint32_t> Heroes::ImbuedAbilities(int32_t slot, uint32_t handle) {
  // Find the ability's list of imbued abilities.
  auto* ability = static_cast<unsigned char*>(players_.Observer().AbilityInstance(slot, handle));
  auto field = services_.Field("CCitadelBaseAbility", "m_vecImbuedAbilities");
  if (ability == nullptr || !field) {
    return {};
  }
  auto list = ReadList(ability + field->offset);
  if (!list || list->size == 0) {
    return {};
  }

  // Copy their definition ids.
  std::vector<uint32_t> tokens(list->size);
  if (!gameinterop::ReadNative(list->elements, tokens.data(), tokens.size() * sizeof(uint32_t))) {
    return {};
  }
  return tokens;
}

Result<> Heroes::SetAbility(const abilities::AbilityOptions& request) {
  // Find the player's ability.
  MODLOCK_TRY(ability, OwnedAbility(request.player(), request.ability()));

  // Apply the requested upgrades and quality at once.
  if (request.has_upgrades() || request.has_enhanced() || request.has_corrupted()) {
    MODLOCK_TRY(bits, WithQuality(request, *ability,
                                  request.has_upgrades()
                                      ? request.upgrades()
                                      : gameinterop::UpgradeBits(ability->upgrade_info)));
    MODLOCK_CHECK(SetUpgrades(request.player(), *ability, *bits));
  }

  // Limit the ability's charges.
  if (request.has_max_charges()) {
    MODLOCK_CHECK(LimitCharges(request.player(), ability->handle, request.max_charges()));
  }

  // Give its cooldowns the length asked for.
  if (request.has_cooldown()) {
    MODLOCK_CHECK(SetCooldownLength(request.player(), ability->handle, request.cooldown()));
  }

  // Stop when no timer was asked for.
  if (!request.has_charges() && !request.has_cooldown_end() && !request.has_recharge_end()) {
    return {};
  }

  // An upgrade can change the charges, so set them on the upgraded ability.
  MODLOCK_CHECK(ability = OwnedAbility(request.player(), request.ability()));
  if (request.has_charges()) {
    ability->charges = request.charges();
  }
  if (request.has_cooldown_end()) {
    ability->cooldown_end = request.cooldown_end();
  }
  if (request.has_recharge_end()) {
    ability->charge_recharge_end = request.recharge_end();
  }
  return players_.Observer().ApplyAbilityTimers(request.player(), std::span(&*ability, 1));
}

Result<> Heroes::SetCooldownLength(int32_t slot, uint32_t handle, float seconds) {
  // Create the cooldown lengths once from the server module.
  if (!cooldown_) {
    MODLOCK_TRY(image, services_.image());
    MODLOCK_TRY(query, gameinterop::ResolveAbilityCooldownSlot(**image));
    MODLOCK_TRY(created, gameinterop::AbilityCooldown::Create(*query));
    cooldown_.Hold(std::move(*created));
  }

  // Give the live ability the length, or the game's own for a negative one.
  auto* ability = players_.Observer().AbilityInstance(slot, handle);
  if (ability == nullptr) {
    return std::unexpected("the ability is not live");
  }
  return (*cooldown_.Find())
      ->Set(ability, handle, seconds < 0 ? std::nullopt : std::optional(seconds));
}

Result<> Heroes::LimitCharges(int32_t slot, uint32_t handle, int32_t maximum) {
  // Create the charge limit once from the server module.
  if (!charge_limit_) {
    // Create the charge limit once.
    MODLOCK_TRY(image, services_.image());
    MODLOCK_TRY(slots, gameinterop::ResolveAbilityChargeSlots(**image));
    MODLOCK_TRY(created, gameinterop::AbilityChargeLimit::Create(slots->max_charges));
    charge_limit_.Hold(std::move(*created));
  }

  // Limit the live ability.
  auto* ability = players_.Observer().AbilityInstance(slot, handle);
  if (ability == nullptr) {
    return std::unexpected("the ability is not live");
  }
  return (*charge_limit_.Find())->Set(ability, handle, maximum);
}

Result<> Heroes::GiveItem(const abilities::GiveItemRequest& request) {
  // Resolve the item tables and the player's live pawn.
  MODLOCK_TRY(definitions, services_.abilities());
  MODLOCK_TRY(items, services_.items());
  MODLOCK_CHECK(players_.LivePawn(request.player()));

  // Grant the item to the player's hero, imbuing an ability when asked.
  const auto item_id = gameinterop::MakeMemberName(request.item()).hash;
  if (!request.has_imbue()) {
    MODLOCK_TRY(item,
                players_.Observer().GrantItem(request.player(), item_id, **definitions, **items));
    return {};
  }
  if (request.imbue() > gameinterop::kLastSignatureSlot) {
    return std::unexpected("imbue names an ability slot from 0 to 3");
  }
  MODLOCK_TRY(imbues, services_.imbues());
  MODLOCK_CHECK(players_.Observer().GrantImbuingItem(request.player(), item_id,
                                                     static_cast<uint16_t>(request.imbue()),
                                                     **definitions, **items, **imbues));
  return {};
}

Result<> Heroes::BuyItem(const abilities::BuyItemRequest& request) {
  // Check the slot and the source, then resolve the shop and the player's pawn.
  if (request.has_imbue() && request.imbue() > gameinterop::kLastSignatureSlot) {
    return std::unexpected("imbue names an ability slot from 0 to 3");
  }
  if (request.source() >= gameinterop::kShopSources) {
    return std::unexpected("source is from 0 to 21");
  }
  MODLOCK_TRY(definitions, services_.abilities());
  MODLOCK_TRY(shop, services_.shop());
  const gameinterop::ImbueFunctions* imbue = nullptr;
  if (request.has_imbue()) {
    MODLOCK_TRY(imbues, services_.imbues());
    imbue = *imbues;
  }
  MODLOCK_CHECK(players_.LivePawn(request.player()));

  // The shop sells it, imbuing the chosen ability, or refuses.
  std::optional<uint16_t> target;
  if (request.has_imbue()) {
    target = static_cast<uint16_t>(request.imbue());
  }
  MODLOCK_CHECK(players_.Observer().BuyItem(
      request.player(), gameinterop::MakeMemberName(request.item()).hash, target,
      static_cast<uint8_t>(request.source()), **definitions, **shop, imbue));
  return {};
}

Result<> Heroes::TrainAbility(const abilities::TrainAbilityRequest& request) {
  // Resolve the game's training and the player's live pawn.
  if (request.slot() > gameinterop::kLastSignatureSlot) {
    return std::unexpected("slot names an ability slot from 0 to 3");
  }
  MODLOCK_TRY(training, services_.training());
  MODLOCK_CHECK(players_.LivePawn(request.player()));

  // The game trains or upgrades the held ability, or refuses.
  MODLOCK_CHECK(players_.Observer().TrainAbility(
      request.player(), static_cast<uint16_t>(request.slot()), **training));
  return {};
}

Result<> Heroes::ReplaceAbility(const abilities::ReplaceAbilityRequest& request) {
  // Check the slot and resolve the ability tables.
  if (request.index() > UINT16_MAX) {
    return std::unexpected("the ability slot is out of range");
  }
  MODLOCK_TRY(definitions, services_.abilities());
  MODLOCK_TRY(slots, services_.slots());
  MODLOCK_TRY(create, services_.create_ability());

  // Find the ability the slot holds now, whose progress keep carries.
  const auto player = request.player();
  const auto slot = static_cast<uint16_t>(request.index());
  MODLOCK_CHECK(players_.LivePawn(player));
  std::optional<gameinterop::PawnObserver::Ability> old;
  if (request.keep()) {
    MODLOCK_TRY(owned, players_.Observer().CurrentAbilitiesForSlot(player));
    if (auto found = std::ranges::find(*owned, slot, &gameinterop::PawnObserver::Ability::slot);
        found != owned->end()) {
      old = *found;
    }
  }

  // Replace the ability, created with the old one's upgrade bits.
  const uint16_t upgrades = old ? static_cast<uint16_t>(old->upgrade_info >> 16) : 0;
  if (auto replaced = (*slots)->Replace(players_.Observer(), player, slot,
                                        gameinterop::MakeMemberName(request.ability()).hash,
                                        upgrades, **definitions, **create);
      !replaced || !old) {
    return replaced;
  }

  // Carry the cooldown, and the charges when both abilities hold them.
  MODLOCK_TRY(owned, players_.Observer().CurrentAbilitiesForSlot(player));
  auto fresh = std::ranges::find(*owned, slot, &gameinterop::PawnObserver::Ability::slot);
  if (fresh == owned->end() || fresh->handle == old->handle) {
    return {};
  }
  fresh->cooldown_start = old->cooldown_start;
  fresh->cooldown_end = old->cooldown_end;
  fresh->charge_recharge_start = old->charge_recharge_start;
  fresh->charge_recharge_end = old->charge_recharge_end;
  if (old->charges > 0 && fresh->charges > 0) {
    fresh->charges = std::min(old->charges, fresh->charges);
  }
  return players_.Observer().ApplyAbilityTimers(player, std::span(&*fresh, 1));
}

Result<gameinterop::PawnObserver::Ability> Heroes::OwnedAbility(int32_t slot,
                                                                std::string_view name) {
  // Resolve the ability table and the player's live abilities.
  MODLOCK_TRY(definitions, services_.abilities());
  MODLOCK_CHECK(players_.LivePawn(slot));
  MODLOCK_TRY(abilities, players_.Observer().CurrentAbilitiesForSlot(slot));

  // Find the owned ability with that name.
  for (const auto& ability : *abilities) {
    const auto definition = (*definitions)->Find(ability.subclass_id);
    if (definition && definition->name == name) {
      return ability;
    }
  }
  return std::unexpected("the hero has no ability named " + std::string(name));
}

Result<> Heroes::AdjustSouls(const players::AdjustSoulsRequest& request) {
  // Adjust the live player's souls.
  MODLOCK_TRY(currency, services_.currency());
  MODLOCK_CHECK(players_.LivePawn(request.player()));
  MODLOCK_CHECK(players_.Observer().AdjustCurrency(request.player(), 0, request.delta(),
                                                   request.silent(), *currency));
  return {};
}

Result<> Heroes::AdjustAbilityPoints(const players::AdjustAbilityPointsRequest& request) {
  // Check that the live player holds every spend before changing either.
  MODLOCK_TRY(currency, services_.currency());
  MODLOCK_CHECK(players_.LivePawn(request.player()));
  const auto sample = players_.Observer().Observe(request.player());
  if (!sample || !sample->currencies) {
    return std::unexpected("native wallet unavailable");
  }
  // EAbilityPoints=1, EAbilityUnlocks=2.
  const std::array changes{std::pair{1u, request.points()}, std::pair{2u, request.unlocks()}};
  for (const auto [type, delta] : changes) {
    if (delta < 0 && (*sample->currencies)[type] < -delta) {
      return std::unexpected("the player holds fewer ability points or unlocks than the spend");
    }
  }

  // Apply each change silently.
  for (const auto [type, delta] : changes) {
    MODLOCK_CHECK(
        players_.Observer().AdjustCurrency(request.player(), type, delta, true, *currency));
  }
  return {};
}

Result<> Heroes::StartingSouls(const players::StartingSoulsRequest& request) {
  // Set the live player's starting souls.
  MODLOCK_TRY(currency, services_.currency());
  MODLOCK_CHECK(players_.LivePawn(request.player()));
  MODLOCK_CHECK(
      players_.Observer().PrepareStartingSouls(request.player(), request.souls(), *currency));
  return {};
}

Result<> Heroes::ResetHero(const players::ResetHeroRequest& request) {
  // Reset the live player's hero to fresh starting souls.
  MODLOCK_TRY(currency, services_.currency());
  MODLOCK_TRY(reset, services_.reset_hero());
  MODLOCK_CHECK(players_.LivePawn(request.player()));
  MODLOCK_CHECK(
      players_.Observer().ResetStartingSouls(request.player(), request.souls(), *currency, *reset));
  return {};
}

Result<> Heroes::HoldLevelSouls(int32_t slot, int32_t level) {
  // Resolve the native calls and the souls progression leaves out of a level.
  MODLOCK_TRY(required, services_.required_souls());
  MODLOCK_TRY(currency, services_.currency());
  MODLOCK_TRY(variables, gameinterop::ConsoleVariables::Resolve());
  MODLOCK_TRY(starting, variables->ReadInt32("citadel_player_starting_gold"));

  // Move the hero's souls into the level's band.
  MODLOCK_CHECK(players_.Observer().HoldLevelSouls(slot, level, *starting, *required, *currency));
  return {};
}

Result<> Heroes::Kill(const players::PlayerRequest& request) {
  // Kill the live player's hero unless it is already dead.
  MODLOCK_TRY(damage, services_.damage());
  MODLOCK_TRY(sample, players_.Live(request.player()));
  return (*damage)->Kill(sample->pawn);
}

}  // namespace modlock::wasm
