#pragma once

#include <algorithm>
#include <cctype>
#include <string>
#include <string_view>

namespace modlock::wasm {

// LowerChar returns the lowercase form of an ASCII letter, and any other
// character unchanged.
inline char LowerChar(char c) {
  return static_cast<char>(std::tolower(static_cast<unsigned char>(c)));
}

// Lowercase returns text with its ASCII letters in lowercase.
inline std::string Lowercase(std::string_view text) {
  std::string lower(text);
  std::ranges::transform(lower, lower.begin(), LowerChar);
  return lower;
}

// EqualIgnoringCase reports whether a and b are the same text in any case.
inline bool EqualIgnoringCase(std::string_view a, std::string_view b) {
  return std::ranges::equal(a, b, {}, LowerChar, LowerChar);
}

}  // namespace modlock::wasm
