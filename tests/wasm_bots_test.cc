// Contract tests for the bots a mod added, whose slots other clients can take.
#include <gtest/gtest.h>

#include <cstdint>
#include <string>
#include <vector>

#include "modlock/gameinterop/connection_tracker.h"
#include "wasm/world/bots.h"

namespace {

using modlock::Result;
using modlock::gameinterop::ConnectionTracker;
using modlock::wasm::Bots;

constexpr int32_t kSlot = 7;
constexpr char kNoBot[] = "the mod added no bot in that slot";

// BotsTest adds bots through the engine's connection callbacks and records the
// slots the mod disconnects. The engine finishes a disconnect later.
class BotsTest : public ::testing::Test, protected modlock::wasm::Module {
 protected:
  void TearDown() override {
    ConnectionTracker::ApplyDisconnect(kSlot);
    ConnectionTracker::ApplyDisconnect(kSlot + 1);
  }

  // Connect puts a bot in slot, which the mod adds.
  void AddBot(int32_t slot) {
    ConnectionTracker::ApplyPutInServer(slot, 0, true, "Bot");
    bots.Add(slot);
  }

  bool refuse = false;
  std::vector<int32_t> disconnected;
  Bots bots{*this, [this](int32_t slot) -> Result<> {
              if (refuse) {
                return std::unexpected("the server cannot disconnect clients");
              }
              disconnected.push_back(slot);
              return {};
            }};
};

TEST_F(BotsTest, AStopDisconnectsTheModsBots) {
  AddBot(kSlot);
  Clear();
  EXPECT_EQ(disconnected, std::vector<int32_t>{kSlot});

  // The bot holds its slot until the engine finishes the disconnect.
  EXPECT_TRUE(bots.Departing());
  ConnectionTracker::ApplyDisconnect(kSlot);
  EXPECT_FALSE(bots.Departing());
}

TEST_F(BotsTest, APlayerInABotsOldSlotStays) {
  // The bot leaves some other way and a player takes its slot.
  AddBot(kSlot);
  ConnectionTracker::ApplyDisconnect(kSlot);
  Leave(kSlot);
  ConnectionTracker::ApplyPutInServer(kSlot, 76561190000000001, false, "Player");

  // Neither a removal, a world change nor a stop disconnects the player.
  EXPECT_EQ(bots.Remove(kSlot).error(), kNoBot);
  AddBot(kSlot + 1);
  ConnectionTracker::ApplyDisconnect(kSlot + 1);
  ConnectionTracker::ApplyPutInServer(kSlot + 1, 76561190000000002, false, "Player");
  WorldEnding();
  Clear();
  EXPECT_TRUE(disconnected.empty());
  EXPECT_FALSE(bots.Departing());
}

TEST_F(BotsTest, AnotherModsBotInTheSlotStays) {
  AddBot(kSlot);
  ConnectionTracker::ApplyDisconnect(kSlot);
  ConnectionTracker::ApplyPutInServer(kSlot, 0, true, "Other");
  WorldEnding();
  EXPECT_TRUE(disconnected.empty());
}

TEST_F(BotsTest, ABotStaysTheModsWhenItsScopeChanges) {
  // The host reports a leave for a slot the mod stops serving, though the bot
  // is still connected.
  AddBot(kSlot);
  Leave(kSlot);
  Clear();
  EXPECT_EQ(disconnected, std::vector<int32_t>{kSlot});
}

TEST_F(BotsTest, RemoveDisconnectsOnceAndCanBeTriedAgain) {
  EXPECT_EQ(bots.Remove(kSlot).error(), kNoBot);

  // A refused disconnect keeps the bot.
  AddBot(kSlot);
  refuse = true;
  EXPECT_EQ(bots.Remove(kSlot).error(), "the server cannot disconnect clients");
  EXPECT_FALSE(bots.Departing());
  refuse = false;
  EXPECT_TRUE(bots.Remove(kSlot));
  EXPECT_EQ(bots.Remove(kSlot).error(), kNoBot);
  Clear();
  EXPECT_EQ(disconnected, std::vector<int32_t>{kSlot});
}

TEST_F(BotsTest, ANewBotReplacesAnOldOneInItsSlot) {
  AddBot(kSlot);
  ConnectionTracker::ApplyDisconnect(kSlot);
  AddBot(kSlot);
  EXPECT_TRUE(bots.Remove(kSlot));
  EXPECT_EQ(disconnected, std::vector<int32_t>{kSlot});
}

}  // namespace
