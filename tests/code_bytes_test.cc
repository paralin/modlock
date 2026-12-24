#include "src/gameinterop/code_bytes.h"

#include <gtest/gtest.h>

namespace modlock::gameinterop {
namespace {

TEST(CodeBytesTest, MatchesOnlyTheExpectedBytes) {
  constexpr uint8_t code[] = {0x48, 0x8b, 0x0d, 0x36, 0x60};
  constexpr int16_t same[] = {0x48, 0x8b, 0x0d, kAnyByte, 0x60};
  constexpr int16_t moved[] = {0x8b, 0x0d, kAnyByte};
  EXPECT_TRUE(CodeMatches(code, same));
  EXPECT_FALSE(CodeMatches(code, moved));
  EXPECT_FALSE(CodeMatches(code + 1, same));
}

}  // namespace
}  // namespace modlock::gameinterop
