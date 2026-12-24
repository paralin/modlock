// Contract tests for a host without a game: the world opens, the stand-in
// player joins, frames run on the host's clock and the player leaves before the
// world ends. A mod runs there as on a server: it hears the frames and the
// player's commands, and its logs and chat reach the controller. A call that
// needs the game is answered empty and logged once per method, however often
// the mod makes it. A stopped mod offers its restart, which the player's
// restart command takes.
#include <algorithm>
#include <chrono>
#include <cstdint>
#include <filesystem>
#include <functional>
#include <string>
#include <string_view>
#include <thread>
#include <vector>

#include "gtest/gtest.h"
#include "host_app/control_link.h"
#include "modlock/engine_host.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/wasm_host.h"
#include "src/host_app/control/control.pb.h"
#include "tests/control_fixture.h"

namespace {

using modlock::EngineHost;
using modlock::PluginContext;
using modlock::WasmHost;
using modlock::WasmHostObserver;
using modlock::WasmMessage;

// Seats records the stand-in player's joins and leaves among other events.
class Seats final : public modlock::gameinterop::ConnectionEventSink {
 public:
  explicit Seats(std::vector<std::string>& seen) : seen_(seen) {}

  void OnConnected(int32_t slot, uint64_t steam_id, bool bot, const char* name) override {
    seen_.push_back("joined " + std::to_string(slot) + " " + std::to_string(steam_id) + " " + name +
                    (bot ? " bot" : ""));
  }

  void OnDisconnecting(int32_t slot, uint64_t, int32_t) override {
    seen_.push_back("left " + std::to_string(slot));
  }

  void OnSeatEnded(int32_t slot, uint64_t, int32_t) override {
    seen_.push_back("seat ended " + std::to_string(slot));
  }

 private:
  std::vector<std::string>& seen_;
};

// Recorder keeps what the mods logged and showed the player, and how often one
// started.
class Recorder final : public WasmHostObserver {
 public:
  void Started(std::string_view, const std::filesystem::path&, bool) override { ++started; }

  void Logged(std::string_view, std::string_view text) override { logs.emplace_back(text); }

  void Failed(std::string_view, std::string_view) override {}

  void Ui(std::string_view, int32_t, const modlock::wasm::ui::Change&) override {}

  void Messaged(std::string_view, const WasmMessage& message) override {
    messages.emplace_back(message.text);
  }

  // Count returns how many logged lines contain text.
  int64_t Count(std::string_view text) const {
    return std::ranges::count_if(logs, [&](const auto& line) { return line.contains(text); });
  }

