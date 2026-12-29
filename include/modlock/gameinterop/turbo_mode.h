#pragma once

#include <atomic>
#include <cstdlib>
#include <cstring>

#include "modlock/export.h"

namespace modlock::gameinterop {

namespace detail {
inline std::atomic<int>& TurboState() {
  static std::atomic<int> state{-1};
  return state;
}
}  // namespace detail

// IsTurboMode reports whether headless RL turbo mode is enabled (MODLOCK_TURBO=1
// or SetTurboMode(true)). In turbo mode, FramePacer never drops frames and
// CheckTransmit short-circuits when zero human clients are connected.
inline bool IsTurboMode() {
  int val = detail::TurboState().load(std::memory_order_relaxed);
  if (val < 0) {
    const char* env = std::getenv("MODLOCK_TURBO");
    val = (env != nullptr && std::strcmp(env, "1") == 0) ? 1 : 0;
    detail::TurboState().store(val, std::memory_order_relaxed);
  }
  return val != 0;
}

inline void SetTurboMode(bool enabled) {
  detail::TurboState().store(enabled ? 1 : 0, std::memory_order_relaxed);
}

}  // namespace modlock::gameinterop
