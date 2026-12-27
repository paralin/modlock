// Contract tests for how the pawn observer changes a player's hero and team when
// the game may refuse the hero, over the same recorded entity images.
#include <array>
#include <cstdint>
#include <cstring>
#include <expected>
#include <string>
#include <vector>

#include "gtest/gtest.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "tests/pawn_observer_fixture.h"

namespace pawn_observer_test {

namespace {

// HeroChange is a player whose game accepts or refuses heroes as it does: a
// hero loads in a field of its own, and a change of team strips a hero.
struct HeroChange {
  static constexpr size_t kLoadingField = 0xc0;
  static constexpr size_t kNoSpawnField = 0xc4;
  static inline HeroChange* active = nullptr;

  Fixture fixture;
  Instance hero{};
  std::array<void*, 106> table{};
  void* table_ptr = table.data();
  std::vector<std::string> steps;
  bool refuse = false;

  HeroChange(int player_team, int pawn_team, uint32_t spawned) {
    // Seat the player on their hero pawn.
    active = this;
    fixture.occupied = true;
    fixture.generation = 3;
    fixture.controller[kTeamField] = static_cast<unsigned char>(player_team);
    hero[kTeamField] = static_cast<unsigned char>(pawn_team);
    Set(kHeroField, spawned);
    fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);
    fixture.image.SetIdentity(3, hero.data(), 8, 0);
    const auto handle = HandleOf(3, 8);
    std::memcpy(fixture.controller.data() + kHeroHandleField, &handle, sizeof(handle));

    // The controller's team change strips the hero of the pawn it moves.
    table[105] = reinterpret_cast<void*>(+[](void* controller, int team) {
      active->steps.push_back("team:" + std::to_string(team));
      static_cast<unsigned char*>(controller)[kTeamField] = static_cast<unsigned char>(team);
      active->hero[kTeamField] = static_cast<unsigned char>(team);
      active->Strip();
    });
    std::memcpy(fixture.controller.data(), &table_ptr, sizeof(table_ptr));
  }

  ~HeroChange() { active = nullptr; }

  void Set(size_t field, uint32_t value) {
    std::memcpy(hero.data() + field, &value, sizeof(value));
  }

  uint32_t Get(size_t field) const {
    uint32_t value = 0;
    std::memcpy(&value, hero.data() + field, sizeof(value));
    return value;
  }

  // Strip clears both heroes of a pawn whose hero has spawned, and no other.
  void Strip() {
    if (Get(kHeroField)) {
      Set(kHeroField, 0);
      Set(kLoadingField, 0);
    }
  }

  PawnObserver::Seams Seams() {
    auto seams = HeroSeamsFor(fixture);
    seams.layout = [layout = *seams.layout()]() -> std::expected<EntityLayout, std::string> {
      auto with_loading = layout;
      with_loading.loading_hero_id = kLoadingField;
      with_loading.no_spawn_hero_id = kNoSpawnField;
      return with_loading;
    };
    return seams;
  }

