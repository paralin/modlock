// Contract tests for the containers that release a module's state.
#include <gtest/gtest.h>

#include <cstdint>
#include <optional>
#include <string>
#include <type_traits>
#include <variant>
#include <vector>

#include "wasm/core/lifetime.h"

namespace {

using namespace modlock::wasm;

// Log records what the containers and hooks under test do, in order.
using Log = std::vector<std::string>;

// kDropped ends with every event; kUndone is undone by every event.
constexpr SlotLife kDropped{.leave = kDrop, .world_ending = kDrop, .clear = kDrop};
constexpr SlotLife kUndone{.leave = kUndo, .world_ending = kUndo, .clear = kUndo};
constexpr SlotLife kKept{.leave = kKeep, .world_ending = kKeep, .clear = kKeep};

// Decides reports whether a container of life compiles.
template <SlotLife kLife>
concept SlotDecides = requires { typename PerSlot<int, kLife>; };
template <WorldLife kLife>
concept WorldDecides =
    requires { typename PerEntity<int, kLife>; } && requires { typename Single<int, kLife>; };

// A container whose life leaves an event undecided does not compile.
static_assert(SlotDecides<kDropped>);
static_assert(!SlotDecides<SlotLife{.world_ending = kDrop, .clear = kDrop}>);
static_assert(!SlotDecides<SlotLife{.leave = kDrop, .clear = kDrop}>);
static_assert(!SlotDecides<SlotLife{.leave = kDrop, .world_ending = kDrop}>);
static_assert(WorldDecides<WorldLife{.world_ending = kKeep, .clear = kDrop}>);
static_assert(!WorldDecides<WorldLife{.clear = kDrop}>);
static_assert(!WorldDecides<WorldLife{.world_ending = kKeep}>);

// A container that undoes a value takes its undo function, and no other does.
static_assert(!std::is_constructible_v<PerSlot<int, kUndone>, Module&>);
static_assert(!std::is_constructible_v<PerSlot<int, kDropped>, Module&, void (*)(int32_t, int&)>);
static_assert(!std::is_constructible_v<
              Single<int, WorldLife{.world_ending = kKeep, .clear = kUndo}>, Module&>);

// Slots is a module with one container of each life, and logs each undo and
// hook.
struct Slots : Module {
  explicit Slots(Log& log) : log(log) {}

  void AfterWorldEnding() override { log.push_back("after world"); }

  void AfterLeave(int32_t slot) override { log.push_back("after leave " + std::to_string(slot)); }

  void AfterClear() override { log.push_back("after clear"); }

  Log& log;
  PerSlot<int, kKept> kept{*this};
  PerSlot<int, kDropped> dropped{*this};
  PerSlot<int, kUndone> first{
      *this, [this](int32_t slot, int& value) {
        log.push_back("first " + std::to_string(slot) + "=" + std::to_string(value));
      }};
  PerSlot<int, kUndone> second{
      *this, [this](int32_t slot, int&) { log.push_back("second " + std::to_string(slot)); }};
};

// Fill holds a value for slots 1 and 2 in every container of slots.
void Fill(Slots& slots) {
  for (const int32_t slot : {1, 2}) {
    slots.kept.Hold(slot, slot * 10);
    slots.dropped.Hold(slot, slot * 10);
    slots.first.Hold(slot, slot * 10);
    slots.second.Hold(slot, slot * 10);
  }
}

TEST(Lifetime, LeaveEndsOnlyTheSlotsValues) {
  // The last container declared goes first, and the hook runs last.
  Log log;
  Slots slots(log);
  Fill(slots);
  slots.Leave(1);
  EXPECT_EQ(log, (Log{"second 1", "first 1=10", "after leave 1"}));

  // The other player's values stay.
  EXPECT_TRUE(slots.kept.Contains(1));
  EXPECT_FALSE(slots.dropped.Contains(1));
  EXPECT_FALSE(slots.first.Contains(1));
  EXPECT_TRUE(slots.dropped.Contains(2));
  EXPECT_TRUE(slots.first.Contains(2));
}

TEST(Lifetime, WorldEndingAndClearEndEveryValue) {
  Log log;
  Slots slots(log);
  Fill(slots);
  slots.WorldEnding();
  EXPECT_EQ(log, (Log{"second 1", "second 2", "first 1=10", "first 2=20", "after world"}));
  EXPECT_FALSE(slots.kept.Empty());
  EXPECT_TRUE(slots.dropped.Empty());

  // A second release has nothing left to undo.
  log.clear();
  slots.Clear();
  EXPECT_EQ(log, (Log{"after clear"}));
  EXPECT_FALSE(slots.kept.Empty());
}

TEST(Lifetime, ForgetSkipsTheUndoAndReleaseRunsIt) {
  Log log;
  Slots slots(log);
  Fill(slots);
  slots.first.Forget(1);
  slots.first.Release(2);
  slots.first.Release(2);
  EXPECT_EQ(log, (Log{"first 2=20"}));
}

TEST(Lifetime, AnUndoMayReleaseOtherEntries) {
  // Releasing 1 releases 2 as well, so the walk skips it and goes on to 3.
  struct Chain : Module {
    Log log;
    PerSlot<int, kUndone> values{*this, [this](int32_t slot, int&) {
                                   log.push_back(std::to_string(slot));
                                   EXPECT_FALSE(values.Contains(slot));
                                   values.Release(slot);
                                   if (slot == 1) {
                                     values.Release(2);
                                   }
                                 }};
  } chain;

  for (const int32_t slot : {1, 2, 3}) {
    chain.values.Hold(slot);
  }
  chain.Clear();
  EXPECT_EQ(chain.log, (Log{"1", "2", "3"}));
}

TEST(Lifetime, EntitiesAndSinglesIgnoreALeave) {
  // Entities holds a value by a handle that equals the leaving player's slot.
  struct Entities : Module {
    int undone = 0;
    PerEntity<std::monostate, WorldLife{.world_ending = kDrop, .clear = kDrop}> entities{*this};
    Single<float, WorldLife{.world_ending = kKeep, .clear = kDrop}> kept{*this};
    Single<int, WorldLife{.world_ending = kDrop, .clear = kUndo}> undo{
        *this, [this](int& value) { undone += value; }};
  } module;

  module.entities.Hold(4);
  module.kept.Hold(1.5f);
  module.undo.Hold(7);
  module.Leave(4);
  EXPECT_TRUE(module.entities.Contains(4));
  EXPECT_TRUE(module.undo);

  // The world's end drops one, keeps one and undoes neither.
  module.WorldEnding();
  EXPECT_TRUE(module.entities.Empty());
  EXPECT_FALSE(module.undo);
  EXPECT_EQ(module.undone, 0);
  EXPECT_EQ(*module.kept.Find(), 1.5f);

  // The mod's stop undoes what it still holds.
  module.undo.Hold(7);
  module.Clear();
  EXPECT_EQ(module.undone, 7);
  EXPECT_EQ(module.kept.Take(), std::nullopt);
}

}  // namespace
