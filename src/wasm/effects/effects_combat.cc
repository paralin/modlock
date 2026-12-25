//go:build deps_only

#include "modlock/gameinterop/native_memory.h"
#include "wasm/effects/effects.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"

namespace modlock::wasm {

std::expected<void, std::string> Effects::Damage(const combat::HitOptions& request) {
  // Resolve the damage service and the victim.
  auto damage = services_.Damage();
  if (!damage) {
    return std::unexpected(damage.error());
  }
  auto victim = Combatant(request.victim());
  if (!victim) {
    return std::unexpected(victim.error());
  }

  // A hit nobody dealt is a hazard: it may kill and credits no one.
  if (request.attacker() == 0) {
    return (*damage)->Hazard(*victim, request.amount());
  }

  auto sources =
      ResolveSources(request.attacker(), request.inflictor(),
                     request.has_ability() ? std::optional(request.ability()) : std::nullopt);
  if (!sources) {
    return std::unexpected(sources.error());
  }
  const int32_t hit_group = request.has_hit_group() ? request.hit_group() : -1;
  return (*damage)->Hit(*victim, sources->inflictor, sources->attacker, sources->ability,
                        request.amount(), hit_group);
}

std::expected<Effects::Sources, std::string> Effects::ResolveSources(
    uint32_t attacker, uint32_t inflictor, std::optional<uint32_t> ability) {
  // Find the attacker and what it used.
  auto dealer = LiveEntity(attacker);
  if (!dealer) {
    return std::unexpected(dealer.error());
  }
  auto weapon = inflictor == 0 ? dealer : LiveEntity(inflictor);
  if (!weapon) {
    return std::unexpected(weapon.error());
  }

  // Find the ability, if one dealt it.
  Sources sources{.attacker = *dealer, .inflictor = *weapon, .ability = nullptr};
  if (ability) {
    auto found = LiveEntity(*ability);
    if (!found) {
      return std::unexpected(found.error());
    }
    sources.ability = *found;
  }
  return sources;
}

std::expected<void*, std::string> Effects::Combatant(uint32_t handle) {
  // Damage events for the world, props or buildings crash clients.
  auto victim = LiveEntity(handle);
  if (!victim) {
    return std::unexpected(victim.error());
  }
  auto type = gameinterop::SchemaClassOfEntity(*victim, gameinterop::ReadNative);
  if (!type) {
    return std::unexpected(type.error());
  }
  if (!services_.Derives(*type, "CBaseCombatCharacter")) {
    return std::unexpected("the victim is a " + std::string(gameinterop::SchemaClassNameOf(*type)) +
                           ", not a hero or unit");
  }
  return *victim;
}

std::expected<void, std::string> Effects::KillEntity(const combat::KillOptions& request) {
  // Resolve a live combat entity before invoking the game's death path.
  auto damage = services_.Damage();
  if (!damage) {
    return std::unexpected(damage.error());
  }
  auto victim = Combatant(request.victim());
  if (!victim) {
    return std::unexpected(victim.error());
  }
  if (request.attacker() == 0) {
    return (*damage)->Kill(*victim);
  }

  auto sources =
      ResolveSources(request.attacker(), request.inflictor(),
                     request.ability() == 0 ? std::nullopt : std::optional(request.ability()));
  if (!sources) {
    return std::unexpected(sources.error());
  }
  return (*damage)->Kill(*victim, sources->attacker, sources->inflictor, sources->ability);
}

}  // namespace modlock::wasm
