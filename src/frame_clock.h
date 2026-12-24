#pragma once

#include <chrono>
#include <cstdint>

namespace modlock {

// FrameClock paces the frames of a host that runs no engine, 60 a second. It
// holds the schedule and never waits or reads the time itself: the caller
// waits until Due, then calls Advance with the time it woke. Frames missed
// while one ran long are dropped rather than run in a burst, so a slow mod
// sees time jump as it does on a server.
class FrameClock {
 public:
  using Clock = std::chrono::steady_clock;

  // kInterval is the time between two frames.
  static constexpr Clock::duration kInterval = std::chrono::duration_cast<Clock::duration>(
      std::chrono::duration<int64_t, std::ratio<1, 60>>(1));

  // The first frame is due one interval after start.
  explicit FrameClock(Clock::time_point start) : start_(start), due_(start + kInterval) {}

  // Due is when the next frame runs.
  [[nodiscard]] Clock::time_point Due() const { return due_; }

  // Advance begins the frame that runs at now, and makes the next one due at
  // the first multiple of the interval after now.
  void Advance(Clock::time_point now) {
    ++tick_;
    now_ = now;
    due_ += kInterval;
    if (due_ <= now) {
      due_ += ((now - due_) / kInterval + 1) * kInterval;
    }
  }

  // Tick counts the frames begun.
  [[nodiscard]] uint64_t Tick() const { return tick_; }

  // Seconds is how long after the start the latest frame began.
  [[nodiscard]] double Seconds() const {
    return std::chrono::duration<double>(now_ - start_).count();
  }

 private:
  Clock::time_point start_;
  Clock::time_point due_;
  Clock::time_point now_ = start_;
  uint64_t tick_ = 0;
};

}  // namespace modlock
