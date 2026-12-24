#pragma once

#include <chrono>
#include <cstdint>
#include <string>

#include "src/wasm/profile/profile.pb.h"
#include "src/wasm/wasm.pb.h"
#include "wasm/runtime/call_profile.h"
#include "wasm/runtime/frame_pacer.h"
#include "wasm/runtime/mods.h"

namespace modlock::wasm {

// ModMeter measures what a mod costs the engine thread. It skips the frames
// that repay slow ones, and reports the skipped frames, the mod's host calls
// and the host's own frame work around it, each about once a minute.
class ModMeter {
 public:
  using Clock = std::chrono::steady_clock;

  // Section is one part of the host's own frame work since the last report.
  struct Section {
    uint32_t frames = 0;
    Clock::duration total{};
    Clock::duration slowest{};

    // Add counts the work that began at began and just ended.
    void Add(Clock::time_point began);
  };

  // mod outlives the meter.
  explicit ModMeter(LoadedMod& mod) : mod_(mod) {}

  // Due reports whether the frame that starts at now runs. A mod that runs
  // past half of the engine thread skips frames, so no player times out
  // behind it; it reads the game clock, so a skipped frame delays its work
  // without losing it.
  bool Due(Clock::time_point now);

  // Ran charges the frame that began at began to the frames after it, and
  // logs the skipped frames at most once a period.
  void Ran(Clock::time_point began);

  // Count records a host call that began at began and just ended with reply.
  void Count(const Call& call, const Reply& reply, bool refused, Clock::time_point began);

  // Report sends the calls counted since the last report to the observers and
  // logs the host's frame work, when there were any.
  void Report();

  // ReportDue reports whether a period passed since the last report.
  bool ReportDue() const;

  // play is the game's work on every open frame, and observe the reading of
  // each frame the mod receives.
  Section play;
  Section observe;

 private:
  LoadedMod& mod_;
  FramePacer pacer_;
  // paced_ counts the frames due since shed_logged_, the last log of the
  // skipped ones, and skipped_ those of them the pacer skipped.
  Clock::time_point shed_logged_;
  uint32_t paced_ = 0;
  uint32_t skipped_ = 0;
  // slowest_ is the slowest frame since then, slowest_report_ describes where
  // its processor time went, and slowest_frame_ holds the same with the
  // stacks sampled during it.
  Clock::duration slowest_{};
  std::string slowest_report_;
  profile::SlowFrame slowest_frame_;
  // calls_ counts the mod's host calls since reported_.
  CallProfile calls_;
  Clock::time_point reported_;
};

}  // namespace modlock::wasm
