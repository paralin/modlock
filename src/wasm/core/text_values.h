#pragma once

#include <cstddef>
#include <expected>
#include <functional>
#include <map>
#include <string>
#include <string_view>
#include <unordered_set>
#include <utility>

#include "src/wasm/manifest.pb.h"

namespace modlock::wasm {

// kAddonToken stands for the mod's content addon in a text value or path.
inline constexpr std::string_view kAddonToken = "{addon}";

// ContentAddon returns the content addon a manifest mounts: its own
// content_addon, or slug-version when it names none.
inline std::string ContentAddon(const Manifest& manifest) {
  return manifest.content_addon().empty() ? manifest.slug() + "-" + manifest.version()
                                          : manifest.content_addon();
}

// WithAddon returns text with each {addon} replaced by addon, or text as it is
// when addon is empty.
inline std::string WithAddon(std::string text, std::string_view addon) {
  if (addon.empty()) {
    return text;
  }
  for (auto at = text.find(kAddonToken); at != std::string::npos;
       at = text.find(kAddonToken, at + addon.size())) {
    text.replace(at, kAddonToken.size(), addon);
  }
  return text;
}

// kMaxInternedText is the most bytes one interned text holds.
inline constexpr size_t kMaxInternedText = 4096;

// kMaxInternedTotal is the most memory the texts one mod interns take
// together, counting kInternedOverhead for each besides its characters.
inline constexpr size_t kMaxInternedTotal = size_t{16} << 20;
inline constexpr size_t kInternedOverhead = 64;

// Interned returns a copy of text, with addon in place of each {addon}, that
// lives for the life of the process and ends in a zero, one copy per distinct
// text. A field the game never frees, such as a symbol or a borrowed buffer
// string, may point to it past the mod that wrote it, so a copy is never
// freed. The new texts of mod, a slug, count against kMaxInternedTotal across
// its restarts. It fails for a text that is too long or that passes the total,
// and every text kept before still works. It takes the same time however many
// texts are kept. It is not thread safe; callers use it on the engine thread.
inline std::expected<std::string_view, std::string> Interned(std::string_view text,
                                                             std::string_view mod,
                                                             std::string_view addon = {}) {
  // Refuse a long text before copying it, and again once the addon is in it.
  const auto too_long = [] {
    return std::unexpected("the text is longer than " + std::to_string(kMaxInternedText) +
                           " bytes");
  };
  if (text.size() > kMaxInternedText) {
    return too_long();
  }
  std::string expanded = WithAddon(std::string(text), addon);
  if (expanded.size() > kMaxInternedText) {
    return too_long();
  }

  // Share a text any mod interned before.
  static auto* texts = new std::unordered_set<std::string>();
  if (const auto found = texts->find(expanded); found != texts->end()) {
    return *found;
  }

  // Count a new one against the mod's total, and keep it.
  static auto* totals = new std::map<std::string, size_t, std::less<>>();
  auto total = totals->find(mod);
  if (total == totals->end()) {
    total = totals->emplace(mod, 0).first;
  }
  const size_t size = expanded.size() + kInternedOverhead;
  if (total->second + size > kMaxInternedTotal) {
    return std::unexpected("the mod wrote " + std::to_string(kMaxInternedTotal >> 20) +
                           " MiB of different texts, the most the server keeps for it");
  }
  total->second += size;
  return *texts->insert(std::move(expanded)).first;
}

}  // namespace modlock::wasm
