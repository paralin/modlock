#include "wasm/runtime/wasm_plugin.h"

#include <algorithm>
#include <cctype>
#include <cstdlib>
#include <iostream>
#include <ranges>
#include <utility>

#include "wasm/core/text_values.h"

namespace modlock::wasm {

namespace {

// kFrameBudget is the part of the frame allowance the budgets share. A mod's
// tasks stop at the budget and then each runs one more step, so the other
// half of the allowance is the room for those steps, and a mod that paces
// stays under the allowance instead of running to it.
constexpr auto kFrameBudget = kFrameAllowance / 2;

// kBudgetFloor is the least budget a frame carries, however many mods share
// kFrameBudget.
constexpr auto kBudgetFloor = std::chrono::milliseconds(1);

// kDepartWait bounds how long a new instance waits for the bots its
// predecessor removed to leave.
constexpr auto kDepartWait = std::chrono::seconds(5);

}  // namespace

ModSet ModSet::FromEnvironment(const char* variable) {
  ModSet set;
  const char* value = std::getenv(variable);
  if (value == nullptr) {
    return set;
  }

  // Take "all", or each name between the commas.
  for (const auto part : std::string_view(value) | std::views::split(',')) {
    const std::string_view name(part.begin(), part.end());
    if (name == "all") {
      set.all = true;
    } else if (!name.empty()) {
      set.mods.emplace(name);
    }
  }
  return set;
}

void LoadedMod::Log(std::string_view text) const {
  if (const auto kept = log->Line(name, text)) {
    Tell(&WasmHostObserver::Logged, *kept);
  }
}

WasmPlugin::WasmPlugin(Mods& host, std::string name, std::string slug, const PluginContext& context)
    : check_only_(context.check_only),
      enforce_required_services_(context.enforce_required_services),
      args_(context.argv + std::min(context.argc, 1), context.argv + context.argc),
      mod_{.host = host,
           .name = std::move(name),
           .slug = slug,
           .engine = context.engine,
           .log = host.Log(slug),
           .events = ModClient([this](const wasm::Call& call) { return Send(call); })},
      game_(host.game, context.engine, *this, mod_.name),
      stand_in_(
          game_.roster,
          [this](const WasmMessage& message) {
            mod_.Tell(&WasmHostObserver::Messaged, message);
          },
          [this](std::string_view text) { mod_.Log(text); }),
      tuning_(mod_),
      quake_(mod_, game_),
      combat_(mod_, game_),
      roster_(mod_, game_),
      records_(mod_),
      ui_(mod_),
      services_(mod_),
      restart_(mod_),
      meter_(mod_) {}

WasmPlugin::~WasmPlugin() {
  mod_.host.game.steps.Scope(&mod_.scope, {}, nullptr);
  auto& plugins = mod_.host.plugins;
  if (auto found = plugins.find(mod_.name); found != plugins.end() && found->second == this) {
    plugins.erase(found);
  }
}

Result<std::unique_ptr<Instance>> WasmPlugin::Instantiate(std::span<const uint8_t> module) {
  const Working working(*this);
  Limits limits;
  limits.sample_after = kFrameAllowance;
  return Instance::Load(
      mod_.host.runtime, module, limits, [this](const wasm::Call& call) { return Call(call); },
      [this](bool error, std::string_view bytes) {
        mod_.log->Print(mod_.name, error ? std::cerr : std::cout, bytes);
      });
}

void WasmPlugin::Attach(std::unique_ptr<Instance> instance, Build build) {
  mod_.instance = std::move(instance);
  mod_.build = std::move(build);
  game_.stepping.Use(std::exchange(mod_.build.step, std::nullopt));
  ui_.Attach();
  restart_.Withdraw();
}

bool WasmPlugin::Start() {
  const Working working(*this);
  // The mod starts before it hears of any world: a world that is already
  // ready reaches it while it subscribes. Send has logged a failed start.
  if (!Begin(false)) {
    return false;
  }
  if (!mod_.WorldOpen()) {
    return true;
  }

  // Player commands need the network system, which loads with the first world.
  Keep(world_,
       mod_.engine->OnWorld(
           [this](std::string_view) {
             if (mod_.GameOpen()) {
               mod_.host.game.console.WorldStarting();
               mod_.host.game.services.WorldStarting();
               game_.WorldStarting();
             }
           },
           [this](std::string_view map) { WorldReady(map); }),
       "player commands are unavailable: ");
  Keep(world_, mod_.engine->OnWorldEnding([this] {
    tuning_.WorldEnding();
    world_due_ = false;
    game_.WorldEnding();
  }),
       "world objects may outlive their world: ");
  return true;
}

void WasmPlugin::WorldReady(std::string_view map) {
  map_ = std::string(map);
  tuning_.WorldReady();
  combat_.NewWorld();
  if (mod_.GameOpen()) {
    mod_.host.game.WorldReady();
    game_.WorldReady();
  }
  restart_.Listen();
  ListenToPlayers();
  if (mod_.GameOpen()) {
    combat_.Listen();
  }
  world_due_ = true;
}

void WasmPlugin::Keep(Subscription& into, Result<Subscription> made, std::string_view feature) {
  if (made) {
    into.Add(std::move(*made));
  } else {
    mod_.Log(std::string(feature) + made.error());
  }
}

std::optional<uint32_t> WasmPlugin::BoardVersion(std::string_view name) const {
  for (const auto& board : mod_.build.manifest.boards()) {
    if (board.name() == name) {
      return board.version();
    }
  }
  return std::nullopt;
}

Result<> WasmPlugin::Begin(bool reloaded) {
  // A mod whose needed service nobody here provides does not start, and the
  // error names the service.
  const auto& manifest = mod_.build.manifest;
  for (const auto& service : manifest.services()) {
    if (enforce_required_services_ && !service.optional() &&
        !mod_.host.extensions.contains(service.name()) &&
        !mod_.host.late_extensions.contains(service.name())) {
      auto error = "the mod needs service " + service.name() + ", which nobody provides here";
      Failed(error);
      return std::unexpected(std::move(error));
    }
  }

  // Clear the previous run and apply the manifest to this one.
  roster_.Reset();
  absent_calls_.clear();
  game_.seating.StartFreeForAll(manifest.free_for_all());
  game_.world.StartMod(manifest.slug(), ContentAddon(manifest));

  // Start the mod and learn which events it consumes.
  StartEvent event;
  event.mutable_args()->Add(args_.begin(), args_.end());
  event.set_check_only(check_only_);
  event.set_source(mod_.build.source.data(), mod_.build.source.size());
  MODLOCK_TRY(started, mod_.events.Start(event));
  mod_.wants = std::move(*started);
  mod_.Tell(&WasmHostObserver::Started, mod_.build.path, reloaded);
  if (map_) {
    ListenToPlayers();
    combat_.Listen();
    world_due_ = true;
  }
  return {};
}

Result<> WasmPlugin::Reload(Build build) {
  if (held_) {
    waiting_ = std::move(build);
    mod_.Log("the new build waits until the running one releases its hold");
    return {};
  }
  if (sending_ || halting_) {
    waiting_ = std::move(build);
    return {};
  }
  mod_.log->Renew();

  // Load the new build first, so a broken one leaves the old one running.
  MODLOCK_TRY(instance, Instantiate(build.module));
  return Succeed(std::move(*instance), std::move(build));
}

Result<> WasmPlugin::Succeed(std::unique_ptr<Instance> instance, std::optional<Build> build) {
  if (mod_.instance) {
    Halt();
  }
  successor_ = Successor{.instance = std::move(instance),
                         .build = std::move(build),
                         .until = std::chrono::steady_clock::now() + kDepartWait};
  return Arrive();
}

Result<> WasmPlugin::Arrive() {
  // Wait for a removed bot to leave, unless the start is overdue.
  if (game_.world.Departing()) {
    if (std::chrono::steady_clock::now() < successor_->until) {
      return {};
    }
    mod_.Log("starts while a bot it removed has not left yet");
  }

  // Attach the successor and start it.
  auto successor = *std::exchange(successor_, std::nullopt);
  if (successor.build) {
    Attach(std::move(successor.instance), std::move(*successor.build));
  } else {
    mod_.instance = std::move(successor.instance);
  }
  return Begin(true);
}

void WasmPlugin::Restart() {
  // A successor already on its way is the restart.
  restart_.Withdraw();
  if (successor_) {
    return;
  }
  const auto succeed = [this](std::unique_ptr<Instance> instance, std::optional<Build> build) {
    if (auto started = Succeed(std::move(instance), std::move(build)); !started) {
      mod_.Log("did not restart: " + started.error());
    }
  };

  // A build that waits for a forced-out hold starts in its place, so the mod
  // starts once and runs its newest build.
  if (auto build = std::exchange(waiting_, std::nullopt)) {
    if (auto instance = Instantiate(build->module)) {
      succeed(std::move(*instance), std::move(build));
      return;
    } else {
      mod_.Log("the waiting build did not load: " + instance.error());
    }
  }

  // A build that no longer instantiates stays stopped, still offered, and
  // clears what a running instance placed and shows, as a reload does. Send
  // stops one that fails as it starts.
  auto instance = Instantiate(mod_.build.module);
  if (instance) {
    succeed(std::move(*instance), std::nullopt);
    return;
  }
  if (mod_.instance) {
    Halt();
  }
  Failed("did not restart: " + instance.error());
  restart_.Stopped();
}

void WasmPlugin::Hold(bool held) {
  if (std::exchange(held_, held) != held) {
    mod_.Tell(&WasmHostObserver::Held, held);
  }
}

void WasmPlugin::Halt() {
  const Working working(*this);
  const bool nested = std::exchange(halting_, true);
  // The hold ends with the instance that took it, and its calls are reported
  // before the next build makes any. The game's own definitions come back,
  // and the next instance writes its build's changes again.
  Hold(false);
  meter_.Report();
  quake_.Stop();
  tuning_.Undo();
  services_.Drop();
  mod_.Tell(&WasmHostObserver::Halted);

  // Drop the subscriptions, the game state and the players' interfaces.
  players_.Reset();
  combat_.Drop();
  mod_.wants.Clear();
  game_.Clear();
  ui_.Clear();

  // Release the instance last, since the steps above may still reach it.
  mod_.instance.reset();
  halting_ = nested;
}

void WasmPlugin::Stop() {
  // Drop the build that would start next and the restart command.
  successor_.reset();
  restart_.Drop();

  // Stop the mod, hand on every player's metrics and drop the handoff state.
  world_.Reset();
  Halt();
  waiting_.reset();
  records_.Stop();
}

void WasmPlugin::Failed(std::string_view error) {
  const auto reason = mod_.log->Failure(mod_.name, error);
  mod_.Tell(&WasmHostObserver::Failed, reason);
}

void WasmPlugin::World() {
  quake_.WorldReady();
  WorldEvent event;
  event.set_map(*map_);
  static_cast<void>(mod_.events.World(event));
}

void WasmPlugin::Play() {
  tuning_.Frame();
  game_.Frame();
  quake_.Frame();
  combat_.Deliver();
  DeliverGameEvents();
}

void WasmPlugin::DeliverGameEvents() {
  // Each event may stop the mod, which ends the delivery.
  for (const auto& change : game_.input.TakeButtonChanges()) {
    if (!mod_.instance) {
      return;
    }
    InputEvent event;
    event.set_player(change.slot);
    event.set_pressed(change.pressed);
    event.set_released(change.released);
    static_cast<void>(mod_.events.Input(event));
  }
  for (const auto& launch : game_.projectiles.TakeLaunches()) {
    if (!mod_.instance) {
      return;
    }
    static_cast<void>(mod_.events.Launch(launch));
  }
  for (const auto& restored : game_.restores.TakeRestored()) {
    if (!mod_.instance) {
      return;
    }
    players::RestoredEvent event;
    event.set_player(restored.slot);
    event.set_error(restored.error);
    static_cast<void>(mod_.events.Restored(event));
  }
  if (auto restored = game_.restores.TakeNpcsRestored(); restored && mod_.instance) {
    npcs::NpcsRestoredEvent event;
    event.set_error(*restored);
    static_cast<void>(mod_.events.NpcsRestored(event));
  }
}

void WasmPlugin::Tick() {
  const Working working(*this);
  // A build that waited for the hold's release replaces the running one
  // outside the mod's own calls.
  ui_.Expire();
  if (waiting_ && !held_) {
    if (auto reloaded = Reload(*std::exchange(waiting_, std::nullopt)); !reloaded) {
      mod_.Log("the waiting build did not load: " + reloaded.error());
    }
  }
  if (successor_) {
    if (auto started = Arrive(); !started) {
      mod_.Log("did not start: " + started.error());
    }
  }
  if (restart_.Due(held_)) {
    Restart();
  } else {
    restart_.Remind();
  }

  // Tell the mod of its world on the world's first frame: the server starts
  // a world before it can take the objects a mod creates there, and a
  // particle created from the startup crashes the server.
  if (std::exchange(world_due_, false)) {
    World();
  }
  if (meter_.ReportDue()) {
    meter_.Report();
  }

  // End the started service calls and console variable queries, which need no
  // game, then run the game's frame work.
  services_.Deliver();
  if (mod_.GameOpen()) {
    const auto played = std::chrono::steady_clock::now();
    Play();
    meter_.play.Add(played);
  }

  // A mod that wants joins but not frames hears them on the frame they
  // happen; a frame reports them before the mod sees it.
  if (mod_.wants.joins() && !mod_.wants.frames()) {
    roster_.Report();
  }
  if (const auto began = std::chrono::steady_clock::now(); WantsFrames() && meter_.Due(began)) {
    Frame(began);
  }
}

void WasmPlugin::Frame(std::chrono::steady_clock::time_point began) {
  FrameEvent frame;
  if (mod_.GameOpen()) {
    Observe(frame);
    meter_.observe.Add(began);
  } else if (mod_.WithoutGame()) {
    const auto now = mod_.engine->Time();
    frame.set_tick(now.tick);
    frame.set_time_seconds(now.seconds);
  }
  frame.set_budget_microseconds(FrameBudget());
  static_cast<void>(mod_.events.Frame(frame));
  meter_.Ran(began);
}

void WasmPlugin::Observe(FrameEvent& frame) {
  // A frame without a clock reads tick zero, which stalls every timer a mod
  // keeps, so log each new reason the clock is unreadable.
  if (auto server = mod_.host.game.services.server()) {
    if (auto clock = (*server)->ReadClock()) {
      frame.set_tick(static_cast<uint64_t>(clock->tick));
      frame.set_time_seconds(clock->current_time);
      clock_error_.clear();
    } else if (clock.error() != clock_error_) {
      clock_error_ = clock.error();
      mod_.Log("the server clock is unreadable: " + clock_error_);
    }
  }

  // Listen to combat once players move, and sample the watched heroes.
  if (map_ && game_.movement.Moving()) {
    combat_.Listen();
  }
  combat_.Sample(frame);

  // List the watched controllers in every frame, not once per tick, since a
  // client streams faster than the server ticks.
  game_.input.Controllers(frame.mutable_controllers());
}

uint32_t WasmPlugin::FrameBudget() const {
  // A mod the flag leaves out gets none.
  if (!mod_.host.budgets.Selects(mod_.name, mod_.slug)) {
    return 0;
  }

  // Share kFrameBudget among the mods that take frames, this one among
  // them. The count walks a handful of mods once a frame.
  const auto sharing = std::ranges::count_if(
      mod_.host.plugins, [](const auto& entry) { return entry.second->WantsFrames(); });
  const auto share = std::max<std::chrono::microseconds>(
      kBudgetFloor, kFrameBudget / std::max<std::ptrdiff_t>(sharing, 1));
  return static_cast<uint32_t>(share.count());
}

}  // namespace modlock::wasm
