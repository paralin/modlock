// Contract tests for the state one build of a mod hands the next: a player's
// part stays with their account, and each part is bounded.
#include <gtest/gtest.h>

#include <string>

#include "wasm/plugin/handoff_state.h"

namespace modlock::wasm {
namespace {

TEST(HandoffStateTest, KeepsAPlayersStateForTheirAccount) {
  HandoffState state;
  ASSERT_TRUE(state.SetGame("round 3"));
  ASSERT_TRUE(state.SetPlayer(2, 100, "gold"));
  EXPECT_EQ(state.Game(), "round 3");
  EXPECT_EQ(state.Player(2, 100), "gold");

  // Another account in the slot reads nothing, and a bot keeps nothing.
  EXPECT_EQ(state.Player(2, 200), "");
  EXPECT_EQ(state.Player(3, 100), "");
  ASSERT_TRUE(state.SetPlayer(4, 0, "bot"));
  EXPECT_EQ(state.Player(4, 0), "");

  // Empty text and a leave drop a player's part, and only it.
  ASSERT_TRUE(state.SetPlayer(2, 100, ""));
  EXPECT_EQ(state.Player(2, 100), "");
  ASSERT_TRUE(state.SetPlayer(2, 100, "gold"));
  state.Leave(2);
  EXPECT_EQ(state.Player(2, 100), "");
  EXPECT_EQ(state.Game(), "round 3");
  state.Clear();
  EXPECT_EQ(state.Game(), "");
}

TEST(HandoffStateTest, RefusesStatePastTheLimit) {
  // A refused write keeps what was there.
  HandoffState state;
  ASSERT_TRUE(state.SetGame("kept"));
  const auto refused = state.SetGame(std::string(65537, 'x'));
  ASSERT_FALSE(refused);
  EXPECT_EQ(refused.error(), "handoff state of 65537 bytes passes the limit of 65536");
  EXPECT_EQ(state.Game(), "kept");
  EXPECT_FALSE(state.SetPlayer(1, 100, std::string(65537, 'x')));
  EXPECT_TRUE(state.SetPlayer(1, 100, std::string(65536, 'x')));
}

}  // namespace
}  // namespace modlock::wasm
