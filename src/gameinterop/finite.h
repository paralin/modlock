#pragma once

#include <algorithm>
#include <cmath>
#include <span>

namespace modlock::gameinterop {

// AllFinite reports whether every value is finite.
inline bool AllFinite(std::span<const float> values) {
  return std::ranges::all_of(values, [](float value) { return std::isfinite(value); });
}

}  // namespace modlock::gameinterop
