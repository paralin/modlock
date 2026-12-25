#pragma once

#include <array>
#include <cstddef>
#include <cstdint>
#include <span>

namespace modlock::gameinterop {

// kAnyByte in an expected instruction accepts whatever byte the code has.
inline constexpr int16_t kAnyByte = -1;

// CodeBytes is the instructions a hook expects, written as in the signature
// file: hex bytes, with ?? for any byte. Text of another form, or of more than
// 16 bytes, does not compile.
class CodeBytes {
 public:
  template <size_t N>
  consteval CodeBytes(const char (&text)[N]) : size_(N / 3) {
    static_assert(N % 3 == 0, "two characters for each byte and one space between them");
    for (size_t i = 0; i < size_; ++i) {
      const char high = text[3 * i];
      const char low = text[3 * i + 1];
      if (i + 1 < size_ && text[3 * i + 2] != ' ') {
        NotCodeBytes();
      }
      bytes_[i] = high == '?' && low == '?' ? kAnyByte
                                            : static_cast<int16_t>(Digit(high) * 16 + Digit(low));
    }
  }

  constexpr std::span<const int16_t> span() const { return {bytes_.data(), size_}; }

 private:
  // Not constexpr, so text that reaches a call to it does not compile.
  static void NotCodeBytes();

  static consteval int Digit(char digit) {
    if (digit >= '0' && digit <= '9') {
      return digit - '0';
    }
    if (digit >= 'A' && digit <= 'F') {
      return digit - 'A' + 10;
    }
    NotCodeBytes();
    return 0;
  }

  std::array<int16_t, 16> bytes_{};
  size_t size_;
};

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
