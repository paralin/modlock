#include "modlock/gameinterop/frame_timing.h"

#include <algorithm>
#include <atomic>
#include <cmath>
#include <cstdio>
#include <format>

#include "google/protobuf/struct.pb.h"
#include "google/protobuf/util/json_util.h"

namespace modlock::gameinterop {
namespace {

double Milliseconds(FrameTiming::Clock::duration duration) {
  return std::chrono::duration<double, std::milli>(duration).count();
}

// g_profiled counts the ModFrames that are on.
std::atomic<uint32_t> g_profiled{0};

// kReportBytes bounds the report the frame thread parses. A library's largest,
// 514 rows and 16 slow events whose every name byte escapes to six, is about
// 860 KB; a typical one is under 200 KB.
constexpr size_t kReportBytes = size_t{1} << 20;

// IsProfileReport reports whether payload is a library's profiler report: a
// JSON object of its mark "modlock":1, its frames, its sites and slow events,
// and its slowMore count. A mod that serves the service itself writes no mark.
// The parse runs on the frame thread, about once a second; a payload over
// kReportBytes is refused unparsed, so no reply costs more than parsing 1 MiB.
bool IsProfileReport(std::string_view payload) {
  // Each library's report starts with its mark, so most else fails at once.
  if (payload.size() > kReportBytes || !payload.starts_with(R"({"modlock")")) {
    return false;
  }
  google::protobuf::Struct root;
  if (!google::protobuf::json::JsonStringToMessage(payload, &root).ok()) {
    return false;
  }
  const auto is = [&](const char* key, google::protobuf::Value::KindCase kind) {
    const auto found = root.fields().find(key);
    return found != root.fields().end() && found->second.kind_case() == kind;
  };
  const auto mark = root.fields().find("modlock");
  return mark != root.fields().end() && mark->second.number_value() == 1 &&
         is("frames", google::protobuf::Value::kStructValue) &&
         is("sites", google::protobuf::Value::kListValue) &&
         is("slow", google::protobuf::Value::kListValue) &&
         is("slowMore", google::protobuf::Value::kNumberValue);
}

}  // namespace

void FrameTiming::Histogram::Add(Clock::duration duration) {
  const auto bucket = static_cast<size_t>(std::max<Clock::rep>(0, duration / kBucket));
  ++counts[std::min(bucket, kBuckets - 1)];
  ++total;
  max = std::max(max, duration);
}

// Percentile returns the upper edge of the bucket that holds the given
// fraction of durations, capped at the exact maximum.
FrameTiming::Clock::duration FrameTiming::Histogram::Percentile(double fraction) const {
  const auto rank = static_cast<uint32_t>(std::ceil(fraction * total));
  uint32_t seen = 0;
  for (size_t bucket = 0; bucket < kBuckets; ++bucket) {
    seen += counts[bucket];
    if (seen >= rank && seen > 0) {
      return std::min<Clock::duration>(max, kBucket * (bucket + 1));
    }
  }
  return max;
}

// CountAbove counts the durations in buckets that start above duration.
uint32_t FrameTiming::Histogram::CountAbove(Clock::duration duration) const {
  uint32_t count = 0;
  for (size_t bucket = duration / kBucket + 1; bucket < kBuckets; ++bucket) {
    count += counts[bucket];
  }
  return count;
}

std::optional<FrameTimingSummary> FrameTiming::Record(Clock::time_point start,
                                                      Clock::time_point engine_end,
                                                      Clock::time_point end) {
  // Split the frame's work, then add the frame.
  engine_.Add(engine_end - start);
  modlock_.Add(end - engine_end);
  ++split_;
  return Record(start, end);
}

std::optional<FrameTimingSummary> FrameTiming::Record(Clock::time_point start,
                                                      Clock::time_point end) {
  // Add the frame to the window.
  if (frames_ == 0) {
    window_start_ = start;
  }
  if (previous_start_) {
    intervals_.Add(start - *previous_start_);
  }
  previous_start_ = start;
  work_.Add(end - start);
  ++frames_;
  if (end - window_start_ < kWindow) {
    return std::nullopt;
  }

  // Summarize a full window and start the next.
  const FrameTimingSummary summary = Summarize(end);
  frames_ = 0;
  intervals_ = {};
  work_ = {};
  if (split_ > 0) {
    split_ = 0;
    engine_ = {};
    modlock_ = {};
  }
  return summary;
}

FrameTimingSummary FrameTiming::Summarize(Clock::time_point now) const {
  const Clock::duration median = intervals_.Percentile(0.5);
  FrameTimingSummary summary{
      .frames = frames_,
      .seconds = std::chrono::duration<double>(now - window_start_).count(),
      .interval_p50_ms = Milliseconds(median),
      .interval_p99_ms = Milliseconds(intervals_.Percentile(0.99)),
      .interval_max_ms = Milliseconds(intervals_.max),
      .work_p50_ms = Milliseconds(work_.Percentile(0.5)),
      .work_p99_ms = Milliseconds(work_.Percentile(0.99)),
      .work_max_ms = Milliseconds(work_.max),
      .late = intervals_.CountAbove(2 * median),
  };

  // Only a window with a profiled mod splits its work.
  if (split_ > 0) {
    summary.engine_p50_ms = Milliseconds(engine_.Percentile(0.5));
    summary.engine_p99_ms = Milliseconds(engine_.Percentile(0.99));
    summary.engine_max_ms = Milliseconds(engine_.max);
    summary.modlock_p50_ms = Milliseconds(modlock_.Percentile(0.5));
    summary.modlock_p99_ms = Milliseconds(modlock_.Percentile(0.99));
    summary.modlock_max_ms = Milliseconds(modlock_.max);
    summary.split = split_;
  }
  return summary;
}

bool FrameProfiling() {
  return g_profiled.load(std::memory_order_relaxed) > 0;
}

ModFrames::~ModFrames() {
  Profile(false);
}

void ModFrames::Profile(bool on) {
  if (on == on_) {
    return;
  }
  on_ = on;
  if (on) {
    g_profiled.fetch_add(1, std::memory_order_relaxed);
  } else {
    g_profiled.fetch_sub(1, std::memory_order_relaxed);
    Reset();
  }
}

void ModFrames::Served(std::string_view method, bool served, std::string_view payload,
                       Clock::time_point now) {
  if (method == "read") {
    const bool report = served && IsProfileReport(payload);
    Profile(report);
    if (report) {
      read_ = now;
    }
  } else if (method == "stop") {
    Profile(false);
  }
}

void ModFrames::Reset() {
  started_ = {};
  frames_ = 0;
  over_ = 0;
  spent_ = {};
  slowest_ = {};
}

std::optional<std::string> ModFrames::Record(Clock::time_point start, Clock::time_point end) {
  // A mod nobody profiles adds nothing.
  if (!on_) {
    return std::nullopt;
  }

  // Add the frame to the period.
  if (frames_ == 0) {
    started_ = start;
  }
  const auto spent = end - start;
  ++frames_;
  spent_ += spent;
  slowest_ = std::max(slowest_, spent);
  if (spent > kOver) {
    ++over_;
  }
  if (end - started_ < kPeriod) {
    return std::nullopt;
  }

  // Summarize a full period and start the next.
  const auto line =
      std::format("frames: {} in {:.0f} s, mean {:.2f} ms, max {:.2f} ms, {} over 4 ms", frames_,
                  std::chrono::duration<double>(end - started_).count(),
                  Milliseconds(spent_) / frames_, Milliseconds(slowest_), over_);
  Reset();
  return line;
}

std::string FormatFrameTiming(const FrameTimingSummary& summary) {
  // A window without a profiled mod has no split to show.
  char line[384];
  if (summary.split == 0) {
    std::snprintf(line, sizeof(line),
                  "[modlock] frames: %u in %.1fs, interval p50 %.1f p99 %.1f max %.1f ms, "
                  "work p50 %.1f p99 %.1f max %.1f ms, late %u",
                  summary.frames, summary.seconds, summary.interval_p50_ms,
                  summary.interval_p99_ms, summary.interval_max_ms, summary.work_p50_ms,
                  summary.work_p99_ms, summary.work_max_ms, summary.late);
    return line;
  }
  std::snprintf(line, sizeof(line),
                "[modlock] frames: %u in %.1fs, interval p50 %.1f p99 %.1f max %.1f ms, "
                "work p50 %.1f p99 %.1f max %.1f ms (engine p50 %.1f p99 %.1f max %.1f, "
                "mods p50 %.1f p99 %.1f max %.1f), late %u",
                summary.frames, summary.seconds, summary.interval_p50_ms, summary.interval_p99_ms,
                summary.interval_max_ms, summary.work_p50_ms, summary.work_p99_ms,
                summary.work_max_ms, summary.engine_p50_ms, summary.engine_p99_ms,
                summary.engine_max_ms, summary.modlock_p50_ms, summary.modlock_p99_ms,
                summary.modlock_max_ms, summary.late);
  return line;
}

}  // namespace modlock::gameinterop
