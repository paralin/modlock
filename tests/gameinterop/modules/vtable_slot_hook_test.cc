// Tests for hooks stacked on one dispatch-table entry. Several parts of a host
// hook the same engine method, and the mods it loads decide in which order, so
// a hook must leave the stack cleanly from any place in it. The fixtures are
// writable fake tables.
#include "modlock/gameinterop/vtable_slot_hook.h"

#include <algorithm>
#include <array>
#include <atomic>
#include <optional>
#include <string>
#include <utility>

#include "gtest/gtest.h"

namespace {

using modlock::gameinterop::VtableSlotHook;

// g_calls records which targets one dispatch reached, in order.
std::string g_calls;

void Engine() {
  g_calls += 'e';
}

// Client is one replacement that records its name and calls through.
template <char kName>
struct Client {
  static inline std::atomic<void*> forward = nullptr;

  static void Thunk() {
    g_calls += kName;
    reinterpret_cast<void (*)()>(forward.load())();
  }
};

void* Ptr(void (*fn)()) {
  return reinterpret_cast<void*>(fn);
}

// Slot is an object whose dispatch table holds the one hooked entry.
struct Slot {
  void* table[1] = {Ptr(Engine)};
  void* object = table;

  template <char kName>
  VtableSlotHook Hook() {
    auto hook =
        VtableSlotHook::Install(&object, 0, Ptr(Client<kName>::Thunk), &Client<kName>::forward);
    EXPECT_TRUE(hook.has_value());
    return std::move(*hook);
  }

  // Dispatch calls the entry as the engine does and returns the targets reached.
  std::string Dispatch() {
    g_calls.clear();
    reinterpret_cast<void (*)()>(table[0])();
    return g_calls;
  }
};

TEST(VtableSlotHook, StackedHooksLeaveInAnyOrder) {
  // Try every order of removing three stacked hooks.
  std::array<size_t, 3> order{0, 1, 2};
  do {
    Slot slot;
    std::array<std::optional<VtableSlotHook>, 3> hooks;
    hooks[0].emplace(slot.Hook<'a'>());
    hooks[1].emplace(slot.Hook<'b'>());
    hooks[2].emplace(slot.Hook<'c'>());
    std::string expected = "cbae";
    ASSERT_EQ(slot.Dispatch(), expected);

    // Each removal leaves the others active, and one call reaches the engine.
    for (const size_t index : order) {
      hooks[index].reset();
      std::erase(expected, static_cast<char>('a' + index));
      EXPECT_EQ(slot.Dispatch(), expected);
    }
    EXPECT_EQ(slot.table[0], Ptr(Engine));
  } while (std::ranges::next_permutation(order).found);
}

TEST(VtableSlotHook, AHookReturnsAfterLeavingTheMiddle) {
  // Remove the older of two hooks, then install it again above the other.
  Slot slot;
  std::optional<VtableSlotHook> older(slot.Hook<'a'>());
  const auto newer = slot.Hook<'b'>();
  older.reset();
  older.emplace(slot.Hook<'a'>());
  EXPECT_EQ(slot.Dispatch(), "abe");
  EXPECT_EQ(older->Original(), Ptr(Client<'b'>::Thunk));
}

TEST(VtableSlotHook, AMovedHookKeepsItsPlace) {
  // Move the older hook while the newer one is stacked on it.
  Slot slot;
  auto older = slot.Hook<'a'>();
  auto newer = slot.Hook<'b'>();
  std::optional<VtableSlotHook> moved(std::move(older));
  EXPECT_EQ(slot.Dispatch(), "bae");

  // The new holder removes it from under the newer hook.
  moved.reset();
  EXPECT_EQ(slot.Dispatch(), "be");
  EXPECT_EQ(newer.Original(), Ptr(Engine));
}

TEST(VtableSlotHook, ForwardKeepsItsTargetAfterRestore) {
  // A thunk the engine already entered can still call through.
  Slot slot;
  auto hook = slot.Hook<'a'>();
  hook.Restore();
  EXPECT_EQ(hook.Original(), nullptr);
  EXPECT_EQ(Client<'a'>::forward.load(), Ptr(Engine));
  EXPECT_EQ(slot.Dispatch(), "e");
}

}  // namespace
