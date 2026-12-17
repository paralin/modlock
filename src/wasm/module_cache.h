#pragma once

#include <cstdint>
#include <expected>
#include <filesystem>
#include <span>
#include <string>
#include <wasmtime.hh>

namespace modlock::wasm {

// ModuleCache keeps the modules one engine compiles as files in a directory,
// so a later process maps a module it compiled before rather than compiling
// it again. Compiling a large module takes seconds and gigabytes; mapping its
// entry takes one file open and leaves Wasmtime to page the code in as it
// runs, with no heap buffer the size of the module.
//
// An entry's name is the module's SHA-256, Wasmtime's version and a
// fingerprint of the engine's settings, so engines with different settings
// keep separate entries in one directory and a Wasmtime upgrade misses
// rather than loading code built for another version. Wasmtime also checks
// each entry against the engine as it maps it, so an entry that slipped past
// the name is rejected there.
//
// Every file in the directory is either an entry or a staged file a writer
// has not yet renamed into place, and each only saves a compile, so deleting
// any of them is safe. An entry is written whole to a staged file, flushed to
// the disk and renamed into place, and is never written again, only replaced
// or removed, so a process mapping it never sees it change. The directory
// keeps the kKeptEntries most recently used entries; Load marks an entry used
// by touching its modification time.
//
// Load is safe on any thread and across processes sharing the directory. Two
// processes that miss the same module both compile it, and the later rename
// wins.
class ModuleCache {
 public:
  // kKeptEntries bounds the entries the directory keeps; a host loads a few
  // interpreters, its mods and their step modules.
  static constexpr size_t kKeptEntries = 16;

  // Origin is where Load found a module.
  enum class Origin {
    // kMapped is an entry an earlier compile wrote.
    kMapped,
    // kCompiled is a compile in this call.
    kCompiled,
  };

  // Loaded is a module ready to instantiate and where Load found it.
  struct Loaded {
    wasmtime::Module module;
    Origin origin;
  };

  // ModuleCache keeps engine's modules in directory, which it creates on the
  // first write. An empty directory keeps nothing, and every Load compiles.
  // The constructor compiles an empty module to fingerprint the engine.
  ModuleCache(wasmtime::Engine engine, std::filesystem::path directory);

  // Load returns the module for bytes: mapped from its entry when the entry
  // exists and the engine accepts it, or else compiled and written as a new
  // entry. A cache that cannot be read or written costs only the compile,
  // and Load fails only when bytes do not compile.
  std::expected<Loaded, std::string> Load(std::span<const uint8_t> bytes);

  // DefaultDirectory is modlock/modules in the user's cache directory:
  // %LOCALAPPDATA% on Windows, ~/Library/Caches on macOS, and
  // $XDG_CACHE_HOME or ~/.cache elsewhere. It is empty when the environment
  // names none.
  static std::filesystem::path DefaultDirectory();

 private:
  // EntryPath returns where the entry for bytes lives, or an empty path when
  // the cache keeps nothing.
  std::filesystem::path EntryPath(std::span<const uint8_t> bytes) const;

  // engine_ compiles and maps every module of this cache.
  wasmtime::Engine engine_;
  // directory_ holds the entries; it is empty when the cache keeps nothing.
  std::filesystem::path directory_;
  // fingerprint_ names the engine's settings in entry names.
  std::string fingerprint_;
};

}  // namespace modlock::wasm
