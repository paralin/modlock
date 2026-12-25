#include "src/gameinterop/hero_pair.h"

#include <gtest/gtest.h>

namespace modlock::gameinterop {
namespace {

// Entity is a stand-in for a game entity.
struct Entity {
  bool hero = false;
  Entity* owner = nullptr;
  int team = 2;
};

constexpr HeroLookup kLookup{
    [](void* entity) { return static_cast<Entity*>(entity)->hero; },
    [](void* entity) -> void* { return static_cast<Entity*>(entity)->owner; },
    [](void* entity) { return static_cast<Entity*>(entity)->team; },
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

TEST(HeroPairTest, BelongsFollowsOwnersWithoutAskingForAHero) {
  static int asked = 0;
  constexpr HeroLookup counted{
      [](void*) { return ++asked > 0; },
      kLookup.owner,
      kLookup.team,
  };
  Entity hero{true};
  Entity rival{true};
  Entity turret{false, &hero};
  Entity bolt{false, &turret};
  EXPECT_TRUE(Belongs(&hero, &hero, counted));
  EXPECT_TRUE(Belongs(&bolt, &hero, counted));
  EXPECT_FALSE(Belongs(&bolt, &rival, counted));
  EXPECT_FALSE(Belongs(nullptr, &hero, counted));
  EXPECT_FALSE(Belongs(&hero, nullptr, counted));

  // A loop of owners ends.
  Entity loop;
  loop.owner = &loop;
  EXPECT_FALSE(Belongs(&loop, &hero, counted));
  EXPECT_EQ(asked, 0);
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
