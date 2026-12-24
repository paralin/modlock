#pragma once

#include <charconv>
#include <cmath>
#include <cstdint>
#include <optional>
#include <string>
#include <string_view>
#include <utility>

// The text a renderer's console lines carry: fields split at a separator,
// decimal numbers, and UTF-8 in base64url.
namespace modlock::wasm {

// Cut splits text at its first separator. The second part is nullopt when
// text holds none.
inline std::pair<std::string_view, std::optional<std::string_view>> Cut(std::string_view text,
                                                                        char separator) {
  const auto at = text.find(separator);
  if (at == std::string_view::npos) {
    return {text, std::nullopt};
  }
  return {text.substr(0, at), text.substr(at + 1)};
}

// Number reads the whole of text as a decimal number that T holds, and
// refuses a float that is not finite.
template <typename T>
std::optional<T> Number(std::string_view text) {
  T value{};
  const auto [end, error] = std::from_chars(text.data(), text.data() + text.size(), value);
  if (error != std::errc{} || end != text.data() + text.size()) {
    return std::nullopt;
  }
  if constexpr (std::is_floating_point_v<T>) {
    if (!std::isfinite(value)) {
      return std::nullopt;
    }
  }
  return value;
}

// DecodeBase64Url decodes unpadded base64url, or returns nullopt for text
// that is not.
std::optional<std::string> DecodeBase64Url(std::string_view text);

// IsUtf8 reports whether text is well-formed UTF-8.
bool IsUtf8(std::string_view text);

// Clean returns text without its control characters and cut to length
// characters, or nullopt when what it reads is not UTF-8.
std::optional<std::string> Clean(std::string_view text, uint32_t length);

}  // namespace modlock::wasm
