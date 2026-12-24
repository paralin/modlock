#pragma once

#include <cstddef>
#include <cstdint>
#include <optional>
#include <string>
#include <string_view>

// Readers for the text a player's game sends in a console line. The sender is
// not trusted, so each refuses what it cannot read exactly.
namespace modlock::wasm {

// DecodeBase64Url decodes unpadded base64url, or returns nullopt for text
// that is not.
std::optional<std::string> DecodeBase64Url(std::string_view text);

// CleanText returns text without its control characters and cut to length
// characters, or nullopt when it is not UTF-8.
std::optional<std::string> CleanText(std::string_view text, uint32_t length);

// IsUtf8 reports whether text is well-formed UTF-8.
bool IsUtf8(std::string_view text);

// TakeField reads one colon-delimited field and advances past its separator.
std::string_view TakeField(std::string_view& line);

// Decimal reads a whole unsigned decimal field without overflow.
std::optional<uint64_t> Decimal(std::string_view field);

}  // namespace modlock::wasm
