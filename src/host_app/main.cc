#include <charconv>
#include <chrono>
#include <csignal>
#include <cstdlib>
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
#include "try.h"

namespace modlock::host_app {
namespace {

void Help() {
  std::cout << "Modlock hosts Deadlock mods: sandboxed WebAssembly modules and native plugins.\n\n"
               "Usage: modlock-host --plugin PATH [options] [-- plugin arguments]\n"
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
               "  --check-plugin      Check library compatibility and lifecycle without a game\n"
               "  --no-game           Run built mods without a Deadlock installation\n"
               "  --version           Print the framework source revision\n"
               "  --help              Show this help\n";
}

// Port reads a UDP port.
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
  Result<gameinterop::GameSignatureLoad> load = std::unexpected("no game data file");
  for (const auto& path : paths) {
    if (path.empty()) {
      continue;
    }
    load = gameinterop::LoadGameSignatures(path);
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
class FailureRecorder final : public WasmHostObserver {
 public:
  std::string error;

  void Started(std::string_view, const std::filesystem::path&, bool) override {}

  void Logged(std::string_view, std::string_view) override {}

  void Failed(std::string_view mod, std::string_view why) override {
    if (error.empty()) {
      error = std::string(mod) + ": " + std::string(why);
    }
  }

  void Ui(std::string_view, int32_t, const wasm::ui::Change&) override {}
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
  net::LaunchConfig launch;
  wasm::Manifest::GameMode game_mode = wasm::Manifest::GAME_MODE_NORMAL;
  bool check_only = false;
  bool no_game = false;
  int plugin_argc = 0;
  const char* const* plugin_argv = nullptr;
};

// ExitCode is the status main returns when something ends the program early.
using ExitCode = int;

// Fail reports text and returns the code main exits with.
std::unexpected<ExitCode> Fail(std::string_view text, ExitCode code = 1) {
  std::cerr << text << '\n';
  return std::unexpected(code);
}

// Store returns the setter of an option whose value is kept as given.
template <auto Member>
constexpr auto Store = [](Options& options, std::string_view value) -> Result<> {
  options.*Member = value;
  return {};
};

Result<> SetMap(Options& options, std::string_view value) {
  constexpr std::string_view kCharacters =
      "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_/-";
  if (value.empty() || value.find_first_not_of(kCharacters) != std::string_view::npos) {
    return std::unexpected("The map must be a Source 2 map name.");
  }
  options.launch.map = value;
  return {};
}

Result<> SetGameMode(Options& options, std::string_view value) {
  const auto mode = wasm::ParseGameMode(value);
  if (!mode) {
    return std::unexpected("The game mode must be one mod.json's gameMode takes.");
  }
  options.game_mode = *mode;
  return {};
}

Result<> SetPort(Options& options, std::string_view value) {
  const auto port = Port(value);
  if (!port) {
    return std::unexpected("The host port must be an integer from 0 to 65535.");
  }
  options.launch.host_port = *port;
  return {};
}

// kSetters stores the value of each option that takes one, or says why the
// value is wrong.
const std::map<std::string_view, Result<> (*)(Options&, std::string_view)> kSetters = {
    {"--plugin",
     [](Options& options, std::string_view value) -> Result<> {
       options.libraries.emplace_back(value);
       return {};
     }},
    {"--engine-args",
     [](Options& options, std::string_view value) -> Result<> {
       options.launch.engine_arguments = value;
       return {};
     }},
    {"--control", Store<&Options::control>},
    {"--settings", Store<&Options::settings_file>},
    {"--files", Store<&Options::files_directory>},
    {"--fixtures", Store<&Options::fixtures_file>},
    {"--dump", Store<&Options::dump_directory>},
    {"--game-data", Store<&Options::game_data>},
    {"--game-dir", Store<&Options::game_dir>},
    {"--map", SetMap},
    {"--game-mode", SetGameMode},
    {"--hostport", SetPort},
};

// ParseOptions reads the environment, then the command line. It fails with
// the exit code when an option is wrong or ends the program, as --help does.
std::expected<Options, ExitCode> ParseOptions(int argc, char** argv) {
  Options options;
  if (const char* directory = std::getenv("DEADLOCK_DIR")) {
    options.game_dir = directory;
  }
  if (const char* value = std::getenv("MODLOCK_HOST_PORT"); value && !SetPort(options, value)) {
    return Fail("MODLOCK_HOST_PORT must be an integer from 0 to 65535.", 2);
  }

  // Read each option; flags take no value, and every other option takes one.
  for (int index = 1; index < argc; ++index) {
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
    const auto setter = kSetters.find(argument);
    if (setter == kSetters.end()) {
      return Fail("Unknown option: " + std::string(argument) + ". Use --help for usage.", 2);
    }
    if (++index == argc) {
      return Fail(std::string(argument) + " needs a value.", 2);
    }
    if (auto set = setter->second(options, argv[index]); !set) {
      return Fail(set.error(), 2);
    }
  }

  // A server launch needs a plugin or a dump.
  if (options.libraries.empty() && options.dump_directory.empty()) {
    return Fail("Select a plugin with --plugin PATH. Use --help for usage.", 2);
  }
  return options;
}

// Provide answers the services the fixtures file names before any mod starts,
// so a mod that needs one starts. A forwarded service goes over link.
Result<> Provide(const std::filesystem::path& path, WasmHost& mods, ControlLink* link) {
  std::ifstream file(path, std::ios::binary);
  if (!file) {
    return std::unexpected("cannot read " + path.string());
  }
  const std::string data{std::istreambuf_iterator<char>(file), {}};
  Forward forward;
  if (link) {
    forward = [link](std::string_view mod, std::string_view service, std::string_view method,
                     std::string_view payload, WasmReply reply) {
      link->Forward(mod, service, method, payload, std::move(reply));
    };
  }

  // A forwarded scores service binds the players this host serves and
  // passes on only the calls whose connections hold.
  auto scores =
      std::make_shared<ScoreConnections>([](int32_t slot) -> std::optional<ScoreConnections::Seat> {
        const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
        if (!state.occupied || state.is_bot || state.xuid == 0) {
          return std::nullopt;
        }
        return ScoreConnections::Seat{.steam_id = state.xuid, .generation = state.generation};
      });
  std::map<std::string, Gate, std::less<>> gates;
  gates["scores"] = {
      .answer = [scores](std::string_view method,
                         std::string_view payload) { return scores->Answer(method, payload); },
      .check = [scores](std::string_view method,
                        std::string_view payload) { return scores->Check(method, payload); },
  };
  MODLOCK_TRY(provided, ProvideFixtures(mods, data, std::move(forward), std::move(gates)));
  std::cout << *provided;
  return {};
}

  // Load loads each selected plugin, a built mod or a native library.
  Result<> Load(const Options& options, const PluginContext& context, host::PluginHost& plugins) {
    for (const auto& library : options.libraries) {
      const auto path = std::filesystem::absolute(library);
      const bool built = path.extension() == ".wasm" || std::filesystem::is_directory(path);
      if (!built && options.no_game) {
        return std::unexpected(path.string() + " is not a built mod, and --no-game runs only those");
      }
      MODLOCK_TRY(plugin,
                  built ? context.wasm->Load(path, context) : LoadPluginLibrary(path, context));
      if (auto error = plugins.Register(std::move(*plugin))) {
        return std::unexpected(std::move(*error));
      }
    }
    return {};
  }

// DumpWorld writes the game dump once the first world is ready, when every
// module has registered its schema, entity classes and console entries, then
// quits the server. dumped receives its counts or why it failed.
Result<Subscription> DumpWorld(EngineHost& engine, const std::filesystem::path& directory,
                               std::optional<Result<GameDumpCounts>>& dumped) {
  return engine.OnWorld({}, [&engine, &dumped, directory](std::string_view) {
    if (dumped) {
      return;
    }
    dumped = WriteGameDump(engine.Paths(), std::filesystem::absolute(directory));
    if (auto server = gameinterop::EngineServer::Resolve()) {
      static_cast<void>(server->ServerCommand("quit\n"));
    }
  });
}

// ReportDump prints what the dump wrote.
void ReportDump(const GameDumpCounts& dumped, const std::filesystem::path& directory) {
  std::cout << "Dumped " << dumped.classes << " schema classes, " << dumped.enums << " enums, "
            << dumped.designer_names << " designer names, " << dumped.data_maps << " data maps, "
            << dumped.inputs << " inputs, " << dumped.outputs << " outputs, " << dumped.variables
            << " console variables and " << dumped.commands << " commands to " << directory.string()
            << ".\n";
}

// Serve runs the engine with the started plugins until it exits, and returns
// the program's exit code.
Result<ExitCode> Serve(const Options& options, EngineHost& engine, WasmHost& mods,
                       ControlLink* link, host::PluginHost& plugins) {
  std::optional<Result<GameDumpCounts>> dumped;
  wasm::WorldGameMode game_mode;
  Subscription events;
  if (!options.dump_directory.empty()) {
    MODLOCK_TRY(dump, DumpWorld(engine, options.dump_directory, dumped));
    events.Add(std::move(*dump));
  }

  // Set a new world's game mode, then tick the mods, each frame.
  MODLOCK_TRY(worlds, engine.OnWorld(
                          {}, [&](std::string_view) { game_mode.WorldReady(options.game_mode); }));
  events.Add(std::move(*worlds));
  MODLOCK_TRY(frames, engine.OnFrame([&] {
    game_mode.Frame();
    if (link) {
      link->RunRequests(mods);
    }
    plugins.TickAll();
  }));
  events.Add(std::move(*frames));

  // Run the engine, then stop the plugins and report the result.
  auto result = engine.Run(options.launch);
  events.Reset();
  plugins.StopAll();
  MODLOCK_CHECK(result);
  if (options.dump_directory.empty()) {
    return plugins.ExitCode(*result);
  }
  if (!dumped) {
    return std::unexpected("dump: the world never became ready");
  }
  if (!*dumped) {
    return std::unexpected("dump: " + dumped->error());
  }
  ReportDump(**dumped, options.dump_directory);
  return 0;
}

// interrupted is set by SIGINT or SIGTERM to stop a host without a game.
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
Result<ExitCode> RunWithoutGame(EngineHost& engine, const std::string& map,
                                host::PluginHost& plugins, WasmHost& mods, ControlLink* link) {
  MODLOCK_TRY(frames, engine.OnFrame([&plugins, &mods, link] {
    if (link) {
      link->RunRequests(mods);
    }
    plugins.TickAll();
  }));
  std::signal(SIGINT, Interrupt);
  std::signal(SIGTERM, Interrupt);
  auto result =
      engine.RunWithoutGame(map, [link] { return interrupted != 0 || (link && link->Closed()); });
  frames->Reset();
  plugins.StopAll();
  if (link) {
    link->Flush(kFlushTimeout);
  }
  MODLOCK_CHECK(result);
  return plugins.ExitCode(*result);
}

// Host loads the selected plugins into a server, or only checks them, and
// returns the program's exit code.
Result<ExitCode> Host(const Options& options, const std::filesystem::path& directory) {
  EngineHost engine;
  if (options.no_game) {
    MODLOCK_CHECK(engine.OpenWithoutGame());
  } else if (!options.check_only) {
    MODLOCK_CHECK(engine.Open(std::filesystem::absolute(options.game_dir)));
  }

  // FileSettings outlives the mods that store players' settings in it.
  std::optional<FileSettings> settings;
  WasmHost mods(directory);
  if (!options.settings_file.empty()) {
    mods.KeepSettings(&settings.emplace(options.settings_file));
  }
  mods.KeepFiles(options.files_directory);
  if (options.no_game) {
    // The stand-in player develops and tests the mods, unless the controller
    // sends other roles.
    wasm::players::RolesTable roles;
    roles.add_humans(wasm::players::MOD_ROLE_DEVELOPER);
    roles.add_humans(wasm::players::MOD_ROLE_TESTER);
    mods.SetRoles(std::move(roles));
  }
  FailureRecorder failures;
  mods.Observe(&failures);

  // The control link reports the mods' progress to the parent controller; if
  // the controller disconnects, the server keeps running.
  std::unique_ptr<ControlLink> link;
  if (!options.control.empty()) {
    MODLOCK_TRY(dialed, ControlLink::Dial(options.control));
    link = std::move(*dialed);
    mods.Observe(link.get());
    if (auto watched = link->Watch(engine); !watched && !options.check_only) {
      std::cerr << "control: " << watched.error() << '\n';
    }
  }
  if (!options.fixtures_file.empty()) {
    if (auto provided = Provide(options.fixtures_file, mods, link.get()); !provided) {
      return std::unexpected("fixtures: " + provided.error());
    }
  }

  // The host destroys plugin instances and libraries before the mods, the
  // link and engine resources.
  host::PluginHost plugins;
  const PluginContext context{.engine = &engine,
                              .argc = options.plugin_argc,
                              .argv = options.plugin_argv,
                              .check_only = options.check_only,
                              .launch = &options.launch,
                              .wasm = &mods};
  MODLOCK_CHECK(Load(options, context, plugins));
  std::string error;
  if (!plugins.StartAll(error)) {
    if (link) {
      link->Flush(kFlushTimeout);
    }
    return std::unexpected(error);
  }
  if (options.no_game) {
    return RunWithoutGame(engine, options.launch.map, plugins, mods, link.get());
  }
  if (!options.check_only) {
    return Serve(options, engine, mods, link.get(), plugins);
  }

  // A check runs one tick and stops.
  plugins.TickAll();
  plugins.StopAll();
  if (!failures.error.empty()) {
    return std::unexpected(failures.error);
  }
  std::cout << "Plugin compatibility and lifecycle check passed. No game was started.\n";
  return 0;
}

// Main runs the program and returns its exit code, once it reported a failure.
ExitCode Main(int argc, char** argv) {
  const auto options = ParseOptions(argc, argv);
  if (!options) {
    return options.error();
  }

  // The game data file and the interpreter modules ship beside the executable;
  // a newer game data file may come from the launcher.
  const auto directory = std::filesystem::absolute(argv[0]).parent_path();
  if (!options->no_game) {
    LoadSignatures({options->game_data, directory / "game_signatures.txtpb"});
  }
  if (!options->check_only && !options->no_game && options->game_dir.empty()) {
    return Fail("Set DEADLOCK_DIR or pass --game-dir with your Deadlock installation.", 2).error();
  }
  const auto code = Host(*options, directory);
  return code ? *code : Fail(code.error()).error();
}

}  // namespace
}  // namespace modlock::host_app

int main(int argc, char** argv) {
  modlock::host_app::InstallStdioGuard();
  std::cout << std::unitbuf;
  return modlock::host_app::Main(argc, argv);
}