  static modlock::gameinterop::PlayerSelectionCalls Calls() {
    modlock::gameinterop::PlayerSelectionCalls calls;
    calls.create_pawn = +[](void*, int) -> void* {
      return nullptr;
    };
    calls.select_hero = +[](void*, void* definition) {
      // The game changes nothing for a hero it refuses or the pawn has.
      const auto id = *static_cast<uint32_t*>(definition);
      active->steps.push_back("hero:" + std::to_string(id));
      if (active->refuse || id == active->Get(kHeroField) || id == active->Get(kLoadingField)) {
        return;
      }
      active->Strip();
      active->Set(kLoadingField, id);
    };
    calls.change_pawn_team = +[](void* pawn, int team) {
      active->steps.push_back("pawn:" + std::to_string(team));
      static_cast<unsigned char*>(pawn)[kTeamField] = static_cast<unsigned char>(team);
      active->Strip();
    };
    return calls;
  }
};

TEST(PawnObserver, RefusedHeroKeepsThePlayersHeroAndTeam) {
  // A player stands on hero 1, and the game refuses hero 13 on the other team.
  uint32_t definition = 13;
  HeroChange change{2, 2, 1};
  change.refuse = true;
  PawnObserver observer{change.Seams()};
  const auto refused =
      observer.SelectPlayer(0, change.fixture.xuid, 3, 3, {&definition, 13}, HeroChange::Calls());
  ASSERT_FALSE(refused);
  EXPECT_NE(refused.error().find("refused"), std::string::npos);

  // Nothing about the player changed.
  EXPECT_EQ(change.Get(kHeroField), 1u);
  EXPECT_EQ(change.fixture.controller[kTeamField], 2);
  EXPECT_EQ(change.steps, (std::vector<std::string>{"hero:13"}));

  // A refusal on the player's own team is an error too.
  EXPECT_FALSE(
      observer.SelectPlayer(0, change.fixture.xuid, 3, 2, {&definition, 13}, HeroChange::Calls()));
  EXPECT_EQ(change.Get(kHeroField), 1u);
}

TEST(PawnObserver, HeroAnotherPlayerHasStaysWithAPlayerWhoAsksToChangeTeams) {
  // Two players stand on hero 13, which the game gives to only one player.
  uint32_t definition = 13;
  const auto calls = [](bool duplicates) {
    auto calls = HeroChange::Calls();
    calls.duplicate_heroes_allowed = duplicates ? +[] { return true; } : +[] { return false; };
    return calls;
  };
  Instance other_controller{};
  Instance other_hero{};
  const auto handle = HandleOf(4, 9);
  std::memcpy(other_controller.data() + kHeroHandleField, &handle, sizeof(handle));
  const auto join = [&](HeroChange& change) {
    change.fixture.image.SetIdentity(2, other_controller.data(), 1, 0);
    change.fixture.image.SetIdentity(4, other_hero.data(), 9, 0);
    return change.Seams();
  };

  // The game counts a hero that spawned, one that loads and one that will not
  // spawn. The other player has no connection, as one who dropped.
  for (const auto field : {HeroChange::kNoSpawnField, HeroChange::kLoadingField, kHeroField}) {
    other_hero.fill(0);
    std::memcpy(other_hero.data() + field, &definition, sizeof(definition));
    HeroChange change{2, 2, 13};
    PawnObserver observer{join(change)};
    EXPECT_FALSE(
        observer.SelectPlayer(0, change.fixture.xuid, 3, 3, {&definition, 13}, calls(false)));
    EXPECT_EQ(change.Get(kHeroField), 13u);
    EXPECT_TRUE(change.steps.empty());
  }

  // The team change would strip a hero the game then refuses, so neither a
  // controller nor a pawn on the other team moves.
  for (const int controller_team : {2, 3}) {
    HeroChange change{controller_team, 2, 13};
    PawnObserver observer{join(change)};
    const auto refused =
        observer.SelectPlayer(0, change.fixture.xuid, 3, 3, {&definition, 13}, calls(false));
    ASSERT_FALSE(refused);
    EXPECT_NE(refused.error().find("refused"), std::string::npos);
    EXPECT_EQ(change.Get(kHeroField), 13u);
    EXPECT_EQ(change.hero[kTeamField], 2);
    EXPECT_TRUE(change.steps.empty());
  }

  // An entity in a player's place that is no controller has no hero.
  {
    HeroChange change{2, 2, 13};
    auto seams = join(change);
    seams.player_controller = [&](void* entity) {
      return entity != other_controller.data();
    };
    PawnObserver observer{seams};
    EXPECT_TRUE(
        observer.SelectPlayer(0, change.fixture.xuid, 3, 3, {&definition, 13}, calls(false)));
  }

  // The player moves where duplicates are allowed.
  HeroChange change{2, 2, 13};
  PawnObserver observer{join(change)};
  ASSERT_TRUE(observer.SelectPlayer(0, change.fixture.xuid, 3, 3, {&definition, 13}, calls(true)));
  EXPECT_EQ(change.Get(HeroChange::kLoadingField), 13u);
  EXPECT_EQ(change.steps, (std::vector<std::string>{"team:3", "hero:13"}));
}

TEST(PawnObserver, HeroSelectionLeavesAHeroOnTheWantedTeam) {
  // Another hero on the other team loads through the team change.
  uint32_t definition = 13;
  {
    HeroChange change{2, 2, 1};
    PawnObserver observer{change.Seams()};
    ASSERT_TRUE(observer.SelectPlayer(0, change.fixture.xuid, 3, 3, {&definition, 13},
                                      HeroChange::Calls()));
    EXPECT_EQ(change.Get(HeroChange::kLoadingField), 13u);
    EXPECT_EQ(change.hero[kTeamField], 3);
  }

  // The team change strips the same hero, which is selected again.
  {
    HeroChange change{2, 2, 13};
    PawnObserver observer{change.Seams()};
    ASSERT_TRUE(observer.SelectPlayer(0, change.fixture.xuid, 3, 3, {&definition, 13},
                                      HeroChange::Calls()));
    EXPECT_EQ(change.Get(HeroChange::kLoadingField), 13u);
    EXPECT_EQ(change.steps, (std::vector<std::string>{"team:3", "hero:13"}));
  }

  // A pawn the controller's change missed joins the team before its hero.
  {
    HeroChange change{2, 0, 0};
    PawnObserver observer{change.Seams()};
    ASSERT_TRUE(observer.SelectPlayer(0, change.fixture.xuid, 3, 2, {&definition, 13},
                                      HeroChange::Calls()));
    EXPECT_EQ(change.hero[kTeamField], 2);
    EXPECT_EQ(change.Get(HeroChange::kLoadingField), 13u);
    EXPECT_EQ(change.steps, (std::vector<std::string>{"pawn:2", "hero:13"}));
  }
}

TEST(PawnObserver, RespawnWaitsForTheHeroAndJoinsItsTeam) {
  static int respawned = 0;
  respawned = 0;
  const auto respawn = +[](void* pawn, bool) {
    EXPECT_EQ(static_cast<unsigned char*>(pawn)[kTeamField], 2);
    ++respawned;
  };

  // The move keeps the hero while the controller's teardown flag is clear.
  constexpr size_t flag = 0xf0;
  const modlock::gameinterop::ChangeTeamKeepingHero change_team{
      .controller = +[](void*, int) { ADD_FAILURE() << "the controller moved"; },
      .pawn =
          +[](void* pawn, int team) {
            EXPECT_EQ(HeroChange::active->fixture.controller[flag], 0);
            static_cast<unsigned char*>(pawn)[kTeamField] = static_cast<unsigned char>(team);
          },
      .keep_hero = flag,
  };

  // A hero that still loads is refused.
  HeroChange change{2, 0, 0};
  change.fixture.controller[flag] = 1;
  change.Set(HeroChange::kLoadingField, 13);
  PawnObserver observer{change.Seams()};
  const auto loading = observer.RespawnPlayer(0, 3, respawn, change_team);
  ASSERT_FALSE(loading);
  EXPECT_NE(loading.error().find("loading"), std::string::npos);

  // Once spawned, it joins its player's team and respawns with its hero.
  change.Set(HeroChange::kLoadingField, 0);
  change.Set(kHeroField, 13);
  EXPECT_FALSE(observer.RespawnPlayer(0, 3, respawn, {}));
  EXPECT_EQ(respawned, 0);
  ASSERT_TRUE(observer.RespawnPlayer(0, 3, respawn, change_team));
  EXPECT_EQ(respawned, 1);
  EXPECT_EQ(change.Get(kHeroField), 13u);
  EXPECT_EQ(change.fixture.controller[flag], 1);

  // A player on no team has none to respawn on.
  change.fixture.controller[kTeamField] = 0;
  EXPECT_FALSE(observer.RespawnPlayer(0, 3, respawn, change_team));
  EXPECT_EQ(respawned, 1);
}

TEST(PawnObserver, TeamChangeRepairsAPawnWhoseControllerAlreadyAgrees) {
  // Give the connection a controller on team 3 and its unchanged hero on team 2.
  static Fixture* active = nullptr;
  static int moves = 0;
  static int repairs = 0;
  Fixture fixture;
  Instance hero{};
  active = &fixture;
  moves = 0;
  repairs = 0;

  // The fixture teardown flag is separate from the real game's byte offset.
  constexpr size_t flag = 0xf0;
  fixture.occupied = true;
  fixture.generation = 3;
  fixture.controller[kTeamField] = 3;
  fixture.controller[flag] = 1;
  hero[kTeamField] = 2;
  hero[0xf1] = 0x5a;

  // Register the hero and bind it to this controller.
  fixture.image.SetIdentity(1, fixture.controller.data(), 1, 0);
  fixture.image.SetIdentity(2, hero.data(), 7, 0);
  const auto handle = HandleOf(2, 7);
  std::memcpy(fixture.controller.data() + kHeroHandleField, &handle, sizeof(handle));
  std::memcpy(fixture.controller.data() + kPawnHandleField, &handle, sizeof(handle));
  PawnObserver observer{HeroSeamsFor(fixture)};

  // Model the native controller early-out, then the pawn's native transition.
  modlock::gameinterop::ChangeTeamKeepingHero change{
      .controller =
          +[](void* entity, int team) {
            if (static_cast<unsigned char*>(entity)[kTeamField] != team) {
              ++moves;
              static_cast<unsigned char*>(entity)[kTeamField] = static_cast<unsigned char>(team);
            }
          },
      .pawn =
          +[](void* entity, int team) {
            EXPECT_EQ(active->controller[flag], 0);
            ++repairs;
            static_cast<unsigned char*>(entity)[kTeamField] = static_cast<unsigned char>(team);
          },
      .keep_hero = flag,
  };

  // A matching controller must not suppress repair of the mismatched pawn.
  ASSERT_TRUE(observer.MovePlayer(0, 3, 3, change));
  EXPECT_EQ(moves, 0);
  EXPECT_EQ(repairs, 1);
  EXPECT_EQ(hero[kTeamField], 3);
  EXPECT_EQ(fixture.controller[flag], 1);
  EXPECT_EQ(hero[0xf1], 0x5a);

  // Both teams already match, so the next call performs no native work.
  ASSERT_TRUE(observer.MovePlayer(0, 3, 3, change));
  EXPECT_EQ(repairs, 1);

  // A normal move still updates the controller and its same hero in place.
  ASSERT_TRUE(observer.MovePlayer(0, 3, 2, change));
  EXPECT_EQ(moves, 1);
  EXPECT_EQ(repairs, 2);
  EXPECT_EQ(hero[kTeamField], 2);
  EXPECT_EQ(hero[0xf1], 0x5a);
  active = nullptr;
}

}  // namespace

}  // namespace pawn_observer_test
