// Contract tests for the mods that change the world: mods built with the
// previous library and with this one make, move, hide and remove one entity of
// each kind through the host's own World over a fake game.
#include <chrono>
#include <cstdint>
#include <memory>
#include <set>
#include <string>
#include <utility>
#include <vector>

#include "gtest/gtest.h"
#include "tests/mod_source.h"
#include "tests/wasm/world/world_fixture.h"
#include "wasm/runtime/instance.h"

namespace world_test {

namespace {

using modlock::wasm::CommandEvent;
using modlock::wasm::CommandResult;
using modlock::wasm::FrameEvent;
using modlock::wasm::Instance;
using modlock::wasm::Limits;
using modlock::wasm::LogRequest;
using modlock::wasm::Runtime;
using modlock::wasm::StartEvent;

// ModTest runs a mod whose chat commands each take one step in the life of a
// model, a text, a particle, a unit, a pickup and a plain entity.
class ModTest : public WorldTest {
 protected:
  // Start loads runtime's module and starts the mod in source.
  void Start(const char* module, std::string source) {
    auto loaded = Instance::Load(runtime_, ReadFile(module), Limits{}, [this](const Call& call) {
      // Keep each log line, and answer the rest from the world.
      if (call.method() == "Log") {
        LogRequest line;
        line.ParseFromString(call.request());
        log_.push_back(line.message());
        return Reply();
      }
      calls_.insert(call.method());
      auto reply = modlock::wasm::Dispatch(HostCalls{.world = world_.get()}, call);
      if (!reply.error().empty()) {
        errors_.push_back(call.method() + ": " + reply.error());
      }
      return reply;
    });
    ASSERT_TRUE(loaded) << loaded.error();
    instance_ = std::move(*loaded);
    StartEvent start;
    start.set_source(std::move(source));
    const auto started = instance_->Deliver(Event("Start", start));
    ASSERT_TRUE(started) << started.error();
    ASSERT_EQ(started->error(), "");
    calls_.clear();
    errors_.clear();
  }

  // Run has Bob type a command and returns what the mod logged of it.
  std::string Run(std::string line) {
    // The mod claims the command, and its handler runs on the next frame.
    log_.clear();
    errors_.clear();
    CommandEvent command;
    command.set_player(kBob);
    command.set_line(line);
    const auto claimed = instance_->Deliver(Event("Command", command));
    EXPECT_TRUE(claimed) << claimed.error();
    CommandResult result;
    EXPECT_TRUE(claimed && result.ParseFromString(claimed->response()) && result.claimed());

    // Run the frame, for the mod and then for its world.
    FrameEvent frame;
    frame.set_tick(++tick_);
    const auto framed = instance_->Deliver(Event("Frame", frame));
    EXPECT_TRUE(framed) << framed.error();
    world_->Frame();
    EXPECT_EQ(log_.size(), 1U);
    return log_.empty() ? "" : log_.front();
  }

  // Made returns the handles of the six entities the mod's make step placed.
  static std::vector<uint32_t> Made() {
    std::vector<uint32_t> handles;
    for (const char* name : {"prop_dynamic_override", "point_worldtext", "info_particle_system",
                             "npc_trooper", "citadel_item_pickup_idol", "prop_dynamic"}) {
      handles.push_back(Now().Only(name));
    }
    return handles;
  }

