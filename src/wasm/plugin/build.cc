//go:build deps_only

#include "wasm/plugin/build.h"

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

// ReadContained reads the file a manifest names inside root. What names it in
// an error.
std::expected<std::vector<uint8_t>, std::string> ReadContained(const std::filesystem::path& root,
                                                               const std::string& file,
                                                               std::string_view what) {
  const auto path = ContainedPath(root, file, what);
  if (!path) {
    return std::unexpected(path.error());
  }
  return ReadFile(*path);
}

// ReadStep compiles the step module at the relative path name inside the
// build at path.
std::expected<step::StepModule, std::string> ReadStep(const std::filesystem::path& path,
                                                      const std::string& name) {
  const auto bytes = ReadContained(path, name, "step module");
  if (!bytes) {
    return std::unexpected(bytes.error());
  }
  return step::StepModule::Load(Steps(), *bytes);
}

// ReadBareModule reads a .wasm file, which is its own build.
std::expected<Build, std::string> ReadBareModule(const std::filesystem::path& path) {
  auto module = ReadFile(path);
  if (!module) {
    return std::unexpected(module.error());
  }
  if (!IsSlug(path.stem().string())) {
    return std::unexpected(path.string() + ": invalid slug");
  }
  return Build{.name = path.stem().string(), .path = path, .module = std::move(*module)};
}

// ReadManifest reads a mod.json and checks its slug. It tolerates fields a
// newer command line writes.
std::expected<wasm::Manifest, std::string> ReadManifest(const std::filesystem::path& path) {
  const auto text = ReadFile(path);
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
    return std::unexpected(path.string() + ": " + std::string(parsed.message()));
  }
  if (manifest.slug().empty()) {
    return std::unexpected(path.string() + ": no slug");
  }
  if (!IsSlug(manifest.slug())) {
    return std::unexpected(path.string() + ": invalid slug");
  }
  return manifest;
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

std::expected<Build, std::string> ReadBuild(const std::filesystem::path& path,
                                            const std::filesystem::path& interpreters) {
  if (!std::filesystem::is_directory(path)) {
    return ReadBareModule(path);
  }

  // Read the entry the manifest names and what its movement model needs.
  const auto manifest_path = path / "mod.json";
  auto manifest = ReadManifest(manifest_path);
  if (!manifest) {
    return std::unexpected(manifest.error());
  }
  auto entry = ReadContained(path, manifest->entry(), "entry");
  if (!entry) {
    return std::unexpected(entry.error());
  }
  Build build{.name = manifest->slug(), .path = path, .data = path / "data"};
  if (manifest->movement().model() == wasm::Movement::MODEL_QUAKEWORLD) {
    auto collision = ReadContained(path / "maps", manifest->map() + ".bsp", "map");
    if (!collision) {
      return std::unexpected(collision.error());
    }
    build.collision = std::move(*collision);
  }
  if (manifest->movement().model() == wasm::Movement::MODEL_STEP) {
    build.step = ReadStep(path, manifest->movement().step());
  }

  // A Wasm entry is the module; any other runs in the host's interpreter.
  if (manifest->runtime() == wasm::Manifest::RUNTIME_WASM) {
    build.module = std::move(*entry);
  } else {
    auto module = ReadInterpreter(manifest->runtime(), interpreters);
    if (!module) {
      return std::unexpected(manifest_path.string() + ": " + module.error());
    }
    build.module = std::move(*module);
    build.source = std::move(*entry);
  }
  build.manifest = std::move(*manifest);
  return build;
}

}  // namespace modlock::wasm
