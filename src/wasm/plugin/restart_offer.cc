//go:build deps_only

#include "wasm/plugin/restart_offer.h"

namespace modlock::wasm {

void RestartOffer::Slow(Clock::time_point now) {
  if (std::holds_alternative<None>(state_) || std::holds_alternative<Slowed>(state_)) {
    state_ = Slowed{now + kSlowWindow};
  }
}

bool RestartOffer::Stop() {
  if (Asked()) {
    return false;
  }
  state_ = Failed{};
  return true;
}

bool RestartOffer::Ask(Clock::time_point now) {
  // A restart that waits for a hold is the host's, which a player cannot
  // hurry.
  const auto* slowed = std::get_if<Slowed>(&state_);
  const bool offered =
      Stopped() || std::holds_alternative<Due>(state_) || (slowed && now < slowed->until);
  if (offered) {
    state_ = Due{};
  }
  return offered;
}

bool RestartOffer::Request(bool force, bool held) {
  if (force || !held) {
    state_ = Due{};
  } else if (!std::holds_alternative<Due>(state_)) {
    state_ = Held{};
  }
  return std::holds_alternative<Held>(state_);
}

}  // namespace modlock::wasm
