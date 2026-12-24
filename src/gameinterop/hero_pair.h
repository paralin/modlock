#pragma once

#include "modlock/export.h"

namespace modlock::gameinterop {

// HeroPair is how an attacker stands to a hero on its own team in
// free-for-all.
enum class HeroPair {
  // The attacker belongs to no hero, as a trooper does.
  kNone,
  // The attacker is the target, or one of the target's summons.
  kSelf,
  // The attacker is another hero, or another hero's summon.
  kRivals,
};

// HeroLookup reads the facts a pair is decided from.
struct HeroLookup {
  // IsHero returns whether a non-null entity is a hero.
  bool (*is_hero)(void* entity);
  // Owner returns the entity that owns a non-null entity, or null.
  void* (*owner)(void* entity);
  // Team returns a non-null entity's team number.
  int (*team)(void* entity);
};

// HeroBehind returns entity when it is a hero, else the hero that owns it
// through at most four owners, or null when no hero does. A null entity gives
// null.
MODLOCK_API void* HeroBehind(void* entity, const HeroLookup& lookup);

// Belongs returns whether entity is owner, or owner owns it through at most four
// owners. It asks nothing about heroes. Either may be null, which gives false.
MODLOCK_API bool Belongs(void* entity, void* owner, const HeroLookup& lookup);

// AuraHero returns the hero an aura must not treat as its enemy: the carrier
// when it is a hero, else the hero behind caster, the entity that cast the
// aura, else the hero behind the carrier. It returns null when no hero is
// behind either.
MODLOCK_API void* AuraHero(void* carrier, void* caster, const HeroLookup& lookup);

// PairOf decides how attacker stands to target, a hero the game calls friendly
// to team. It is the only place that says who is whose enemy in free-for-all.
// The pair says nothing about another team's view of target, so an attacker on
// another team gives kNone. A null entity and a target that is no hero give
// kNone too.
MODLOCK_API HeroPair PairOf(void* attacker, void* target, int team, const HeroLookup& lookup);

}  // namespace modlock::gameinterop
