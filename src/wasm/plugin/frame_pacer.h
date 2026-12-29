#pragma once

#include <algorithm>
#include <chrono>

#include "modlock/gameinterop/turbo_mode.h"

namespace modlock::wasm {

// kFrameAllowance is the time a mod may run ahead of half of the engine
// thread before it skips frames: half of a 64-tick frame.
inline constexpr auto kFrameAllowance = std::chrono::milliseconds(8);

// kClockStep is the coarsest step in which a thread's processor clock moves:
// Windows adds to it once a scheduler tick, about every 16 ms. A shorter frame
// can read as no processor time at all.
inline constexpr auto kClockStep = std::chrono::milliseconds(16);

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
// long as it ran past twice the allowance. A long wait costs the mod little,
// since the engine thread does not run the mod while it waits, for example
// for memory paged out to disk or for a processor another program holds. The
// debt never goes below zero, so a quiet stretch does not bank time for a
// later burst.
class FramePacer {
 public:
  using Clock = std::chrono::steady_clock;

  // Due repays half the time since the previous frame and reports whether
  // the frame that starts at now runs. The engine thread calls it once a
  // frame.
  bool Due(Clock::time_point now) {
    if (gameinterop::IsTurboMode()) {
      last_ = now;
      owed_ = Clock::duration::zero();
      return true;
    }
    if (now > last_) {
      owed_ = std::max(Clock::duration::zero(), owed_ - (now - last_) / 2);
      last_ = now;
    }
    return owed_ < kFrameAllowance;
  }

  // Ran charges a frame that Due let run and that took spent, of which the mod
  // used processor on the processor clock. It charges no more than a clock step
  // over processor, so a longer wait is not the mod's to repay.
  void Ran(Clock::duration spent, std::chrono::nanoseconds processor) {
    if (gameinterop::IsTurboMode()) {
      return;
    }
    owed_ += std::min(spent, std::chrono::ceil<Clock::duration>(processor) + kClockStep);
  }

 private:
  Clock::duration owed_{};
  Clock::time_point last_{};
};

}  // namespace modlock::wasm
