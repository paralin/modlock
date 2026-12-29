#include "host_app/host_run.h"

#include <chrono>
#include <csignal>
#include <cstdlib>
#include <expected>
#include <fstream>
#include <functional>
#include <initializer_list>
#include <iostream>
#include <iterator>
#include <map>
#include <memory>
#include <optional>
#include <string>
#include <string_view>
#include <utility>

#include "host_app/control_link.h"
#include "host_app/fixtures.h"
#include "host_app/game_dump/world_dump.h"
#include "host_app/score_connections.h"
#include "modlock/engine_host.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/game_symbols.h"
#include "modlock/host.h"
#include "modlock/plugin_library.h"
#include "modlock/rl_actor_service.h"
#include "modlock/wasm_game_mode.h"
#include "modlock/wasm_host.h"
#include "modlock/wasm_settings.h"

namespace modlock::host_app {
namespace {

// kFlushTimeout bounds how long a host about to exit waits for a slow
// controller to take its last events.
constexpr auto kFlushTimeout = std::chrono::seconds(1);

// kScoresService is the service that ranks players' scores.
constexpr char kScoresService[] = "scores";

// interrupted is set by the signals that end a run without a game.
volatile std::sig_atomic_t interrupted = 0;

void Interrupt(int) {
  interrupted = 1;
}

// LoadSignatures reads the first readable game data file of paths and logs how
// many entries it loaded and every entry it skips, so a broken entry disables
// only the features that resolve it. With none readable, the built-in game data
// stays.
void LoadSignatures(std::initializer_list<std::filesystem::path> paths) {
  // Load the first readable game data file and report what it skipped.
  std::expected<gameinterop::GameSignatureLoad, std::string> load =
      std::unexpected("no game data file");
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

// Open loads the game data and opens the game, or the host's own clock for a
// run without one. A check opens neither.
std::expected<void, std::string> Open(EngineHost& engine, const Options& options,
                                      const std::filesystem::path& directory) {
  if (options.no_game) {
    return engine.OpenWithoutGame();
  }

  // A newer game data file than the shipped one may come from the launcher.
  LoadSignatures({options.game_data, directory / "game_signatures.txtpb"});
  if (options.check_only) {
    return {};
  }
  return engine.Open(std::filesystem::absolute(options.game_dir));
}

// ScoresGate returns the gate of a forwarded scores service: it binds the
// players this host serves and passes on only the calls whose connections
// hold.
Gate ScoresGate() {
  auto scores =
      std::make_shared<ScoreConnections>([](int32_t slot) -> std::optional<ScoreConnections::Seat> {
        const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
        if (!state.occupied || state.is_bot || state.xuid == 0) {
          return std::nullopt;
        }
        return ScoreConnections::Seat{.steam_id = state.xuid, .generation = state.generation};
      });
  return {
      .answer = [scores](std::string_view method,
                         std::string_view payload) { return scores->Answer(method, payload); },
      .check = [scores](std::string_view method,
                        std::string_view payload) { return scores->Check(method, payload); },
  };
}

// FailureRecorder keeps the first error of a mod that stopped, which fails
// a check: a mod stops itself without stopping the host.
class FailureRecorder final : public WasmHostObserver {
 public:
  // Error returns the first error, or empty.
  const std::string& Error() const { return error_; }

  void Started(std::string_view, const std::filesystem::path&, bool) override {}

  void Logged(std::string_view, std::string_view) override {}

  void Failed(std::string_view mod, std::string_view why) override {
    if (error_.empty()) {
      error_ = std::string(mod) + ": " + std::string(why);
    }
  }

  void Ui(std::string_view, int32_t, const wasm::ui::Change&) override {}

 private:
  std::string error_;
};

// HostRun is one run of the host on an open engine: the mods, the link to the
// controller and the plugins that the options select.
class HostRun {
 public:
  // options and engine outlive the run. directory holds the interpreter
  // modules.
  HostRun(const Options& options, const std::filesystem::path& directory, EngineHost& engine)
      : options_(options), directory_(directory), engine_(engine), mods_(directory) {}

  ~HostRun() {
    if (rl_actor_) {
      rl_actor_->Detach(mods_);
    }
  }

  // Run carries out the options and returns the program's exit code.
  ExitCode Run();

 private:
  // Start readies the mods and starts every plugin.
  std::expected<void, std::string> Start();
  // Dial links the host to its controller, which hears how the mods get on.
  // When the controller disconnects, the server keeps running.
  std::expected<void, std::string> Dial();
  // Provide answers services from the fixtures file. It runs before any mod
  // starts, so a mod that needs one of them starts.
  std::expected<void, std::string> Provide();
  // AttachRlActor attaches the synchronous deadlock.rl_actor CallService
  // extension when blood_mingru.wasm is available beside the host or via
  // MODLOCK_RL_ACTOR_WASM.
  std::expected<void, std::string> AttachRlActor();
  // Load loads each plugin, built mod or native library.
  std::expected<void, std::string> Load();

  // Check ticks and stops the started plugins once.
  std::expected<ExitCode, std::string> Check();
  // RunWithoutGame runs the started plugins on the engine's own frame clock
  // until a signal or the controller's end stops it.
  std::expected<ExitCode, std::string> RunWithoutGame();
  // RunGame runs the started plugins in the game until the server quits.
  std::expected<ExitCode, std::string> RunGame();
  // Tick runs the controller's requests and the plugins' frame.
  void Tick();

  const Options& options_;
  std::filesystem::path directory_;
  EngineHost& engine_;

  // The run destroys the plugins and their libraries before the link, the
  // RL actor service, the mods and the settings the mods keep.
  std::optional<FileSettings> settings_;
  WasmHost mods_;
  std::unique_ptr<RlActorService> rl_actor_;
  FailureRecorder failures_;
  std::unique_ptr<ControlLink> link_;
  host::PluginHost plugins_;
};

ExitCode HostRun::Run() {
  auto result = Start().and_then([this] {
    if (options_.no_game) {
      return RunWithoutGame();
    }
    return options_.check_only ? Check() : RunGame();
  });
  if (!result) {
    std::cerr << result.error() << '\n';
    return kFailed;
  }
  return *result;
}

std::expected<void, std::string> HostRun::Start() {
  // Keep the players' settings and the mods' files where the options say.
  if (!options_.settings_file.empty()) {
    mods_.KeepSettings(&settings_.emplace(options_.settings_file));
  }
  mods_.KeepFiles(options_.files_directory);
  if (options_.no_game) {
    // The stand-in player develops and tests the mods, unless the controller
    // sends other roles.
    wasm::players::RolesTable roles;
    roles.add_humans(wasm::players::MOD_ROLE_DEVELOPER);
    roles.add_humans(wasm::players::MOD_ROLE_TESTER);
    mods_.SetRoles(std::move(roles));
  }
  mods_.Observe(&failures_);

  // Link the controller and the fixtures before any mod loads.
  if (auto dialed = Dial(); !dialed) {
    return dialed;
  }
  if (auto provided = Provide(); !provided) {
    return provided;
  }
  if (auto attached = AttachRlActor(); !attached) {
    return attached;
  }
  if (auto loaded = Load(); !loaded) {
    return loaded;
  }
  std::string error;
  if (!plugins_.StartAll(error)) {
    // Let the controller take the mods' last events before the host exits.
    if (link_) {
      link_->Flush(kFlushTimeout);
    }
    return std::unexpected(std::move(error));
  }
  return {};
}

std::expected<void, std::string> HostRun::Dial() {
  if (options_.control.empty()) {
    return {};
  }
  auto dialed = ControlLink::Dial(options_.control);
  if (!dialed) {
    return std::unexpected(dialed.error());
  }
  link_ = std::move(*dialed);
  mods_.Observe(link_.get());
  if (auto watched = link_->Watch(engine_); !watched && !options_.check_only) {
    std::cerr << "control: " << watched.error() << '\n';
  }
  return {};
}

std::expected<void, std::string> HostRun::Provide() {
  // Read the file.
  if (options_.fixtures_file.empty()) {
    return {};
  }
  std::ifstream file(options_.fixtures_file, std::ios::binary);
  if (!file) {
    return std::unexpected("fixtures: cannot read " + options_.fixtures_file.string());
  }
  const std::string data{std::istreambuf_iterator<char>(file), {}};

  // A service the fixtures forward goes over the control link.
  Forward forward;
  if (link_) {
    forward = std::bind_front(&ControlLink::Forward, link_.get());
  }
  std::map<std::string, Gate, std::less<>> gates;
  gates[kScoresService] = ScoresGate();
  auto provided = ProvideFixtures(mods_, data, std::move(forward), std::move(gates));
  if (!provided) {
    return std::unexpected("fixtures: " + provided.error());
  }
  std::cout << *provided;
  return {};
}

std::expected<void, std::string> HostRun::AttachRlActor() {
  std::filesystem::path wasm_path;
  if (const char* env_path = std::getenv("MODLOCK_RL_ACTOR_WASM"); env_path && *env_path) {
    wasm_path = env_path;
  } else {
    wasm_path = directory_ / "blood_mingru.wasm";
    if (!std::filesystem::exists(wasm_path)) {
      return {};
    }
  }
  auto service = RlActorService::FromFile(wasm_path);
  if (!service) {
    return std::unexpected("rl_actor: " + service.error());
  }
  rl_actor_ = std::move(*service);
  rl_actor_->Attach(mods_);
  std::cerr << "[modlock] rl_actor: attached " << RlActorService::kServiceName << " from "
            << wasm_path.string() << '\n';
  return {};
}

std::expected<void, std::string> HostRun::Load() {
  const PluginContext context{.engine = &engine_,
                              .argc = options_.plugin_argc,
                              .argv = options_.plugin_argv,
                              .check_only = options_.check_only,
                              .launch = &options_.launch,
                              .wasm = &mods_};
  for (const auto& library : options_.libraries) {
    const auto path = std::filesystem::absolute(library);
    const bool built = path.extension() == ".wasm" || std::filesystem::is_directory(path);
    if (!built && options_.no_game) {
      return std::unexpected(path.string() + " is not a built mod, and --no-game runs only those");
    }
    auto plugin = built ? mods_.Load(path, context) : LoadPluginLibrary(path, context);
    if (!plugin) {
      return std::unexpected(plugin.error());
    }
    if (auto error = plugins_.Register(std::move(*plugin))) {
      return std::unexpected(std::move(*error));
    }
  }
  return {};
}

void HostRun::Tick() {
  if (link_) {
    link_->RunRequests(mods_);
  }
  plugins_.TickAll();
}

std::expected<ExitCode, std::string> HostRun::Check() {
  plugins_.TickAll();
  plugins_.StopAll();
  if (!failures_.Error().empty()) {
    return std::unexpected(failures_.Error());
  }
  std::cout << "Plugin compatibility and lifecycle check passed. No game was started.\n";
  return 0;
}

std::expected<ExitCode, std::string> HostRun::RunWithoutGame() {
  auto frames = engine_.OnFrame([this] { Tick(); });
  if (!frames) {
    return std::unexpected(frames.error());
  }

  // Run until told to stop, then stop the mods while the link still reports
  // them.
  std::signal(SIGINT, Interrupt);
  std::signal(SIGTERM, Interrupt);
  auto result = engine_.RunWithoutGame(
      options_.launch.map, [this] { return interrupted != 0 || (link_ && link_->Closed()); });
  frames->Reset();
  plugins_.StopAll();
  if (link_) {
    link_->Flush(kFlushTimeout);
  }
  if (!result) {
    return std::unexpected(result.error());
  }
  return plugins_.ExitCode(*result);
}

std::expected<ExitCode, std::string> HostRun::RunGame() {
  // Follow each world: a dump writes the first, and every one gets its game
  // mode.
  std::optional<WorldDump> dump;
  if (!options_.dump_directory.empty()) {
    dump.emplace(options_.dump_directory);
    if (auto watched = dump->Watch(engine_); !watched) {
      return std::unexpected(watched.error());
    }
  }
  wasm::WorldGameMode game_mode;
  auto worlds = engine_.OnWorld({}, [&game_mode, mode = options_.game_mode](std::string_view) {
    game_mode.WorldReady(mode);
  });
  if (!worlds) {
    return std::unexpected(worlds.error());
  }

  // Set a new world's game mode, then tick the mods, each frame.
  auto frames = engine_.OnFrame([this, &game_mode] {
    game_mode.Frame();
    Tick();
  });
  if (!frames) {
    return std::unexpected(frames.error());
  }

  // Run the engine, then stop the plugins and report the result.
  auto result = engine_.Run(options_.launch);
  frames->Reset();
  if (dump) {
    dump->Stop();
  }
  worlds->Reset();
  plugins_.StopAll();
  if (!result) {
    return std::unexpected(result.error());
  }
  if (dump) {
    return dump->Report().transform([] { return ExitCode{0}; });
  }
  return plugins_.ExitCode(*result);
}

}  // namespace

ExitCode RunHost(const Options& options, const std::filesystem::path& directory) {
  // The mods' runtime starts after the game's modules have loaded.
  EngineHost engine;
  if (auto opened = Open(engine, options, directory); !opened) {
    std::cerr << opened.error() << '\n';
    return kFailed;
  }
  return HostRun(options, directory, engine).Run();
}

}  // namespace modlock::host_app
