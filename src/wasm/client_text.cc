//go:build deps_only

#include "wasm/client_text.h"

#include <charconv>
#include <system_error>

namespace modlock::wasm {
namespace {

// Base64Digit returns the value of a base64url digit, or -1 for another
// character.
int Base64Digit(char c) {
  if (c >= 'A' && c <= 'Z') {
    return c - 'A';
  }
  if (c >= 'a' && c <= 'z') {
    return c - 'a' + 26;
  }
  if (c >= '0' && c <= '9') {
    return c - '0' + 52;
  }
  return c == '-' ? 62 : c == '_' ? 63 : -1;
}

// CharacterSize returns the length in bytes of the UTF-8 character lead
// begins, or zero for a byte that begins none.
size_t CharacterSize(unsigned char lead) {
  if (lead < 0x80) {
    return 1;
  }
  if ((lead >> 5) == 0x6) {
    return 2;
  }
  if ((lead >> 4) == 0xe) {
    return 3;
  }
  return (lead >> 3) == 0x1e ? 4 : 0;
}

// ReadCharacter decodes the UTF-8 character of size bytes at the start of
// text, or returns nullopt for one that is malformed, overlong or a
// surrogate.
std::optional<uint32_t> ReadCharacter(std::string_view text, size_t size) {
  // Gather the lead's bits and six from each continuation byte.
  const uint32_t lead = size == 1 ? 0x7f : 0xff >> (size + 1);
  auto point = static_cast<uint32_t>(static_cast<unsigned char>(text[0])) & lead;
  for (size_t i = 1; i < size; ++i) {
    const auto next = static_cast<unsigned char>(text[i]);
    if ((next & 0xc0) != 0x80) {
      return std::nullopt;
    }
    point = (point << 6) | (next & 0x3f);
  }

  // Refuse a character written longer than it needs, or one UTF-8 forbids.
  constexpr uint32_t kShortest[] = {0, 0, 0x80, 0x800, 0x10000};
  const bool surrogate = point >= 0xd800 && point <= 0xdfff;
  if ((size > 1 && point < kShortest[size]) || point > 0x10ffff || surrogate) {
    return std::nullopt;
  }
  return point;
}

}  // namespace

std::optional<std::string> DecodeBase64Url(std::string_view text) {
  std::string decoded;
  uint32_t bits = 0;
  int count = 0;
  for (char c : text) {
    // Gather six bits per digit and take each whole byte.
    const int digit = Base64Digit(c);
    if (digit < 0) {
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

std::optional<std::string> CleanText(std::string_view text, uint32_t length) {
  std::string cleaned;
  uint32_t characters = 0;
  for (size_t at = 0; at < text.size() && characters < length;) {
    // Read one character.
    const size_t size = CharacterSize(static_cast<unsigned char>(text[at]));
    if (size == 0 || at + size > text.size()) {
      return std::nullopt;
    }
    const auto point = ReadCharacter(text.substr(at), size);
    if (!point) {
      return std::nullopt;
    }

    // Keep it unless it is a control character.
    if (*point >= 0x20 && !(*point >= 0x7f && *point <= 0x9f)) {
      cleaned.append(text.substr(at, size));
      ++characters;
    }
    at += size;
  }
  return cleaned;
}

bool IsUtf8(std::string_view text) {
  while (!text.empty()) {
    const auto size = CharacterSize(static_cast<unsigned char>(text[0]));
    if (size == 0 || size > text.size() || !ReadCharacter(text, size)) {
      return false;
    }
    text.remove_prefix(size);
  }
  return true;
}

std::string_view TakeField(std::string_view& line) {
  const auto end = line.find(':');
  const auto field = line.substr(0, end);
  line.remove_prefix(end == std::string_view::npos ? line.size() : end + 1);
  return field;
}

std::optional<uint64_t> Decimal(std::string_view field) {
  if (field.empty()) {
    return std::nullopt;
  }
  uint64_t value = 0;
  const auto [end, error] = std::from_chars(field.data(), field.data() + field.size(), value);
  if (error != std::errc{} || end != field.data() + field.size()) {
    return std::nullopt;
  }
  return value;
}

}  // namespace modlock::wasm
