// Contract tests for the players a mod serves: a mod limited to some players
// rules only their hits.
#include "wasm/players/player_scope.h"

#include <cstdint>
#include <optional>
#include <set>

#include "gtest/gtest.h"

namespace {

using Contact = modlock::wasm::PlayerScope::Contact;

TEST(PlayerScope, LimitedScopeRulesOnlyItsPlayersHits) {
  // A limited scope hears hits among its players, blocks hits that cross to
  // another player, and leaves others' hits alone. A hit with one player,
  // such as on a trooper or from a hazard, follows that player.
  modlock::wasm::PlayerScope scope;
  scope.Limit({.players = std::set<int32_t>{1, 2}, .apart = true});
  EXPECT_EQ(scope.Hit(1, 2), Contact::kHear);
  EXPECT_EQ(scope.Hit(1, 1), Contact::kHear);
  EXPECT_EQ(scope.Hit(1, 3), Contact::kBlock);
  EXPECT_EQ(scope.Hit(3, 2), Contact::kBlock);
  EXPECT_EQ(scope.Hit(3, 4), Contact::kPass);
  EXPECT_EQ(scope.Hit(1, std::nullopt), Contact::kHear);
  EXPECT_EQ(scope.Hit(std::nullopt, 2), Contact::kHear);
  EXPECT_EQ(scope.Hit(3, std::nullopt), Contact::kPass);
  EXPECT_EQ(scope.Hit(std::nullopt, std::nullopt), Contact::kPass);
  EXPECT_EQ(scope.Apart(), 0b110u);
  EXPECT_FALSE(scope.World());

  // An unlimited scope hears every hit and holds the world, and apart means
  // nothing without players to keep apart.
  scope.Limit({.apart = true});
  EXPECT_EQ(scope.Hit(3, 4), Contact::kHear);
  EXPECT_EQ(scope.Hit(std::nullopt, std::nullopt), Contact::kHear);
  EXPECT_EQ(scope.Apart(), 0u);
  EXPECT_TRUE(scope.World());
}

}  // namespace
