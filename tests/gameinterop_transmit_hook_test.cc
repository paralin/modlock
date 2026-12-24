// Contract tests for the per-player transmit seam: reading a player's slot and
// withholding entities from the transmit bit vector the engine filled.
#include <gtest/gtest.h>

#include <cstdint>

#include "modlock/gameinterop/transmit_hook.h"
#include "transmit_fixture.h"

namespace {

using modlock::gameinterop::TransmitHook;
using modlock::gameinterop::TransmitSet;
using modlock::testing::FakeInfo;

TEST(TransmitSet, ReadsThePlayerSlot) {
  FakeInfo info(7);
  TransmitSet set(info.bytes.data());
  EXPECT_EQ(set.Slot(), 7);
}

TEST(TransmitSet, WithholdsOnlyTheHandlesEntity) {
  // Point a set at a fresh info.
  FakeInfo info(0);
  TransmitSet set(info.bytes.data());

  // The serial number above the index bits does not matter.
  set.Withhold((5u << 15) | 300);
  EXPECT_FALSE(info.Sends(300));
  EXPECT_TRUE(info.Sends(299));
  EXPECT_TRUE(info.Sends(301));
}

TEST(TransmitSet, SendsReadsTheBitOfTheHandlesIndex) {
  FakeInfo info(0);
  TransmitSet set(info.bytes.data());
  set.Withhold(300);
  EXPECT_FALSE(set.Sends(300));
  EXPECT_FALSE(set.Sends((9u << 15) | 300));
  EXPECT_TRUE(set.Sends(301));
  EXPECT_TRUE(set.Sends((9u << 15) | 299));
  EXPECT_FALSE(set.Sends(TransmitSet::kEntityCount));
}

TEST(TransmitSet, SendsNothingWithoutABitVector) {
  FakeInfo info(0);
  std::memset(info.bytes.data(), 0, sizeof(void*));
  TransmitSet set(info.bytes.data());
  EXPECT_FALSE(set.Sends(1));
  set.Withhold(1);
}

TEST(TransmitSet, IgnoresAnIndexPastTheSet) {
  FakeInfo info(0);
  TransmitSet set(info.bytes.data());

  set.Withhold(TransmitSet::kEntityCount + 1);
  for (uint32_t word : info.bits) {
    EXPECT_EQ(word, ~uint32_t{0});
  }
}

TEST(TransmitSet, SendsAListedEntityOnlyToItsPlayers) {
  // A listed entity sends to a listed player.
  const uint64_t slots = (uint64_t{1} << 3) | (uint64_t{1} << 9);
  FakeInfo listed(3);
  TransmitSet listed_set(listed.bytes.data());
  EXPECT_FALSE(listed_set.WithholdUnlessIn(300, slots));
  EXPECT_TRUE(listed.Sends(300));

  // An unlisted player does not see it.
  FakeInfo other(4);
  TransmitSet other_set(other.bytes.data());
  EXPECT_TRUE(other_set.WithholdUnlessIn(300, slots));
  EXPECT_FALSE(other.Sends(300));
  EXPECT_TRUE(other.Sends(301));
}

TEST(TransmitSet, WithholdsFromEveryoneWhenNoPlayerIsListed) {
  FakeInfo info(0);
  TransmitSet set(info.bytes.data());
  set.WithholdUnlessIn(300, 0);
  EXPECT_FALSE(info.Sends(300));
}

TEST(TransmitSet, WithholdsFromASlotPastTheMask) {
  FakeInfo info(64);
  TransmitSet set(info.bytes.data());
  set.WithholdUnlessIn(300, ~uint64_t{0});
  EXPECT_FALSE(info.Sends(300));
}

TEST(TransmitHook, InstallFailsClosedWithoutMappedServerModule) {
  // No game modules are mapped in this process, so the only correct outcome
  // is a named error and no hook.
  auto hook = TransmitHook::Install([](TransmitSet&) {});
  ASSERT_FALSE(hook.has_value());
  EXPECT_FALSE(hook.error().empty());
}

TEST(TransmitHook, InstallFinalFailsClosedWithoutMappedServerModule) {
  auto hook = TransmitHook::InstallFinal([](std::span<TransmitSet>) {});
  ASSERT_FALSE(hook.has_value());
  EXPECT_FALSE(hook.error().empty());
}

}  // namespace
