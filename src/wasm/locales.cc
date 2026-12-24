//go:build deps_only

#include "wasm/locales.h"

#include <algorithm>
#include <array>
#include <cctype>
#include <cstdint>
#include <fstream>
#include <sstream>
#include <utility>
#include <vector>

namespace modlock::wasm {

namespace {

constexpr size_t kMaxLocaleFileBytes = 256 * 1024;
constexpr size_t kMaxLocalesTotalBytes = 4 * 1024 * 1024;
constexpr size_t kMaxLocaleTagLen = 16;

constexpr std::array<std::pair<std::string_view, std::string_view>, 31> kSteamLanguageTags = {{
    {"arabic", "ar"},     {"brazilian", "pt-BR"}, {"bulgarian", "bg"},     {"czech", "cs"},
    {"danish", "da"},     {"dutch", "nl"},        {"english", "en"},       {"finnish", "fi"},
    {"french", "fr"},     {"german", "de"},       {"greek", "el"},         {"hungarian", "hu"},
    {"indonesian", "id"}, {"italian", "it"},      {"japanese", "ja"},      {"koreana", "ko"},
    {"korean", "ko"},     {"latam", "es-419"},    {"norwegian", "no"},     {"polish", "pl"},
    {"portuguese", "pt"}, {"romanian", "ro"},     {"russian", "ru"},       {"schinese", "zh-Hans"},
    {"spanish", "es"},    {"swedish", "sv"},      {"tchinese", "zh-Hant"}, {"thai", "th"},
    {"turkish", "tr"},    {"ukrainian", "uk"},    {"vietnamese", "vi"},
}};

bool IsAsciiLower(std::string_view s) {
  return !s.empty() && std::ranges::all_of(s, [](unsigned char c) { return c >= 'a' && c <= 'z'; });
}

bool IsAsciiUpper(std::string_view s) {
  return !s.empty() && std::ranges::all_of(s, [](unsigned char c) { return c >= 'A' && c <= 'Z'; });
}

bool IsAsciiDigits(std::string_view s) {
  return !s.empty() && std::ranges::all_of(s, [](unsigned char c) { return c >= '0' && c <= '9'; });
}

bool IsCanonicalTag(std::string_view tag) {
  if (tag.empty() || tag.size() > kMaxLocaleTagLen) {
    return false;
  }
  std::vector<std::string_view> parts;
  for (size_t start = 0; start <= tag.size();) {
    const auto end = std::min(tag.find('-', start), tag.size());
    parts.push_back(tag.substr(start, end - start));
    start = end + 1;
  }
  if (parts.empty() || parts.size() > 3) {
    return false;
  }
  if ((parts[0].size() != 2 && parts[0].size() != 3) || !IsAsciiLower(parts[0])) {
    return false;
  }
  size_t idx = 1;
  if (idx < parts.size() && parts[idx].size() == 4) {
    if (!(parts[idx][0] >= 'A' && parts[idx][0] <= 'Z') || !IsAsciiLower(parts[idx].substr(1))) {
      return false;
    }
    ++idx;
  }
  if (idx < parts.size()) {
    const auto region = parts[idx];
    const bool ok = (region.size() == 2 && IsAsciiUpper(region)) ||
                    (region.size() == 3 && IsAsciiDigits(region));
    if (!ok) {
      return false;
    }
    ++idx;
  }
  return idx == parts.size();
}

std::string_view StripHash(std::string_view key) {
  return key.starts_with('#') ? key.substr(1) : key;
}

void AppendUtf8(std::string& out, uint32_t cp) {
  if (cp < 0x80) {
    out.push_back(static_cast<char>(cp));
  } else if (cp < 0x800) {
    out.push_back(static_cast<char>(0xC0 | (cp >> 6)));
    out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
  } else if (cp < 0x10000) {
    out.push_back(static_cast<char>(0xE0 | (cp >> 12)));
    out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
    out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
  } else {
    out.push_back(static_cast<char>(0xF0 | (cp >> 18)));
    out.push_back(static_cast<char>(0x80 | ((cp >> 12) & 0x3F)));
    out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
    out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
  }
}

bool ParseHex4(std::string_view s, size_t pos, uint32_t& out) {
  if (pos + 4 > s.size()) {
    return false;
  }
  uint32_t val = 0;
  for (size_t i = 0; i < 4; ++i) {
    const char c = s[pos + i];
    uint32_t d = 0;
    if (c >= '0' && c <= '9') {
      d = static_cast<uint32_t>(c - '0');
    } else if (c >= 'a' && c <= 'f') {
      d = static_cast<uint32_t>(c - 'a' + 10);
    } else if (c >= 'A' && c <= 'F') {
      d = static_cast<uint32_t>(c - 'A' + 10);
    } else {
      return false;
    }
    val = (val << 4) | d;
  }
  out = val;
  return true;
}

void SkipWs(std::string_view s, size_t& pos) {
  while (pos < s.size() && (s[pos] == ' ' || s[pos] == '\t' || s[pos] == '\r' || s[pos] == '\n')) {
    ++pos;
  }
}

// ParseUnicodeEscape reads the four hex digits at pos, after a \u, and the
// second half of a surrogate pair when one follows. It moves pos past them.
std::expected<uint32_t, std::string> ParseUnicodeEscape(std::string_view s, size_t& pos) {
  uint32_t cp = 0;
  if (!ParseHex4(s, pos, cp)) {
    return std::unexpected("invalid \\u escape in JSON string");
  }
  pos += 4;
  uint32_t low = 0;
  if (cp >= 0xD800 && cp <= 0xDBFF && s.substr(pos).starts_with("\\u") &&
      ParseHex4(s, pos + 2, low) && low >= 0xDC00 && low <= 0xDFFF) {
    pos += 6;
    cp = 0x10000 + (((cp - 0xD800) << 10) | (low - 0xDC00));
  }
  return cp;
}

// ParseEscape reads the escape sequence at pos, after its backslash, appends
// what it stands for to out, and moves pos past it.
std::expected<void, std::string> ParseEscape(std::string_view s, size_t& pos, std::string& out) {
  // Most escapes stand for one character.
  constexpr std::string_view kEscapes = "\"\\/bfnrt";
  constexpr std::string_view kMeanings = "\"\\/\b\f\n\r\t";
  static_assert(kEscapes.size() == kMeanings.size());
  if (pos >= s.size()) {
    return std::unexpected("unterminated escape sequence in JSON string");
  }
  const char escape = s[pos++];
  if (const auto at = kEscapes.find(escape); at != std::string_view::npos) {
    out.push_back(kMeanings[at]);
    return {};
  }

  // The other is a character by its number.
  if (escape != 'u') {
    return std::unexpected("unknown escape in JSON string");
  }
  const auto cp = ParseUnicodeEscape(s, pos);
  if (!cp) {
    return std::unexpected(cp.error());
  }
  AppendUtf8(out, *cp);
  return {};
}

std::expected<std::string, std::string> ParseJsonString(std::string_view s, size_t& pos) {
  if (pos >= s.size() || s[pos] != '"') {
    return std::unexpected("expected JSON string");
  }
  ++pos;
  std::string out;
  while (pos < s.size()) {
    const char c = s[pos++];
    if (c == '"') {
      return out;
    }
    if (static_cast<unsigned char>(c) < 0x20) {
      return std::unexpected("unescaped control character in JSON string");
    }
    if (c != '\\') {
      out.push_back(c);
      continue;
    }
    if (auto escaped = ParseEscape(s, pos, out); !escaped) {
      return std::unexpected(escaped.error());
    }
  }
  return std::unexpected("unterminated JSON string");
}

template <typename Lookup>
std::string Interpolate(std::string_view tmpl, const Lookup& lookup) {
  if (tmpl.find('{') == std::string_view::npos) {
    return std::string(tmpl);
  }
  std::string out;
  out.reserve(tmpl.size());
  size_t pos = 0;
  while (pos < tmpl.size()) {
    const auto open = tmpl.find('{', pos);
    if (open == std::string_view::npos) {
      out.append(tmpl.substr(pos));
      break;
    }
    out.append(tmpl.substr(pos, open - pos));
    const auto close = tmpl.find('}', open + 1);
    if (close == std::string_view::npos) {
      out.append(tmpl.substr(open));
      break;
    }
    std::string_view name = tmpl.substr(open + 1, close - open - 1);
    if (name.starts_with("s:")) {
      name.remove_prefix(2);
    }
    if (const auto* value = lookup(name)) {
      out.append(*value);
    } else {
      out.append(tmpl.substr(open, close - open + 1));
    }
    pos = close + 1;
  }
  return out;
}

}  // namespace

std::string NormalizeLocale(std::string_view raw) {
  while (!raw.empty() && std::isspace(static_cast<unsigned char>(raw.front()))) {
    raw.remove_prefix(1);
  }
  while (!raw.empty() && std::isspace(static_cast<unsigned char>(raw.back()))) {
    raw.remove_suffix(1);
  }
  if (raw.empty() || raw.size() > 32) {
    return {};
  }

  std::string lower(raw.size(), '\0');
  std::ranges::transform(raw, lower.begin(),
                         [](unsigned char c) { return static_cast<char>(std::tolower(c)); });
  for (const auto& [steam, tag] : kSteamLanguageTags) {
    if (lower == steam) {
      return std::string(tag);
    }
  }

  std::string normalized(raw);
  std::ranges::replace(normalized, '_', '-');
  std::vector<std::string> parts;
  for (size_t start = 0; start <= normalized.size();) {
    const auto end = std::min(normalized.find('-', start), normalized.size());
    parts.push_back(normalized.substr(start, end - start));
    start = end + 1;
  }
  if (parts.empty() || parts.size() > 3) {
    return {};
  }
  std::ranges::transform(parts[0], parts[0].begin(),
                         [](unsigned char c) { return static_cast<char>(std::tolower(c)); });
  for (size_t i = 1; i < parts.size(); ++i) {
    auto& sub = parts[i];
    if (sub.size() == 4) {
      std::ranges::transform(sub, sub.begin(),
                             [](unsigned char c) { return static_cast<char>(std::tolower(c)); });
      sub[0] = static_cast<char>(std::toupper(static_cast<unsigned char>(sub[0])));
    } else if (sub.size() == 2) {
      std::ranges::transform(sub, sub.begin(), [](unsigned char c) {
        return static_cast<char>(std::toupper(static_cast<unsigned char>(c)));
      });
    } else if (sub.size() != 3) {
      return {};
    }
  }
  std::string tag = parts[0];
  for (size_t i = 1; i < parts.size(); ++i) {
    tag.push_back('-');
    tag.append(parts[i]);
  }
  if (!IsCanonicalTag(tag)) {
    return {};
  }
  return tag;
}

std::expected<std::unordered_map<std::string, std::string>, std::string> ParseLocaleJson(
    std::string_view json) {
  size_t pos = 0;
  SkipWs(json, pos);
  if (pos >= json.size() || json[pos] != '{') {
    return std::unexpected("locale catalog must be a JSON object");
  }
  ++pos;
  std::unordered_map<std::string, std::string> entries;
  SkipWs(json, pos);
  if (pos < json.size() && json[pos] == '}') {
    ++pos;
    SkipWs(json, pos);
    if (pos != json.size()) {
      return std::unexpected("unexpected trailing data in locale catalog");
    }
    return entries;
  }
  while (pos < json.size()) {
    auto key = ParseJsonString(json, pos);
    if (!key) {
      return std::unexpected(key.error());
    }
    SkipWs(json, pos);
    if (pos >= json.size() || json[pos] != ':') {
      return std::unexpected("expected ':' after key in locale catalog");
    }
    ++pos;
    SkipWs(json, pos);
    auto value = ParseJsonString(json, pos);
    if (!value) {
      return std::unexpected(value.error());
    }
    entries.insert_or_assign(std::move(*key), std::move(*value));
    SkipWs(json, pos);
    if (pos >= json.size()) {
      return std::unexpected("unterminated JSON object in locale catalog");
    }
    if (json[pos] == '}') {
      ++pos;
      break;
    }
    if (json[pos] != ',') {
      return std::unexpected("expected ',' or '}' in locale catalog");
    }
    ++pos;
    SkipWs(json, pos);
  }
  SkipWs(json, pos);
  if (pos != json.size()) {
    return std::unexpected("unexpected trailing data in locale catalog");
  }
  return entries;
}

std::expected<LocaleCatalog, std::string> LocaleCatalog::Load(
    const std::filesystem::path& mod_dir) {
  LocaleCatalog catalog;
  const auto dir = mod_dir / "locales";
  std::error_code ec;
  if (!std::filesystem::exists(dir, ec)) {
    return catalog;
  }
  if (!std::filesystem::is_directory(dir, ec)) {
    return std::unexpected("locales is not a directory");
  }

  size_t total_bytes = 0;
  for (const auto& entry : std::filesystem::directory_iterator(dir, ec)) {
    if (ec) {
      return std::unexpected("read locales directory: " + ec.message());
    }
    const auto name = entry.path().filename().string();
    if (name.starts_with('.')) {
      continue;
    }
    if (!entry.is_regular_file(ec) || !name.ends_with(".json")) {
      continue;
    }
    const auto tag = NormalizeLocale(std::string_view(name).substr(0, name.size() - 5));
    if (tag.empty()) {
      return std::unexpected("invalid locale filename: " + name);
    }

    std::ifstream file(entry.path(), std::ios::binary | std::ios::ate);
    const auto size = file.tellg();
    if (!file || size < 0 || static_cast<size_t>(size) > kMaxLocaleFileBytes || !file.seekg(0)) {
      return std::unexpected("cannot read locale file: " + name);
    }
    total_bytes += static_cast<size_t>(size);
    if (total_bytes > kMaxLocalesTotalBytes) {
      return std::unexpected("locales exceed total size limit");
    }
    std::string contents(static_cast<size_t>(size), '\0');
    if (size > 0 && !file.read(contents.data(), size)) {
      return std::unexpected("cannot read locale file: " + name);
    }
    auto parsed = ParseLocaleJson(contents);
    if (!parsed) {
      return std::unexpected(name + ": " + parsed.error());
    }
    Table table;
    table.reserve(parsed->size());
    for (auto& [k, v] : *parsed) {
      catalog.keys_.insert(k);
      table.emplace(std::move(k), std::move(v));
    }
    catalog.catalogs_.insert_or_assign(tag, std::move(table));
  }
  return catalog;
}

bool LocaleCatalog::HasKey(std::string_view key) const {
  return keys_.contains(StripHash(key));
}

const std::string* LocaleCatalog::LookupTemplate(std::string_view language,
                                                 std::string_view key) const {
  if (catalogs_.empty()) {
    return nullptr;
  }
  const auto normalized = NormalizeLocale(language);
  const auto lookup = [&](std::string_view tag) -> const std::string* {
    if (tag.empty()) {
      return nullptr;
    }
    const auto it = catalogs_.find(tag);
    if (it == catalogs_.end()) {
      return nullptr;
    }
    const auto found = it->second.find(key);
    return found == it->second.end() ? nullptr : &found->second;
  };

  if (const auto* exact = lookup(normalized)) {
    return exact;
  }
  if (const auto dash = normalized.find('-'); dash != std::string::npos) {
    if (const auto* base = lookup(std::string_view(normalized).substr(0, dash))) {
      return base;
    }
  }
  return lookup("en");
}

std::string LocaleCatalog::Resolve(std::string_view language, std::string_view key,
                                   const google::protobuf::Map<std::string, std::string>& variables,
                                   std::string_view fallback) const {
  const auto clean = StripHash(key);
  const auto* tmpl = LookupTemplate(language, clean);
  if (!tmpl) {
    return fallback.empty() ? std::string(key) : std::string(fallback);
  }
  return Interpolate(*tmpl, [&](std::string_view name) -> const std::string* {
    const auto it = variables.find(std::string(name));
    return it == variables.end() ? nullptr : &it->second;
  });
}

std::string LocaleCatalog::Resolve(std::string_view language, std::string_view key,
                                   const std::map<std::string, std::string>& variables,
                                   std::string_view fallback) const {
  const auto clean = StripHash(key);
  const auto* tmpl = LookupTemplate(language, clean);
  if (!tmpl) {
    return fallback.empty() ? std::string(key) : std::string(fallback);
  }
  return Interpolate(*tmpl, [&](std::string_view name) -> const std::string* {
    const auto it = variables.find(std::string(name));
    return it == variables.end() ? nullptr : &it->second;
  });
}

}  // namespace modlock::wasm