  int started = 0;
  std::vector<std::string> logs;
  std::vector<std::string> messages;
};

TEST(GamelessHost, SeatsAPlayerAndRunsFramesOnItsClock) {
  // Open a host without a game, which then opens no game.
  EngineHost engine;
  EXPECT_FALSE(engine.RunWithoutGame("dl_test", [] { return true; }));
  ASSERT_TRUE(engine.OpenWithoutGame());
  EXPECT_TRUE(engine.WithoutGame());
  EXPECT_FALSE(engine.Opened());
  EXPECT_FALSE(engine.Open("."));
  EXPECT_FALSE(engine.OpenWithoutGame());

  // Record its events.
  std::vector<std::string> seen;
  std::vector<uint64_t> ticks;
  std::vector<double> seconds;
  auto world = engine.OnWorld(
      {}, [&](std::string_view map) { seen.push_back("world " + std::string(map)); });
  auto ending = engine.OnWorldEnding([&] { seen.push_back("world ends"); });
  auto seats = engine.OnConnection(std::make_shared<Seats>(seen));
  auto frames = engine.OnFrame([&] {
    // The player is ready to play from the first frame on.
    const auto player =
        modlock::gameinterop::ConnectionTracker::StateForSlot(EngineHost::kStandInSlot);
    EXPECT_TRUE(player.occupied && player.fully_connected && !player.is_bot);
    ticks.push_back(engine.Time().tick);
    seconds.push_back(engine.Time().seconds);
  });
  ASSERT_TRUE(world && ending && seats && frames);

  // Run a fifth of a second of frames.
  const auto began = std::chrono::steady_clock::now();
  auto result = engine.RunWithoutGame("dl_test", [&] { return ticks.size() == 12; });
  const auto took = std::chrono::steady_clock::now() - began;
  ASSERT_TRUE(result) << result.error();
  EXPECT_EQ(*result, 0);
  EXPECT_GE(took, std::chrono::milliseconds(199));

  // The clock counts each frame and only moves forward.
  EXPECT_EQ(ticks, (std::vector<uint64_t>{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}));
  EXPECT_TRUE(std::ranges::is_sorted(seconds));
  EXPECT_GE(seconds.back(), 0.199);
  EXPECT_EQ(seen, (std::vector<std::string>{"world dl_test", "joined 0 76561197960265728 Player",
                                            "left 0", "seat ended 0", "world ends"}));

  // It runs once, and nobody is left to release.
  EXPECT_FALSE(engine.ReleaseStandIn());
  EXPECT_FALSE(engine.RunWithoutGame("dl_test", [] { return true; }));
}

TEST(GamelessHost, AnswersGameCallsEmptyAndLogsEachMethodOnce) {
  // Load the test mod on a host without a game.
  EngineHost engine;
  ASSERT_TRUE(engine.OpenWithoutGame());
  WasmHost host({});
  Recorder recorder;
  host.Observe(&recorder);
  auto plugin = host.Load(EXTENSION_GO_WASM, PluginContext{.engine = &engine});
  ASSERT_TRUE(plugin) << plugin.error();
  ASSERT_TRUE((*plugin)->Start());

  // Make a game call on each of five frames, and end after them.
  int frame = 0;
  auto frames = engine.OnFrame([&] {
    ++frame;
    (*plugin)->Tick();
    auto shown = host.Call("extension-go", "reach", "show", "0");
    EXPECT_TRUE(shown) << shown.error();
  });
  ASSERT_TRUE(frames);
  ASSERT_TRUE(engine.RunWithoutGame("dl_test", [&] { return frame == 5; }));
  EXPECT_EQ(recorder.Count("ShowEntityOnlyTo needs the game"), 1);
  EXPECT_EQ(recorder.Count("no game is running"), 0);

  // A server command is logged each time in place of running, and a call that
  // needs no game still fails with its own error.
  ASSERT_TRUE(host.Call("extension-go", "reach", "command", ""));
  ASSERT_TRUE(host.Call("extension-go", "reach", "command", ""));
  EXPECT_EQ(recorder.Count("server command: echo"), 2);
  auto refused = host.Call("extension-go", "echo", "say", "hi");
  ASSERT_FALSE(refused);
  EXPECT_EQ(refused.error(), "this host provides no service shout");

  // The next build starts with nothing logged.
  ASSERT_TRUE(host.Reload(EXTENSION_GO_WASM));
  ASSERT_TRUE(host.Call("extension-go", "reach", "show", "0"));
  EXPECT_EQ(recorder.Count("ShowEntityOnlyTo needs the game"), 2);
  (*plugin)->Stop();
  host.Unobserve(&recorder);
}

TEST(GamelessHost, APlayerRestartsAStoppedMod) {
  // Load a mod on a host without a game, and crash it on the first frame.
  EngineHost engine;
  ASSERT_TRUE(engine.OpenWithoutGame());
  WasmHost host({});
  Recorder recorder;
  host.Observe(&recorder);
  auto plugin = host.Load(EXTENSION_GO_WASM, PluginContext{.engine = &engine});
  ASSERT_TRUE(plugin) << plugin.error();
  ASSERT_TRUE((*plugin)->Start());
  int frame = 0;
  auto frames = engine.OnFrame([&] {
    (*plugin)->Tick();
    if (++frame == 1) {
      // A running mod offers no restart, and one that stops tells the player.
      EXPECT_FALSE(host.Command(EngineHost::kStandInSlot, "restartmod"));
      EXPECT_FALSE(host.Call("extension-go", "crash", "", ""));
    } else if (frame == 2) {
      EXPECT_FALSE(host.Command(EngineHost::kStandInSlot, "restartmod another-mod"));
      EXPECT_TRUE(host.Command(EngineHost::kStandInSlot, "RestartMod extension-go"));
    }
  });
  ASSERT_TRUE(frames);
  ASSERT_TRUE(engine.RunWithoutGame("dl_test", [&] { return frame == 4; }));
  EXPECT_EQ(recorder.messages,
            std::vector<std::string>{"extension-go stopped. Type /restartmod to start it again."});
  EXPECT_EQ(recorder.started, 2);
  (*plugin)->Stop();
  host.Unobserve(&recorder);
}

#ifndef _WIN32
TEST(GamelessHost, ReportsAModOverTheControlLink) {
  // Dial a controller from a host without a game, and load the Go example.
  modlock::testing::Controller controller;
  auto dialed = modlock::host_app::ControlLink::Dial(controller.Address());
  ASSERT_TRUE(dialed) << dialed.error();
  controller.Accept();
  auto& link = **dialed;
  EngineHost engine;
  ASSERT_TRUE(engine.OpenWithoutGame());
  ASSERT_TRUE(link.Watch(engine));
  WasmHost host({});
  host.Observe(&link);
  auto plugin = host.Load(HELLO_GO_WASM, PluginContext{.engine = &engine});
  ASSERT_TRUE(plugin) << plugin.error();
  ASSERT_TRUE((*plugin)->Start());
  auto frames = engine.OnFrame([&] {
    link.RunRequests(host);
    (*plugin)->Tick();
  });
  ASSERT_TRUE(frames);

  // Drive it as a controller does: greet, release the player and hang up.
  using Event = modlock::host_app::control::HostEvent;
  std::vector<Event> events;
  std::thread driver([&] {
    const auto until = [&](const std::function<bool(const Event&)>& last) {
      do {
        events.push_back(controller.Next());
      } while (!last(events.back()) && !::testing::Test::HasFatalFailure());
    };
    until([](const Event& event) { return event.has_log(); });
    modlock::host_app::control::ControlRequest command;
    command.set_command("hello");
    controller.Send(command);
    until([](const Event& event) { return event.has_message(); });
    modlock::host_app::control::ControlRequest release;
    release.mutable_release();
    controller.Send(release);
    until([](const Event& event) { return event.has_released(); });
    controller.Hangup();
  });
  auto result = engine.RunWithoutGame("dl_test", [&link] { return link.Closed(); });
  driver.join();
  ASSERT_TRUE(result) << result.error();

  // The controller heard what a game server would have reported, with the chat
  // the game would have shown.
  ASSERT_EQ(events.size(), 7U);
  EXPECT_EQ(events[0].started().mod(), "hello-go");
  EXPECT_EQ(events[1].ready().map(), "dl_test");
  EXPECT_EQ(events[2].joined().name(), "Player");
  EXPECT_EQ(events[2].joined().steam_id(), 76561197960265728U);
  EXPECT_EQ(events[3].log().text(), "first frame at tick 1");
  EXPECT_EQ(events[4].message().mod(), "hello-go");
  EXPECT_EQ(events[4].message().slot(), EngineHost::kStandInSlot);
  EXPECT_EQ(events[4].message().text(), "Hello from Go!");
  EXPECT_EQ(events[5].left().slot(), EngineHost::kStandInSlot);
  EXPECT_EQ(events[6].released().count(), 1);
  (*plugin)->Stop();
  host.Unobserve(&link);
}
#endif

}  // namespace
