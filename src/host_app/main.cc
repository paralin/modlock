#include <charconv>
#include <chrono>
#include <csignal>
#include <cstdlib>
#include <expected>
#include <filesystem>
#include <fstream>
#include <initializer_list>
#include <iostream>
#include <iterator>
#include <map>
#include <memory>
#include <optional>
#include <string>
#include <string_view>
#include <vector>

#include "host_app/control_link.h"
#include "host_app/fixtures.h"
#include "host_app/game_dump.h"
#include "host_app/score_connections.h"
#include "modlock/build.h"
#include "modlock/engine_host.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/engine_server.h"
#include "modlock/gameinterop/game_symbols.h"
#include "modlock/host.h"
#include "modlock/host_app/stdio_guard.h"
#include "modlock/plugin_library.h"
#include "modlock/wasm_game_mode.h"
#include "modlock/wasm_host.h"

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

std::optional<uint16_t> Port(std::string_view value) {
  unsigned port = 0;
  const auto parsed = std::from_chars(value.data(), value.data() + value.size(), port);
  if (parsed.ec != std::errc{} || parsed.ptr != value.data() + value.size() || port > 65535) {
    return std::nullopt;
  }
  return static_cast<uint16_t>(port);
}

// LoadSignatures reads the first readable game data file of paths and logs how
// many entries it loaded and every entry it skips, so a broken entry disables
// only the features that resolve it. With none readable, the built-in game data
// stays.
void LoadSignatures(std::initializer_list<std::filesystem::path> paths) {
  // Load the first readable game data file and report what it skipped.
  std::expected<modlock::gameinterop::GameSignatureLoad, std::string> load =
      std::unexpected("no game data file");
  for (const auto& path : paths) {
    if (path.empty()) {
      continue;
    }
    load = modlock::gameinterop::LoadGameSignatures(path);
    if (load) {
      break;
    }
    std::cerr << "[modlock] " << load.error() << '\n';
  }
  if (!load) {
    std::cerr << "[modlock] using the built-in game data\n";
    return;
  }
  std::cerr << "[modlock] game data: " << load->loaded << " signatures and " << load->slots
            << " virtual slots loaded, " << load->skipped.size() << " skipped\n";
  for (const auto& skipped : load->skipped) {
    std::cerr << "[modlock] game data entry skipped: " << skipped << '\n';
  }
}

// FailureRecorder keeps the first error of a mod that stopped, which fails
// a check: a mod stops itself without stopping the host.
class FailureRecorder final : public modlock::WasmHostObserver {
 public:
  std::string error;

  void Started(std::string_view, const std::filesystem::path&, bool) override {}

  void Logged(std::string_view, std::string_view) override {}

  void Failed(std::string_view mod, std::string_view why) override {
    if (error.empty()) {
      error = std::string(mod) + ": " + std::string(why);
    }
  }

  void Ui(std::string_view, int32_t, const modlock::wasm::ui::Change&) override {}
};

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
  modlock::net::LaunchConfig launch;
  modlock::wasm::Manifest::GameMode game_mode = modlock::wasm::Manifest::GAME_MODE_NORMAL;
  bool check_only = false;
  bool no_game = false;
  int plugin_argc = 0;
  const char* const* plugin_argv = nullptr;
};

// The characters a map name may hold.
constexpr std::string_view kMapCharacters =
    "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_/-";

// ExitCode is the status main returns when parsing ends the program.
using ExitCode = int;

bool OnlyCharacters(std::string_view value, std::string_view allowed) {
  return !value.empty() && value.find_first_not_of(allowed) == std::string_view::npos;
}

