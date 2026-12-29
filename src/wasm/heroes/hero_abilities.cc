#include <algorithm>
#include <optional>
#include <span>
#include <utility>
#include <vector>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/keyvalues.h"
#include "modlock/gameinterop/native_memory.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"
#include "wasm/heroes/heroes.h"

namespace modlock::wasm {

namespace {

// CarryTimers gives fresh the cooldown and recharge times of old, and its
// charges when both abilities hold them.
void CarryTimers(const gameinterop::PawnObserver::Ability& old,
                 gameinterop::PawnObserver::Ability& fresh) {
  fresh.cooldown_start = old.cooldown_start;
  fresh.cooldown_end = old.cooldown_end;
  fresh.charge_recharge_start = old.charge_recharge_start;
  fresh.charge_recharge_end = old.charge_recharge_end;
  if (old.charges > 0 && fresh.charges > 0) {
    fresh.charges = std::min(old.charges, fresh.charges);
  }
}

}  // namespace

std::expected<void, std::string> Heroes::RefreshAbility(
    const abilities::RefreshAbilityRequest& request) {
  // Find the player's ability and clear its cooldown.
  auto ability = OwnedAbility(request.player(), request.ability());
  if (!ability) {
    return std::unexpected(ability.error());
  }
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
  const auto definitions = services_.Abilities();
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

std::expected<abilities::AbilitiesResponse, std::string> Heroes::Abilities(
    const players::PlayerRequest& request) {
  const auto slot = request.player();
  auto live = OwnedAbilities(slot);
  if (!live) {
    return std::unexpected(live.error());
  }

  // Answer each ability's name, slot and timers. A game without qualities has
  // reported it, and its items read standard.
  abilities::AbilitiesResponse response;
  const auto qualities = services_.Qualities();
  for (const auto& ability : live->abilities) {
    // Name the ability, its slot and its entity.
    auto* out = response.add_abilities();
    if (auto definition = live->definitions->Find(ability.subclass_id)) {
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
    out->set_upgrades(gameinterop::UpgradeBits(ability.upgrade_info));
    out->set_charges(ability.charges);
    out->set_cooldown_end(ability.cooldown_end);
    out->set_id(ability.subclass_id);
    out->set_state(ability.upgrade_info);
    out->set_cooldown_start(ability.cooldown_start);
    out->set_recharge_start(ability.charge_recharge_start);
    out->set_recharge_end(ability.charge_recharge_end);

    // An imbuing item names the abilities it strengthens.
    for (const auto token : ImbuedAbilities(slot, ability.handle)) {
      if (auto definition = live->definitions->Find(token)) {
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

std::expected<void, std::string> Heroes::SetAbility(const abilities::AbilityOptions& request) {
  // Find the player's ability.
  auto ability = OwnedAbility(request.player(), request.ability());
  if (!ability) {
    return std::unexpected(ability.error());
  }

  // Apply the requested upgrades and quality at once.
  if (request.has_upgrades() || request.has_enhanced() || request.has_corrupted()) {
    const auto bits =
        WithQuality(request, *ability,
                    request.has_upgrades() ? request.upgrades()
                                           : gameinterop::UpgradeBits(ability->upgrade_info));
    if (!bits) {
      return std::unexpected(bits.error());
    }
    if (auto applied = SetUpgrades(request.player(), *ability, *bits); !applied) {
      return applied;
    }
  }

  // Limit the ability's charges.
  if (request.has_max_charges()) {
    if (auto limited = LimitCharges(request.player(), ability->handle, request.max_charges());
        !limited) {
      return limited;
    }
  }

  // Give its cooldowns the length asked for.
  if (request.has_cooldown()) {
    if (auto set = SetCooldownLength(request.player(), ability->handle, request.cooldown()); !set) {
      return set;
    }
  }

  if (!request.has_charges() && !request.has_cooldown_end() && !request.has_recharge_end()) {
    return {};
  }
  return SetTimers(request);
}

std::expected<void, std::string> Heroes::SetTimers(const abilities::AbilityOptions& request) {
  // An upgrade can change the charges, so find the ability as it is now.
  auto ability = OwnedAbility(request.player(), request.ability());
  if (!ability) {
    return std::unexpected(ability.error());
  }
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

std::expected<void, std::string> Heroes::SetCooldownLength(int32_t slot, uint32_t handle,
                                                           float seconds) {
  // Create the cooldown lengths once from the server module.
  auto* cooldown = cooldown_.Find();
  if (cooldown == nullptr) {
    auto image = services_.Image();
    if (!image) {
      return std::unexpected(image.error());
    }
    auto query = gameinterop::ResolveAbilityCooldownSlot(**image);
    if (!query) {
      return std::unexpected(query.error());
    }
    auto created = gameinterop::AbilityCooldown::Create(*query);
    if (!created) {
      return std::unexpected(created.error());
    }
    cooldown = &cooldown_.Hold(std::move(*created));
  }

  // Give the live ability the length, or the game's own for a negative one.
  auto* ability = players_.Observer().AbilityInstance(slot, handle);
  if (ability == nullptr) {
    return std::unexpected("the ability is not live");
  }
  return (*cooldown)->Set(ability, handle, seconds < 0 ? std::nullopt : std::optional(seconds));
}

std::expected<void, std::string> Heroes::LimitCharges(int32_t slot, uint32_t handle,
                                                      int32_t maximum) {
  // Create the charge limit once from the server module.
  auto* charge_limit = charge_limit_.Find();
  if (charge_limit == nullptr) {
    // Create the charge limit once.
    auto image = services_.Image();
    if (!image) {
      return std::unexpected(image.error());
    }
    auto slots = gameinterop::ResolveAbilityChargeSlots(**image);
    if (!slots) {
      return std::unexpected(slots.error());
    }
    auto created = gameinterop::AbilityChargeLimit::Create(slots->max_charges);
    if (!created) {
      return std::unexpected(created.error());
    }
    charge_limit = &charge_limit_.Hold(std::move(*created));
  }

  // Limit the live ability.
  auto* ability = players_.Observer().AbilityInstance(slot, handle);
  if (ability == nullptr) {
    return std::unexpected("the ability is not live");
  }
  return (*charge_limit)->Set(ability, handle, maximum);
}

std::expected<void, std::string> Heroes::GiveItem(const abilities::GiveItemRequest& request) {
  // Resolve the item tables and the player's live pawn.
  auto definitions = services_.Abilities();
  if (!definitions) {
    return std::unexpected(definitions.error());
  }
  auto items = services_.Items();
  if (!items) {
    return std::unexpected(items.error());
  }
  if (auto pawn = players_.LivePawn(request.player()); !pawn) {
    return std::unexpected(pawn.error());
  }

  // Grant the item to the player's hero, imbuing an ability when asked.
  const auto item_id = gameinterop::MakeMemberName(request.item()).hash;
  if (!request.has_imbue()) {
    auto item = players_.Observer().GrantItem(request.player(), item_id, **definitions, **items);
    if (!item) {
      return std::unexpected(item.error());
    }
    return {};
  }
  if (request.imbue() > gameinterop::kLastSignatureSlot) {
    return std::unexpected("imbue names an ability slot from 0 to 3");
  }
  auto imbues = services_.Imbues();
  if (!imbues) {
    return std::unexpected(imbues.error());
  }
  auto item = players_.Observer().GrantImbuingItem(request.player(), item_id,
                                                   static_cast<uint16_t>(request.imbue()),
                                                   **definitions, **items, **imbues);
  if (!item) {
    return std::unexpected(item.error());
  }
  return {};
}

std::expected<void, std::string> Heroes::BuyItem(const abilities::BuyItemRequest& request) {
  // Check the slot and the source, then resolve the shop and the player's pawn.
  if (request.has_imbue() && request.imbue() > gameinterop::kLastSignatureSlot) {
    return std::unexpected("imbue names an ability slot from 0 to 3");
  }
  if (request.source() >= gameinterop::kShopSources) {
    return std::unexpected("source is from 0 to 21");
  }
  auto definitions = services_.Abilities();
  if (!definitions) {
    return std::unexpected(definitions.error());
  }
  auto shop = services_.Shop();
  if (!shop) {
    return std::unexpected(shop.error());
  }
  const gameinterop::ImbueFunctions* imbue = nullptr;
  if (request.has_imbue()) {
    auto imbues = services_.Imbues();
    if (!imbues) {
      return std::unexpected(imbues.error());
    }
    imbue = *imbues;
  }
  if (auto pawn = players_.LivePawn(request.player()); !pawn) {
    return std::unexpected(pawn.error());
  }

  // The shop sells it, imbuing the chosen ability, or refuses.
  std::optional<uint16_t> target;
  if (request.has_imbue()) {
    target = static_cast<uint16_t>(request.imbue());
  }
  auto bought = players_.Observer().BuyItem(
      request.player(), gameinterop::MakeMemberName(request.item()).hash, target,
      static_cast<uint8_t>(request.source()), **definitions, **shop, imbue);
  if (!bought) {
    return std::unexpected(bought.error());
  }
  return {};
}

std::expected<void, std::string> Heroes::TrainAbility(
    const abilities::TrainAbilityRequest& request) {
  // Resolve the game's training and the player's live pawn.
  if (request.slot() > gameinterop::kLastSignatureSlot) {
    return std::unexpected("slot names an ability slot from 0 to 3");
  }
  auto training = services_.Training();
  if (!training) {
    return std::unexpected(training.error());
  }
  if (auto pawn = players_.LivePawn(request.player()); !pawn) {
    return std::unexpected(pawn.error());
  }

  // The game trains or upgrades the held ability, or refuses.
  auto trained = players_.Observer().TrainAbility(
      request.player(), static_cast<uint16_t>(request.slot()), **training);
  if (!trained) {
    return std::unexpected(trained.error());
  }
  return {};
}

std::expected<void, std::string> Heroes::ReplaceAbility(
    const abilities::ReplaceAbilityRequest& request) {
  // Check the slot and resolve the ability tables.
  if (request.index() > UINT16_MAX) {
    return std::unexpected("the ability slot is out of range");
  }
  auto definitions = services_.Abilities();
  if (!definitions) {
    return std::unexpected(definitions.error());
  }
  auto slots = services_.Slots();
  if (!slots) {
    return std::unexpected(slots.error());
  }
  auto create = services_.CreateAbility();
  if (!create) {
    return std::unexpected(create.error());
  }

  // Find the ability the slot holds now, whose progress keep carries.
  const auto player = request.player();
  const auto slot = static_cast<uint16_t>(request.index());
  if (auto pawn = players_.LivePawn(player); !pawn) {
    return std::unexpected(pawn.error());
  }
  std::optional<gameinterop::PawnObserver::Ability> old;
  if (request.keep()) {
    const auto held = AbilityIn(player, slot);
    if (!held) {
      return std::unexpected(held.error());
    }
    old = *held;
  }

  // Replace the ability, created with the old one's upgrade bits.
  const auto upgrades =
      static_cast<uint16_t>(old ? gameinterop::UpgradeBits(old->upgrade_info) : 0);
  if (auto replaced = (*slots)->Replace(players_.Observer(), player, slot,
                                        gameinterop::MakeMemberName(request.ability()).hash,
                                        upgrades, **definitions, *create);
      !replaced || !old) {
    return replaced;
  }

  // Carry the old ability's progress, unless the slot still holds it.
  const auto created = AbilityIn(player, slot);
  if (!created) {
    return std::unexpected(created.error());
  }
  if (!*created || (*created)->handle == old->handle) {
    return {};
  }
  auto fresh = **created;
  CarryTimers(*old, fresh);
  return players_.Observer().ApplyAbilityTimers(player, std::span(&fresh, 1));
}

std::expected<std::optional<gameinterop::PawnObserver::Ability>, std::string> Heroes::AbilityIn(
    int32_t player, uint16_t slot) {
  const auto owned = players_.Observer().CurrentAbilitiesForSlot(player);
  if (!owned) {
    return std::unexpected(owned.error());
  }
  const auto found = std::ranges::find(*owned, slot, &gameinterop::PawnObserver::Ability::slot);
  return found == owned->end() ? std::nullopt : std::optional(*found);
}

std::expected<Heroes::LiveAbilities, std::string> Heroes::OwnedAbilities(int32_t slot) {
  auto definitions = services_.Abilities();
  if (!definitions) {
    return std::unexpected(definitions.error());
  }
  if (auto pawn = players_.LivePawn(slot); !pawn) {
    return std::unexpected(pawn.error());
  }
  auto abilities = players_.Observer().CurrentAbilitiesForSlot(slot);
  if (!abilities) {
    return std::unexpected(abilities.error());
  }
  return LiveAbilities{.definitions = *definitions, .abilities = std::move(*abilities)};
}

std::expected<gameinterop::PawnObserver::Ability, std::string> Heroes::OwnedAbility(
    int32_t slot, std::string_view name) {
  auto live = OwnedAbilities(slot);
  if (!live) {
    return std::unexpected(live.error());
  }

  // Find the owned ability with that name.
  for (const auto& ability : live->abilities) {
    const auto definition = live->definitions->Find(ability.subclass_id);
    if (definition && definition->name == name) {
      return ability;
    }
  }
  return std::unexpected("the hero has no ability named " + std::string(name));
}

}  // namespace modlock::wasm
