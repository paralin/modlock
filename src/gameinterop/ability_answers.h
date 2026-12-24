#pragma once

#include <cstddef>
#include <cstdint>
#include <expected>
#include <optional>
#include <string>
#include <unordered_map>
#include <utility>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/vtable_slot_hook.h"
#include "try.h"

namespace modlock::gameinterop {

// AbilityAnswers replaces the answer one virtual query gives for the abilities
// that have their own answer, keyed by entity handle. Every other ability
// reaches the entry its table held. At most one lives for each Answer type,
// since the replacement carries no state of its own. It belongs to the engine
// thread, and destruction restores every entry.
template <typename Answer>
class AbilityAnswers {
 public:
  using HandleOf = std::optional<uint32_t> (*)(void* ability);

  // Installed reports whether one is live.
  static bool Installed() { return active_ != nullptr; }

  AbilityAnswers(size_t slot, HandleOf handle_of)
      : slot_(slot), handle_of_(handle_of != nullptr ? handle_of : ReferenceHandleOf) {
    active_ = this;
  }

  AbilityAnswers(const AbilityAnswers&) = delete;
  AbilityAnswers& operator=(const AbilityAnswers&) = delete;

  ~AbilityAnswers() {
    // The hooks restore their entries as they go.
    hooks_.clear();
    active_ = nullptr;
  }

  // Set gives the live ability an answer, or returns it to the game's own.
  std::expected<void, std::string> Set(void* ability, uint32_t handle,
                                       std::optional<Answer> answer) {
    if (handle_of_(ability) != handle) {
      return std::unexpected("the ability handle does not match its entity");
    }
    if (!answer) {
      answers_.erase(handle);
      return {};
    }

    // Hook the ability's table once and store the answer.
    auto* table = *static_cast<void***>(ability);
    if (!hooks_.contains(table)) {
      MODLOCK_TRY(hook, VtableSlotHook::Install(ability, slot_, reinterpret_cast<void*>(&Reply)));
      hooks_.emplace(table, std::move(*hook));
    }
    answers_[handle] = *answer;
    return {};
  }

  // Find returns the answer Set gave the handle, or nothing.
  std::optional<Answer> Find(uint32_t handle) const {
    const auto found = answers_.find(handle);
    return found == answers_.end() ? std::nullopt : std::optional(found->second);
  }

 private:
  // Reply replaces the query.
  static Answer Reply(void* ability) {
    const auto hook = active_->hooks_.find(*static_cast<void***>(ability));
    if (hook == active_->hooks_.end()) {
      return 0;
    }
    if (const auto handle = active_->handle_of_(ability)) {
      if (const auto answer = active_->Find(*handle)) {
        return *answer;
      }
    }
    return reinterpret_cast<Answer (*)(void*)>(hook->second.Original())(ability);
  }

  static inline AbilityAnswers* active_ = nullptr;

  size_t slot_;
  HandleOf handle_of_;
  // hooks_ holds one hook for each dispatch table, which the abilities of a
  // class share.
  std::unordered_map<void**, VtableSlotHook> hooks_;
  std::unordered_map<uint32_t, Answer> answers_;
};

}  // namespace modlock::gameinterop
