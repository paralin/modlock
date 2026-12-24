#pragma once

#include <cstddef>
#include <cstdint>
#include <string_view>

namespace modlock::gameinterop {

// MurmurHash2 is the engine's 32-bit mix (tier1/generichash.cpp) over the
// lowercased bytes of text. The engine names string tokens, sound events and
// sound event fields by it, each under its own seed.
inline uint32_t MurmurHash2(std::string_view text, uint32_t seed) {
  constexpr uint32_t m = 0x5bd1e995;
  const auto byte = [&](size_t i) {
    const auto c = static_cast<uint8_t>(text[i]);
    return static_cast<uint32_t>(c >= 'A' && c <= 'Z' ? c + 32 : c);
  };

  // Mix the input four bytes at a time.
  uint32_t h = seed ^ static_cast<uint32_t>(text.size());
  size_t i = 0;
  for (; text.size() - i >= 4; i += 4) {
    uint32_t k = byte(i) | byte(i + 1) << 8 | byte(i + 2) << 16 | byte(i + 3) << 24;
    k *= m;
    k ^= k >> 24;
    k *= m;
    h = h * m ^ k;
  }

  // Mix the remaining bytes and finish.
  switch (text.size() - i) {
    case 3:
      h ^= byte(i + 2) << 16;
      [[fallthrough]];
    case 2:
      h ^= byte(i + 1) << 8;
      [[fallthrough]];
    case 1:
      h ^= byte(i);
      h *= m;
  }
  h ^= h >> 13;
  h *= m;
  return h ^ h >> 15;
}

}  // namespace modlock::gameinterop
