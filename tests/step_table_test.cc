// Contract tests for the step table: mods serving different players each move
// their own players with their own step while the rest keep the game's own
// movement, a nested game's step wins over the game around it, a successor
// takes over from the game it replaces, a player moved to another mod takes
// its step on the next tick, and a stepper that leaves gives its players back.
// Scopes that cross without nesting warn, and two steps for every player are
// refused.
#include "wasm/step_table.h"

#include <cstdint>
#include <set>
#include <string>
#include <string_view>
#include <vector>

#include "gtest/gtest.h"

namespace {

using modlock::gameinterop::MovementCall;
using modlock::wasm::StepTable;

// Mod is a stepper serving a set of players, or every player, which records
// the slots it stepped.
struct Mod {
  std::string name;
  std::set<int32_t> players;
  bool everyone = false;
  std::vector<int32_t> stepped;

  // Register adds the mod's step to table.
  bool Register(StepTable& table) {
    auto set = table.Set(
        this, name, [this](int32_t slot) { return everyone || players.contains(slot); },
        [this](MovementCall& call) {
          stepped.push_back(call.slot);
          return true;
        });
    return set.has_value();
  }
};

// Tick steps each slot once, and returns the slots the game's own movement
// moved.
std::vector<int32_t> Tick(const StepTable& table, const std::vector<int32_t>& slots) {
  std::vector<int32_t> stock;
  for (auto slot : slots) {
    MovementCall call;
    call.slot = slot;
    if (!table.Step(call)) {
      stock.push_back(slot);
    }
  }
  return stock;
}

// Warnings collects the table's warnings.
struct Warnings {
  std::vector<std::string> lines;

