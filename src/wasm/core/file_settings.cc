#include <google/protobuf/json/json.h>

#include <fstream>
#include <iostream>
#include <optional>
#include <string>
#include <system_error>
#include <utility>

#include "modlock/wasm_settings.h"

namespace modlock {
namespace {

// ReadWhole returns the text of the file at path, or nothing when it cannot
// be opened or read.
std::optional<std::string> ReadWhole(const std::filesystem::path& path) {
  std::ifstream file(path, std::ios::binary);
  std::string text;
  char buffer[4096];
  while (file.read(buffer, sizeof(buffer)) || file.gcount() > 0) {
    text.append(buffer, static_cast<size_t>(file.gcount()));
  }
  return file.is_open() && !file.bad() ? std::optional(std::move(text)) : std::nullopt;
}

// SetAside renames the file at path to path.unreadable, or to the first of
// path.unreadable.2, path.unreadable.3 and so on that is free, since an
// earlier one may hold the only good copy. It returns the new name, or sets
// error.
std::filesystem::path SetAside(const std::filesystem::path& path, std::error_code& error) {
  auto aside = path;
  aside += ".unreadable";
  for (int number = 2;; ++number) {
    // Take the first name that nothing has.
    const auto status = std::filesystem::symlink_status(aside, error);
    if (status.type() == std::filesystem::file_type::not_found) {
      std::filesystem::rename(path, aside, error);
      return aside;
    }
    if (error) {
      return {};
    }
    aside = path;
    aside += ".unreadable." + std::to_string(number);
  }
}

}  // namespace

FileSettings::FileSettings(std::filesystem::path path) : path_(std::move(path)) {
  // Start empty without a file.
  std::error_code error;
  if (path_.empty() ||
      std::filesystem::status(path_, error).type() == std::filesystem::file_type::not_found) {
    return;
  }

  // Leave alone a file that cannot be read, since another program may only be
  // holding it, and keep this run's values in memory.
  const auto text = ReadWhole(path_);
  if (!text) {
    std::cerr << "settings: cannot read " << path_.string()
              << "; leaving it alone and keeping new settings in memory only\n";
    path_.clear();
    return;
  }

  // Read its settings.
  google::protobuf::json::ParseOptions options;
  options.ignore_unknown_fields = true;
  const auto parsed = google::protobuf::json::JsonStringToMessage(*text, &stored_, options);
  if (parsed.ok()) {
    return;
  }
  stored_.Clear();

  // Move aside a file that does not decode, so the first save does not
  // replace the only copy of the players' settings. One that cannot move stays,
  // and this run's values stay in memory.
  const auto aside = SetAside(path_, error);
  std::cerr << "settings: " << path_.string() << " does not decode: " << parsed.message();
  if (error) {
    std::cerr << "; cannot move it (" << error.message()
              << "), so keeping new settings in memory only\n";
    path_.clear();
  } else {
    std::cerr << "; moved it to " << aside.string() << " and starting without it\n";
  }
}

std::optional<std::string> FileSettings::Value(std::string_view mod, uint64_t steam_id,
                                               std::string_view key) {
  for (const auto& stored : stored_.values()) {
    if (stored.mod() == mod && stored.steam_id() == steam_id && stored.key() == key) {
      return stored.value();
    }
  }
  return std::nullopt;
}

void FileSettings::Store(std::string_view mod, uint64_t steam_id, std::string_view key,
                         std::string_view value) {
  // Replace the player's earlier value, or add the first.
  wasm::settings::StoredSetting* found = nullptr;
  for (auto& stored : *stored_.mutable_values()) {
    if (stored.mod() == mod && stored.steam_id() == steam_id && stored.key() == key) {
      found = &stored;
      break;
    }
  }
  if (!found) {
    found = stored_.add_values();
    found->set_mod(mod);
    found->set_steam_id(steam_id);
    found->set_key(key);
  }
  found->set_value(value);

  // Rewrite the file whole through a staged copy.
  if (path_.empty()) {
    return;
  }
  std::string text;
  google::protobuf::json::PrintOptions options;
  options.add_whitespace = true;
  if (auto printed = google::protobuf::json::MessageToJsonString(stored_, &text, options);
      !printed.ok()) {
    std::cerr << "settings: " << printed.message() << '\n';
    return;
  }

  // Stage the text. The close flushes it, so only then is a full disk known.
  std::error_code error;
  std::filesystem::create_directories(path_.parent_path(), error);
  auto staged = path_;
  staged += ".tmp";
  std::ofstream file(staged, std::ios::binary | std::ios::trunc);
  file << text;
  file.close();
  if (!file) {
    std::cerr << "settings: cannot write " << staged.string() << "; keeping the previous file\n";
    std::filesystem::remove(staged, error);
    return;
  }

  // Rename it over the file, or leave the file as it was.
  std::filesystem::rename(staged, path_, error);
  if (error) {
    std::cerr << "settings: cannot write " << path_.string() << ": " << error.message() << '\n';
    std::filesystem::remove(staged, error);
  }
}

}  // namespace modlock
