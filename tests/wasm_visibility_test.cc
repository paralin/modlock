// Contract tests for the entities a mod hides from each player.
#include <gtest/gtest.h>

#include <cstdint>
#include <optional>

#include "transmit_fixture.h"
#include "wasm/world/visibility.h"

namespace {

using modlock::gameinterop::TransmitSet;
using modlock::testing::FakeInfo;

TEST(Visibility, RemoveObjectPreservesAudienceForHeldClients) {
  // An object shown only to slot 0 keeps sending to slot 0 while retiring,
  // and stays withheld from slot 1 until Prune drops it.
  modlock::wasm::Visibility visibility;
  visibility.ShowObjectOnlyTo(10, uint64_t{1} << 0);
  visibility.RemoveObject(10, 300);

  const auto no_handle = [](uint32_t) -> std::optional<uint32_t> {
    return std::nullopt;
  };
  const auto no_children = [](uint32_t, auto) {
  };

  FakeInfo viewer(0);
  TransmitSet viewer_set(viewer.bytes.data());
  visibility.Withhold(viewer_set, no_handle, no_children);
  EXPECT_TRUE(viewer.Sends(300));

  FakeInfo other(1);
  TransmitSet other_set(other.bytes.data());
  visibility.Withhold(other_set, no_handle, no_children);
  EXPECT_FALSE(other.Sends(300));

  // An object hidden only from slot 2 keeps sending to slot 0 while retiring
  // and stays withheld from slot 2.
  visibility.Hide(2, 11);
  visibility.RemoveObject(11, 301);

  FakeInfo unhidden(0);
  TransmitSet unhidden_set(unhidden.bytes.data());
  visibility.Withhold(unhidden_set, no_handle, no_children);
  EXPECT_TRUE(unhidden.Sends(301));

  FakeInfo hidden(2);
  TransmitSet hidden_set(hidden.bytes.data());
  visibility.Withhold(hidden_set, no_handle, no_children);
  EXPECT_FALSE(hidden.Sends(301));
}

}  // namespace