  StepTable::Warn Sink() {
    return [this](std::string_view line) {
      lines.emplace_back(line);
    };
  }
};

TEST(StepTable, ScopedStepsCoexistWithStockMovement) {
  // Two mods step their own players; slots 4 and 5 serve a third, stock game.
  StepTable table;
  Mod skate{.name = "skate", .players = {0, 1}};
  Mod acro{.name = "acro", .players = {2, 3}};
  ASSERT_TRUE(skate.Register(table));
  ASSERT_TRUE(acro.Register(table));

  // Each mod steps only its players, and the rest move by the game's own.
  EXPECT_EQ(Tick(table, {0, 1, 2, 3, 4, 5}), (std::vector<int32_t>{4, 5}));
  EXPECT_EQ(skate.stepped, (std::vector<int32_t>{0, 1}));
  EXPECT_EQ(acro.stepped, (std::vector<int32_t>{2, 3}));

  // A slot outside the server's players is no one's.
  EXPECT_EQ(Tick(table, {-1, 64}), (std::vector<int32_t>{-1, 64}));
}

TEST(StepTable, TheInnermostGameSteps) {
  // A host's room serves every connected player, its stage the unseated ones,
  // and each seated game its own; all of them step.
  Warnings warnings;
  StepTable table(warnings.Sink());
  Mod room{.name = "room", .players = {0, 1, 2, 3, 4, 5, 6}};
  Mod stage{.name = "stage", .players = {4, 5, 6}};
  Mod skate{.name = "skate", .players = {0, 1}};
  Mod acro{.name = "acro", .players = {2, 3}};
  Mod sub{.name = "sub", .players = {6}};
  for (auto* mod : {&room, &stage, &skate, &acro, &sub}) {
    ASSERT_TRUE(mod->Register(table));
  }

  // Each player moves by the innermost game holding them, and nesting is no
  // conflict. A game the stage owns serves players the stage serves too.
  EXPECT_TRUE(Tick(table, {0, 1, 2, 3, 4, 5, 6}).empty());
  EXPECT_EQ(skate.stepped, (std::vector<int32_t>{0, 1}));
  EXPECT_EQ(acro.stepped, (std::vector<int32_t>{2, 3}));
  EXPECT_EQ(stage.stepped, (std::vector<int32_t>{4, 5}));
  EXPECT_EQ(sub.stepped, (std::vector<int32_t>{6}));
  EXPECT_TRUE(room.stepped.empty());
  EXPECT_TRUE(warnings.lines.empty());

  // A player who leaves every seated game moves by the room's step.
  room.players.insert(7);
  table.Rescope();
  Tick(table, {7});
  EXPECT_EQ(room.stepped, (std::vector<int32_t>{7}));
}

TEST(StepTable, ASuccessorTakesTheStageOver) {
  // A stage switch gives the leaving stage and its successor the same
  // players, and the successor, the newer, steps them.
  Warnings warnings;
  StepTable table(warnings.Sink());
  Mod leaving{.name = "leaving", .players = {4, 5}};
  Mod next{.name = "next", .players = {4, 5}};
  ASSERT_TRUE(leaving.Register(table));
  ASSERT_TRUE(next.Register(table));
  Tick(table, {4, 5});
  EXPECT_TRUE(leaving.stepped.empty());
  EXPECT_EQ(next.stepped, (std::vector<int32_t>{4, 5}));
  EXPECT_TRUE(warnings.lines.empty());

  // Replacing the leaving stage's step keeps its age, so the successor still
  // steps the players.
  ASSERT_TRUE(leaving.Register(table));
  Tick(table, {4});
  EXPECT_TRUE(leaving.stepped.empty());

  // Once the successor stops, the leaving stage steps its players again.
  table.Set(&next, {}, nullptr, nullptr);
  Tick(table, {4});
  EXPECT_EQ(leaving.stepped, (std::vector<int32_t>{4}));
}

TEST(StepTable, CrossedScopesWarn) {
  // Two scopes that share a player without nesting have no innermost game.
  Warnings warnings;
  StepTable table(warnings.Sink());
  Mod left{.name = "left", .players = {0, 1}};
  Mod right{.name = "right", .players = {1, 2}};
  ASSERT_TRUE(left.Register(table));
  ASSERT_TRUE(right.Register(table));
  ASSERT_EQ(warnings.lines.size(), 1u);
  EXPECT_NE(warnings.lines[0].find("left"), std::string::npos);
  EXPECT_NE(warnings.lines[0].find("right"), std::string::npos);

  // Play goes on: every player still moves by one of the two steps.
  EXPECT_TRUE(Tick(table, {0, 1, 2}).empty());
}

TEST(StepTable, TwoStepsForEveryoneAreRefused) {
  // The second step for every player is refused, and the first keeps them.
  StepTable table;
  Mod first{.name = "first", .everyone = true};
  Mod second{.name = "second", .everyone = true};
  ASSERT_TRUE(first.Register(table));
  EXPECT_FALSE(second.Register(table));
  Tick(table, {0, 63});
  EXPECT_EQ(first.stepped, (std::vector<int32_t>{0, 63}));
  EXPECT_TRUE(second.stepped.empty());

  // The first may still replace its own step.
  EXPECT_TRUE(first.Register(table));
}

TEST(StepTable, AMovedPlayerTakesTheNewStepOnTheNextTick) {
  // Slot 1 starts with the first mod.
  StepTable table;
  Mod skate{.name = "skate", .players = {0, 1}};
  Mod acro{.name = "acro", .players = {2}};
  ASSERT_TRUE(skate.Register(table));
  ASSERT_TRUE(acro.Register(table));
  Tick(table, {1});
  EXPECT_EQ(skate.stepped, (std::vector<int32_t>{1}));

  // The seat moves to the second mod, and the next tick steps it there.
  skate.players.erase(1);
  acro.players.insert(1);
  table.Rescope();
  EXPECT_TRUE(Tick(table, {1}).empty());
  EXPECT_EQ(skate.stepped, (std::vector<int32_t>{1}));
  EXPECT_EQ(acro.stepped, (std::vector<int32_t>{1}));

  // Seated in a game without a step, the player moves by the game's own.
  acro.players.erase(1);
  table.Rescope();
  EXPECT_EQ(Tick(table, {1}), (std::vector<int32_t>{1}));
}

TEST(StepTable, ALeavingStepperGivesItsPlayersBack) {
  // A step for every player keeps only those no narrower step serves.
  StepTable table;
  Mod scoped{.name = "scoped", .players = {0}};
  Mod everyone{.name = "everyone", .everyone = true};
  ASSERT_TRUE(scoped.Register(table));
  ASSERT_TRUE(everyone.Register(table));
  Tick(table, {0, 1});
  EXPECT_EQ(scoped.stepped, (std::vector<int32_t>{0}));
  EXPECT_EQ(everyone.stepped, (std::vector<int32_t>{1}));

  // Once the scoped stepper leaves, the other steps its player.
  table.Set(&scoped, {}, nullptr, nullptr);
  Tick(table, {0});
  EXPECT_EQ(everyone.stepped, (std::vector<int32_t>{1, 0}));

  // With no stepper left, every player moves by the game's own.
  table.Set(&everyone, {}, nullptr, nullptr);
  EXPECT_TRUE(table.Empty());
  EXPECT_EQ(Tick(table, {0, 1}), (std::vector<int32_t>{0, 1}));
}

}  // namespace
