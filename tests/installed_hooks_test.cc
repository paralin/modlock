#include "installed_hooks.h"

#include <gtest/gtest.h>

#include <algorithm>
#include <array>
#include <expected>
#include <optional>
#include <string>
#include <utility>
#include <vector>

#include "modlock/gameinterop/thunk_owner.h"
#include "modlock/gameinterop/vtable_slot_hook.h"

namespace {

using modlock::InstalledHooks;
using modlock::gameinterop::ThunkOwner;
using modlock::gameinterop::VtableSlotHook;

// Event stands for the engine object whose one method three hooks share.
struct Event {
  void* method = this;
  void** table = &method;
};

TEST(InstalledHooks, PutsTheEngineFunctionBackAfterEveryOrderOfInstallation) {
  // Install the three hooks in each order.
  std::array<int, 3> order{0, 1, 2};
  do {
    Event event;
    std::array<int, 3> targets{};
    std::array<std::optional<ThunkOwner>, 3> slots;
    {
      InstalledHooks hooks;
      for (const int hook : order) {
        ASSERT_TRUE(hooks.Install(slots[hook], [&]() -> std::expected<ThunkOwner, std::string> {
          auto installed = VtableSlotHook::Install(&event.table, 0, &targets[hook]);
          if (!installed) {
            return std::unexpected(installed.error());
          }
          return ThunkOwner(std::move(*installed), nullptr);
        }));
        ASSERT_EQ(event.method, &targets[hook]);
      }
    }

    // Every hook is off, and the engine's own function is back.
    EXPECT_EQ(event.method, &event);
    for (const auto& slot : slots) {
      EXPECT_FALSE(slot);
    }
  } while (std::next_permutation(order.begin(), order.end()));
}

// Named records its name when it is removed.
struct Named {
  Named(std::vector<std::string>& log, std::string name) : log(&log), name(std::move(name)) {}

  Named(Named&& other) noexcept : log(std::exchange(other.log, nullptr)), name(other.name) {}

  ~Named() {
    if (log) {
      log->push_back(name);
    }
  }

  std::vector<std::string>* log;
  std::string name;
};

TEST(InstalledHooks, OrdersAHookByTheCallThatInstalledIt) {
  // Fail the ping filter once, then install it after the chat hook.
  std::vector<std::string> removed;
  std::optional<Named> posts;
  std::optional<Named> chat;
  std::optional<Named> pings;
  InstalledHooks hooks;
  const auto named = [&](const char* name) {
    return [&removed, name]() -> std::expected<Named, std::string> {
      return Named(removed, name);
    };
  };
  ASSERT_TRUE(hooks.Install(posts, named("posts")));
  EXPECT_FALSE(hooks.Install(
      pings, []() -> std::expected<Named, std::string> { return std::unexpected("not ready"); }));
  ASSERT_TRUE(hooks.Install(chat, named("chat")));
  ASSERT_TRUE(hooks.Install(pings, named("pings")));

  // A later call finds the post filter installed and does not move it.
  ASSERT_TRUE(hooks.Install(posts, named("posts again")));
  ASSERT_TRUE(removed.empty());

  // The ping filter goes before the post filter it registered with.
  hooks.Remove();
  EXPECT_EQ(removed, (std::vector<std::string>{"pings", "chat", "posts"}));
  hooks.Remove();
  EXPECT_EQ(removed.size(), 3U);
}

}  // namespace
