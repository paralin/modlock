#pragma once

#include <cstddef>
#include <cstdint>
#include <string_view>

namespace modlock::gameinterop {

// MurmurHash2 is the game's 32-bit hash of a name (tier1/generichash.cpp) over
// its lowercased bytes, so the hash ignores case. Entity key values, game data
// entries and sound events are all found by it, each with a seed of its own.
inline uint32_t MurmurHash2(std::string_view text, uint32_t seed) {
  constexpr uint32_t m = 0x5bd1e995;
  constexpr int r = 24;
  const auto byte = [&](size_t i) {
    const auto c = static_cast<uint8_t>(text[i]);
    return static_cast<uint32_t>(c >= 'A' && c <= 'Z' ? c + 32 : c);
  };
  uint32_t h = seed ^ static_cast<uint32_t>(text.size());
  size_t i = 0;
  for (; text.size() - i >= 4; i += 4) {
    uint32_t k = byte(i) | byte(i + 1) << 8 | byte(i + 2) << 16 | byte(i + 3) << 24;
    k *= m;
    k ^= k >> r;
    k *= m;
    h = h * m ^ k;
  }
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
