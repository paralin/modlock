#include "gameinterop/hero_pair.h"

namespace modlock::gameinterop {
namespace {

// A summon's projectile is two owners from its hero. The bound also ends a
// loop of owners.
constexpr int kMaxOwners = 4;

}  // namespace

void* HeroBehind(void* entity, const HeroLookup& lookup) {
  for (int owners = 0; entity != nullptr; ++owners) {
    if (lookup.is_hero(entity)) {
      return entity;
    }
    if (owners == kMaxOwners) {
      return nullptr;
    }
    entity = lookup.owner(entity);
  }
  return nullptr;
}

void* AuraHero(void* carrier, void* caster, const HeroLookup& lookup) {
  if (carrier != nullptr && lookup.is_hero(carrier)) {
    return carrier;
  }
  void* const hero = HeroBehind(caster, lookup);
  return hero != nullptr ? hero : HeroBehind(carrier, lookup);
}

HeroPair PairOf(void* attacker, void* target, int team, const HeroLookup& lookup) {
  if (attacker == nullptr || target == nullptr || lookup.team(attacker) != team ||
      !lookup.is_hero(target)) {
    return HeroPair::kNone;
  }
  void* const hero = HeroBehind(attacker, lookup);
  if (hero == nullptr) {
    return HeroPair::kNone;
  }
  if (hero == target) {
    return HeroPair::kSelf;
  }
  return lookup.allied(hero, target) ? HeroPair::kAllies : HeroPair::kRivals;
}

}  // namespace modlock::gameinterop
