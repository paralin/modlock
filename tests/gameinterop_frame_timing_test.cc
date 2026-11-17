// Contract tests for server frame timing: window boundaries, interval and work
// percentiles, late-frame counting, the log line, and the split and mod
// summaries only a profiled mod turns on.
#include <gtest/gtest.h>

#include <chrono>
#include <optional>
#include <string>
#include <string_view>

#include "modlock/gameinterop/frame_timing.h"

namespace {

using modlock::gameinterop::FormatFrameTiming;
using modlock::gameinterop::FrameProfiling;
using modlock::gameinterop::FrameTiming;
using modlock::gameinterop::FrameTimingSummary;
using modlock::gameinterop::ModFrames;
using std::chrono::microseconds;
using std::chrono::milliseconds;

// RunFrames records frames every interval, each working for work, of which
// the mods take mods when a mod is profiled, until one returns a summary, and
// returns it.
std::optional<FrameTimingSummary> RunFrames(FrameTiming& timing, FrameTiming::Clock::time_point& at,
                                            microseconds interval, microseconds work, int frames,
                                            std::optional<microseconds> mods = std::nullopt) {
  for (int frame = 0; frame < frames; ++frame) {
    auto summary =
        mods ? timing.Record(at, at + work - *mods, at + work) : timing.Record(at, at + work);
    if (summary) {
      return summary;
    }
    at += interval;
  }
  return std::nullopt;
}

TEST(FrameTiming, SummarizesOneSteadyWindow) {
  // Run a minute of steady frames.
  FrameTiming timing;
  FrameTiming::Clock::time_point at{};
  const auto summary = RunFrames(timing, at, microseconds(16'667), microseconds(3'050), 4000);

  // One window summarizes them.
  ASSERT_TRUE(summary);
  EXPECT_EQ(summary->frames, 3601u);
  EXPECT_NEAR(summary->seconds, 60.0, 0.01);
  EXPECT_NEAR(summary->interval_p50_ms, 16.667, 1e-9);
  EXPECT_NEAR(summary->interval_max_ms, 16.667, 1e-9);
  EXPECT_NEAR(summary->work_p50_ms, 3.05, 1e-9);
  EXPECT_EQ(summary->late, 0u);
}

TEST(FrameTiming, CountsLateFramesAndKeepsTheExactMaximum) {
  // Run frames with one 300 ms stall.
  FrameTiming timing;
  FrameTiming::Clock::time_point at{};
  ASSERT_FALSE(RunFrames(timing, at, microseconds(16'667), microseconds(2'000), 100));
  at += milliseconds(300);
  ASSERT_FALSE(RunFrames(timing, at, microseconds(16'667), microseconds(2'000), 1));
  const auto summary = RunFrames(timing, at, microseconds(16'667), microseconds(2'000), 4000);

  // The stall is late, and its interval is the maximum.
  ASSERT_TRUE(summary);
  EXPECT_EQ(summary->late, 1u);
  EXPECT_NEAR(summary->interval_max_ms, 316.667, 1e-9);
}

TEST(FrameTiming, StartsTheNextWindowAfterASummary) {
  // Finish one window and run another.
  FrameTiming timing;
  FrameTiming::Clock::time_point at{};
  ASSERT_TRUE(RunFrames(timing, at, microseconds(16'667), microseconds(1'000), 4000));
  at += microseconds(16'667);
  const auto next = RunFrames(timing, at, microseconds(16'667), microseconds(1'000), 4000);

  // The next window counts its own frames.
  ASSERT_TRUE(next);
  EXPECT_EQ(next->frames, 3601u);
  EXPECT_NEAR(next->interval_p50_ms, 16.667, 1e-9);
}

TEST(FrameTiming, SplitsTheEngineFromTheMods) {
  // Run a minute of frames in which the mods take 1.2 ms of 3.05 ms.
  FrameTiming timing;
  FrameTiming::Clock::time_point at{};
  const auto summary =
      RunFrames(timing, at, microseconds(16'667), microseconds(3'050), 4000, microseconds(1'250));

  // The engine's share and the mods' share come apart.
  ASSERT_TRUE(summary);
  EXPECT_NEAR(summary->work_p50_ms, 3.05, 1e-9);
  EXPECT_NEAR(summary->engine_p50_ms, 1.8, 1e-9);
  EXPECT_NEAR(summary->engine_max_ms, 1.8, 1e-9);
  EXPECT_NEAR(summary->modlock_p50_ms, 1.25, 1e-9);
  EXPECT_NEAR(summary->modlock_max_ms, 1.25, 1e-9);
  EXPECT_EQ(summary->split, 3601u);
}

TEST(FrameTiming, SplitsNothingWithoutAProfiledMod) {
  // Run a minute of frames timed as a whole.
  FrameTiming timing;
  FrameTiming::Clock::time_point at{};
  const auto summary = RunFrames(timing, at, microseconds(16'667), microseconds(3'050), 4000);

  // The summary and its line carry no split.
  ASSERT_TRUE(summary);
  EXPECT_EQ(summary->split, 0u);
  EXPECT_EQ(summary->engine_max_ms, 0);
  EXPECT_EQ(summary->modlock_max_ms, 0);
  EXPECT_EQ(FormatFrameTiming(*summary).find("engine"), std::string::npos);
}

TEST(FrameTiming, FormatsOneLogLine) {
  const FrameTimingSummary summary{
      .frames = 3600,
      .seconds = 60.02,
      .interval_p50_ms = 16.7,
      .interval_p99_ms = 17.3,
      .interval_max_ms = 48.25,
      .work_p50_ms = 3.1,
      .work_p99_ms = 6.4,
      .work_max_ms = 31.0,
      .engine_p50_ms = 1.9,
      .engine_p99_ms = 2.6,
      .engine_max_ms = 7.0,
      .modlock_p50_ms = 1.2,
      .modlock_p99_ms = 3.8,
      .modlock_max_ms = 24.0,
      .split = 3600,
      .late = 2,
  };
  EXPECT_EQ(FormatFrameTiming(summary),
            "[modlock] frames: 3600 in 60.0s, interval p50 16.7 p99 17.3 max 48.2 ms, "
            "work p50 3.1 p99 6.4 max 31.0 ms (engine p50 1.9 p99 2.6 max 7.0, "
            "mods p50 1.2 p99 3.8 max 24.0), late 2");

  // A window without a profiled mod keeps the line it had before the split.
  EXPECT_EQ(FormatFrameTiming({.frames = 3600,
                               .seconds = 60.02,
                               .interval_p50_ms = 16.7,
                               .interval_p99_ms = 17.3,
                               .interval_max_ms = 48.25,
                               .work_p50_ms = 3.1,
                               .work_p99_ms = 6.4,
                               .work_max_ms = 31.0,
                               .late = 2}),
            "[modlock] frames: 3600 in 60.0s, interval p50 16.7 p99 17.3 max 48.2 ms, "
            "work p50 3.1 p99 6.4 max 31.0 ms, late 2");
}

TEST(ModFrames, SummarizesAMinuteOfOneModsFrames) {
  // Run a minute of a profiled mod's frames, every hundredth of them slow.
  ModFrames mod;
  mod.Profile(true);
  ModFrames::Clock::time_point at{};
  std::optional<std::string> line;
  int frames = 0;
  for (; !line && frames < 5000; ++frames) {
    const auto spent = frames % 100 == 99 ? microseconds(9'100) : microseconds(1'100);
    line = mod.Record(at, at + spent);
    at += microseconds(16'667);
  }

  // One line sums the minute, and the next minute counts afresh.
  ASSERT_TRUE(line);
  EXPECT_EQ(frames, 3601);
  EXPECT_EQ(*line, "frames: 3601 in 60 s, mean 1.18 ms, max 9.10 ms, 36 over 4 ms");
  EXPECT_FALSE(mod.Record(at, at + microseconds(1'000)));
}

TEST(ModFrames, SummarizesNothingUntilProfiled) {
  // Run more than a minute of a mod nobody profiles.
  EXPECT_FALSE(FrameProfiling());
  std::optional<ModFrames> mod(std::in_place);
  ModFrames::Clock::time_point at{};
  for (int frame = 0; frame < 4000; ++frame) {
    ASSERT_FALSE(mod->Record(at, at + microseconds(1'000)));
    at += microseconds(16'667);
  }
  EXPECT_FALSE(FrameProfiling());

  // Profiling it splits the frames, and its summary starts from then.
  mod->Profile(true);
  EXPECT_TRUE(FrameProfiling());
  std::optional<std::string> line;
  for (int frame = 0; !line && frame < 4000; ++frame) {
    line = mod->Record(at, at + microseconds(1'000));
    at += microseconds(16'667);
  }
  ASSERT_TRUE(line);
  EXPECT_TRUE(line->starts_with("frames: 3601 in 60 s"));

  // Stopping, or the mod's end, stops the split.
  mod->Profile(false);
  EXPECT_FALSE(FrameProfiling());
  mod->Profile(true);
  mod.reset();
  EXPECT_FALSE(FrameProfiling());
}

TEST(ModFrames, ProfilesOnlyWhenTheLibraryAnsweredTheRead) {
  ModFrames mod;
  const auto now = ModFrames::Clock::now();
  constexpr std::string_view kReport =
      R"({"modlock":1,"frames":{"kind":"frame"},"sites":[],"slow":[],"slowMore":0})";

  // A mod that serves modlock.profile itself, a library that refuses it and
  // a failed read leave the summary off.
  mod.Served("read", true, R"("own read")", now);
  EXPECT_FALSE(mod.profiling());
  mod.Served("read", true, "", now);
  EXPECT_FALSE(mod.profiling());
  mod.Served("read", false, "", now);
  EXPECT_FALSE(mod.profiling());
  EXPECT_FALSE(FrameProfiling());

  // The library's report turns it on, as Python writes it too, and a later
  // failed read turns it off.
  mod.Served("read", true, kReport, now);
  EXPECT_TRUE(mod.profiling());
  mod.Served("read", false, "", now);
  EXPECT_FALSE(mod.profiling());
  mod.Served(
      "read", true,
      R"({"modlock": 1, "frames": {"kind": "frame"}, "sites": [], "slow": [], "slowMore": 0})",
      now);
  EXPECT_TRUE(mod.profiling());
  EXPECT_TRUE(FrameProfiling());

  // A stop turns it off whatever the answer, and other methods change
  // nothing.
  mod.Served("other", false, "", now);
  EXPECT_TRUE(mod.profiling());
  mod.Served("stop", false, "", now);
  EXPECT_FALSE(mod.profiling());
  EXPECT_FALSE(FrameProfiling());
}

TEST(ModFrames, ProfilesOnlyForAWholeReport) {
  // A mod's own reply that starts as a report but is not one leaves the
  // summary off.
  ModFrames mod;
  const auto now = ModFrames::Clock::now();
  for (const std::string_view reply :
       {R"({"modlock":1,"frames":0})", R"({"modlock":1,"frames":{"kind":"frame"})",
        R"({"modlock":1,"frames":{},"sites":[],"slow":[])",
        R"({"modlock":1,"frames":{},"sites":[],"slow":[],"slowMore":"0"})",
        R"({"modlock":1,"frames":{},"sites":[],"slow":[],"slowMore":0)"}) {
    mod.Served("read", true, reply, now);
    EXPECT_FALSE(mod.profiling()) << reply;
  }
  mod.Served("read", true, R"({"modlock":1,"frames":{},"sites":[],"slow":[],"slowMore":0})", now);
  EXPECT_TRUE(mod.profiling());
}

TEST(ModFrames, ProfilesOnlyForTheLibrarysMark) {
  // A mod that serves modlock.profile itself with a whole report but not the
  // library's mark leaves the summary off, so the host never sends it a stop.
  ModFrames mod;
  const auto now = ModFrames::Clock::now();
  for (const std::string_view reply :
       {R"({"frames":{},"sites":[],"slow":[],"slowMore":0})",
        R"({"modlock":2,"frames":{},"sites":[],"slow":[],"slowMore":0})",
        R"({"modlock":"1","frames":{},"sites":[],"slow":[],"slowMore":0})"}) {
    mod.Served("read", true, reply, now);
    EXPECT_FALSE(mod.profiling()) << reply;
  }
  EXPECT_FALSE(FrameProfiling());
  mod.Served("read", true, R"({"modlock":1,"frames":{},"sites":[],"slow":[],"slowMore":0})", now);
  EXPECT_TRUE(mod.profiling());
}

TEST(ModFrames, ProfilesOnlyForAReportUnder1MiB) {
  // A whole, marked report over 1 MiB is refused before it is parsed, and one
  // of exactly 1 MiB is read.
  const auto report = [](size_t bytes) {
    constexpr std::string_view kStart = R"({"modlock":1,"frames":{},"sites":[)";
    constexpr std::string_view kEnd = R"(],"slow":[],"slowMore":0})";
    std::string text(kStart);
    while (text.size() + kEnd.size() + 3 <= bytes) {
      text += text.ends_with('[') ? "{}" : ",{}";
    }
    text.append(bytes - text.size() - kEnd.size(), ' ');
    return text + std::string(kEnd);
  };
  const auto over = report((size_t{1} << 20) + 1);
  const auto at = report(size_t{1} << 20);
  ASSERT_EQ(over.size(), (size_t{1} << 20) + 1);
  ASSERT_EQ(at.size(), size_t{1} << 20);
  ModFrames mod;
  const auto now = ModFrames::Clock::now();
  mod.Served("read", true, over, now);
  EXPECT_FALSE(mod.profiling());
  mod.Served("read", true, at, now);
  EXPECT_TRUE(mod.profiling());
}

TEST(ModFrames, ProfilingEndsWhenTheReaderStopsReading) {
  // Profile from a read, then let time pass with no read.
  ModFrames mod;
  const auto read = ModFrames::Clock::now();
  constexpr std::string_view kReport =
      R"({"modlock":1,"frames":{},"sites":[],"slow":[],"slowMore":0})";
  mod.Served("read", true, kReport, read);
  EXPECT_FALSE(mod.Unread(read + ModFrames::kUnread - std::chrono::milliseconds(1)));
  EXPECT_TRUE(mod.Unread(read + ModFrames::kUnread));
  EXPECT_EQ(ModFrames::kUnread, std::chrono::seconds(30));

  // A later read starts the wait again, and a mod that is off is never unread.
  mod.Served("read", true, kReport, read + std::chrono::seconds(20));
  EXPECT_FALSE(mod.Unread(read + ModFrames::kUnread));
  mod.Served("stop", true, "", read);
  EXPECT_FALSE(mod.Unread(read + std::chrono::hours(1)));
}

}  // namespace
