//go:build deps_only

#include "wasm/ui/ui_text.h"

namespace modlock::wasm {
namespace {

// Character is one decoded UTF-8 character and its length in bytes.
struct Character {
  uint32_t point;
  size_t size;
};

// ReadCharacter decodes the UTF-8 character at the start of text, or returns
// nullopt for one that is malformed, overlong or a surrogate.
std::optional<Character> ReadCharacter(std::string_view text) {
  // The lead byte gives the size and the point's first bits.
  const auto lead = static_cast<unsigned char>(text[0]);
  if (lead < 0x80) {
    return Character{lead, 1};
  }
  const size_t size = (lead >> 5) == 0x6 ? 2 : (lead >> 4) == 0xe ? 3 : (lead >> 3) == 0x1e ? 4 : 0;
  if (size == 0 || size > text.size()) {
    return std::nullopt;
  }
  uint32_t point = lead & (0xff >> (size + 1));

  // Each continuation byte adds six bits.
  for (const char c : text.substr(1, size - 1)) {
    const auto next = static_cast<unsigned char>(c);
    if ((next & 0xc0) != 0x80) {
      return std::nullopt;
    }
    point = (point << 6) | (next & 0x3f);
  }

  // Refuse a character written longer than it needs, or one UTF-8 forbids.
  constexpr uint32_t kShortest[] = {0, 0, 0x80, 0x800, 0x10000};
  const bool surrogate = point >= 0xd800 && point <= 0xdfff;
  if (point < kShortest[size] || point > 0x10ffff || surrogate) {
    return std::nullopt;
  }
  return Character{point, size};
}

}  // namespace

std::optional<std::string> DecodeBase64Url(std::string_view text) {
  // Gather six bits per digit and take each whole byte.
  constexpr std::string_view kDigits =
      "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
  std::string decoded;
  uint32_t bits = 0;
  int count = 0;
  for (const char c : text) {
    const auto digit = kDigits.find(c);
    if (digit == std::string_view::npos) {
      return std::nullopt;
    }
    bits = (bits << 6) | static_cast<uint32_t>(digit);
    count += 6;
    if (count >= 8) {
      count -= 8;
      decoded.push_back(static_cast<char>((bits >> count) & 0xff));
    }
  }
  return decoded;
}

bool IsUtf8(std::string_view text) {
  while (!text.empty()) {
    const auto character = ReadCharacter(text);
    if (!character) {
      return false;
    }
    text.remove_prefix(character->size);
  }
  return true;
}

std::optional<std::string> Clean(std::string_view text, uint32_t length) {
  std::string cleaned;
  for (uint32_t characters = 0; !text.empty() && characters < length;) {
    const auto character = ReadCharacter(text);
    if (!character) {
      return std::nullopt;
    }
    const auto [point, size] = *character;
    if (point >= 0x20 && !(point >= 0x7f && point <= 0x9f)) {
      cleaned.append(text.substr(0, size));
      ++characters;
    }
    text.remove_prefix(size);
  }
  return cleaned;
}

}  // namespace modlock::wasm
