//go:build deps_only

#include "wasm/visibility.h"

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

void Visibility::Unhide(int32_t slot, uint32_t object) {
  auto hidden = hidden_.find(slot);
  if (hidden == hidden_.end()) {
    return;
  }
  hidden->second.erase(object);
  if (hidden->second.empty()) {
    hidden_.erase(hidden);
  }
}

void Visibility::RemoveObject(uint32_t object, std::optional<uint32_t> entity) {
  // Keep each retiring entity hidden from the same players who could not see
  // the object, without withholding it from clients that already hold it.
  bool restricted = false;
  uint64_t allowed = ~uint64_t{0};
  if (const auto audience = object_audiences_.find(object); audience != object_audiences_.end()) {
    restricted = true;
    allowed &= audience->second;
    object_audiences_.erase(audience);
  }
  for (auto it = hidden_.begin(); it != hidden_.end();) {
    if (it->second.erase(object) != 0) {
      restricted = true;
      if (gameinterop::IsPlayerSlot(it->first)) {
        allowed &= ~(uint64_t{1} << it->first);
      }
    }
    if (it->second.empty()) {
      it = hidden_.erase(it);
    } else {
      ++it;
    }
  }
  if (restricted && entity) {
    const auto [entry, added] = audiences_.try_emplace(*entity, allowed);
    if (!added) {
      entry->second &= allowed;
    }
  }
}

void Visibility::Leave(int32_t slot) {
  // Show the slot every object, and take its bit out of every audience.
  hidden_.erase(slot);
  if (!gameinterop::IsPlayerSlot(slot)) {
    return;
  }
  const uint64_t bit = uint64_t{1} << slot;
  for (auto& [entity, slots] : audiences_) {
    slots &= ~bit;
  }
  for (auto& [object, slots] : object_audiences_) {
    slots &= ~bit;
  }
}

}  // namespace modlock::wasm
