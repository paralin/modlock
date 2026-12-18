//go:build deps_only

#include "wasm/build.h"

#include <google/protobuf/json/json.h>

#include <algorithm>
#include <fstream>
#include <iterator>
#include <utility>

namespace modlock::wasm {

namespace {

// ReadFile returns the bytes of path.
std::expected<std::vector<uint8_t>, std::string> ReadFile(const std::filesystem::path& path) {
  std::ifstream file(path, std::ios::binary);
  if (!file) {
    return std::unexpected("cannot read " + path.string());
  }
  return std::vector<uint8_t>(std::istreambuf_iterator<char>(file),
                              std::istreambuf_iterator<char>());
}

// InterpreterFile names the interpreter module that runs an interpreted
// runtime, or is empty for a compiled one.
std::string_view InterpreterFile(wasm::Manifest::Runtime runtime) {
  switch (runtime) {
    case wasm::Manifest::RUNTIME_QUICKJS:
      return "quickjs.wasm";
    case wasm::Manifest::RUNTIME_LUAU:
      return "luau.wasm";
    case wasm::Manifest::RUNTIME_PYTHON:
      return "python.wasm";
    default:
      return {};
  }
}

// IsSlug reports whether name is a slug, as check.Slug holds one.
bool IsSlug(std::string_view name) {
  return !name.empty() && !name.starts_with('-') && !name.ends_with('-') && !name.contains("--") &&
         std::ranges::all_of(name, [](char c) {
           return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-';
         });
}

// Steps returns the process's step engine. Its traps reach Wasmtime through
// signals, as the mod runtime's do, since an engine without signal handlers
// would leave the runtime's traps uncaught.
const step::StepEngine& Steps() {
  static const step::StepEngine engine(step::Traps::kSignals);
  return engine;
}

// ContainedPath resolves relative inside root, rejecting empty names, root
// prefixes (including Windows drive-relative and root-relative paths), ".."
// segments, and symlink escapes outside root.
std::expected<std::filesystem::path, std::string> ContainedPath(const std::filesystem::path& root,
                                                                std::string_view name,
                                                                std::string_view label) {
  if (name.empty()) {
    return std::unexpected("the manifest names no " + std::string(label));
  }
  const std::filesystem::path relative(name);
  if (relative.is_absolute() || relative.has_root_name() || relative.has_root_directory() ||
      std::ranges::find(relative, std::filesystem::path("..")) != relative.end()) {
    return std::unexpected("the " + std::string(label) + " " + std::string(name) +
                           " lies outside the build");
  }
  std::error_code ec;
  const auto base = std::filesystem::weakly_canonical(root, ec);
  if (ec) {
    return std::unexpected("cannot resolve build root: " + ec.message());
  }
  const auto target = std::filesystem::weakly_canonical(base / relative, ec);
  if (ec) {
    return std::unexpected("cannot resolve " + std::string(label) + ": " + ec.message());
  }
  const auto [base_it, target_it] =
      std::mismatch(base.begin(), base.end(), target.begin(), target.end());
  if (base_it != base.end() || target_it == target.end()) {
    return std::unexpected("the " + std::string(label) + " " + std::string(name) +
                           " lies outside the build");
  }
  return target;
}

// ReadStep compiles the step module at the relative path name inside the
// build at path.
std::expected<step::StepModule, std::string> ReadStep(const std::filesystem::path& path,
                                                      const std::string& name) {
  auto target = ContainedPath(path, name, "step module");
  if (!target) {
    return std::unexpected(target.error());
  }
  auto bytes = ReadFile(*target);
  if (!bytes) {
    return std::unexpected(bytes.error());
  }
  return step::StepModule::Load(Steps(), *bytes);
}

}  // namespace

std::expected<std::vector<uint8_t>, std::string> ReadInterpreter(
    wasm::Manifest::Runtime runtime, const std::filesystem::path& interpreters) {
  const auto interpreter = InterpreterFile(runtime);
  if (interpreter.empty()) {
    return std::unexpected("this host does not know the runtime");
  }
  return ReadFile(interpreters / interpreter);
}

// ReadBuild reads a built mod directory through its mod.json, or a bare
// .wasm file. An interpreted mod's module comes from interpreters.
std::expected<Build, std::string> ReadBuild(const std::filesystem::path& path,
                                            const std::filesystem::path& interpreters) {
  // A bare module is its own build.
  if (!std::filesystem::is_directory(path)) {
    auto module = ReadFile(path);
    if (!module) {
      return std::unexpected(module.error());
    }
    if (!IsSlug(path.stem().string())) {
      return std::unexpected(path.string() + ": invalid slug");
    }
    return Build{.name = path.stem().string(), .path = path, .module = std::move(*module)};
  }

  // Parse the manifest, tolerating fields a newer command line writes.
  const auto manifest_path = path / "mod.json";
  auto text = ReadFile(manifest_path);
  if (!text) {
    return std::unexpected(text.error());
  }
  wasm::Manifest manifest;
  google::protobuf::json::ParseOptions options;
  options.ignore_unknown_fields = true;
  const auto parsed = google::protobuf::json::JsonStringToMessage(
      std::string_view(reinterpret_cast<const char*>(text->data()), text->size()), &manifest,
      options);
  if (!parsed.ok()) {
    return std::unexpected(manifest_path.string() + ": " + std::string(parsed.message()));
  }

  // Read the entry the manifest names, the interpreter that runs it and the
  // collision its movement model needs.
  if (manifest.slug().empty()) {
    return std::unexpected(manifest_path.string() + ": no slug");
  }
  if (!IsSlug(manifest.slug())) {
    return std::unexpected(manifest_path.string() + ": invalid slug");
  }
  auto entry_path = ContainedPath(path, manifest.entry(), "entry");
  if (!entry_path) {
    return std::unexpected(entry_path.error());
  }
  auto entry = ReadFile(*entry_path);
  if (!entry) {
    return std::unexpected(entry.error());
  }
  Build build{.name = manifest.slug(), .path = path, .data = path / "data"};
  if (manifest.movement().model() == wasm::Movement::MODEL_QUAKEWORLD) {
    auto map_path = ContainedPath(path / "maps", manifest.map() + ".bsp", "map");
    if (!map_path) {
      return std::unexpected(map_path.error());
    }
    auto collision = ReadFile(*map_path);
    if (!collision) {
      return std::unexpected(collision.error());
    }
    build.collision = std::move(*collision);
  }
  if (manifest.movement().model() == wasm::Movement::MODEL_STEP) {
    build.step = ReadStep(path, manifest.movement().step());
  }
  if (manifest.runtime() == wasm::Manifest::RUNTIME_WASM) {
    build.module = std::move(*entry);
  } else {
    // Other runtimes run their source in the host's interpreter.
    auto module = ReadInterpreter(manifest.runtime(), interpreters);
    if (!module) {
      return std::unexpected(manifest_path.string() + ": " + module.error());
    }
    build.module = std::move(*module);
    build.source = std::move(*entry);
  }
  build.manifest = std::move(manifest);
  return build;
}

}  // namespace modlock::wasm
