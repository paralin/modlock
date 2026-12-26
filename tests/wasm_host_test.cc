// Contract tests for extension services: the host calls a service a mod
// serves, the mod calls a service the host provides, and each error reaches
// the caller. A mod that holds its running build keeps it through a reload
// until it releases the hold, and a restart the host asks for waits for the
// same release unless forced. A mod that stops stays stopped until a player
// or a reload restarts it. A mod limited to some players reaches only them,
// changes the whole server only while it holds the world, which one limited
// mod holds at a time, and rules only the hits of its players. A mod hears
// exactly one leave for each player it heard join. A mod reads a watched
// player's controllers only from the current watch's frames, with every press
// and release since its previous frame.
#include "modlock/wasm_host.h"

#include <algorithm>
#include <cctype>
#include <chrono>
#include <expected>
#include <filesystem>
#include <fstream>
#include <functional>
#include <set>
#include <string>
#include <string_view>
#include <thread>
#include <utility>
#include <vector>

#include "gtest/gtest.h"
#include "wasm/players/attendance.h"
#include "wasm/runtime/call_profile.h"
#include "wasm/players/controller_table.h"
#include "wasm/players/player_scope.h"

namespace {

using modlock::PluginContext;
using modlock::WasmHost;
using modlock::WasmHostObserver;
using modlock::WasmScope;
using Contact = modlock::wasm::PlayerScope::Contact;

// Events records what happens to the host's mods.
class Events final : public WasmHostObserver {
 public:
  void Started(std::string_view, const std::filesystem::path& path, bool reloaded) override {
    seen.push_back(reloaded ? "reloaded" : "started");
    paths.push_back(path);
  }

  void Logged(std::string_view, std::string_view) override {}

  void Failed(std::string_view, std::string_view error) override {
    seen.push_back("failed: " + std::string(error));
  }

  void Ui(std::string_view, int32_t, const modlock::wasm::ui::Change&) override {}

  void Held(std::string_view, bool held) override { seen.push_back(held ? "held" : "released"); }

  void Commanded(std::string_view, std::string_view) override { ++commanded; }

  // Halted keeps how many events came before each halt, and runs on_halted.
  void Halted(std::string_view) override {
    halted.push_back(seen.size());
    if (const auto run = on_halted) {
      run();
    }
  }

  void Called(std::string_view mod, const modlock::wasm::profile::CallProfile& reported) override {
    if (mod == "extension-go") {
      calls.MergeFrom(reported);
    }
  }

  // Key returns the counts calls holds for method and key, or empty counts.
  modlock::wasm::profile::Counts Key(std::string_view method, std::string_view key) const {
    for (const auto& kept : calls.keys()) {
      if (kept.method() == method && kept.key() == key) {
        return kept.counts();
      }
    }
    return {};
  }

