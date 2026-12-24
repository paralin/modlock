#pragma once

#include <cstddef>
#include <cstdint>
#include <span>

namespace modlock::gameinterop {

// kAnyByte in an expected instruction accepts whatever byte the code has.
inline constexpr int16_t kAnyByte = -1;

// CodeMatches returns whether code holds the expected bytes. It reads
// expected.size() bytes.
constexpr bool CodeMatches(const uint8_t* code, std::span<const int16_t> expected) {
  for (size_t i = 0; i < expected.size(); ++i) {
    if (expected[i] != kAnyByte && expected[i] != code[i]) {
      return false;
    }
  }
  return true;
}

}  // namespace modlock::gameinterop