// SetOption stores the value of one option that takes a value, or fails with
// the exit code after reporting why.
std::expected<void, ExitCode> SetOption(Options& options, std::string_view argument,
                                        std::string_view value) {
  // Store paths and strings as given.
  if (argument == "--plugin") {
    options.libraries.emplace_back(value);
  } else if (argument == "--engine-args") {
    options.launch.engine_arguments = value;
  } else if (argument == "--control") {
    options.control = value;
  } else if (argument == "--settings") {
    options.settings_file = value;
  } else if (argument == "--files") {
    options.files_directory = value;
  } else if (argument == "--fixtures") {
    options.fixtures_file = value;
  } else if (argument == "--dump") {
    options.dump_directory = value;
  } else if (argument == "--game-data") {
    options.game_data = value;
  } else if (argument == "--game-dir") {
    options.game_dir = value;
    return {};
  }

  // Check the map, and parse the game mode and the port.
  if (argument == "--map") {
    if (!OnlyCharacters(value, kMapCharacters)) {
      std::cerr << "The map must be a Source 2 map name.\n";
      return std::unexpected(2);
    }
    options.launch.map = value;
  } else if (argument == "--game-mode") {
    auto mode = modlock::wasm::ParseGameMode(value);
    if (!mode) {
      std::cerr << "The game mode must be one mod.json's gameMode takes.\n";
      return std::unexpected(2);
    }
    options.game_mode = *mode;
  } else if (argument == "--hostport") {
    auto port = Port(value);
    if (!port) {
      std::cerr << "The host port must be an integer from 0 to 65535.\n";
      return std::unexpected(2);
    }
    options.launch.host_port = *port;
  }
  return {};
}

// ParseOptions reads the environment, then the command line. It fails with
// the exit code when an option is wrong or ends the program, as --help does.
std::expected<Options, ExitCode> ParseOptions(int argc, char** argv) {
  // Read the environment.
  Options options;
  if (const char* environment = std::getenv("DEADLOCK_DIR")) {
    options.game_dir = environment;
  }
  if (const char* environment = std::getenv("MODLOCK_HOST_PORT")) {
    auto port = Port(environment);
    if (!port) {
      std::cerr << "MODLOCK_HOST_PORT must be an integer from 0 to 65535.\n";
      return std::unexpected(2);
    }
    options.launch.host_port = *port;
  }

  // Then read the command line.
  for (int index = 1; index < argc; ++index) {
    // Read each option; flags take no value.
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
    if (argument != "--plugin" && argument != "--game-dir" && argument != "--hostport" &&
        argument != "--map" && argument != "--game-mode" && argument != "--engine-args" &&
        argument != "--control" && argument != "--settings" && argument != "--files" &&
        argument != "--fixtures" && argument != "--dump" && argument != "--game-data") {
      std::cerr << "Unknown option: " << argument << ". Use --help for usage.\n";
      return std::unexpected(2);
    }
    if (++index == argc) {
      std::cerr << argument << " needs a value.\n";
      return std::unexpected(2);
    }
    if (auto set = SetOption(options, argument, argv[index]); !set) {
      return std::unexpected(set.error());
    }
  }

  // A run without a game has none to check against or dump.
  if (options.no_game && (options.check_only || !options.dump_directory.empty())) {
    std::cerr << "--no-game runs without --check-plugin and --dump.\n";
    return std::unexpected(2);
  }
  return options;
}

// interrupted is set by the signals that end a run without a game.
volatile std::sig_atomic_t interrupted = 0;

void Interrupt(int) {
  interrupted = 1;
}

// kFlushTimeout bounds how long a host about to exit waits for a slow
// controller to take its last events.
constexpr auto kFlushTimeout = std::chrono::seconds(1);

// RunWithoutGame runs the started plugins on the engine's own frame clock until
// a signal or, with a link, the controller's end stops it, and returns the
// program's exit code.
ExitCode RunWithoutGame(modlock::EngineHost& engine, const std::string& map,
                        modlock::host::PluginHost& plugins, modlock::WasmHost& mods,
                        modlock::host_app::ControlLink* link) {
  // Tick the mods each frame.
  auto frames = engine.OnFrame([&plugins, &mods, link] {
    if (link) {
      link->RunRequests(mods);
    }
    plugins.TickAll();
  });
  if (!frames) {
    std::cerr << frames.error() << '\n';
    return 1;
  }

  // Run until told to stop, then stop the mods while the link still reports
  // them.
  std::signal(SIGINT, Interrupt);
  std::signal(SIGTERM, Interrupt);
  auto result =
      engine.RunWithoutGame(map, [link] { return interrupted != 0 || (link && link->Closed()); });
  frames->Reset();
  plugins.StopAll();
  if (link) {
    link->Flush(kFlushTimeout);
  }
  if (!result) {
    std::cerr << result.error() << '\n';
    return 1;
  }
  return plugins.ExitCode(*result);
}

}  // namespace