  // commanded counts the console lines reported.
  int commanded = 0;
  std::vector<std::string> seen;
  // paths keeps the build path of each start, in order.
  std::vector<std::filesystem::path> paths;
  std::vector<size_t> halted;
  std::function<void()> on_halted;
  modlock::wasm::profile::CallProfile calls;
};

// Shout answers with the method and the payload in capitals, or refuses the
// method "refuse".
std::expected<std::string, std::string> Shout(std::string_view mod, std::string_view method,
                                              std::string_view payload) {
  if (method == "refuse") {
    return std::unexpected(std::string(mod) + " may not refuse");
  }
  std::string answer = std::string(method) + ":" + std::string(payload);
  for (auto& c : answer) {
    c = static_cast<char>(std::toupper(static_cast<unsigned char>(c)));
  }
  return answer;
}

TEST(WasmHost, ModsAndHostCallEachOthersServices) {
  // Load the test mod with the shout service.
  WasmHost host({});
  host.Provide("shout", Shout);
  auto plugin = host.Load(EXTENSION_GO_WASM, PluginContext{.check_only = true});
  ASSERT_TRUE(plugin) << plugin.error();
  ASSERT_TRUE((*plugin)->Start());

  // A call travels through the mod to the host's service and back.
  auto answer = host.Call("extension-go", "echo", "say", "hi");
  ASSERT_TRUE(answer) << answer.error();
  EXPECT_EQ(*answer, "SAY:HI");

  // The host's error reaches the mod, which returns it to the host.
  auto refused = host.Call("extension-go", "echo", "refuse", "");
  ASSERT_FALSE(refused);
  EXPECT_EQ(refused.error(), "extension-go may not refuse");

  // A service the mod does not serve, and a mod that is not loaded, fail.
  auto missing = host.Call("extension-go", "missing", "say", "");
  ASSERT_FALSE(missing);
  EXPECT_EQ(missing.error(), "the mod serves no service missing");
  EXPECT_FALSE(host.Call("absent", "echo", "say", ""));

  // A mod limited to some players is refused a request that addresses
  // another player or the whole server, ahead of the check's own refusal.
  ASSERT_TRUE(host.Scope("extension-go", {.players = std::set<int32_t>{1}}));
  auto served = host.Call("extension-go", "reach", "show", "1");
  ASSERT_FALSE(served);
  EXPECT_EQ(served.error(), "no game is running");
  auto other = host.Call("extension-go", "reach", "show", "2");
  ASSERT_FALSE(other);
  EXPECT_EQ(other.error(), "this mod does not serve the player ShowEntityOnlyTo names");
  auto server = host.Call("extension-go", "reach", "command", "");
  ASSERT_FALSE(server);
  EXPECT_EQ(server.error(), "this mod serves only some players and may not call ServerCommand");

  // Holding the world lets it change the whole server, still only for its
  // players' requests, and a second limited mod may not hold it too.
  ASSERT_TRUE(host.Scope("extension-go", {.players = std::set<int32_t>{1}, .world = true}));
  auto world = host.Call("extension-go", "reach", "command", "");
  ASSERT_FALSE(world);
  EXPECT_EQ(world.error(), "no game is running");
  auto still = host.Call("extension-go", "reach", "show", "2");
  ASSERT_FALSE(still);
  EXPECT_EQ(still.error(), "this mod does not serve the player ShowEntityOnlyTo names");
  // A second instance of the same build runs under its own name, for its own
  // players, while the first keeps its name and scope.
  EXPECT_FALSE(host.Load(EXTENSION_GO_WASM, PluginContext{.check_only = true}));
  auto second = host.Load(EXTENSION_GO_WASM, PluginContext{.check_only = true}, "second");
  ASSERT_TRUE(second) << second.error();
  ASSERT_TRUE((*second)->Start());
  EXPECT_STREQ((*second)->Name(), "second");
  ASSERT_TRUE(host.Scope("second", {.players = std::set<int32_t>{2}}));
  auto own = host.Call("second", "reach", "show", "2");
  ASSERT_FALSE(own);
  EXPECT_EQ(own.error(), "no game is running");
  auto first = host.Call("second", "reach", "show", "1");
  ASSERT_FALSE(first);
  EXPECT_EQ(first.error(), "this mod does not serve the player ShowEntityOnlyTo names");
  auto taken = host.Scope("second", {.players = std::set<int32_t>{2}, .world = true});
  ASSERT_FALSE(taken);
  EXPECT_EQ(taken.error(), "the mod extension-go already changes the world");
  ASSERT_TRUE(host.Scope("extension-go", {.players = std::set<int32_t>{1}}));
  ASSERT_TRUE(host.Scope("second", {.players = std::set<int32_t>{2}, .world = true}));
  (*second)->Stop();

  // Serving every player again lifts every limit.
  ASSERT_TRUE(host.Scope("extension-go", {}));
  auto unlimited = host.Call("extension-go", "reach", "show", "2");
  ASSERT_FALSE(unlimited);
  EXPECT_EQ(unlimited.error(), "no game is running");
  EXPECT_FALSE(host.Scope("absent", {}));

  // A withdrawn service fails the mod's call.
  host.Provide("shout", nullptr);
  auto withdrawn = host.Call("extension-go", "echo", "say", "hi");
  ASSERT_FALSE(withdrawn);
  EXPECT_EQ(withdrawn.error(), "this host provides no service shout");

  // The mod's calls reach the observers when its build stops, counted by
  // method and by what they name. A command a mod may not run, a file name
  // outside its files, a method the host lacks and a call outside its scope
  // are refused under their own key; a call past the kept keys overflows.
  ASSERT_TRUE(host.Call("extension-go", "probe", "", ""));
  Events events;
  host.Observe(&events);
  (*plugin)->Stop();
  host.Unobserve(&events);
  EXPECT_EQ(events.Key("CallService", "shout").calls(), 3);
  EXPECT_EQ(events.Key("ServerCommand", "echo").calls(), 2);
  EXPECT_EQ(events.Key("ServerCommand", "echo").refused(), 1);
  EXPECT_EQ(events.Key("ServerCommand", "say").calls(), 1);
  EXPECT_EQ(events.Key("ServerCommand", "say").refused(), 0);
  EXPECT_EQ(events.Key("ServerCommand", "exec").refused(), 1);
  EXPECT_EQ(events.Key("ReadFile", "../outside").refused(), 1);
  EXPECT_EQ(events.Key("", "NoSuchMethod").refused(), 1);
  EXPECT_EQ(events.calls.keys_size(), modlock::wasm::CallProfile::kMaxKeys);
  EXPECT_GT(events.calls.overflow(), 0);
  for (const auto& method : events.calls.methods()) {
    if (method.method() == "ReadFile") {
      EXPECT_EQ(method.counts().calls(), 301);
      EXPECT_GE(method.counts().refused(), 1);
    }
  }
}

TEST(WasmHost, StartedServiceCallsEndInALaterFrame) {
  // Load the test mod with the shout service, answered at once, and the
  // slow service, which keeps each call's reply for later.
  WasmHost host({});
  Events events;
  host.Observe(&events);
  host.Provide("shout", Shout);
  std::vector<modlock::WasmReply> kept;
  host.ProvideLater("slow", [&](std::string_view mod, std::string_view method,
                                std::string_view payload, modlock::WasmReply reply) {
    EXPECT_EQ(mod, "extension-go");
    EXPECT_EQ(method, "wait");
    kept.push_back(std::move(reply));
  });
  auto plugin = host.Load(EXTENSION_GO_WASM, PluginContext{.check_only = true});
  ASSERT_TRUE(plugin) << plugin.error();
  ASSERT_TRUE((*plugin)->Start());
  const auto start = [&](std::string_view call) {
    auto started = host.Call("extension-go", "later", "start", call);
    ASSERT_TRUE(started) << started.error();
  };
  const auto ended = [&] {
    auto answer = host.Call("extension-go", "later", "ended", "");
    return answer ? *answer : "error: " + answer.error();
  };

  // Nothing ends during the call, not even an answer the service gave at
  // once; the next frame ends the answered, the refused and the call to a
  // service nobody provides, which is never asked.
  start("shout|say|hi|0");
  start("shout|refuse|no|0");
  start("nobody|any|lost|0");
  start("slow|wait|first|0");
  start("slow|wait|second|20");
  EXPECT_EQ(ended(), "");
  (*plugin)->Tick();
  EXPECT_EQ(ended(),
            "hi SAY:HI\n"
            "no SERVICE_FAILURE_REFUSED: extension-go may not refuse\n"
            "lost SERVICE_FAILURE_UNAVAILABLE: this host provides no service nobody");
  ASSERT_EQ(kept.size(), 2u);

  // A late answer ends its call in the frame after it, and a call past its
  // timeout ends with the timeout; its reply afterwards does nothing.
  kept[0]("FIRST");
  std::this_thread::sleep_for(std::chrono::milliseconds(40));
  (*plugin)->Tick();
  kept[1]("SECOND");
  (*plugin)->Tick();
  EXPECT_EQ(ended(),
            "hi SAY:HI\n"
            "no SERVICE_FAILURE_REFUSED: extension-go may not refuse\n"
            "lost SERVICE_FAILURE_UNAVAILABLE: this host provides no service nobody\n"
            "first FIRST\n"
            "second SERVICE_FAILURE_TIMEOUT: the service did not answer in time");

  // A late service refuses the call that expects an answer at once.
  auto unary = host.Call("extension-go", "echo", "say", "hi");
  ASSERT_TRUE(unary);
  host.Provide("shout", nullptr);
  host.ProvideLater(
      "shout", [](std::string_view, std::string_view, std::string_view, modlock::WasmReply) {});
  auto refused = host.Call("extension-go", "echo", "say", "hi");
  ASSERT_FALSE(refused);
  EXPECT_EQ(refused.error(), "the service shout answers only calls started with StartServiceCall");

  // A mod that stops holds nothing: the reply to a call its last build left
  // does not reach the next one.
  start("slow|wait|left|0");
  ASSERT_EQ(kept.size(), 3u);
  // The host hears the halt before the next build starts, so it can forget
  // the calls first.
  ASSERT_TRUE(host.Reload(EXTENSION_GO_WASM));
  EXPECT_EQ(events.seen, (std::vector<std::string>{"started", "reloaded"}));
  EXPECT_EQ(events.halted, (std::vector<size_t>{1}));
  kept[2]("LEFT");
  (*plugin)->Tick();
  EXPECT_EQ(ended(), "");
  (*plugin)->Stop();
  EXPECT_EQ(events.halted, (std::vector<size_t>{1, 2}));
  host.Unobserve(&events);
}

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

TEST(Attendance, PairsEachJoinWithOneLeave) {
  namespace players = modlock::wasm::players;
  // Connection is a roster entry for slot.
  auto connection = [](int32_t slot, uint32_t generation, bool ready) {
    players::Connection entry;
    entry.set_player(slot);
    entry.set_steam_id(76561198000000000ULL + slot);
    entry.set_generation(generation);
    entry.set_ready(ready);
    return entry;
  };
  google::protobuf::RepeatedPtrField<players::Connection> roster;
  *roster.Add() = connection(1, 1, true);
  *roster.Add() = connection(2, 1, false);

  // Only a ready player joins, once; one still joining joins when ready.
  modlock::wasm::Attendance attendance;
  auto changes = attendance.Reconcile(roster);
  ASSERT_EQ(changes.joined.size(), 1u);
  EXPECT_EQ(changes.joined[0].connection().steam_id(), 76561198000000001ULL);
  EXPECT_TRUE(changes.left.empty());
  EXPECT_TRUE(attendance.Reconcile(roster).joined.empty());
  roster[1].set_ready(true);
  changes = attendance.Reconcile(roster);
  ASSERT_EQ(changes.joined.size(), 1u);
  EXPECT_EQ(changes.joined[0].connection().player(), 2);

  // A kick leaves with its reason, while the player is still listed, and
  // the report that drops them adds no second leave.
  auto kicked = attendance.Leave(1, players::DISCONNECT_REASON_KICKED);
  ASSERT_TRUE(kicked);
  EXPECT_TRUE(kicked->disconnected());
  EXPECT_EQ(kicked->reason(), players::DISCONNECT_REASON_KICKED);
  EXPECT_EQ(kicked->connection().steam_id(), 76561198000000001ULL);
  EXPECT_FALSE(attendance.Leave(1, players::DISCONNECT_REASON_KICKED));
  roster.DeleteSubrange(0, 1);
  EXPECT_TRUE(attendance.Reconcile(roster).left.empty());

  // A player the mod stops serving leaves without disconnecting.
  auto unserved = attendance.Leave(2, std::nullopt);
  ASSERT_TRUE(unserved);
  EXPECT_FALSE(unserved->disconnected());
  EXPECT_FALSE(unserved->has_reason());

  // Served again, they join again; a disconnect the engine gives no reason
  // for leaves without one.
  EXPECT_EQ(attendance.Reconcile(roster).joined.size(), 1u);
  auto unexplained = attendance.Leave(2, 0);
  ASSERT_TRUE(unexplained);
  EXPECT_TRUE(unexplained->disconnected());
  EXPECT_FALSE(unexplained->has_reason());

  // A report that shows a missed disconnect, a missing slot or a new
  // connection in the slot, leaves the old one without a reason.
  attendance.Clear();
  EXPECT_EQ(attendance.Reconcile(roster).joined.size(), 1u);
  roster[0] = connection(2, 2, true);
  changes = attendance.Reconcile(roster);
  ASSERT_EQ(changes.left.size(), 1u);
  EXPECT_EQ(changes.left[0].connection().generation(), 1u);
  EXPECT_TRUE(changes.left[0].disconnected());
  EXPECT_FALSE(changes.left[0].has_reason());
  ASSERT_EQ(changes.joined.size(), 1u);
  EXPECT_EQ(changes.joined[0].connection().generation(), 2u);
  roster.Clear();
  EXPECT_EQ(attendance.Reconcile(roster).left.size(), 1u);

  // A joined player who disconnects goes away once, keeps their seat, and
  // returns once when ready again; the seat's end is its one leave.
  *roster.Add() = connection(3, 1, true);
  EXPECT_EQ(attendance.Reconcile(roster).joined.size(), 1u);
  roster[0].set_away(true);
  roster[0].set_ready(false);
  changes = attendance.Reconcile(roster);
  ASSERT_EQ(changes.away.size(), 1u);
  EXPECT_TRUE(changes.left.empty());
  EXPECT_TRUE(attendance.Reconcile(roster).away.empty());
  roster[0].set_away(false);
  EXPECT_TRUE(attendance.Reconcile(roster).returned.empty());
  roster[0].set_ready(true);
  changes = attendance.Reconcile(roster);
  ASSERT_EQ(changes.returned.size(), 1u);
  EXPECT_TRUE(changes.joined.empty());
  roster[0].set_away(true);
  EXPECT_EQ(attendance.Reconcile(roster).away.size(), 1u);
  EXPECT_TRUE(attendance.Leave(3, players::DISCONNECT_REASON_KICKED));
  EXPECT_TRUE(attendance.Reconcile(roster).joined.empty());
}

TEST(ControllerTable, KeepsEachWatchersPressesAndOnlyTheCurrentEpoch) {
  namespace controllers = modlock::wasm::controllers;
  using Table = modlock::wasm::ControllerTable;
  Table table;
  std::vector<controllers::ControllerWants> wants;
  table.Listen([&](const controllers::ControllerWants& next) { wants.push_back(next); });
  const auto start = Table::Clock::now();
  int mod = 0;

  // Frame builds one frame of epoch for device 7, with button 0's edges.
  auto frame = [](uint32_t epoch, bool full, std::vector<uint32_t> pressed,
                  std::vector<uint32_t> released) {
    google::protobuf::RepeatedPtrField<controllers::ControllerFrame> frames;
    auto* f = frames.Add();
    f->set_epoch(epoch);
    f->set_full(full);
    f->set_focused(true);
    if (full) {
      f->add_added()->set_id(7);
    }
    auto* state = f->add_changed();
    state->set_id(7);
    state->add_axes(0.5F);
    state->mutable_pressed()->Add(pressed.begin(), pressed.end());
    state->mutable_released()->Add(released.begin(), released.end());
    return frames;
  };
  // Read lists what the mod reads at now.
  auto read = [&](Table::Clock::time_point now) {
    google::protobuf::RepeatedPtrField<controllers::PlayerControllers> out;
    table.Read(&mod, &out, now);
    return out;
  };

  // A watch is wanted with its epoch, and shows no stream until a full frame.
  table.Watch(&mod, 3, true);
  ASSERT_EQ(wants.size(), 2u);
  ASSERT_EQ(wants.back().wants_size(), 1);
  EXPECT_EQ(wants.back().wants(0).epoch(), 1u);
  table.Apply(3, frame(1, false, {0}, {}), false, start);
  EXPECT_EQ(read(start)[0].stream(), controllers::CONTROLLER_STREAM_NONE);

  // A tap between two of the mod's frames reaches it as a press and a
  // release, once.
  table.Apply(3, frame(1, true, {0}, {}), false, start);
  table.Apply(3, frame(1, false, {}, {0}), false, start);
  auto listed = read(start);
  ASSERT_EQ(listed[0].stream(), controllers::CONTROLLER_STREAM_LIVE);
  ASSERT_EQ(listed[0].controllers_size(), 1);
  EXPECT_EQ(listed[0].controllers(0).state().axes(0), 0.5F);
  EXPECT_EQ(listed[0].controllers(0).state().pressed_size(), 1);
  EXPECT_EQ(listed[0].controllers(0).state().released_size(), 1);
  EXPECT_EQ(read(start)[0].controllers(0).state().pressed_size(), 0);

  // A gap of 250 ms, as while QUIC resends one lost packet, stays live.
  EXPECT_EQ(read(start + std::chrono::milliseconds(250))[0].stream(),
            controllers::CONTROLLER_STREAM_LIVE);

  // Past the deadline the stream is stale and keeps its last state.
  listed = read(start + Table::kDeadline + std::chrono::milliseconds(1));
  EXPECT_EQ(listed[0].stream(), controllers::CONTROLLER_STREAM_STALE);
  EXPECT_EQ(listed[0].controllers_size(), 1);

  // A watch that ends and starts again is a new epoch, which the old
  // epoch's frames do not sync.
  table.Watch(&mod, 3, false);
  table.Watch(&mod, 3, true);
  EXPECT_EQ(wants.back().wants(0).epoch(), 2u);
  table.Apply(3, frame(1, true, {}, {}), false, start);
  EXPECT_EQ(read(start)[0].stream(), controllers::CONTROLLER_STREAM_NONE);

  // A reader that is opening or unavailable shows its state and reason,
  // with no deadline, until its full set arrives.
  auto answer = [](uint32_t epoch, controllers::ControllerReader reader, const char* reason) {
    google::protobuf::RepeatedPtrField<controllers::ControllerFrame> frames;
    auto* f = frames.Add();
    f->set_epoch(epoch);
    f->set_full(true);
    f->set_reader(reader);
    f->set_reason(reason);
    return frames;
  };
  table.Apply(3, answer(2, controllers::CONTROLLER_READER_OPENING, ""), false, start);
  EXPECT_EQ(read(start)[0].stream(), controllers::CONTROLLER_STREAM_OPENING);
  table.Apply(3, answer(2, controllers::CONTROLLER_READER_UNAVAILABLE, "no SDL3"), false, start);
  listed = read(start + Table::kDeadline * 2);
  EXPECT_EQ(listed[0].stream(), controllers::CONTROLLER_STREAM_UNAVAILABLE);
  EXPECT_EQ(listed[0].reason(), "no SDL3");
  EXPECT_EQ(listed[0].controllers_size(), 0);

  // An ended stream shows none again, and the mod's stop unwants the slot.
  table.Apply(3, frame(2, true, {}, {}), false, start);
  EXPECT_EQ(read(start)[0].reason(), "");
  EXPECT_EQ(read(start)[0].stream(), controllers::CONTROLLER_STREAM_LIVE);
  table.Apply(3, {}, true, start);
  EXPECT_EQ(read(start)[0].stream(), controllers::CONTROLLER_STREAM_NONE);
  table.Release(&mod);
  EXPECT_EQ(wants.back().wants_size(), 0);
  EXPECT_TRUE(read(start).empty());
}

TEST(ControllerTable, KeepsAtMostItsDeviceLimit) {
  namespace controllers = modlock::wasm::controllers;
  using Table = modlock::wasm::ControllerTable;
  Table table;
  int mod = 0;
  table.Watch(&mod, 3, true);

  // Name a new device in each frame, twice as many as the table keeps.
  const auto now = Table::Clock::now();
  google::protobuf::RepeatedPtrField<controllers::ControllerFrame> frames;
  for (uint32_t id = 0; id < 2 * Table::kMaxDevices; ++id) {
    auto* frame = frames.Add();
    frame->set_epoch(1);
    frame->set_full(id == 0);
    frame->add_added()->set_id(id);
  }
  table.Apply(3, frames, false, now);

  // Read back the first devices named.
  google::protobuf::RepeatedPtrField<controllers::PlayerControllers> out;
  table.Read(&mod, &out, now);
  ASSERT_EQ(out.size(), 1);
  EXPECT_EQ(out[0].controllers_size(), static_cast<int>(Table::kMaxDevices));
  EXPECT_EQ(out[0].controllers(0).info().id(), 0u);
}

TEST(ControllerTable, WantCarriesTheNewestHeldBinding) {
  namespace controllers = modlock::wasm::controllers;
  modlock::wasm::ControllerTable table;
  std::vector<controllers::ControllerWants> wants;
  table.Listen([&](const controllers::ControllerWants& next) { wants.push_back(next); });
  int first = 0;
  int second = 0;
  controllers::CommandBinding sticks;
  sticks.set_marker(1);
  controllers::CommandBinding other;
  other.set_marker(2);

  // A watch with a binding carries it, at the watch's epoch.
  table.Watch(&first, 3, true, &sticks);
  ASSERT_EQ(wants.back().wants_size(), 1);
  EXPECT_EQ(wants.back().wants(0).epoch(), 1u);
  EXPECT_EQ(wants.back().wants(0).binding().marker(), 1u);

  // The same binding again publishes nothing; a second watcher's binding
  // replaces it and keeps the epoch.
  const auto published = wants.size();
  table.Watch(&first, 3, true, &sticks);
  EXPECT_EQ(wants.size(), published);
  table.Watch(&second, 3, true, &other);
  EXPECT_EQ(wants.back().wants(0).epoch(), 1u);
  EXPECT_EQ(wants.back().wants(0).binding().marker(), 2u);

  // The newest watcher's stop restores the older binding, and the last
  // binding cleared leaves none.
  table.Watch(&second, 3, false);
  EXPECT_EQ(wants.back().wants(0).binding().marker(), 1u);
  table.Watch(&first, 3, true);
  EXPECT_FALSE(wants.back().wants(0).has_binding());
  EXPECT_EQ(wants.back().wants(0).epoch(), 1u);
}

TEST(WasmHost, HeldModKeepsItsBuildUntilReleased) {
  // Load the test mod, watching its events.
  WasmHost host({});
  Events events;
  host.Observe(&events);
  auto plugin = host.Load(EXTENSION_GO_WASM, PluginContext{.check_only = true});
  ASSERT_TRUE(plugin) << plugin.error();
  ASSERT_TRUE((*plugin)->Start());

  // Two builds of the mod at their own paths.
  const auto builds = std::filesystem::temp_directory_path() / "modlock-held-builds";
  const auto first = builds / "first" / "extension-go.wasm";
  const auto second = builds / "second" / "extension-go.wasm";
  for (const auto& build : {first, second}) {
    std::filesystem::create_directories(build.parent_path());
    std::filesystem::copy_file(EXTENSION_GO_WASM, build,
                               std::filesystem::copy_options::overwrite_existing);
  }

  // A reload of a held mod succeeds but leaves the running build in place.
  ASSERT_TRUE(host.Call("extension-go", "hold", "take", ""));
  EXPECT_TRUE(host.Held("extension-go"));
  ASSERT_TRUE(host.Reload(first));
  ASSERT_TRUE(host.Reload(second));
  EXPECT_EQ(events.seen, (std::vector<std::string>{"started", "held"}));

  // The newest waiting build replaces the running one on the frame after
  // release, starts without a hold, and its start names its own path.
  ASSERT_TRUE(host.Call("extension-go", "hold", "release", ""));
  EXPECT_EQ(events.seen, (std::vector<std::string>{"started", "held", "released"}));
  (*plugin)->Tick();
  EXPECT_EQ(events.seen, (std::vector<std::string>{"started", "held", "released", "reloaded"}));
  EXPECT_EQ(events.paths, (std::vector<std::filesystem::path>{EXTENSION_GO_WASM, second}));
  EXPECT_FALSE(host.Held("extension-go"));

  // Without a hold, a reload applies at once.
  ASSERT_TRUE(host.Reload(first));
  EXPECT_EQ(events.seen.back(), "reloaded");
  EXPECT_EQ(events.paths.back(), first);

  // A restart of a held mod waits, a second request is the same one, and
  // the first frame after the release restarts it once.
  ASSERT_TRUE(host.Call("extension-go", "hold", "take", ""));
  ASSERT_TRUE(host.Restart("extension-go"));
  ASSERT_TRUE(host.Restart("extension-go"));
  EXPECT_TRUE(host.Restarting("extension-go"));
  (*plugin)->Tick();
  EXPECT_EQ(events.seen.back(), "held");
  ASSERT_TRUE(host.Call("extension-go", "hold", "release", ""));
  (*plugin)->Tick();
  EXPECT_EQ(events.seen.back(), "reloaded");
  EXPECT_EQ(events.paths.back(), first);
  EXPECT_FALSE(host.Restarting("extension-go"));
  (*plugin)->Tick();
  EXPECT_EQ(events.seen.back(), "reloaded");
  EXPECT_EQ(std::ranges::count(events.seen, "reloaded"), 3);

  // A forced restart goes despite the hold, and the new instance holds
  // nothing.
  ASSERT_TRUE(host.Call("extension-go", "hold", "take", ""));
  ASSERT_TRUE(host.Restart("extension-go", true));
  (*plugin)->Tick();
  EXPECT_EQ(events.seen.back(), "reloaded");
  EXPECT_FALSE(host.Held("extension-go"));
  EXPECT_FALSE(host.Restarting("extension-go"));
  EXPECT_FALSE(host.Restart("no-such-mod"));
  (*plugin)->Stop();
  host.Unobserve(&events);
  std::filesystem::remove_all(builds);
}

// A service a mod calls can ask the host to replace or end that mod while the
// mod waits for the answer. The host says the mod is busy, and a reload waits
// for the next frame instead of freeing the running instance.
TEST(WasmHost, AModInsideAHostCallIsBusyAndKeepsItsInstance) {
  // Load two mods. The service the first one calls reloads it, and notes who
  // is busy.
  WasmHost host({});
  std::vector<bool> busy;
  host.Provide("shout",
               [&](std::string_view, std::string_view method,
                   std::string_view payload) -> std::expected<std::string, std::string> {
                 busy = {host.Busy("extension-go"), host.Busy("second"), host.Busy("absent")};
                 if (auto reloaded = host.Reload(EXTENSION_GO_WASM); !reloaded) {
                   return std::unexpected(reloaded.error());
                 }
                 return std::string(method) + ":" + std::string(payload);
               });
  Events events;
  host.Observe(&events);
  auto plugin = host.Load(EXTENSION_GO_WASM, PluginContext{.check_only = true});
  ASSERT_TRUE(plugin) << plugin.error();
  ASSERT_TRUE((*plugin)->Start());
  auto second = host.Load(EXTENSION_GO_WASM, PluginContext{.check_only = true}, "second");
  ASSERT_TRUE(second) << second.error();
  ASSERT_TRUE((*second)->Start());
  EXPECT_FALSE(host.Busy("extension-go"));

  // The running instance finishes its event, and only its mod was busy.
  const auto answer = host.Call("extension-go", "echo", "say", "hi");
  ASSERT_TRUE(answer) << answer.error();
  EXPECT_EQ(*answer, "say:hi");
  EXPECT_EQ(busy, (std::vector<bool>{true, false, false}));
  EXPECT_FALSE(host.Busy("extension-go"));
  EXPECT_EQ(events.seen, (std::vector<std::string>{"started", "started"}));

  // The new build starts on the next frame.
  (*plugin)->Tick();
  EXPECT_EQ(events.seen.back(), "reloaded");
  EXPECT_FALSE(host.Busy("extension-go"));
  (*second)->Stop();
  (*plugin)->Stop();
  host.Unobserve(&events);
}

// A mod can still be called while its build stops, so a line it sends then
// reaches the host as any other. Once stopped, it sends no more.
TEST(WasmHost, AStoppingModsLinesReachTheHostUntilItHasStopped) {
  // Have the mod send a line from inside its own halt.
  WasmHost host({});
  host.Provide("shout", Shout);
  Events events;
  std::expected<std::string, std::string> stopping;
  events.on_halted = [&] {
    stopping = host.Call("extension-go", "reach", "command", "");
  };
  host.Observe(&events);
  auto plugin = host.Load(EXTENSION_GO_WASM, PluginContext{.check_only = true});
  ASSERT_TRUE(plugin) << plugin.error();
  ASSERT_TRUE((*plugin)->Start());
  (*plugin)->Stop();
  ASSERT_FALSE(stopping);
  EXPECT_EQ(stopping.error(), "no game is running");

  // The stopped mod's code no longer runs, and no line ran without a game.
  const auto stopped = host.Call("extension-go", "reach", "command", "");
  ASSERT_FALSE(stopped);
  EXPECT_NE(stopped.error(), "no game is running");
  EXPECT_EQ(events.commanded, 0);
  host.Unobserve(&events);
}

// A mod that stops tells the others, and one of them may reload it at once.
// The new build waits for the next frame and is not lost with the old one.
TEST(WasmHost, AModReloadedWhileItStopsStartsOnTheNextFrame) {
  // Reload the mod from inside its own halt.
  WasmHost host({});
  host.Provide("shout", Shout);
  Events events;
  events.on_halted = [&] {
    events.on_halted = nullptr;
    EXPECT_TRUE(host.Reload(EXTENSION_GO_WASM));
  };
  host.Observe(&events);
  auto plugin = host.Load(EXTENSION_GO_WASM, PluginContext{.check_only = true});
  ASSERT_TRUE(plugin) << plugin.error();
  ASSERT_TRUE((*plugin)->Start());
  EXPECT_FALSE(host.Call("extension-go", "crash", "now", ""));
  EXPECT_FALSE(events.on_halted);

  // The next frame starts the new build.
  (*plugin)->Tick();
  const auto answer = host.Call("extension-go", "echo", "say", "hi");
  ASSERT_TRUE(answer) << answer.error();
  EXPECT_EQ(*answer, "SAY:HI");
  (*plugin)->Stop();
  host.Unobserve(&events);
}

TEST(WasmHost, StoppedModWaitsForRestart) {
  // Load the test mod with the shout service, watching its events.
  WasmHost host({});
  host.Provide("shout", Shout);
  Events events;
  host.Observe(&events);
  auto plugin = host.Load(EXTENSION_GO_WASM, PluginContext{.check_only = true});
  ASSERT_TRUE(plugin) << plugin.error();
  ASSERT_TRUE((*plugin)->Start());

  // A stopped mod stays stopped through later frames.
  EXPECT_FALSE(host.Call("extension-go", "crash", "now", ""));
  (*plugin)->Tick();
  ASSERT_EQ(events.seen.size(), 2u);
  EXPECT_TRUE(events.seen[1].starts_with("failed: stopped: "));
  EXPECT_FALSE(host.Call("extension-go", "echo", "say", "hi"));

  // A reload starts it again, serving.
  ASSERT_TRUE(host.Reload(EXTENSION_GO_WASM));
  EXPECT_EQ(events.seen.back(), "reloaded");
  auto answer = host.Call("extension-go", "echo", "say", "hi");
  ASSERT_TRUE(answer) << answer.error();
  EXPECT_EQ(*answer, "SAY:HI");
  (*plugin)->Stop();
  host.Unobserve(&events);
}

TEST(WasmHost, LoadsOnlyABuildNamedByASlug) {
  // A build whose manifest names anything but a slug does not load.
  WasmHost host({});
  const auto build = std::filesystem::temp_directory_path() / "modlock-slug";
  std::filesystem::create_directories(build);
  for (const char* slug : {"..", "a b", "a;quit", "Arena", "a--b", "a-"}) {
    std::ofstream(build / "mod.json") << R"({"slug": ")" << slug << R"(", "entry": "mod.wasm"})";
    auto plugin = host.Load(build, PluginContext{.check_only = true});
    ASSERT_FALSE(plugin) << slug;
    EXPECT_TRUE(plugin.error().ends_with("invalid slug")) << plugin.error();
  }

  // A slug passes, and the load goes on to the entry this build lacks.
  std::ofstream(build / "mod.json") << R"({"slug": "arena-2", "entry": "mod.wasm"})";
  auto named = host.Load(build, PluginContext{.check_only = true});
  ASSERT_FALSE(named);
  EXPECT_TRUE(named.error().starts_with("cannot read ")) << named.error();
  std::filesystem::remove_all(build);
}

TEST(WasmHost, PreparesABuildOffTheCallingThread) {
  // Prepare compiles in the background and reports ready, and the load that
  // follows reuses the compiled module.
  WasmHost host({});
  auto ready = host.Prepare(EXTENSION_GO_WASM);
  ASSERT_TRUE(ready) << ready.error();
  EXPECT_FALSE(*ready);
  const auto deadline = std::chrono::steady_clock::now() + std::chrono::seconds(60);
  while (ready && !*ready && std::chrono::steady_clock::now() < deadline) {
    std::this_thread::sleep_for(std::chrono::milliseconds(10));
    ready = host.Prepare(EXTENSION_GO_WASM);
  }
  ASSERT_TRUE(ready) << ready.error();
  ASSERT_TRUE(*ready);
  const auto started = std::chrono::steady_clock::now();
  auto plugin = host.Load(EXTENSION_GO_WASM, PluginContext{.check_only = true});
  ASSERT_TRUE(plugin) << plugin.error();
  EXPECT_LT(std::chrono::steady_clock::now() - started, std::chrono::seconds(1));

  // A build that cannot be read fails once, and the next call tries again.
  const auto missing = std::filesystem::temp_directory_path() / "modlock-prepare-missing";
  ASSERT_TRUE(host.Prepare(missing).value_or(true) == false);
  auto failed = host.Prepare(missing);
  while (failed && !*failed) {
    std::this_thread::sleep_for(std::chrono::milliseconds(10));
    failed = host.Prepare(missing);
  }
  ASSERT_FALSE(failed);
  auto again = host.Prepare(missing);
  ASSERT_TRUE(again);
  EXPECT_FALSE(*again);
}

}  // namespace
