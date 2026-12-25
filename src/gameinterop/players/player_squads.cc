#include "modlock/gameinterop/player_squads.h"

#include <array>
#include <atomic>

#include "modlock/gameinterop/connection_tracker.h"

namespace modlock::gameinterop {
namespace {

std::array<std::atomic<uint8_t>, kMaxPlayerSlots> g_squads;

// g_members counts the slots in a squad, so a free-for-all without squads costs
// one read.
std::atomic<int32_t> g_members{0};

}  // namespace

void SetSquad(int32_t slot, uint8_t squad) {
  if (!IsPlayerSlot(slot)) {
    return;
  }
  const auto before = g_squads[slot].exchange(squad, std::memory_order_relaxed);
  g_members.fetch_add((squad != 0) - (before != 0), std::memory_order_relaxed);
}

uint8_t SquadOf(int32_t slot) {
  return IsPlayerSlot(slot) ? g_squads[slot].load(std::memory_order_relaxed) : uint8_t{0};
}

bool HasSquads() {
  return g_members.load(std::memory_order_relaxed) != 0;
}

bool SameSquad(int32_t slot, int32_t other) {
  const auto squad = SquadOf(slot);
  return squad != 0 && slot != other && squad == SquadOf(other);
}

}  // namespace modlock::gameinterop
