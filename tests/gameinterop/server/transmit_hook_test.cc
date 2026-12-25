// Contract tests for the per-player transmit seam: reading a player's slot and
// withholding entities from the transmit bit vector the engine filled.
#include "modlock/gameinterop/transmit_hook.h"

#include <gtest/gtest.h>

#include <array>
#include <cstdint>
#include <cstring>

#include "wasm/world/visibility.h"

namespace {

using modlock::gameinterop::TransmitHook;
using modlock::gameinterop::TransmitSet;

// FakeInfo lays out the CCheckTransmitInfo fields the seam reads: the transmit
// bit vector pointer first and the player slot at kSlotOffset.
struct FakeInfo {
  explicit FakeInfo(int32_t slot) {
    bits.fill(~uint32_t{0});
    uint32_t* pointer = bits.data();
    std::memcpy(bytes.data(), &pointer, sizeof(pointer));
    std::memcpy(bytes.data() + TransmitSet::kSlotOffset, &slot, sizeof(slot));
  }

  bool Sends(uint32_t index) const { return (bits[index / 32] >> (index % 32)) & 1; }

  std::array<uint32_t, TransmitSet::kEntityCount / 32> bits;
  alignas(void*) std::array<uint8_t, TransmitSet::kSlotOffset + 8> bytes{};
};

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

// Sends reports whether visibility lets the player in slot receive the entity
// at index, with nothing parented to any entity.
bool Sends(const modlock::wasm::Visibility& visibility, int32_t slot, uint32_t index) {
  FakeInfo info(slot);
  TransmitSet set(info.bytes.data());
  visibility.Withhold(set, [](uint32_t, auto) {});
  return info.Sends(index);
}

TEST(Visibility, RemovePreservesAudienceForHeldClients) {
  // An entity shown only to slot 0 keeps sending to slot 0 while retiring,
  // and stays withheld from slot 1 until Prune drops it.
  modlock::wasm::Visibility visibility;
  visibility.ShowOnlyTo(300, uint64_t{1} << 0);
  visibility.Remove(300);
  EXPECT_TRUE(Sends(visibility, 0, 300));
  EXPECT_FALSE(Sends(visibility, 1, 300));

  // An entity hidden only from slot 2 keeps sending to slot 0 while retiring
  // and stays withheld from slot 2.
  visibility.Hide(2, 301);
  visibility.Remove(301);
  EXPECT_TRUE(Sends(visibility, 0, 301));
  EXPECT_FALSE(Sends(visibility, 2, 301));

  // Once both are gone, whatever takes their indexes reaches everyone.
  visibility.Prune([](uint32_t) { return true; }, [](uint32_t) { return false; });
  EXPECT_TRUE(visibility.Empty());
  EXPECT_TRUE(Sends(visibility, 1, 300));
}

}  // namespace
