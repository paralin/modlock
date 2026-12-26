// Contract tests for a mod's restart offer: who may ask for a restart, when a
// hold delays it, and how often the players hear of a mod's trouble.
#include <gtest/gtest.h>

#include <chrono>
#include <vector>

#include "wasm/runtime/mods.h"
#include "wasm/runtime/restart_offer.h"

namespace modlock::wasm {
namespace {

using std::chrono::seconds;

constexpr RestartOffer::Clock::time_point kStart{std::chrono::hours(1)};

struct WarningRecorder final : WasmHostObserver {
  void Started(std::string_view, const std::filesystem::path&, bool) override {}
  void Logged(std::string_view, std::string_view) override {}
  void Failed(std::string_view, std::string_view) override {}
  void Ui(std::string_view, int32_t, const ui::Change&) override {}
  void Messaged(std::string_view, const WasmMessage& message) override {
    messages.emplace_back(message.text);
  }
  std::vector<std::string> messages;
};

TEST(RestartOfferTest, PlayersMayAskOnlyWhileARestartIsOffered) {
  Mods mods;
  LoadedMod mod{.host = mods,
                .name = "test",
                .slug = "test",
                .engine = nullptr,
                .log = mods.Log("test"),
                .events = ModClient([](const Call&) { return Reply{}; })};
  auto now = kStart;
  RestartOffer offer{mod, [&] { return now; }};
  EXPECT_FALSE(offer.HearCommand("restartmod"));

  // A slow event offers one until its window ends.
  offer.Slowed();
  now = kStart + RestartOffer::kSlowWindow;
  EXPECT_FALSE(offer.HearCommand("restartmod"));
  EXPECT_FALSE(offer.Pending());
  now = kStart + RestartOffer::kSlowWindow - seconds(1);
  EXPECT_TRUE(offer.HearCommand("restartmod"));
  EXPECT_TRUE(offer.Due(true));

  // A withdrawn offer is gone.
  offer.Withdraw();
  EXPECT_FALSE(offer.HearCommand("restartmod"));
}

TEST(RestartOfferTest, AStoppedModOffersItsRestartUntilOneIsAsked) {
  Mods mods;
  LoadedMod mod{.host = mods,
                .name = "test",
                .slug = "test",
                .engine = nullptr,
                .log = mods.Log("test"),
                .events = ModClient([](const Call&) { return Reply{}; })};
  auto now = kStart;
  RestartOffer offer{mod, [&] { return now; }};
  offer.Stopped();
  EXPECT_TRUE(offer.StoppedState());

  // A later slow event does not put a deadline on it.
  offer.Slowed();
  now = kStart + std::chrono::hours(24);
  EXPECT_TRUE(offer.HearCommand("restartmod"));
  EXPECT_FALSE(offer.StoppedState());

  // A mod that stops again still runs the restart already asked for.
  offer.Stopped();
  EXPECT_TRUE(offer.Pending());
}

TEST(RestartOfferTest, AHoldDelaysARequestUnlessItIsForced) {
  Mods mods;
  LoadedMod mod{.host = mods,
                .name = "test",
                .slug = "test",
                .engine = nullptr,
                .log = mods.Log("test"),
                .events = ModClient([](const Call&) { return Reply{}; })};
  auto now = kStart;
  RestartOffer offer{mod, [&] { return now; }};
  offer.Request(false, true);
  EXPECT_TRUE(offer.Pending());
  EXPECT_FALSE(offer.Due(true));
  EXPECT_TRUE(offer.Due(false));

  // A player cannot hurry it, and force can.
  EXPECT_FALSE(offer.HearCommand("restartmod"));
  offer.Request(true, true);
  EXPECT_TRUE(offer.Due(true));

  // A later request does not put a due restart back behind the hold.
  offer.Request(false, true);
  EXPECT_TRUE(offer.Due(true));
}

TEST(RestartOfferTest, WarnsOnceAPeriod) {
  Mods mods;
  EngineHost engine;
  ASSERT_TRUE(engine.OpenWithoutGame());
  WarningRecorder recorder;
  mods.observers.push_back(&recorder);
  LoadedMod mod{.host = mods,
                .name = "test",
                .slug = "test",
                .engine = &engine,
                .log = mods.Log("test"),
                .events = ModClient([](const Call&) { return Reply{}; })};
  auto now = kStart;
  RestartOffer offer{mod, [&] { return now; }};

  offer.Stopped();
  EXPECT_EQ(recorder.messages.size(), 1U);
  now = kStart + RestartOffer::kWarnPeriod - seconds(1);
  offer.Remind();
  EXPECT_EQ(recorder.messages.size(), 1U);
  now = kStart + RestartOffer::kWarnPeriod;
  offer.Remind();
  EXPECT_EQ(recorder.messages.size(), 2U);
}

}  // namespace
}  // namespace modlock::wasm