  Runtime runtime_;
  std::unique_ptr<Instance> instance_;
  std::vector<std::string> log_;
  std::vector<std::string> errors_;
  std::set<std::string> calls_;
  int32_t tick_ = 0;
};

TEST_F(ModTest, AModOfThePreviousLibraryKeepsWorking) {
  // Make one of each kind. A text answers no entity, as before.
  const auto source = ReadFile(ENTITIES_PREVIOUS_JS);
  ASSERT_NO_FATAL_FAILURE(Start(QUICKJS_WASM, {source.begin(), source.end()}));
  EXPECT_EQ(Run("make"), "make true true true true true true true false true true");
  EXPECT_EQ(errors_, Strings{"ObjectEntity: the object is text, which has no entity"});
  const auto made = Made();
  EXPECT_EQ(Now().Living(), made.size());
  EXPECT_EQ(Now().Find(made[1]).text, "one");
  EXPECT_EQ(Now().Find(made[3]).position, (Vector{10, 11, 12}));

  // Move each one, in the way its kind moves.
  EXPECT_EQ(Run("move"), "move true true true true true true");
  EXPECT_EQ(errors_, Strings{});
  Strings moved;
  for (const auto handle : made) {
    moved.push_back(Now().Find(handle).moved);
  }
  EXPECT_EQ(moved, (Strings{"set", "teleport", "teleport", "set", "teleport", "teleport"}));
  for (const size_t each : {0, 1, 2, 3, 4}) {
    EXPECT_EQ(Now().Find(made[each]).position, (Vector{100, 200, 300})) << each;
  }

  // A part the mod left out stays, but this call turns a text to zero angles.
  EXPECT_EQ(Now().Find(made[0]).facing, (Vector{0, 90, 0}));
  EXPECT_EQ(Now().Find(made[1]).facing, (Vector{0, 0, 0}));
  EXPECT_EQ(Now().Find(made[2]).facing, (Vector{0, 45, 0}));
  EXPECT_EQ(Now().Find(made[3]).velocity, (Vector{5, 0, 0}));
  EXPECT_EQ(Now().Find(made[5]).position, (Vector{16, 17, 18}));
  EXPECT_EQ(Now().Find(made[5]).facing, (Vector{0, 60, 0}));

  // Change the text's words.
  EXPECT_EQ(Run("rename"), "rename true");
  EXPECT_EQ(Now().Find(made[1]).text, "two");

  // Hide the objects from Bob, then show them again.
  EXPECT_EQ(Run("hide"), "hide true true true");
  EXPECT_EQ(Receivers(made), (Strings{"A", "A", "A", "AB", "AB", "AB"}));
  EXPECT_EQ(Run("reveal"), "reveal true true true");
  EXPECT_EQ(Receivers(made), (Strings{"AB", "AB", "AB", "AB", "AB", "AB"}));

  // Show every one only to Bob, then to everyone.
  EXPECT_EQ(Run("only"), "only true true true true true true");
  EXPECT_EQ(Receivers(made), (Strings{"B", "B", "B", "B", "B", "B"}));
  EXPECT_EQ(Run("all"), "all true true true true true true");
  EXPECT_EQ(Receivers(made), (Strings{"AB", "AB", "AB", "AB", "AB", "AB"}));

  // Remove them. The particle's entity stays until its end cap has played.
  EXPECT_EQ(Run("remove"), "remove true true true true true true false false");
  EXPECT_EQ(errors_, Strings{"MoveObject: no object has that identifier"});
  EXPECT_EQ(Now().Living(), 1U);
  services_->elapsed = std::chrono::seconds(3);
  world_->Frame();
  EXPECT_EQ(Now().Living(), 0U);
}

TEST_F(ModTest, StoppingAModOfThePreviousLibraryLeavesNothing) {
  // Make one of each kind, shown only to Bob.
  const auto source = ReadFile(ENTITIES_PREVIOUS_JS);
  ASSERT_NO_FATAL_FAILURE(Start(QUICKJS_WASM, {source.begin(), source.end()}));
  Run("make");
  Run("only");
  const auto made = Made();

  // Stop the mod: nothing it made stays, and no limit outlives it.
  instance_.reset();
  world_->Clear();
  EXPECT_EQ(Receivers(made), (Strings{"AB", "AB", "AB", "AB", "AB", "AB"}));
  services_->elapsed = std::chrono::seconds(3);
  world_->Frame();
  EXPECT_EQ(Now().Living(), 0U);
}

// Library is a language whose current library runs the mod in ENTITIES_MOD.
struct Library {
  const char* name;
  const char* module;
  std::string (*source)();
};

// LuauMod packs the mod with the Luau library.
std::string LuauMod() {
  const std::string library = LUAU_LIBRARY;
  return Zip({
      {"main.luau", Text(ENTITIES_MOD "/main.luau")},
      {"@modlock/init.luau", Text(library + "/init.luau")},
      {"@modlock/wire.luau", Text(library + "/wire.luau")},
  });
}

// PythonMod packs the mod with the Python library.
std::string PythonMod() {
  const std::string library = PYTHON_LIBRARY;
  return Zip({
      {"main.py", Text(ENTITIES_MOD "/main.py")},
      {"modlock/__init__.py", Text(library + "/__init__.py")},
      {"modlock/hero_table.py", Text(library + "/hero_table.py")},
      {"modlock/heroes.py", Text(library + "/heroes.py")},
      {"modlock/wire.py", Text(library + "/wire.py")},
  });
}

// LibraryTest runs the mod that reaches every kind through Entity's methods.
class LibraryTest : public ModTest, public ::testing::WithParamInterface<Library> {};

INSTANTIATE_TEST_SUITE_P(Libraries, LibraryTest,
                         ::testing::Values(Library{"Luau", LUAU_WASM, &LuauMod},
                                           Library{"Python", PYTHON_WASM, &PythonMod}),
                         [](const auto& test) { return test.param.name; });

TEST_P(LibraryTest, EntityServesEveryKind) {
  // Make one of each kind.
  ASSERT_NO_FATAL_FAILURE(Start(GetParam().module, GetParam().source()));
  EXPECT_EQ(Run("make"), "make true true");
  EXPECT_EQ(errors_, Strings{});
  const auto made = Made();
  EXPECT_EQ(Now().Living(), made.size());

  // One call moves them all, each in the way its kind moves.
  const std::string all = " true true true true true true";
  EXPECT_EQ(Run("move"), "move" + all);
  Strings moved;
  for (const auto handle : made) {
    const auto& entity = Now().Find(handle);
    moved.push_back(entity.moved);
    EXPECT_EQ(entity.position, (Vector{100, 200, 300})) << entity.name;
    EXPECT_EQ(entity.facing, (Vector{0, 30, 0})) << entity.name;
    EXPECT_EQ(entity.velocity, (Vector{5, 0, 0})) << entity.name;
  }
  EXPECT_EQ(moved[3], "set");

  // A part the mod leaves out stays.
  EXPECT_EQ(Run("turn"), "turn" + all);
  for (const auto handle : made) {
    const auto& entity = Now().Find(handle);
    EXPECT_EQ(entity.position, (Vector{100, 200, 300})) << entity.name;
    EXPECT_EQ(entity.facing, (Vector{0, 60, 0})) << entity.name;
  }

  // A kind keeps the calls that are its own.
  EXPECT_EQ(Run("rename"), "rename true");
  EXPECT_EQ(Now().Find(made[1]).text, "two");

  // Hide every one from Bob, a unit and a pickup included, and show it again.
  EXPECT_EQ(Run("hide"), "hide" + all);
  EXPECT_EQ(Receivers(made), (Strings{"A", "A", "A", "A", "A", "A"}));
  EXPECT_EQ(Run("reveal"), "reveal" + all);
  EXPECT_EQ(Receivers(made), (Strings{"AB", "AB", "AB", "AB", "AB", "AB"}));

  // Show every one only to Bob, then to everyone.
  EXPECT_EQ(Run("only"), "only" + all);
  EXPECT_EQ(Receivers(made), (Strings{"B", "B", "B", "B", "B", "B"}));
  EXPECT_EQ(Run("all"), "all" + all);
  EXPECT_EQ(Receivers(made), (Strings{"AB", "AB", "AB", "AB", "AB", "AB"}));

  // Remove them. The particle's entity stays until its end cap has played.
  EXPECT_EQ(Run("remove"), "remove" + all);
  EXPECT_EQ(errors_, Strings{});
  EXPECT_EQ(Now().Living(), 1U);
  services_->elapsed = std::chrono::seconds(3);
  EXPECT_EQ(Run("gone"), "gone false false");
  EXPECT_EQ(errors_, Strings{"MoveEntity: no live entity has that handle"});
  EXPECT_EQ(Now().Living(), 0U);

  // The library reached no call that is deprecated.
  EXPECT_EQ(calls_,
            (std::set<std::string>{"CreateEntity", "CreateModel", "CreateParticle", "CreatePickup",
                                   "CreateText", "MoveEntity", "PickupPresent", "RemoveEntity",
                                   "SetEntityHidden", "SetText", "ShowEntityOnlyTo",
                                   "ShowEntityToAll", "SpawnNpc"}));
}

TEST_P(LibraryTest, StoppingTheModLeavesNothing) {
  // Make one of each kind, shown only to Bob.
  ASSERT_NO_FATAL_FAILURE(Start(GetParam().module, GetParam().source()));
  EXPECT_EQ(Run("make"), "make true true");
  Run("only");
  const auto made = Made();

  // Stop the mod: nothing it made stays, and no limit outlives it.
  instance_.reset();
  world_->Clear();
  EXPECT_EQ(Receivers(made), (Strings{"AB", "AB", "AB", "AB", "AB", "AB"}));
  services_->elapsed = std::chrono::seconds(3);
  world_->Frame();
  EXPECT_EQ(Now().Living(), 0U);
}

}  // namespace

}  // namespace world_test
