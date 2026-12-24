//go:build deps_only

#include "modlock/gameinterop/native_memory.h"
#include "try.h"
#include "wasm/combat/effects.h"
#include "wasm/core/services.h"
#include "wasm/core/values.h"

namespace modlock::wasm {

Result<> Effects::Damage(const combat::HitOptions& request) {
  // Resolve the damage service and the victim.
  MODLOCK_TRY(damage, services_.damage());
  MODLOCK_TRY(victim, Combatant(request.victim()));

  // A hit nobody dealt is a hazard: it may kill and credits no one.
  if (request.attacker() == 0) {
    return (*damage)->Hazard(*victim, request.amount());
  }

  // Resolve who dealt the hit and with what.
  MODLOCK_TRY(attacker, LiveEntity(request.attacker()));
  MODLOCK_TRY(inflictor, request.inflictor() == 0 ? attacker : LiveEntity(request.inflictor()));
  const int32_t hit_group = request.has_hit_group() ? request.hit_group() : -1;
  void* ability = nullptr;
  if (request.has_ability()) {
    MODLOCK_TRY(found, LiveEntity(request.ability()));
    ability = *found;
  }
  return (*damage)->Hit(*victim, *inflictor, *attacker, ability, request.amount(), hit_group);
}

Result<void*> Effects::Combatant(uint32_t handle) {
  // Damage events for the world, props or buildings crash clients.
  MODLOCK_TRY(victim, LiveEntity(handle));
  MODLOCK_TRY(type, gameinterop::SchemaClassOfEntity(*victim, gameinterop::ReadNative));
  if (!services_.Derives(*type, "CBaseCombatCharacter")) {
    return std::unexpected("the victim is a " + std::string(gameinterop::SchemaClassNameOf(*type)) +
                           ", not a hero or unit");
  }
  return *victim;
}

Result<> Effects::KillEntity(const combat::KillOptions& request) {
  // Resolve a live combat entity before invoking the game's death path.
  MODLOCK_TRY(damage, services_.damage());
  MODLOCK_TRY(victim, Combatant(request.victim()));
  if (request.attacker() == 0) {
    return (*damage)->Kill(*victim);
  }

  // Preserve generation-checked source handles; stale sources cannot get credit.
  MODLOCK_TRY(attacker, LiveEntity(request.attacker()));
  MODLOCK_TRY(inflictor, request.inflictor() == 0 ? attacker : LiveEntity(request.inflictor()));
  void* ability = nullptr;
  if (request.ability() != 0) {
    MODLOCK_TRY(found, LiveEntity(request.ability()));
    ability = *found;
  }
  return (*damage)->Kill(*victim, *attacker, *inflictor, ability);
}

}  // namespace modlock::wasm
