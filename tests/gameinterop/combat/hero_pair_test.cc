#include "src/gameinterop/hero_pair.h"

#include <gtest/gtest.h>

namespace modlock::gameinterop {
namespace {

// Entity is a stand-in for a game entity.
struct Entity {
  bool hero = false;
  Entity* owner = nullptr;
  int team = 2;
  int squad = 0;
};

constexpr HeroLookup kLookup{
    [](void* entity) { return static_cast<Entity*>(entity)->hero; },
    [](void* entity) -> void* { return static_cast<Entity*>(entity)->owner; },
    [](void* entity) { return static_cast<Entity*>(entity)->team; },
    [](void* hero, void* other) {
      const int squad = static_cast<Entity*>(hero)->squad;
      return squad != 0 && squad == static_cast<Entity*>(other)->squad;
    },
};

HeroPair Pair(Entity* attacker, Entity* target) {
  return PairOf(attacker, target, 2, kLookup);
}

TEST(HeroPairTest, TwoHeroesAreRivalsAndAHeroIsNotItsOwn) {
  Entity hero{true};
  Entity other{true};
  EXPECT_EQ(Pair(&hero, &other), HeroPair::kRivals);
  EXPECT_EQ(Pair(&hero, &hero), HeroPair::kSelf);
}

TEST(HeroPairTest, SummonStandsWhereItsHeroStands) {
  Entity hero{true};
  Entity other{true};
  Entity turret{false, &hero};
  Entity shot{false, &turret};
  EXPECT_EQ(Pair(&turret, &hero), HeroPair::kSelf);
  EXPECT_EQ(Pair(&shot, &hero), HeroPair::kSelf);
  EXPECT_EQ(Pair(&turret, &other), HeroPair::kRivals);
  EXPECT_EQ(Pair(&shot, &other), HeroPair::kRivals);
}

TEST(HeroPairTest, ASquadAndItsSummonsAreAllies) {
  Entity hero{.hero = true, .squad = 1};
  Entity ally{.hero = true, .squad = 1};
  Entity rival{.hero = true, .squad = 2};
  Entity alone{.hero = true};
  Entity turret{.owner = &ally};
  EXPECT_EQ(Pair(&ally, &hero), HeroPair::kAllies);
  EXPECT_EQ(Pair(&turret, &hero), HeroPair::kAllies);
  EXPECT_EQ(Pair(&turret, &ally), HeroPair::kSelf);
  EXPECT_EQ(Pair(&turret, &rival), HeroPair::kRivals);
  EXPECT_EQ(Pair(&alone, &hero), HeroPair::kRivals);
}

TEST(HeroPairTest, AnythingWithoutAHeroIsNoPair) {
  Entity hero{true};
  Entity trooper;
  Entity turret{false, &hero};
  Entity loop;
  loop.owner = &loop;
  EXPECT_EQ(Pair(&trooper, &hero), HeroPair::kNone);
  EXPECT_EQ(Pair(&loop, &hero), HeroPair::kNone);
  EXPECT_EQ(Pair(&hero, &turret), HeroPair::kNone);
  EXPECT_EQ(Pair(nullptr, &hero), HeroPair::kNone);
  EXPECT_EQ(Pair(&hero, nullptr), HeroPair::kNone);
}

TEST(HeroPairTest, AttackerOnAnotherTeamIsNoPair) {
  // Inside a check by a hero of team 2, the game asks how team 3 sees a hero of
  // team 3. They are friends, whatever the caster is.
  Entity caster{true};
  Entity turret{false, &caster};
  Entity target{true, nullptr, 3};
  EXPECT_EQ(PairOf(&caster, &target, 3, kLookup), HeroPair::kNone);
  EXPECT_EQ(PairOf(&turret, &target, 3, kLookup), HeroPair::kNone);

  // The same question from a hero of team 3 is about a rival.
  Entity rival{true, nullptr, 3};
  EXPECT_EQ(PairOf(&rival, &target, 3, kLookup), HeroPair::kRivals);
}

TEST(HeroPairTest, AuraSparesItsCarrierBeforeItsCaster) {
  Entity hero{true};
  Entity other{true};
  Entity turret{false, &hero};
  Entity orphan;
  EXPECT_EQ(AuraHero(&other, &hero, kLookup), &other);
  EXPECT_EQ(AuraHero(&orphan, &hero, kLookup), &hero);
  EXPECT_EQ(AuraHero(&turret, &other, kLookup), &other);
  EXPECT_EQ(AuraHero(&turret, nullptr, kLookup), &hero);
  EXPECT_EQ(AuraHero(&orphan, nullptr, kLookup), nullptr);
  EXPECT_EQ(AuraHero(nullptr, &hero, kLookup), &hero);
}

}  // namespace
}  // namespace modlock::gameinterop
