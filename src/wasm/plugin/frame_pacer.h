#pragma once

#include <algorithm>
#include <chrono>

namespace modlock::wasm {

// kFrameAllowance is the time a mod may run ahead of half of the engine
// thread before it skips frames: half of a 64-tick frame.
inline constexpr auto kFrameAllowance = std::chrono::milliseconds(8);

// FramePacer decides which of a mod's frames run, so that the mod's frame
// handler holds at most half of the engine thread over time and no player
// times out behind it.
//
// The mod owes the time its frames ran, and repays half of the time that
// passes, so that a mod which runs as long as it waits owes nothing. A frame
// runs while the mod owes less than kFrameAllowance and is skipped
// otherwise. A mod therefore skips frames in proportion to how far it runs
// past half of the engine thread: a mod whose frames take a little over half
// of the frame interval skips one frame in many, one that takes the whole
// interval skips every other frame, and one long frame skips frames for as
// long as it ran past twice the allowance. The debt never goes below zero,
// so a quiet stretch does not bank time for a later burst.
class FramePacer {
 public:
  using Clock = std::chrono::steady_clock;

  // Due repays half the time since the previous frame and reports whether
  // the frame that starts at now runs. The engine thread calls it once a
  // frame.
  bool Due(Clock::time_point now) {
    if (now > last_) {
      owed_ = std::max(Clock::duration::zero(), owed_ - (now - last_) / 2);
      last_ = now;
    }
    return owed_ < kFrameAllowance;
  }

  // Ran charges the time that a frame Due let run took.
  void Ran(Clock::duration spent) { owed_ += spent; }

 private:
  Clock::duration owed_{};
  Clock::time_point last_{};
};

}  // namespace modlock::wasm
