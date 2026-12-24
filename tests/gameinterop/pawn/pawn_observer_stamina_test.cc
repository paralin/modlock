// Contract tests for the pawn observer's stamina, over the same recorded entity
// images.
#include <array>
#include <cstdint>
#include <cstring>
#include <limits>

#include "gtest/gtest.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "tests/pawn_observer_fixture.h"

namespace pawn_observer_test {

namespace {

TEST(PawnObserver, ObservesStaminaOnlyWhenFiniteAndPositive) {
  // Observe finite, positive stamina.
  ItemFixture fixture;
  PawnObserver observer{StaminaSeams(fixture)};
  fixture.connection.occupied = true;
  WriteStamina(fixture.pawn, 40.5f, 100.0f, 12.0f, 40.5f);

  // It reads back as written.
  auto sample = observer.Observe();
  ASSERT_TRUE(sample);
  ASSERT_TRUE(sample->stamina);
  EXPECT_FLOAT_EQ(sample->stamina->current, 40.5f);
  EXPECT_FLOAT_EQ(sample->stamina->max, 100.0f);

  // A non-finite current or a non-positive maximum is absence, not zero.
  WriteStamina(fixture.pawn, std::numeric_limits<float>::quiet_NaN(), 100.0f, 0, 0);
  sample = observer.Observe();
  ASSERT_TRUE(sample);
  EXPECT_FALSE(sample->stamina);

  // So does an infinite maximum.
  WriteStamina(fixture.pawn, 40.5f, std::numeric_limits<float>::infinity(), 0, 0);
  sample = observer.Observe();
  ASSERT_TRUE(sample);
  EXPECT_FALSE(sample->stamina);

  // And a zero maximum.
  WriteStamina(fixture.pawn, 40.5f, 0.0f, 0, 0);
  sample = observer.Observe();
  ASSERT_TRUE(sample);
  EXPECT_FALSE(sample->stamina);

  // Without the seam the capability does not exist at all.
  PawnObserver without{fixture.Seams()};
  WriteStamina(fixture.pawn, 40.5f, 100.0f, 0, 0);
  sample = without.Observe();
  ASSERT_TRUE(sample);
  EXPECT_FALSE(sample->stamina);
}

TEST(PawnObserver, SetsStaminaWithinNativeMaximumWithCallerTime) {
  // Observe a pawn with stamina and seeded regen bookkeeping.
  ItemFixture fixture;
  AttachNotifyTable(fixture);
  PawnObserver observer{StaminaSeams(fixture)};
  fixture.connection.occupied = true;
  WriteStamina(fixture.pawn, 10.0f, 100.0f, 3.25f, 10.0f);
  const float seeded_regen = 7.25f;
  std::memcpy(fixture.pawn.data() + kStaminaPrevRegenField, &seeded_regen, sizeof(seeded_regen));
  ASSERT_TRUE(observer.Observe());

  // A non-finite time is a caller defect before any write or notification.
  EXPECT_FALSE(observer.SetPracticeStamina(0, std::numeric_limits<float>::quiet_NaN()));
  float current = 0, latch_time = 0, latch_value = 0, max = 0;
  std::memcpy(&current, fixture.pawn.data() + kStaminaCurrentField, sizeof(current));
  EXPECT_FLOAT_EQ(current, 10.0f);
  std::memcpy(&latch_time, fixture.pawn.data() + kStaminaLatchTimeField, sizeof(latch_time));
  EXPECT_FLOAT_EQ(latch_time, 3.25f);

  // A stale connection is refused before any write.
  fixture.connection.occupied = false;
  EXPECT_FALSE(observer.SetPracticeStamina(0, 500.0f));
  std::memcpy(&current, fixture.pawn.data() + kStaminaCurrentField, sizeof(current));
  EXPECT_FLOAT_EQ(current, 10.0f);
  fixture.connection.occupied = true;

  // The refill mirrors HeroRefresh: current = max, latchValue = max,
  // latchTime = the caller's simulation seconds.
  auto restored = observer.SetPracticeStamina(0, 500.0f);
  ASSERT_TRUE(restored) << restored.error();
  std::memcpy(&current, fixture.pawn.data() + kStaminaCurrentField, sizeof(current));
  std::memcpy(&max, fixture.pawn.data() + kStaminaMaxField, sizeof(max));
  std::memcpy(&latch_value, fixture.pawn.data() + kStaminaLatchValueField, sizeof(latch_value));
  std::memcpy(&latch_time, fixture.pawn.data() + kStaminaLatchTimeField, sizeof(latch_time));

  // Current and latch value reach the maximum at the caller's time.
  EXPECT_FLOAT_EQ(current, 100.0f);
  EXPECT_FLOAT_EQ(latch_value, 100.0f);
  EXPECT_FLOAT_EQ(latch_time, 500.0f);

  // The native maximum itself is never rewritten.
  EXPECT_FLOAT_EQ(max, 100.0f);

  // The engine's regen bookkeeping survives the refill untouched.
  float regen = 0;
  std::memcpy(&regen, fixture.pawn.data() + kStaminaPrevRegenField, sizeof(regen));
  EXPECT_FLOAT_EQ(regen, 7.25f);

  // A chosen value drains the resource, and one past the maximum fills it.
  auto drained = observer.SetPracticeStamina(0, 502.0f, 0.0f);
  ASSERT_TRUE(drained) << drained.error();
  std::memcpy(&current, fixture.pawn.data() + kStaminaCurrentField, sizeof(current));
  std::memcpy(&latch_value, fixture.pawn.data() + kStaminaLatchValueField, sizeof(latch_value));
  EXPECT_FLOAT_EQ(current, 0.0f);
  EXPECT_FLOAT_EQ(latch_value, 0.0f);

  // A value past the maximum fills it.
  ASSERT_TRUE(observer.SetPracticeStamina(0, 503.0f, 250.0f));
  std::memcpy(&current, fixture.pawn.data() + kStaminaCurrentField, sizeof(current));
  EXPECT_FLOAT_EQ(current, 100.0f);

  // An unusable native maximum is refused before any write.
  WriteStamina(fixture.pawn, 10.0f, 0.0f, 0, 0);
  EXPECT_FALSE(observer.SetPracticeStamina(0, 501.0f));
  std::memcpy(&current, fixture.pawn.data() + kStaminaCurrentField, sizeof(current));
  EXPECT_FLOAT_EQ(current, 10.0f);
}

// The notification can replace the pawn: the controller adopts a different
// pawn handle and the image plants the new pawn at a fresh identity.
TEST(PawnObserver, StaminaRestoreRejectsPawnReplacedDuringTheNotification) {
  // Give the pawn a notification that replaces it with another pawn.
  ItemFixture fixture;
  auto seams = StaminaSeams(fixture);
  std::array<void*, 29> table{};
  table[28] = reinterpret_cast<void*>(+[](void*, const void*) {
    // Bind the controller to a new pawn handle.
    auto& f = *ItemFixture::current;
    const uint32_t replacement = HandleOf(9, 3);
    f.connection.controller = MakeController(replacement);
    f.connection.image.SetIdentity(9, f.pawn.data(), 3, 0);
    std::memcpy(f.connection.controller.data() + kPawnHandleField, &replacement,
                sizeof(replacement));
  });
  WritePointer(fixture.pawn.data(), table.data());

  // Observe the pawn's stamina.
  PawnObserver observer{seams};
  fixture.connection.occupied = true;
  WriteStamina(fixture.pawn, 10.0f, 100.0f, 3.25f, 10.0f);
  ASSERT_TRUE(observer.Observe());

  // The notification swaps the pawn; the write must not report success.
  EXPECT_FALSE(observer.SetPracticeStamina(0, 500.0f));
}

}  // namespace

}  // namespace pawn_observer_test
