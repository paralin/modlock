// Contract tests for frame pacing: a mod skips frames in proportion to how far
// it runs past half of the engine thread, and a frame just over the allowance
// does not cost a whole frame.
#include <gtest/gtest.h>

#include <chrono>

#include "wasm/runtime/frame_pacer.h"

namespace modlock::wasm {
namespace {

using std::chrono::microseconds;
using std::chrono::milliseconds;

// kInterval is the time between two frames of a 64-tick server.
constexpr microseconds kInterval(15625);

// Skipped runs frames at kInterval, each that runs taking work, and returns
// how many of them the pacer skipped.
int Skipped(FramePacer& pacer, microseconds work, int frames) {
  FramePacer::Clock::time_point at{std::chrono::hours(1)};
  int skipped = 0;
  for (int frame = 0; frame < frames; ++frame, at += kInterval) {
    if (!pacer.Due(at)) {
      ++skipped;
      continue;
    }
    pacer.Ran(work);
  }
  return skipped;
}

TEST(FramePacerTest, FramesUnderHalfTheIntervalAllRun) {
  FramePacer pacer;
  EXPECT_EQ(Skipped(pacer, microseconds(7800), 3840), 0);
}

TEST(FramePacerTest, FramesJustOverTheAllowanceSkipFew) {
  // A 9 ms frame owes 1.2 ms a frame, so the mod skips about one frame in
  // eight rather than every other one.
  FramePacer pacer;
  const int skipped = Skipped(pacer, milliseconds(9), 3840);
  EXPECT_GT(skipped, 3840 / 10);
  EXPECT_LT(skipped, 3840 / 6);
}

TEST(FramePacerTest, FramesAsLongAsTheIntervalSkipHalf) {
  FramePacer pacer;
  const int skipped = Skipped(pacer, kInterval, 3840);
  EXPECT_GE(skipped, 3840 / 2 - 1);
  EXPECT_LE(skipped, 3840 / 2 + 1);
}

TEST(FramePacerTest, OneLongFrameSkipsUntilRepaid) {
  // A 100 ms frame ends 100 ms on, owing 50 ms, and repays 7.8 ms a frame
  // after that until it owes less than the allowance.
  FramePacer pacer;
  FramePacer::Clock::time_point at{std::chrono::hours(1)};
  ASSERT_TRUE(pacer.Due(at));
  pacer.Ran(milliseconds(100));
  at += milliseconds(100);
  int skipped = 0;
  while (!pacer.Due(at)) {
    ++skipped;
    at += kInterval;
  }
  EXPECT_EQ(skipped, 6);
}

TEST(FramePacerTest, QuietTimeBanksNothing) {
  // An hour with no frames leaves the mod owing nothing, not owed an hour.
  FramePacer pacer;
  FramePacer::Clock::time_point at{std::chrono::hours(1)};
  ASSERT_TRUE(pacer.Due(at));
  pacer.Ran(milliseconds(1));
  at += std::chrono::hours(1);
  ASSERT_TRUE(pacer.Due(at));
  pacer.Ran(milliseconds(40));
  EXPECT_FALSE(pacer.Due(at + kInterval));
}

}  // namespace
}  // namespace modlock::wasm
