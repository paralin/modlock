#pragma once

#include <cstdint>
#include <expected>
#include <filesystem>
#include <optional>
#include <string>
#include <vector>

#include "modlock/step/step_module.h"
#include "src/wasm/manifest.pb.h"
#include "wasm/instance.h"

namespace modlock::wasm {

// Build is one built mod read from disk.
struct Build {
  // name identifies the mod among the host's plugins.
  std::string name;
  // path is where the build was read from: its directory or .wasm file.
  std::filesystem::path path;
  // module holds the WebAssembly bytes to run.
  std::vector<uint8_t> module;
  // source holds an interpreted mod's entry, which module evaluates at start.
  std::vector<uint8_t> source;
  // manifest is the mod's mod.json; a bare .wasm file has an empty one.
  wasm::Manifest manifest;
  // collision holds the map's Quake collision when the manifest's movement
  // model needs it.
  std::vector<uint8_t> collision;
  // step is the compiled step module the manifest's MODEL_STEP movement
  // names, or why it cannot run, which leaves the mod itself running.
  std::optional<std::expected<step::StepModule, std::string>> step;
  // data is the build's data/ directory, the files the mod ships, or empty
  // for a bare .wasm file.
  std::filesystem::path data;
};

// ReadBuild reads a built mod directory through its mod.json, or a bare
// .wasm file. An interpreted mod's module comes from interpreters.
std::expected<Build, std::string> ReadBuild(const std::filesystem::path& path,
                                            const std::filesystem::path& interpreters);

// ReadInterpreter reads the module from interpreters that runs source of
// runtime, or fails for a compiled runtime or one the host does not know.
std::expected<std::vector<uint8_t>, std::string> ReadInterpreter(
    wasm::Manifest::Runtime runtime, const std::filesystem::path& interpreters);

}  // namespace modlock::wasm
