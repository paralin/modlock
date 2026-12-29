#pragma once

#include <cstdint>
#include <expected>
#include <string>

// A batch call does the work of many calls at once. The mod's time budget is not
// checked while the host answers a call, and the answer is built outside the
// mod's memory, so each batch call bounds what it takes to keep one call within
// a few tens of milliseconds.

namespace modlock::wasm {

// kMaxBatchValues bounds the values one ReadFields call reads.
inline constexpr int64_t kMaxBatchValues = 10000;

// kMaxBatchEntities bounds the entities one EntityPositions or MoveEntities call
// takes.
inline constexpr int64_t kMaxBatchEntities = 5000;

// CheckBatch refuses a call that asks for more than limit. Does says what a call
// does and to what, such as "reads" and "values".
inline std::expected<void, std::string> CheckBatch(int64_t asked, int64_t limit, const char* does,
                                                   const char* what) {
  if (asked <= limit) {
    return {};
  }
  return std::unexpected(std::string("a call ") + does + " at most " + std::to_string(limit) + " " +
                         what + ", and this one asks for " + std::to_string(asked));
}

}  // namespace modlock::wasm
