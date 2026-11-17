#pragma once

#include <array>
#include <chrono>
#include <cstdint>
#include <optional>
#include <string>
#include <string_view>

#include "modlock/export.h"

namespace modlock::gameinterop {

// FrameTimingSummary describes the server frames of one reporting window.
// Interval is the time from one frame's start to the next frame's start; work
// is the time a frame spent in GameFrame and modlock's frame callbacks. While a
// mod is profiled, split counts the frames that also split work by phase: the
// engine's GameFrame, then modlock's mods; the engine and modlock figures cover
// only those frames. Late frames started more than twice the median interval
// after the previous one.
struct FrameTimingSummary {
  uint32_t frames = 0;
  double seconds = 0;
  double interval_p50_ms = 0;
  double interval_p99_ms = 0;
  double interval_max_ms = 0;
  double work_p50_ms = 0;
  double work_p99_ms = 0;
  double work_max_ms = 0;
  double engine_p50_ms = 0;
  double engine_p99_ms = 0;
  double engine_max_ms = 0;
  double modlock_p50_ms = 0;
  double modlock_p99_ms = 0;
  double modlock_max_ms = 0;
  uint32_t split = 0;
  uint32_t late = 0;
};

// FrameTiming accumulates server frame timing into fixed histograms of
// kBucket resolution up to kRange, so recording a frame never allocates.
// Longer frames count in the last bucket and still set the exact maximum.
class MODLOCK_API FrameTiming {
 public:
  using Clock = std::chrono::steady_clock;

  static constexpr Clock::duration kWindow = std::chrono::seconds(60);
  static constexpr Clock::duration kBucket = std::chrono::microseconds(100);
  static constexpr Clock::duration kRange = std::chrono::milliseconds(250);

  // Record adds a frame that ran from start to end. Once the window that began
  // at its first frame spans kWindow, Record returns its summary and starts the
  // next window.
  std::optional<FrameTimingSummary> Record(Clock::time_point start, Clock::time_point end);

  // Record adds a frame that ran from start to end, as above, in which the
  // engine's own frame ended at engine_end and modlock's work took the rest.
  std::optional<FrameTimingSummary> Record(Clock::time_point start, Clock::time_point engine_end,
                                           Clock::time_point end);

 private:
  static constexpr size_t kBuckets = kRange / kBucket;

  // Histogram counts durations by bucket and keeps their exact maximum.
  struct Histogram {
    std::array<uint32_t, kBuckets> counts{};
    uint32_t total = 0;
    Clock::duration max{};

    void Add(Clock::duration duration);
    [[nodiscard]] Clock::duration Percentile(double fraction) const;
    [[nodiscard]] uint32_t CountAbove(Clock::duration duration) const;
  };

  [[nodiscard]] FrameTimingSummary Summarize(Clock::time_point now) const;

  std::optional<Clock::time_point> previous_start_;
  Clock::time_point window_start_;
  uint32_t frames_ = 0;
  uint32_t split_ = 0;
  Histogram intervals_;
  Histogram work_;
  Histogram engine_;
  Histogram modlock_;
};

// FrameProfiling reports whether any mod is profiled, so the frame hook
// splits each frame's work between the engine and modlock.
MODLOCK_API bool FrameProfiling();

// ModFrames totals one mod's frames for the summary the log takes of them
// once a minute, while the mod is profiled. A mod nobody profiles, as on a
// production server, costs it one flag test a frame.
class MODLOCK_API ModFrames {
 public:
  using Clock = FrameTiming::Clock;

  ModFrames() = default;
  ModFrames(const ModFrames&) = delete;
  ModFrames& operator=(const ModFrames&) = delete;
  ~ModFrames();

  static constexpr Clock::duration kPeriod = std::chrono::minutes(1);
  // kOver is the time a mod may spend of a server frame.
  static constexpr Clock::duration kOver = std::chrono::milliseconds(4);

  // Profile turns the summary on or off. Turning it off drops the period so
  // far. While any ModFrames is on, FrameProfiling is true.
  void Profile(bool on);

  // kUnread is how long the summary stays on after the last read the mod's
  // library answered: three of the profiler's 10 s reports, which it reads
  // each second. A reader that went away without a stop ends it so.
  static constexpr Clock::duration kUnread = std::chrono::seconds(30);

  // Served turns the summary on or off after one call of method to the
  // profiler service at now, which the mod answered with payload, or failed
  // when served is false. Only a read the mod's library answered with its
  // report, a JSON object of the library's mark "modlock":1, its frames,
  // sites, slow events and slowMore count, turns the summary on: a mod that
  // serves the service itself, a library that refuses it and a failed read
  // leave it off. A stop turns it off whatever the answer.
  void Served(std::string_view method, bool served, std::string_view payload,
              Clock::time_point now);

  // Unread reports whether the summary is on but no read turned it on in
  // the kUnread before now, so the reader has gone.
  [[nodiscard]] bool Unread(Clock::time_point now) const { return on_ && now - read_ >= kUnread; }

  // profiling reports whether the summary is on.
  [[nodiscard]] bool profiling() const { return on_; }

  // Record adds a frame of the mod that ran from start to end, while the
  // summary is on. Once the period that began at its first frame spans
  // kPeriod, Record returns the period's summary line, such as "frames: 3600
  // in 60 s, mean 1.20 ms, max 9.10 ms, 3 over 4 ms", and starts the next
  // period.
  std::optional<std::string> Record(Clock::time_point start, Clock::time_point end);

 private:
  // Reset starts a period with no frames.
  void Reset();

  bool on_ = false;
  // read_ is when the last read the library answered arrived.
  Clock::time_point read_;
  Clock::time_point started_;
  uint32_t frames_ = 0;
  uint32_t over_ = 0;
  Clock::duration spent_{};
  Clock::duration slowest_{};
};

// FormatFrameTiming renders summary as one log line.
MODLOCK_API std::string FormatFrameTiming(const FrameTimingSummary& summary);

}  // namespace modlock::gameinterop
