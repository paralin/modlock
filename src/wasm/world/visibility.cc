//go:build deps_only

#include "wasm/world/visibility.h"

#include "modlock/gameinterop/connection_tracker.h"

namespace modlock::wasm {

std::expected<uint64_t, std::string> Visibility::Audience(
    const google::protobuf::RepeatedField<int32_t>& players) {
  uint64_t slots = 0;
  for (const auto slot : players) {
    if (!gameinterop::IsPlayerSlot(slot)) {
      return std::unexpected("player slot out of range");
    }
    slots |= uint64_t{1} << slot;
  }
  return slots;
}

void Visibility::Unhide(int32_t slot, uint32_t entity) {
  auto hidden = hidden_.find(slot);
  if (hidden == hidden_.end()) {
    return;
  }
  hidden->second.erase(entity);
  if (hidden->second.empty()) {
    hidden_.erase(hidden);
  }
}

void Visibility::Remove(uint32_t entity) {
  // Take the entity's limits out, collecting the players they allow.
  const auto current = Current(entity);
  replaced_.erase(entity);
  bool limited = false;
  uint64_t allowed = ~uint64_t{0};
  if (const auto audience = audiences_.find(entity); audience != audiences_.end()) {
    limited = true;
    allowed = audience->second;
    audiences_.erase(audience);
  }
  for (auto it = hidden_.begin(); it != hidden_.end();) {
    if (it->second.erase(entity) != 0) {
      limited = true;
      if (gameinterop::IsPlayerSlot(it->first)) {
        allowed &= ~(uint64_t{1} << it->first);
      }
    }
    it = it->second.empty() ? hidden_.erase(it) : std::next(it);
  }

  // Keep them as one audience on the entity that retires.
  if (limited && current) {
    audiences_[*current] = allowed;
  }
}

void Visibility::Leave(int32_t slot) {
  // Show the slot every entity, and take its bit out of every audience.
  hidden_.erase(slot);
  if (!gameinterop::IsPlayerSlot(slot)) {
    return;
  }
  const uint64_t bit = uint64_t{1} << slot;
  for (auto& [entity, slots] : audiences_) {
    slots &= ~bit;
  }
}

}  // namespace modlock::wasm
