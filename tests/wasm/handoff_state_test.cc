// Contract tests for the state one build of a mod hands the next: a player's
// part stays with their account, and each part is bounded.
#include <gtest/gtest.h>

#include <cstdint>
#include <map>
#include <optional>
#include <string>

#include "wasm/players/player_records.h"
#include "wasm/runtime/mods.h"

namespace modlock::wasm {
namespace {

TEST(HandoffStateTest, KeepsAPlayersStateForTheirAccount) {
  Mods mods;
  LoadedMod mod{.host = mods,
                .name = "test",
                .slug = "test",
                .engine = nullptr,
                .events = ModClient([](const Call&) { return Reply{}; })};
  std::map<int32_t, uint64_t> accounts{{2, 100}, {3, 0}, {4, 0}};
  PlayerRecords state{mod, [&](int32_t slot) -> uint64_t {
                        const auto it = accounts.find(slot);
                        return it == accounts.end() ? 0 : it->second;
                      }};

  ASSERT_TRUE(state.Handoff(std::nullopt, "round 3"));
  ASSERT_TRUE(state.Handoff(2, "gold"));
  EXPECT_EQ(state.HandedOff(std::nullopt), "round 3");
  EXPECT_EQ(state.HandedOff(2), "gold");

  // Another account in the slot reads nothing, and a bot keeps nothing.
  accounts[2] = 200;
  EXPECT_EQ(state.HandedOff(2), "");
  accounts[2] = 100;
  accounts[3] = 100;
  EXPECT_EQ(state.HandedOff(3), "");
  ASSERT_TRUE(state.Handoff(4, "bot"));
  EXPECT_EQ(state.HandedOff(4), "");

  // Empty text and a leave drop a player's part, and only it.
  ASSERT_TRUE(state.Handoff(2, ""));
  EXPECT_EQ(state.HandedOff(2), "");
  ASSERT_TRUE(state.Handoff(2, "gold"));
  state.Leave(2);
  EXPECT_EQ(state.HandedOff(2), "");
  EXPECT_EQ(state.HandedOff(std::nullopt), "round 3");
  state.Stop();
  EXPECT_EQ(state.HandedOff(std::nullopt), "");
}

TEST(HandoffStateTest, RefusesStatePastTheLimit) {
  // A refused write keeps what was there.
  Mods mods;
  LoadedMod mod{.host = mods,
                .name = "test",
                .slug = "test",
                .engine = nullptr,
                .events = ModClient([](const Call&) { return Reply{}; })};
  PlayerRecords state{mod, [](int32_t) -> uint64_t { return 100; }};

  ASSERT_TRUE(state.Handoff(std::nullopt, "kept"));
  const auto refused = state.Handoff(std::nullopt, std::string(65537, 'x'));
  ASSERT_FALSE(refused);
  EXPECT_EQ(refused.error(), "handoff state of 65537 bytes passes the limit of 65536");
  EXPECT_EQ(state.HandedOff(std::nullopt), "kept");
  EXPECT_FALSE(state.Handoff(1, std::string(65537, 'x')));
  EXPECT_TRUE(state.Handoff(1, std::string(65536, 'x')));
}

}  // namespace
}  // namespace modlock::wasm
