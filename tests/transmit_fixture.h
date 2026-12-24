#pragma once

#include <array>
#include <cstdint>
#include <cstring>

#include "modlock/gameinterop/transmit_hook.h"

namespace modlock::testing {

using gameinterop::TransmitSet;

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

}  // namespace modlock::testing
