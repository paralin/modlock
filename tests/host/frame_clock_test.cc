// Contract tests for the frame clock of a host without a game: it schedules 60
// frames a second from its start, and drops the frames it missed instead of
// running them in a burst.
#include "frame_clock.h"

#include <chrono>

#include "gtest/gtest.h"

namespace {

using modlock::FrameClock;

TEST(FrameClock, SchedulesSixtyFramesASecond) {
  // Run each frame exactly when it is due.
  const FrameClock::Clock::time_point start{std::chrono::hours(1)};
  FrameClock clock(start);
  EXPECT_EQ(clock.Tick(), 0U);
  EXPECT_EQ(clock.Seconds(), 0);
  for (int frame = 1; frame <= 60; ++frame) {
    ASSERT_EQ(clock.Due(), start + frame * FrameClock::kInterval);
    clock.Advance(clock.Due());
  }
  EXPECT_EQ(clock.Tick(), 60U);
  EXPECT_NEAR(clock.Seconds(), 1, 1e-6);
}

TEST(FrameClock, ALateFrameKeepsTheScheduleAndMissedOnesAreDropped) {
  // A frame half an interval late leaves the next one when it was due.
  const FrameClock::Clock::time_point start{std::chrono::hours(1)};
  FrameClock clock(start);
  clock.Advance(clock.Due() + FrameClock::kInterval / 2);
  EXPECT_EQ(clock.Due(), start + 2 * FrameClock::kInterval);

  // One that held the thread for ten intervals and a half is followed by the
  // next multiple, counts as one frame and shows the time that passed.
  const auto late = start + 12 * FrameClock::kInterval + FrameClock::kInterval / 2;
  clock.Advance(late);
  EXPECT_EQ(clock.Due(), start + 13 * FrameClock::kInterval);
  EXPECT_EQ(clock.Tick(), 2U);
  EXPECT_NEAR(clock.Seconds(), 12.5 / 60, 1e-6);

  // A frame that ends exactly on a multiple waits for the one after it.
  clock.Advance(start + 20 * FrameClock::kInterval);
  EXPECT_EQ(clock.Due(), start + 21 * FrameClock::kInterval);
}

}  // namespace
