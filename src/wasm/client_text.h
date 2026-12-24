#pragma once

#include <charconv>
#include <cmath>
#include <cstddef>
#include <cstdint>
#include <optional>
#include <string>
#include <string_view>
#include <system_error>
#include <type_traits>

// Readers for the text a player's game sends in a console line. The sender is
// not trusted, so each refuses what it cannot read exactly.
namespace modlock::wasm {

// Parts is a text cut at its first separator: what comes before it and what
// comes after, or the whole text before and nothing after when found is false.
struct Parts {
  std::string_view before;
  std::string_view after;
  bool found = false;
};

// Cut cuts text at its first separator.
constexpr Parts Cut(std::string_view text, char separator) {
  const auto at = text.find(separator);
  if (at == std::string_view::npos) {
    return {.before = text, .after = {}, .found = false};
  }
  return {.before = text.substr(0, at), .after = text.substr(at + 1), .found = true};
}

// ReadNumber reads text as one whole decimal number, or returns nullopt for
// anything else: an empty text, trailing characters, a number T cannot hold, or
// one that is not finite.
template <typename T>
std::optional<T> ReadNumber(std::string_view text) {
  T number{};
  const auto* end = text.data() + text.size();
  const auto [stopped, error] = std::from_chars(text.data(), end, number);
  if (error != std::errc{} || stopped != end) {
    return std::nullopt;
  }
  if constexpr (std::is_floating_point_v<T>) {
    if (!std::isfinite(number)) {
      return std::nullopt;
    }
  }
  return number;
}

// Base64UrlSize returns the characters unpadded base64url spells size bytes in.
constexpr size_t Base64UrlSize(size_t size) {
  return (size * 4 + 2) / 3;
}

// DecodeBase64Url decodes unpadded base64url, or returns nullopt for text
// that is not.
std::optional<std::string> DecodeBase64Url(std::string_view text);

// CleanText returns text without its control characters and cut to length
// characters, or nullopt when it is not UTF-8.
std::optional<std::string> CleanText(std::string_view text, uint32_t length);

// IsUtf8 reports whether text is well-formed UTF-8.
bool IsUtf8(std::string_view text);

}  // namespace modlock::wasm
