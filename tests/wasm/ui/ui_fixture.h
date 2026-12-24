#pragma once

// What the tests of a mod's interface trees share.

#include <chrono>
#include <string>
#include <utility>

#include "wasm/ui/ui.h"

namespace ui_test {

using modlock::wasm::UiTrees;
using modlock::wasm::ui::Change;
using modlock::wasm::ui::Kind;

// Set returns a change that sets one node.
inline Change Set(std::string id, Kind kind, bool reset = false) {
  // Build a change that sets one node.
  Change change;
  change.set_reset(reset);
  auto* node = change.add_set();
  node->set_id(std::move(id));
  node->set_kind(kind);
  return change;
}

// kStart is when a test's presses begin.
inline constexpr auto kStart = std::chrono::steady_clock::time_point(std::chrono::hours(1));

}  // namespace ui_test