int main(int argc, char** argv) {
  // Guard stdio and unbuffer the output.
  modlock::host_app::InstallStdioGuard();
  std::cout << std::unitbuf;

  // Read the options.
  auto parsed = ParseOptions(argc, argv);
  if (!parsed) {
    return parsed.error();
  }
  Options& options = *parsed;
  // A server launch needs a plugin or a dump.
  if (options.libraries.empty() && options.dump_directory.empty()) {
    std::cerr << "Select a plugin with --plugin PATH. Use --help for usage.\n";
    return 2;
  }

  // The game data file and the interpreter modules ship beside the executable;
  // a newer game data file may come from the launcher.
  const auto directory = std::filesystem::absolute(argv[0]).parent_path();
  if (!options.no_game) {
    LoadSignatures({options.game_data, directory / "game_signatures.txtpb"});
  }

  // Open the game unless only checking the plugin or running without one.
  modlock::EngineHost engine;
  if (options.no_game) {
    if (auto opened = engine.OpenWithoutGame(); !opened) {
      std::cerr << opened.error() << '\n';
      return 1;
    }
  } else if (!options.check_only) {
    if (options.game_dir.empty()) {
      std::cerr << "Set DEADLOCK_DIR or pass --game-dir with your Deadlock installation.\n";
      return 2;
    }
    if (auto opened = engine.Open(std::filesystem::absolute(options.game_dir)); !opened) {
      std::cerr << opened.error() << '\n';
      return 1;
    }
  }

  // The control link reports mod progress to the parent controller; if the
  // controller disconnects, the server keeps running. FileSettings outlives
  // mods that store player settings in it.
  std::optional<modlock::FileSettings> settings;
  modlock::WasmHost mods(directory);
  if (!options.settings_file.empty()) {
    mods.KeepSettings(&settings.emplace(options.settings_file));
  }
  mods.KeepFiles(options.files_directory);
  if (options.no_game) {
    // The stand-in player develops and tests the mods, unless the controller
    // sends other roles.
    modlock::wasm::players::RolesTable roles;
    roles.add_humans(modlock::wasm::players::MOD_ROLE_DEVELOPER);
    roles.add_humans(modlock::wasm::players::MOD_ROLE_TESTER);
    mods.SetRoles(std::move(roles));
  }
  FailureRecorder failures;
  mods.Observe(&failures);
  std::unique_ptr<modlock::host_app::ControlLink> link;
  if (!options.control.empty()) {
    // Dial the control link and watch the engine through it.
    auto dialed = modlock::host_app::ControlLink::Dial(options.control);
    if (!dialed) {
      std::cerr << dialed.error() << '\n';
      return 1;
    }
    link = std::move(*dialed);
    mods.Observe(link.get());
    if (auto watched = link->Watch(engine); !watched && !options.check_only) {
      std::cerr << "control: " << watched.error() << '\n';
    }
  }

  if (!options.fixtures_file.empty()) {
    // The fixtures answer before any mod starts, so a mod that needs one
    // starts; a forwarded service goes over the control link.
    std::ifstream file(options.fixtures_file, std::ios::binary);
    if (!file) {
      std::cerr << "fixtures: cannot read " << options.fixtures_file.string() << '\n';
      return 1;
    }
    const std::string data{std::istreambuf_iterator<char>(file), {}};
    modlock::host_app::Forward forward;
    if (link) {
      forward = [&link](std::string_view mod, std::string_view service, std::string_view method,
                        std::string_view payload, modlock::WasmReply reply) {
        link->Forward(mod, service, method, payload, std::move(reply));
      };
    }
    // A forwarded scores service binds the players this host serves and
    // passes on only the calls whose connections hold.
    auto scores = std::make_shared<modlock::host_app::ScoreConnections>(
        [](int32_t slot) -> std::optional<modlock::host_app::ScoreConnections::Seat> {
          const auto state = modlock::gameinterop::ConnectionTracker::StateForSlot(slot);
          if (!state.occupied || state.is_bot || state.xuid == 0) {
            return std::nullopt;
          }
          return modlock::host_app::ScoreConnections::Seat{.steam_id = state.xuid,
                                                           .generation = state.generation};
        });
    std::map<std::string, modlock::host_app::Gate, std::less<>> gates;
    gates["scores"] = {
        .answer = [scores](std::string_view method,
                           std::string_view payload) { return scores->Answer(method, payload); },
        .check = [scores](std::string_view method,
                          std::string_view payload) { return scores->Check(method, payload); },
    };
    auto provided =
        modlock::host_app::ProvideFixtures(mods, data, std::move(forward), std::move(gates));
    if (!provided) {
      std::cerr << "fixtures: " << provided.error() << '\n';
      return 1;
    }
    std::cout << *provided;
  }

  // The host destroys plugin instances and libraries before the mods, the
  // link and engine resources.
  modlock::host::PluginHost plugins;
  const modlock::PluginContext context{.engine = &engine,
                                       .argc = options.plugin_argc,
                                       .argv = options.plugin_argv,
                                       .check_only = options.check_only,
                                       .launch = &options.launch,
                                       .wasm = &mods};
  for (const auto& library : options.libraries) {
    // Load each plugin, built mod or native library.
    const auto path = std::filesystem::absolute(library);
    const bool built = path.extension() == ".wasm" || std::filesystem::is_directory(path);
    if (!built && options.no_game) {
      std::cerr << path.string() << " is not a built mod, and --no-game runs only those\n";
      return 1;
    }
    auto plugin = built ? mods.Load(path, context) : modlock::LoadPluginLibrary(path, context);
    if (!plugin) {
      std::cerr << plugin.error() << '\n';
      return 1;
    }
    if (auto error = plugins.Register(std::move(*plugin))) {
      std::cerr << *error << '\n';
      return 1;
    }
  }

  // Start the plugins; a check ticks and stops them once.
  std::string error;
  if (!plugins.StartAll(error)) {
    std::cerr << error << '\n';
    if (link) {
      link->Flush(kFlushTimeout);
    }
    return 1;
  }
  if (options.no_game) {
    return RunWithoutGame(engine, options.launch.map, plugins, mods, link.get());
  }
  if (options.check_only) {
    // A check runs one tick and stops.
    plugins.TickAll();
    plugins.StopAll();
    if (!failures.error.empty()) {
      std::cerr << failures.error << '\n';
      return 1;
    }
    std::cout << "Plugin compatibility and lifecycle check passed. No game was started.\n";
    return 0;
  }

  // A dump runs once the world is ready, when every module has registered its
  // schema, entity classes and console entries, then quits the server.
  std::optional<modlock::host_app::GameDumpCounts> dumped;
  std::string dump_error;
  modlock::Subscription dump_world;
  if (!options.dump_directory.empty()) {
    auto subscribed = engine.OnWorld({}, [&](std::string_view) {
      // Write the dump once, then quit the server.
      if (dumped || !dump_error.empty()) {
        return;
      }
      auto written = modlock::host_app::WriteGameDump(
          engine.Paths(), std::filesystem::absolute(options.dump_directory));
      if (written) {
        dumped = *written;
      } else {
        dump_error = written.error();
      }
      auto server = modlock::gameinterop::EngineServer::Resolve();
      if (server) {
        static_cast<void>(server->ServerCommand("quit\n"));
      }
    });
    if (!subscribed) {
      std::cerr << subscribed.error() << '\n';
      return 1;
    }
    dump_world = std::move(*subscribed);
  }

  // Name the game mode of each world.
  modlock::wasm::WorldGameMode game_mode;
  auto mode_world = engine.OnWorld(
      {}, [&game_mode, mode = options.game_mode](std::string_view) { game_mode.WorldReady(mode); });
  if (!mode_world) {
    std::cerr << mode_world.error() << '\n';
    return 1;
  }

  // Set a new world's game mode, then tick the mods, each frame.
  auto frames = engine.OnFrame([&game_mode, &plugins, &mods, &link] {
    game_mode.Frame();
    if (link) {
      link->RunRequests(mods);
    }
    plugins.TickAll();
  });
  if (!frames) {
    std::cerr << frames.error() << '\n';
    return 1;
  }

  // Run the engine, then stop the plugins and report the result.
  auto result = engine.Run(options.launch);
  frames->Reset();
  dump_world.Reset();
  mode_world->Reset();
  plugins.StopAll();
  if (!result) {
    std::cerr << result.error() << '\n';
    return 1;
  }
  if (!options.dump_directory.empty()) {
    if (!dumped) {
      std::cerr << "dump: " << (dump_error.empty() ? "the world never became ready" : dump_error)
                << '\n';
      return 1;
    }
    std::cout << "Dumped " << dumped->classes << " schema classes, " << dumped->enums << " enums, "
              << dumped->designer_names << " designer names, " << dumped->data_maps
              << " data maps, " << dumped->inputs << " inputs, " << dumped->outputs << " outputs, "
              << dumped->variables << " console variables and " << dumped->commands
              << " commands to " << options.dump_directory.string() << ".\n";
    return 0;
  }
  return plugins.ExitCode(*result);
}
