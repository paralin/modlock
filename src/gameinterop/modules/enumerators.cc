#include <algorithm>
#include <cstring>
#include <limits>
#include <map>
#include <mutex>
#include <optional>
#include <vector>

#include "gameinterop/live_memory.h"
#include "modlock/gameinterop/game_symbols.h"

namespace modlock::gameinterop {
namespace {

// IsNameCharacter reports whether c can appear in a C++ identifier.
bool IsNameCharacter(char c) {
  return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_';
}

// NameAt returns the whole NUL-terminated identifier at offset at of text, or
// nothing when at is inside a longer string or the string is not one.
std::string_view NameAt(std::string_view text, size_t at) {
  if (at == 0 || at >= text.size() || text[at - 1] != '\0') {
    return {};
  }
  size_t end = at;
  while (end < text.size() && IsNameCharacter(text[end])) {
    ++end;
  }
  if (end == text.size() || text[end] != '\0') {
    return {};
  }
  return text.substr(at, end - at);
}

// EnumeratorIndex holds an image's enumerator records by name. It reads the
// image in one pass, so a lookup after that costs no search of the image.
class EnumeratorIndex {
 public:
  // The index views image's bytes, which must outlive it.
  explicit EnumeratorIndex(const ModuleImage& image);

  // Value returns the value in [0, limit) that every record of name holds.
  std::expected<uint32_t, std::string> Value(std::string_view name, int64_t limit) const;

 private:
  struct Record {
    // name views the image's bytes.
    std::string_view name;
    uint32_t value;
  };

  // records_ is sorted by name. Unrelated data that has a record's shape is
  // here too: it needs a pointer to a name and a small number after it.
  std::vector<Record> records_;
};

EnumeratorIndex::EnumeratorIndex(const ModuleImage& image) {
  // Read each aligned pair of a pointer into the image and a value.
  const auto bytes = image.image_bytes();
  const std::string_view text(reinterpret_cast<const char*>(bytes.data()), bytes.size());
  const uint64_t base = image.base();
  for (size_t at = 0; at + 2 * sizeof(uint64_t) <= bytes.size(); at += sizeof(uint64_t)) {
    // Most words do not point into the image. One below base wraps past its end.
    const uint64_t name_at = ReadAt<uint64_t>(bytes.data(), at) - base;
    if (name_at >= bytes.size()) {
      continue;
    }
    const auto value = ReadAt<uint64_t>(bytes.data(), at + sizeof(uint64_t));
    if (value > std::numeric_limits<uint32_t>::max()) {
      continue;
    }

    // Keep the pair when the pointer reaches a name.
    if (const auto name = NameAt(text, name_at); !name.empty()) {
      records_.push_back({name, static_cast<uint32_t>(value)});
    }
  }
  std::ranges::sort(records_, {}, &Record::name);
}

std::expected<uint32_t, std::string> EnumeratorIndex::Value(std::string_view name,
                                                            int64_t limit) const {
  // Every plausible record of the name must agree on one value.
  std::optional<uint32_t> value;
  for (const auto& record : std::ranges::equal_range(records_, name, {}, &Record::name)) {
    if (record.value >= limit) {
      continue;
    }
    if (value && *value != record.value) {
      return std::unexpected(std::string(name) + " has conflicting values");
    }
    value = record.value;
  }
  if (!value) {
    return std::unexpected(std::string(name) + " has no enumerator record in the game module");
  }
  return *value;
}

// LoadedEnumerators keeps the index of each loaded module for the life of the
// process, built by the first lookup in that module.
class LoadedEnumerators {
 public:
  // Of returns the index of the loaded module image, which is never removed.
  const EnumeratorIndex& Of(const ModuleImage& image) {
    const std::lock_guard lock(mu_);
    return indexes_.try_emplace(image.base(), image).first->second;
  }

 private:
  // mu_ guards indexes_, and is held while a module is indexed so a second
  // caller waits for that index instead of building its own.
  std::mutex mu_;
  // indexes_ holds each loaded module's index by its base.
  std::map<std::uintptr_t, EnumeratorIndex> indexes_;
};

// Loaded returns the process's indexes of loaded modules.
LoadedEnumerators& Loaded() {
  static LoadedEnumerators loaded;
  return loaded;
}

}  // namespace

void IndexEnumerators(const ModuleImage& image) {
  if (image.loaded()) {
    static_cast<void>(Loaded().Of(image));
  }
}

std::expected<uint32_t, std::string> EnumeratorValue(const ModuleImage& image,
                                                     std::string_view name, int64_t limit) {
  // A loaded module is indexed once; any other image, for this lookup.
  if (!image.loaded()) {
    return EnumeratorIndex(image).Value(name, limit);
  }
  return Loaded().Of(image).Value(name, limit);
}

}  // namespace modlock::gameinterop
