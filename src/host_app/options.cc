#include "host_app/options.h"

#include <algorithm>
#include <charconv>
#include <cstdint>
#include <cstdlib>
#include <iostream>
#include <iterator>
#include <optional>
#include <string>
#include <system_error>

#include "modlock/build.h"
#include "modlock/wasm_game_mode.h"

namespace modlock::host_app {
namespace {

void Help() {
  std::cout << "Modlock hosts Deadlock mods: sandboxed WebAssembly modules and native plugins.\n\n"
               "Usage: modlock-host --plugin PATH [options] [-- plugin arguments]\n"
               "       modlock-host --no-game --plugin PATH [options] [-- mod arguments]\n"
               "       modlock-host --dump DIRECTORY [options]\n\n"
               "  --plugin PATH       Load a built mod (a directory with mod.json or a .wasm\n"
               "                      file) or a plugin library; may be repeated\n"
               "  --game-dir PATH     Deadlock installation (or DEADLOCK_DIR)\n"
               "  --hostport PORT     Server UDP port (default 27067)\n"
               "  --map NAME          Startup map (default dl_midtown)\n"
               "  --game-mode MODE    Game mode, as mod.json's gameMode names it (default\n"
               "                      GAME_MODE_NORMAL)\n"
               "  --engine-args ARGS  Append engine command-line arguments\n"
               "  --settings PATH     Keep players' mod settings in the JSON file PATH\n"
               "  --files DIRECTORY   Keep the files mods write in DIRECTORY, one\n"
               "                      directory per mod\n"
               "  --fixtures PATH     Answer the services the Fixtures message in PATH names\n"
               "                      with its replies, or over --control where it\n"
               "                      forwards them\n"
               "  --game-data PATH    Read signatures and virtual slots from PATH instead\n"
               "                      of the game_signatures.txtpb beside the host\n"
               "  --control ADDRESS   Report to and take reloads from the controller at\n"
               "                      ADDRESS, a host and port\n"
               "  --dump DIRECTORY    Start the server, write its schemas, entity classes and\n"
               "                      console to DIRECTORY as JSON, and quit\n"
               "  --no-game           Run built mods without the game, on a 60 Hz frame clock\n"
               "                      with a stand-in player, until interrupted or the\n"
               "                      controller at --control disconnects\n"
               "  --check-plugin      Check library compatibility and lifecycle without a game\n"
               "  --version           Print the framework source revision\n"
               "  --help              Show this help\n";
}

// ParsePort reads value as a UDP port.
std::optional<uint16_t> ParsePort(std::string_view value) {
  uint16_t port = 0;
  const auto* end = value.data() + value.size();
  const auto parsed = std::from_chars(value.data(), end, port);
  if (parsed.ec != std::errc{} || parsed.ptr != end) {
    return std::nullopt;
  }
  return port;
}

// kMapCharacters lists the characters a map name may hold.
constexpr std::string_view kMapCharacters =
    "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_/-";

// ValueOption is an option that takes a value. set stores the value, or
// returns why it cannot.
struct ValueOption {
  std::string_view name;
  std::expected<void, std::string_view> (*set)(Options& options, std::string_view value);
};

// Store returns the setter of a member that takes any value.
template <auto Member>
constexpr auto Store =
    [](Options& options, std::string_view value) -> std::expected<void, std::string_view> {
  options.*Member = value;
  return {};
};

std::expected<void, std::string_view> AddPlugin(Options& options, std::string_view value) {
  options.libraries.emplace_back(value);
  return {};
}

std::expected<void, std::string_view> SetEngineArguments(Options& options, std::string_view value) {
  options.launch.engine_arguments = value;
  return {};
}

std::expected<void, std::string_view> SetMap(Options& options, std::string_view value) {
  if (value.empty() || value.find_first_not_of(kMapCharacters) != std::string_view::npos) {
    return std::unexpected("The map must be a Source 2 map name.");
  }
  options.launch.map = value;
  return {};
}

std::expected<void, std::string_view> SetGameMode(Options& options, std::string_view value) {
  const auto mode = wasm::ParseGameMode(value);
  if (!mode) {
    return std::unexpected("The game mode must be one mod.json's gameMode takes.");
  }
  options.game_mode = *mode;
  return {};
}

std::expected<void, std::string_view> SetHostPort(Options& options, std::string_view value) {
  const auto port = ParsePort(value);
  if (!port) {
    return std::unexpected("The host port must be an integer from 0 to 65535.");
  }
  options.launch.host_port = *port;
  return {};
}

constexpr ValueOption kValueOptions[] = {
    {"--plugin", AddPlugin},
    {"--game-dir", Store<&Options::game_dir>},
    {"--hostport", SetHostPort},
    {"--map", SetMap},
    {"--game-mode", SetGameMode},
    {"--engine-args", SetEngineArguments},
    {"--control", Store<&Options::control>},
    {"--settings", Store<&Options::settings_file>},
    {"--files", Store<&Options::files_directory>},
    {"--fixtures", Store<&Options::fixtures_file>},
    {"--dump", Store<&Options::dump_directory>},
    {"--game-data", Store<&Options::game_data>},
};

// ReadEnvironment stores what the environment selects, or returns why it
// cannot.
std::expected<void, std::string_view> ReadEnvironment(Options& options) {
  if (const char* directory = std::getenv("DEADLOCK_DIR")) {
    options.game_dir = directory;
  }
  if (const char* value = std::getenv("MODLOCK_HOST_PORT")) {
    const auto port = ParsePort(value);
    if (!port) {
      return std::unexpected("MODLOCK_HOST_PORT must be an integer from 0 to 65535.");
    }
    options.launch.host_port = *port;
  }
  return {};
}

// CheckOptions returns why options cannot run together, if they cannot.
std::expected<void, std::string_view> CheckOptions(const Options& options) {
  // A run without a game has none to check against or dump.
  if (options.no_game && (options.check_only || !options.dump_directory.empty())) {
    return std::unexpected("--no-game runs without --check-plugin and --dump.");
  }

  // A server launch needs a plugin or a dump, and a game.
  if (options.libraries.empty() && options.dump_directory.empty()) {
    return std::unexpected("Select a plugin with --plugin PATH. Use --help for usage.");
  }
  if (options.game_dir.empty() && !options.no_game && !options.check_only) {
    return std::unexpected("Set DEADLOCK_DIR or pass --game-dir with your Deadlock installation.");
  }
  return {};
}

// Refuse prints why the options are wrong and returns the exit code.
std::unexpected<ExitCode> Refuse(std::string_view why) {
  std::cerr << why << '\n';
  return std::unexpected(kUsage);
}

}  // namespace

std::expected<Options, ExitCode> ParseOptions(int argc, char** argv) {
  Options options;
  if (auto read = ReadEnvironment(options); !read) {
    return Refuse(read.error());
  }
  for (int index = 1; index < argc; ++index) {
    // Flags take no value.
    const std::string_view argument(argv[index]);
    if (argument == "--help") {
      Help();
      return std::unexpected(0);
    }
    if (argument == "--version") {
      std::cout << "Modlock " << MODLOCK_SOURCE_REVISION << '\n';
      return std::unexpected(0);
    }
    if (argument == "--check-plugin") {
      options.check_only = true;
      continue;
    }
    if (argument == "--no-game") {
      options.no_game = true;
      continue;
    }
    if (argument == "--") {
      options.plugin_argc = argc - index;
      options.plugin_argv = argv + index;
      break;
    }

    // Every other option takes one.
    const auto option = std::ranges::find(kValueOptions, argument, &ValueOption::name);
    if (option == std::end(kValueOptions)) {
      return Refuse("Unknown option: " + std::string(argument) + ". Use --help for usage.");
    }
    if (++index == argc) {
      return Refuse(std::string(argument) + " needs a value.");
    }
    if (auto set = option->set(options, argv[index]); !set) {
      return Refuse(set.error());
    }
  }
  if (auto checked = CheckOptions(options); !checked) {
    return Refuse(checked.error());
  }
  return options;
}

}  // namespace modlock::host_app
