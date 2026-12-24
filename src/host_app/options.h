#pragma once

#include <expected>
#include <filesystem>
#include <string_view>
#include <vector>

#include "modlock/net/listen_boot.h"
#include "src/wasm/manifest.pb.h"

namespace modlock::host_app {

// ExitCode is the status the program ends with.
using ExitCode = int;

// kFailed ends a run that failed, and kUsage one whose options are wrong.
inline constexpr ExitCode kFailed = 1;
inline constexpr ExitCode kUsage = 2;

// Options holds what the environment and the command line select.
struct Options {
  std::vector<std::filesystem::path> libraries;
  std::filesystem::path game_dir;
  std::string_view control;
  std::filesystem::path settings_file;
  std::filesystem::path files_directory;
  std::filesystem::path fixtures_file;
  std::filesystem::path dump_directory;
  std::filesystem::path game_data;
  net::LaunchConfig launch;
  wasm::Manifest::GameMode game_mode = wasm::Manifest::GAME_MODE_NORMAL;
  bool check_only = false;
  bool no_game = false;
  int plugin_argc = 0;
  const char* const* plugin_argv = nullptr;
};

// ParseOptions reads the environment, then the command line, whose text
// outlives the options. It fails with the exit code when an option is wrong or
// ends the program, as --help does, after printing why.
std::expected<Options, ExitCode> ParseOptions(int argc, char** argv);

}  // namespace modlock::host_app
