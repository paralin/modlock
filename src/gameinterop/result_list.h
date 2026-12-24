#pragma once

#include <cstddef>
#include <cstdint>
#include <cstring>

namespace modlock::gameinterop {

// DropResults takes every entry that drop answers true for out of a search's
// list of count entries of stride bytes, and returns how many are left. The
// others keep their order. drop gets an entry's address.
template <typename Drop>
int32_t DropResults(void* entries, int32_t count, size_t stride, Drop drop) {
  auto* const first = static_cast<uint8_t*>(entries);
  int32_t left = 0;
  for (int32_t i = 0; i < count; ++i) {
    auto* const entry = first + i * stride;
    if (drop(entry)) {
      continue;
    }
    if (left != i) {
      std::memcpy(first + left * stride, entry, stride);
    }
    ++left;
  }
  return left;
}

}  // namespace modlock::gameinterop
