//go:build deps_only

#include <algorithm>
#include <cstdint>
#include <functional>
#include <optional>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "modlock/gameinterop/entity_abi.h"
#include "wasm/wasm_plugin.h"

// What a mod hears of the game's fights, and the hits it rules.
namespace modlock::wasm {

namespace {

// kModifierEventPrefix starts every EModifierEvent name; a mod may leave it
// out.
constexpr std::string_view kModifierEventPrefix = "MODIFIER_EVENT_";

}  // namespace

bool WasmPlugin::WantsCombat() const {
  return wants_.damage() || wants_.damaged() || wants_.kills() || wants_.casts() ||
         wants_.heals() || wants_.levels() || wants_.melees() || wants_.parries() ||
         !wants_.modifier_events().empty() || game_.Moving() || scope_.Limited();
}

void WasmPlugin::ListenToCombat() {
  // Listen once in a game.
  if (combat_.Active() || !instance_ || combat_unavailable_ || !GameOpen() || !WantsCombat()) {
    return;
  }

  // A mod that wants damage can block or change each hit, and a limited one
  // blocks each hit between its players and others.
  std::function<bool(const gameinterop::DamageContactEvent&)> suppress;
  gameinterop::AdjustDamage adjust;
  if (wants_.damage() || scope_.Limited()) {
    suppress = [this](const gameinterop::DamageContactEvent& contact) {
      return Hit(contact);
    };
  }
  if (wants_.damage()) {
    adjust = [this](const gameinterop::DamageContactEvent&, float& amount) {
      if (adjusted_) {
        amount = *std::exchange(adjusted_, std::nullopt);
      }
    };
  }

  // Subscribe to combat.
  auto combat = engine_->OnCombat(
      [this, wants = wants_](const gameinterop::CombatEvent& event) { fought_.Push(event, wants); },
      std::move(suppress), std::move(adjust));
  if (!combat) {
    // The hook installs from the game's code, so it fails the same way until
    // the next world; trying again on every frame would only repeat the log.
    combat_unavailable_ = true;
    Log("damage events are unavailable: " + combat.error());
    return;
  }
  combat_ = std::move(*combat);
  WatchModifierEvents();
}

void WasmPlugin::WatchModifierEvents() {
  for (const auto& name : wants_.modifier_events()) {
    const auto full =
        name.starts_with(kModifierEventPrefix) ? name : std::string(kModifierEventPrefix) + name;
    auto id = engine_->WatchModifierEvent(full);
    if (!id) {
      Log("modifier event " + name + " is unavailable: " + id.error());
      continue;
    }

    // An event named twice, with and without the prefix, keeps one watch and
    // answers to both names.
    if (!fought_.Watch(*id, name)) {
      engine_->UnwatchModifierEvent(*id);
    }
  }
}

bool WasmPlugin::Hit(const gameinterop::DamageContactEvent& contact) {
  // Forget the last adjustment.
  adjusted_.reset();

  // The mod rules only hits it hears, and blocks those that cross its scope.
  switch (Contact(contact.attacker_handle, contact.victim_handle)) {
    case PlayerScope::Contact::kBlock:
      return true;
    case PlayerScope::Contact::kPass:
      return false;
    case PlayerScope::Contact::kHear:
      break;
  }
  if (!wants_.damage()) {
    return false;
  }

  // Describe the hit to the mod.
  wasm::combat::DamageEvent event;
  event.set_victim(contact.victim_handle);
  event.set_attacker(contact.attacker_handle);
  event.set_inflictor(contact.inflictor_handle == UINT32_MAX ? 0 : contact.inflictor_handle);
  event.set_ability(contact.ability_handle);
  event.set_flags(contact.flags);
  event.set_hit_group(contact.hit_group);
  event.set_amount(contact.amount);

  // A hit the mod's own damage request causes arrives while the mod runs, and
  // the instance refuses it; the hit goes through unchanged.
  auto result = mod_.Damage(event);
  if (!result) {
    return false;
  }
  if (result->block()) {
    return true;
  }
  if (result->has_amount()) {
    adjusted_ = result->amount();
  }
  return false;
}

PlayerScope::Contact WasmPlugin::Contact(uint32_t attacker, uint32_t victim) const {
  // Only a limited mod pays for the players' slots.
  if (!scope_.Limited()) {
    return PlayerScope::Contact::kHear;
  }
  return scope_.Hit(game_.SlotOfPawn(attacker), game_.SlotOfPawn(victim));
}

void WasmPlugin::DeliverDamaged() {
  for (const auto& hit : fought_.TakeHits()) {
    // Stop once the mod is gone.
    if (!instance_) {
      return;
    }

    // Tell the mod about each hit it hears.
    if (Contact(hit.attacker_handle, hit.victim_handle) != PlayerScope::Contact::kHear) {
      continue;
    }
    if (wants_.damaged()) {
      wasm::combat::DamagedEvent event;
      event.set_victim(hit.victim_handle);
      event.set_attacker(hit.attacker_handle);
      event.set_ability(hit.ability_handle);
      event.set_health_lost(hit.health_lost);
      event.set_health_before(hit.health_before);
      event.set_dealt(hit.damage_dealt);
      static_cast<void>(mod_.Damaged(event));
    }

    // A hit that removed all the health its victim had left killed it.
    if (!instance_ || !wants_.kills() || hit.health_before <= 0 ||
        hit.health_lost < hit.health_before) {
      continue;
    }
    wasm::combat::KillEvent kill;
    kill.set_victim(hit.victim_handle);
    kill.set_victim_player(SlotOf(hit.victim_handle));
    kill.set_attacker(EntityOf(hit.attacker_handle));
    kill.set_attacker_player(SlotOf(hit.attacker_handle));
    kill.set_ability(EntityOf(hit.ability_handle));
    static_cast<void>(mod_.Killed(kill));
  }
}

void WasmPlugin::DeliverCombat() {
  // Tell the mod about each cast it hears, until it is gone.
  const auto fights = fought_.TakeFights();
  for (const auto& cast : fights.casts) {
    if (!instance_) {
      return;
    }
    if (Serves(cast.caster_handle)) {
      static_cast<void>(mod_.AbilityCast(
          game_.Cast(cast.caster_handle, cast.ability_handle, cast.target_handle)));
    }
  }

  // Then about each heal, level, swing and parry.
  for (const auto& event : fights.typed) {
    if (!instance_) {
      return;
    }
    if (event.heal) {
      Deliver(*event.heal);
    } else if (event.level) {
      Deliver(*event.level);
    } else if (event.melee) {
      Deliver(*event.melee);
    } else if (event.parry) {
      Deliver(*event.parry);
    }
  }

  // Then about each watched event.
  for (const auto& event : fights.fired) {
    if (const auto names = fights.watched.find(event.id); names != fights.watched.end()) {
      Deliver(event, names->second);
    }
  }
}

void WasmPlugin::Deliver(const gameinterop::HealedEvent& heal) {
  if (!Serves(heal.target_handle) && !Serves(heal.healer_handle)) {
    return;
  }
  wasm::combat::HealEvent event;
  event.set_target(EntityOf(heal.target_handle));
  event.set_target_player(SlotOf(heal.target_handle));
  event.set_healer(EntityOf(heal.healer_handle));
  event.set_healer_player(SlotOf(heal.healer_handle));
  event.set_ability(EntityOf(heal.ability_handle));
  event.set_applied(heal.applied);
  event.set_requested(heal.requested);
  static_cast<void>(mod_.Healed(event));
}

void WasmPlugin::Deliver(const gameinterop::LevelChangedEvent& level) {
  if (!Serves(level.hero_handle)) {
    return;
  }
  wasm::combat::LevelEvent event;
  event.set_hero(EntityOf(level.hero_handle));
  event.set_player(SlotOf(level.hero_handle));
  event.set_level(level.level);
  static_cast<void>(mod_.LevelChanged(event));
}

void WasmPlugin::Deliver(const gameinterop::MeleeEvent& melee) {
  if (!Serves(melee.attacker_handle) &&
      std::ranges::none_of(melee.hit_handles, [this](uint32_t hit) { return Serves(hit); })) {
    return;
  }
  wasm::combat::MeleeEvent event;
  event.set_attacker(EntityOf(melee.attacker_handle));
  event.set_attacker_player(SlotOf(melee.attacker_handle));
  event.set_heavy(melee.heavy);
  for (const auto hit : melee.hit_handles) {
    event.add_hits(EntityOf(hit));
  }
  static_cast<void>(mod_.Melee(event));
}

void WasmPlugin::Deliver(const gameinterop::ParryEvent& parry) {
  if (!Serves(parry.parrier_handle) && !Serves(parry.attacker_handle)) {
    return;
  }
  wasm::combat::ParryEvent event;
  event.set_parrier(EntityOf(parry.parrier_handle));
  event.set_player(SlotOf(parry.parrier_handle));
  event.set_attacker(EntityOf(parry.attacker_handle));
  event.set_attacker_player(SlotOf(parry.attacker_handle));
  static_cast<void>(mod_.Parried(event));
}

void WasmPlugin::Deliver(const gameinterop::ModifierFiredEvent& fired,
                         const std::vector<std::string>& names) {
  if (!Serves(fired.caster_handle) && !Serves(fired.target_handle)) {
    return;
  }
  wasm::combat::ModifierFiredEvent event;
  event.set_caster(EntityOf(fired.caster_handle));
  event.set_player(SlotOf(fired.caster_handle));
  event.set_target(EntityOf(fired.target_handle));
  event.set_ability(EntityOf(fired.ability_handle));
  for (const auto& name : names) {
    if (!instance_) {
      return;
    }
    event.set_name(name);
    static_cast<void>(mod_.ModifierFired(event));
  }
}

void WasmPlugin::Sample(wasm::FrameEvent& frame) {
  // Sample once per tick.
  if (frame.tick() == sampled_) {
    return;
  }
  sampled_ = frame.tick();

  // Sample movement while the mod moves players.
  const auto facts = fought_.TakeFacts();
  if (!game_.Moving()) {
    return;
  }
  for (auto& sample : game_.Movement(facts)) {
    *frame.add_movement() = std::move(sample);
  }
  const auto observed = engine_->ObservedInteractions();
  if (observed.pickups) {
    frame.add_interactions(wasm::movement::INTERACTION_KIND_PICKUP_COLLECTED);
  }
  if (observed.breaks) {
    frame.add_interactions(wasm::movement::INTERACTION_KIND_PROP_BROKEN);
  }
}

bool WasmPlugin::Serves(uint32_t entity) const {
  if (!scope_.Limited()) {
    return true;
  }
  const auto slot = game_.SlotOfPawn(entity);
  return slot && scope_.Serves(*slot);
}

uint32_t WasmPlugin::EntityOf(uint32_t handle) {
  return handle == gameinterop::kInvalidEHandleIndex ? 0 : handle;
}

int32_t WasmPlugin::SlotOf(uint32_t handle) const {
  return game_.SlotOfPawn(handle).value_or(-1);
}

}  // namespace modlock::wasm
