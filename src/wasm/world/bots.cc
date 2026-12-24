#include "wasm/world/bots.h"

#include "modlock/gameinterop/connection_tracker.h"

namespace modlock::wasm {

using gameinterop::ConnectionTracker;

bool Bots::Holds(int32_t slot, uint32_t generation) {
  const auto state = ConnectionTracker::StateForSlot(slot);
  return state.occupied && state.is_bot && state.generation == generation;
}

void Bots::Add(int32_t slot) {
  added_.Hold(slot, ConnectionTracker::StateForSlot(slot).generation);
}

Result<> Bots::Remove(int32_t slot) {
  // A bot that already left, whoever holds its slot now, is no longer the
  // mod's.
  const auto* added = added_.Find(slot);
  if (added == nullptr || !Holds(slot, *added)) {
    added_.Forget(slot);
    return std::unexpected("the mod added no bot in that slot");
  }

  // Disconnect it, and forget it only once the server agreed.
  const uint32_t generation = *added;
  MODLOCK_CHECK(disconnect_(slot));
  added_.Forget(slot);
  departing_[slot] = generation;
  return {};
}

bool Bots::Departing() {
  std::erase_if(departing_, [](const auto& entry) { return !Holds(entry.first, entry.second); });
  return !departing_.empty();
}

}  // namespace modlock::wasm
