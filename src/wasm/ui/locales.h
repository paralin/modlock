//go:build deps_only
#pragma once

#include <google/protobuf/map.h>

#include <expected>
#include <filesystem>
#include <map>
#include <string>
#include <string_view>
#include <unordered_map>
#include <unordered_set>

namespace modlock::wasm {

// NormalizeLocale converts a Steam language name (such as "spanish", "latam",
// or "japanese") or a loose BCP-47 tag (such as "pt_br" or "zh-hans") into a
// canonical BCP-47 tag. Returns an empty string when raw is invalid.
std::string NormalizeLocale(std::string_view raw);

// ParseLocaleJson decodes a flat UTF-8 JSON object mapping translation keys to
// string templates.
std::expected<std::unordered_map<std::string, std::string>, std::string> ParseLocaleJson(
    std::string_view json);

// LocaleCatalog holds a mod's immutable locales/*.json tables loaded once at
// mod startup. When a mod ships no locales/ directory, Empty() is true and all
// lookups short-circuit without allocations.
class LocaleCatalog {
 public:
  LocaleCatalog() = default;

  // Load reads mod_dir/locales/*.json when present. A missing locales/
  // directory returns an empty catalog without error.
  static std::expected<LocaleCatalog, std::string> Load(const std::filesystem::path& mod_dir);

  // Empty reports whether this mod ships no locale catalogs.
  bool Empty() const { return catalogs_.empty(); }

  // HasKey reports whether any loaded locale defines key (with or without a
  // leading '#').
  bool HasKey(std::string_view key) const;

  // Resolve looks up key (with or without a leading '#') using the fallback
  // chain exact -> base -> en -> fallback (or key when fallback is empty), and
  // interpolates {name} and {s:name} placeholders from variables.
  std::string Resolve(std::string_view language, std::string_view key,
                      const google::protobuf::Map<std::string, std::string>& variables,
                      std::string_view fallback = "") const;

  std::string Resolve(std::string_view language, std::string_view key,
                      const std::map<std::string, std::string>& variables,
                      std::string_view fallback = "") const;

 private:
  // LookupTemplate finds the raw template string for key in language, its base
  // subtag, or "en", returning nullptr if absent.
  const std::string* LookupTemplate(std::string_view language, std::string_view key) const;

  // ResolveWith is Resolve for either kind of map.
  template <typename Variables>
  std::string ResolveWith(std::string_view language, std::string_view key,
                          const Variables& variables, std::string_view fallback) const;

  struct StringHash {
    using is_transparent = void;

    size_t operator()(std::string_view sv) const noexcept {
      return std::hash<std::string_view>{}(sv);
    }
  };

  using Table = std::unordered_map<std::string, std::string, StringHash, std::equal_to<>>;
  std::unordered_map<std::string, Table, StringHash, std::equal_to<>> catalogs_;
  std::unordered_set<std::string, StringHash, std::equal_to<>> keys_;
};

}  // namespace modlock::wasm
