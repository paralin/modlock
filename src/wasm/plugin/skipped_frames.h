#pragma once

#include <chrono>
#include <cstdint>
#include <optional>
#include <string>

#include "src/wasm/profile/profile.pb.h"
#include "wasm/plugin/frame_pacer.h"

namespace modlock::wasm {

class Instance;

// SkippedFrames counts the frames a slow mod skips and keeps where the time of
// its slowest frame went, for a report at most once a period.
class SkippedFrames {
 public:
  using Clock = FramePacer::Clock;

  // kReportPeriod is how often the skipped frames are reported.
  static constexpr auto kReportPeriod = std::chrono::minutes(1);

  // Report is what one period's skipped frames come to: a line for the log
  // and the slowest frame with the stacks sampled during it.
  struct Report {
    std::string text;
    profile::SlowFrame slowest;
  };

  // Due counts a frame that was due, and whether the pacer skipped it.
  void Due(bool skipped);

  // Ran notes a frame that took spent, which instance ran. The slowest keeps
  // its processor time report, since time the engine thread spent waiting, as
  // on a page fault or a lock, is in the frame but not in its report. instance
  // is null when the frame ended it.
  void Ran(Clock::duration spent, const Instance* instance);

  // Take returns the report and counts afresh when frames were skipped and
  // kReportPeriod passed since the last one.
  std::optional<Report> Take(Clock::time_point now);

 private:
  Clock::time_point reported_;
  uint32_t due_ = 0;
  uint32_t skipped_ = 0;
  // slowest_ is the time of the slowest frame since the last report,
  // slowest_text_ where its processor time went, and slowest_frame_ the same
  // with its stacks.
  Clock::duration slowest_{};
  std::string slowest_text_;
  profile::SlowFrame slowest_frame_;
};

}  // namespace modlock::wasm
