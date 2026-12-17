//go:build deps_only

#include "wasm/module_cache.h"

#include <wasmtime.h>

#include <algorithm>
#include <array>
#include <chrono>
#include <cstdlib>
#include <format>
#include <iostream>
#include <random>
#include <string_view>
#include <system_error>
#include <utility>
#include <vector>

#if defined(_WIN32)
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#else
#include <fcntl.h>
#include <unistd.h>

#include <cerrno>
#endif

#include "modlock/step/step_module.h"

namespace modlock::wasm {
namespace {

namespace fs = std::filesystem;

// kEntryExtension ends the name of every entry.
constexpr std::string_view kEntryExtension = ".cwasm";

// kStagedExtension ends the name of a file a writer has not yet renamed
// into place.
constexpr std::string_view kStagedExtension = ".tmp";

// kStaleStaged is the age past which a staged file belongs to a writer that
// stopped, since a write takes well under a minute.
constexpr std::chrono::hours kStaleStaged{1};

// kEmptyModule is the smallest valid module, which the constructor compiles
// to fingerprint the engine.
constexpr std::array<uint8_t, 8> kEmptyModule = {0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00};

// Hex spells bytes in lowercase hexadecimal.
std::string Hex(std::span<const uint8_t> bytes) {
  // Spell each byte as two digits.
  constexpr std::string_view kDigits = "0123456789abcdef";
  std::string text;
  text.reserve(bytes.size() * 2);
  for (const uint8_t byte : bytes) {
    text.push_back(kDigits[byte >> 4]);
    text.push_back(kDigits[byte & 0xf]);
  }
  return text;
}

// Utf8 spells path in UTF-8, as Wasmtime's C API reads file names.
std::string Utf8(const fs::path& path) {
  const auto text = path.u8string();
  return {reinterpret_cast<const char*>(text.data()), text.size()};
}

// Image returns the compiled image of module, the bytes Wasmtime would
// serialize, as a view into the module's own mapping.
std::span<const uint8_t> Image(const wasmtime::Module& module) {
  // Ask Wasmtime where the image lies.
  void* start = nullptr;
  void* end = nullptr;
  wasmtime_module_image_range(module.capi(), &start, &end);
  const auto* first = static_cast<const uint8_t*>(start);
  return {first, static_cast<size_t>(static_cast<const uint8_t*>(end) - first)};
}

// Fingerprint names engine's settings: the start of the SHA-256 of an empty
// module's image, whose engine section records Wasmtime's version, target,
// compiler flags and memory settings, the same record Wasmtime checks when
// it maps an entry. It is empty when the engine cannot compile.
std::string Fingerprint(wasmtime::Engine& engine) {
  auto compiled = wasmtime::Module::compile(
      engine,
      wasmtime::Span<uint8_t>(const_cast<uint8_t*>(kEmptyModule.data()), kEmptyModule.size()));
  if (!compiled) {
    return {};
  }
  const auto digest = step::DigestOf(Image(compiled.ok_ref()));
  return Hex(std::span(digest).first(8));
}

// StagedPath returns a name beside entry no other writer picks.
fs::path StagedPath(const fs::path& entry) {
  std::random_device random;
  auto staged = entry;
  staged += std::format(".{:08x}{:08x}{}", random(), random(), kStagedExtension);
  return staged;
}

#if defined(_WIN32)

// WriteNew writes bytes to a new file at path and flushes it to the disk. It
// fails when path exists.
std::expected<void, std::string> WriteNew(const fs::path& path, std::span<const uint8_t> bytes) {
  // Create the file, refusing one that exists.
  HANDLE file = CreateFileW(path.c_str(), GENERIC_WRITE, 0, nullptr, CREATE_NEW,
                            FILE_ATTRIBUTE_NORMAL, nullptr);
  if (file == INVALID_HANDLE_VALUE) {
    return std::unexpected(std::system_category().message(static_cast<int>(GetLastError())));
  }

  // Write in chunks WriteFile can count, then flush.
  DWORD error = 0;
  size_t written = 0;
  while (written < bytes.size()) {
    const auto chunk = static_cast<DWORD>(std::min<size_t>(bytes.size() - written, 1u << 30));
    DWORD count = 0;
    if (!WriteFile(file, bytes.data() + written, chunk, &count, nullptr)) {
      error = GetLastError();
      break;
    }
    written += count;
  }
  if (error == 0 && !FlushFileBuffers(file)) {
    error = GetLastError();
  }
  CloseHandle(file);
  if (error != 0) {
    return std::unexpected(std::system_category().message(static_cast<int>(error)));
  }
  return {};
}

#else

// WriteNew writes bytes to a new file at path and flushes it to the disk. It
// fails when path exists.
std::expected<void, std::string> WriteNew(const fs::path& path, std::span<const uint8_t> bytes) {
  // Create the file, refusing one that exists.
  const int file = ::open(path.c_str(), O_WRONLY | O_CREAT | O_EXCL | O_CLOEXEC, 0644);
  if (file < 0) {
    return std::unexpected(std::system_category().message(errno));
  }

  // Write until every byte is out, then flush.
  int error = 0;
  size_t written = 0;
  while (written < bytes.size()) {
    const auto count = ::write(file, bytes.data() + written, bytes.size() - written);
    if (count < 0 && errno != EINTR) {
      error = errno;
      break;
    }
    written += count < 0 ? 0 : static_cast<size_t>(count);
  }
  if (error == 0 && ::fsync(file) != 0) {
    error = errno;
  }
  ::close(file);
  if (error != 0) {
    return std::unexpected(std::system_category().message(error));
  }
  return {};
}

#endif

// Publish writes module's image as the entry at path: whole to a staged
// file, then renamed into place. A failure leaves no staged file behind.
std::expected<void, std::string> Publish(const wasmtime::Module& module, const fs::path& path) {
  // Write the whole image to a staged file.
  std::error_code error;
  fs::create_directories(path.parent_path(), error);
  const auto staged = StagedPath(path);
  if (auto written = WriteNew(staged, Image(module)); !written) {
    fs::remove(staged, error);
    return written;
  }

  // Rename it into place, replacing an entry that did not load.
  fs::rename(staged, path, error);
  if (error) {
    fs::remove(staged, error);
    return std::unexpected(error.message());
  }
  return {};
}

// Evict removes the entries beyond the kKeptEntries most recently used and
// the staged files older than kStaleStaged from directory, keeping kept.
// Every file it removes only saves a compile, and a removal that fails, as
// for a file another process has mapped on Windows, is left for the next.
void Evict(const fs::path& directory, const fs::path& kept) {
  // List the entries by last use, and remove stale staged files.
  std::error_code error;
  std::vector<std::pair<fs::file_time_type, fs::path>> entries;
  const auto stale = fs::file_time_type::clock::now() - kStaleStaged;
  fs::directory_iterator file(directory, error);
  for (; !error && file != fs::directory_iterator(); file.increment(error)) {
    // Collect an entry, or remove a staged file its writer abandoned.
    std::error_code unread;
    const auto used = file->last_write_time(unread);
    const auto extension = file->path().extension();
    if (extension == kEntryExtension && file->path() != kept) {
      entries.emplace_back(used, file->path());
    }
    if (extension == kStagedExtension && used < stale) {
      fs::remove(file->path(), unread);
    }
  }

  // Remove the least recently used beyond the bound, counting kept.
  if (entries.size() < ModuleCache::kKeptEntries) {
    return;
  }
  std::ranges::sort(entries, std::greater{}, &std::pair<fs::file_time_type, fs::path>::first);
  for (size_t i = ModuleCache::kKeptEntries - 1; i < entries.size(); ++i) {
    fs::remove(entries[i].second, error);
  }
}

// Map returns the module in the entry at path, or why it does not load.
// Mapping marks the entry used.
std::expected<wasmtime::Module, std::string> Map(wasmtime::Engine& engine, const fs::path& path) {
  // Mark the entry used, then map it.
  std::error_code error;
  fs::last_write_time(path, fs::file_time_type::clock::now(), error);
  auto mapped = wasmtime::Module::deserialize_file(engine, Utf8(path));
  if (!mapped) {
    return std::unexpected(mapped.err().message());
  }
  return std::move(mapped.ok_ref());
}

#if defined(_WIN32)

// UserCacheDirectory returns %LOCALAPPDATA%, where Windows keeps a user's
// caches, or an empty path when the environment names none.
fs::path UserCacheDirectory() {
  const wchar_t* local = _wgetenv(L"LOCALAPPDATA");
  if (!local || !*local) {
    return {};
  }
  return local;
}

#elif defined(__APPLE__)

// UserCacheDirectory returns ~/Library/Caches, where macOS keeps a user's
// caches, or an empty path without a home directory.
fs::path UserCacheDirectory() {
  const char* home = std::getenv("HOME");
  if (!home || !*home) {
    return {};
  }
  return fs::path(home) / "Library" / "Caches";
}

#else

// UserCacheDirectory returns an absolute $XDG_CACHE_HOME, or else
// ~/.cache, as Go's os.UserCacheDir does, or an empty path when the
// environment names neither.
fs::path UserCacheDirectory() {
  // Prefer the directory XDG names.
  const char* xdg = std::getenv("XDG_CACHE_HOME");
  if (xdg && *xdg == '/') {
    return xdg;
  }

  // Fall back to the home directory's.
  const char* home = std::getenv("HOME");
  if (!home || !*home) {
    return {};
  }
  return fs::path(home) / ".cache";
}

#endif

}  // namespace

ModuleCache::ModuleCache(wasmtime::Engine engine, fs::path directory)
    : engine_(std::move(engine)), directory_(std::move(directory)) {
  // Keep nothing for an engine that cannot be fingerprinted.
  if (!directory_.empty()) {
    fingerprint_ = Fingerprint(engine_);
  }
  if (fingerprint_.empty()) {
    directory_.clear();
  }
}

std::expected<ModuleCache::Loaded, std::string> ModuleCache::Load(std::span<const uint8_t> bytes) {
  // Map the module an earlier compile kept, unless its entry is missing or
  // the engine rejects it.
  const auto entry = EntryPath(bytes);
  std::error_code error;
  if (!entry.empty() && fs::exists(entry, error)) {
    auto mapped = Map(engine_, entry);
    if (mapped) {
      return Loaded{.module = std::move(*mapped), .origin = Origin::kMapped};
    }
    std::cerr << "compiled modules: " << Utf8(entry) << " does not load (" << mapped.error()
              << "); compiling it again\n";
  }

  // Compile the module.
  std::cerr << "compiled modules: compiling a " << bytes.size() << "-byte module\n";
  auto compiled = wasmtime::Module::compile(
      engine_, wasmtime::Span<uint8_t>(const_cast<uint8_t*>(bytes.data()), bytes.size()));
  if (!compiled) {
    return std::unexpected(compiled.err().message());
  }

  // Keep it for the next process, and bound the directory.
  if (!entry.empty()) {
    if (auto published = Publish(compiled.ok_ref(), entry); !published) {
      std::cerr << "compiled modules: cannot write " << Utf8(entry) << ": " << published.error()
                << '\n';
    }
    Evict(directory_, entry);
  }
  return Loaded{.module = std::move(compiled.ok_ref()), .origin = Origin::kCompiled};
}

fs::path ModuleCache::DefaultDirectory() {
  const auto base = UserCacheDirectory();
  if (base.empty()) {
    return {};
  }
  return base / "modlock" / "modules";
}

fs::path ModuleCache::EntryPath(std::span<const uint8_t> bytes) const {
  if (directory_.empty()) {
    return {};
  }
  const auto digest = step::DigestOf(bytes);
  return directory_ /
         (Hex(digest) + "-" + WASMTIME_VERSION + "-" + fingerprint_ + std::string(kEntryExtension));
}

}  // namespace modlock::wasm
