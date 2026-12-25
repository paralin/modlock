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

TEST(CodeBytesTest, ReadsTheSignatureFilesText) {
  constexpr uint8_t code[] = {0x48, 0x8b, 0x0d, 0x36, 0x60};
  constexpr CodeBytes text("48 8B 0D ?? 60");
  ASSERT_EQ(text.span().size(), 5u);
  EXPECT_TRUE(CodeMatches(code, text.span()));
  EXPECT_FALSE(CodeMatches(code + 1, text.span()));
  EXPECT_EQ(CodeBytes("38 86").span().size(), 2u);
}

}  // namespace
}  // namespace modlock::gameinterop
