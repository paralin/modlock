#include "wasm/plugin/wasm_plugin.h"

#include <algorithm>
#include <chrono>
#include <cstdint>
#include <expected>
#include <format>
#include <iostream>
#include <memory>
#include <optional>
#include <span>
#include <string>
#include <string_view>
#include <utility>

#include "wasm/core/text_values.h"
#include "wasm/plugin/frame_pacer.h"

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

// kCallsPeriod is how often a mod's host calls are reported while it runs.
constexpr auto kCallsPeriod = std::chrono::minutes(1);

// kDepartWait bounds how long a new instance waits for the bots its
// predecessor removed to leave.
constexpr auto kDepartWait = std::chrono::seconds(5);

}  // namespace

WasmPlugin::Shipped WasmPlugin::ShippedBy(const Build& build) {
  Shipped shipped{.manifest = build.manifest, .data = build.data, .locales = {}};
  if (!build.data.empty()) {
    shipped.locales = LocaleCatalog::Load(build.data.parent_path()).value_or(LocaleCatalog());
  }
  return shipped;
}

WasmPlugin::Shipped WasmPlugin::Ship(Shipped shipped) {
  game_.StartContentAddon(shipped.manifest.slug(), ContentAddon(shipped.manifest));
  return std::exchange(shipped_, std::move(shipped));
}

std::expected<std::unique_ptr<wasm::Instance>, std::string> WasmPlugin::Instantiate(
    const Build& build) {
  // Put the running build's back after the load: that one plays on when the load
  // fails, and until it halts when the load succeeds.
  auto running = Ship(ShippedBy(build));
  auto instance = InstantiateModule(build.module);
  static_cast<void>(Ship(std::move(running)));
  return instance;
}

std::expected<std::unique_ptr<wasm::Instance>, std::string> WasmPlugin::InstantiateModule(
    std::span<const uint8_t> module) {
  // The module's initialization calls the host.
  const Working working(*this);
  wasm::Limits limits;
  limits.sample_after = kFrameAllowance;
  return wasm::Instance::Load(
      host_.runtime, module, limits, [this](const wasm::Call& call) { return Call(call); },
      [this](bool error, std::string_view bytes) {
        log_->Print(name_, error ? std::cerr : std::cout, bytes);
      });
}

bool WasmPlugin::Start() {
  const Working working(*this);

  // The mod starts before it hears of any world: a world that is already
  // ready reaches it while it subscribes. Send has logged a failed start.
  if (!Begin(false)) {
    return false;
  }
  if (!WorldOpen()) {
    return true;
  }

  // Player commands need the network system, which loads with the first world.
  Listen(world_,
         engine_->OnWorld(
             [this](std::string_view) {
               if (GameOpen()) {
                 host_.game.WorldStarting();
                 game_.WorldStarting();
               }
             },
             [this](std::string_view map) { OnWorld(map); }),
         "player commands are unavailable");
  Listen(world_, engine_->OnWorldEnding([this] {
    // The world's hero definitions end with it.
    tuning_.ForgetWorld();
    world_due_ = false;
    game_.WorldEnding();
  }),
         "world objects may outlive their world");
  return true;
}

void WasmPlugin::OnWorld(std::string_view map) {
  // Hero definitions belong to the world, so the definition changes are
  // written again.
  map_ = std::string(map);
  tuning_.Renew();
  combat_unavailable_ = false;

  // Attach game observers to the new world, and start everything that waits
  // for one.
  if (GameOpen()) {
    host_.game.WorldReady();
    game_.WorldReady();
  }
  ListenForRestart();
  ListenToPlayers();
  ListenToCombat();
  world_due_ = true;
}

std::expected<void, std::string> WasmPlugin::Begin(bool reloaded) {
  // A mod whose needed service nobody here provides does not start, and the
  // error names the service.
  for (const auto& service : shipped_.manifest.services()) {
    if (enforce_required_services_ && !service.optional() &&
        !host_.extensions.contains(service.name()) &&
        !host_.late_extensions.contains(service.name())) {
      auto error = "the mod needs service " + service.name() + ", which nobody provides here";
      Failed(error);
      return std::unexpected(std::move(error));
    }
  }

  // Start the mod and learn which events it consumes.
  wasm::StartEvent event;
  for (const auto& arg : args_) {
    event.add_args(arg);
  }
  event.set_check_only(check_only_);
  event.set_source(source_.data(), source_.size());

  // Clear the previous run before applying the manifest to this start.
  reported_.reset();
  attendance_.Clear();
  deferred_leaves_.clear();
  absent_calls_.clear();
  game_.StartFreeForAll(shipped_.manifest.free_for_all());

  // Start it and keep the events it wants.
  auto started = mod_.Start(event);
  if (!started) {
    return std::unexpected(started.error());
  }
  wants_ = std::move(*started);
  host_.Notify([&](WasmHostObserver& observer) { observer.Started(name_, path_, reloaded); });
  if (map_) {
    ListenToPlayers();
    ListenToCombat();
    world_due_ = true;
  }
  return {};
}

void WasmPlugin::Hold(bool held) {
  if (held == held_) {
    return;
  }
  held_ = held;
  host_.Notify([&](WasmHostObserver& observer) { observer.Held(name_, held); });
}

std::expected<void, std::string> WasmPlugin::Reload(Build build) {
  if (held_) {
    waiting_ = std::move(build);
    Log("the new build waits until the running one releases its hold");
    return {};
  }

  // The running instance is on the stack while it handles an event, as when a
  // service it calls reloads it. While it is being halted, another mod that
  // hears of it may reload it. Either way the next frame starts the new build.
  if (sending_ || halting_) {
    waiting_ = std::move(build);
    return {};
  }

  // The host brought a new build, so what the old one logged is not held
  // against it.
  log_->Renew();

  // Load the new build first, so a broken one leaves the old one running.
  auto instance = Instantiate(build);
  if (!instance) {
    return std::unexpected(instance.error());
  }

  return Succeed(std::move(*instance), std::move(build));
}

std::expected<void, std::string> WasmPlugin::Succeed(std::unique_ptr<wasm::Instance> instance,
                                                     std::optional<Build> build) {
  if (instance_) {
    Halt();
  }
  successor_ = Successor{.instance = std::move(instance),
                         .build = std::move(build),
                         .until = std::chrono::steady_clock::now() + kDepartWait};
  return Arrive();
}

std::expected<void, std::string> WasmPlugin::Arrive() {
  // Wait for a removed bot to leave, unless the start is overdue.
  if (game_.Departing()) {
    if (std::chrono::steady_clock::now() < successor_->until) {
      return {};
    }
    Log("starts while a bot it removed has not left yet");
  }

  // Attach the successor and start it.
  auto successor = std::move(*successor_);
  successor_.reset();
  if (successor.build) {
    Attach(std::move(successor.instance), std::move(*successor.build));
  } else {
    instance_ = std::move(successor.instance);
  }
  return Begin(true);
}

void WasmPlugin::Halt() {
  // Removing what the mod placed raises events other mods hear.
  const Working working(*this);
  const bool nested = std::exchange(halting_, true);

  // The hold ends with the instance that took it, and its calls are reported
  // before the next build makes any.
  Hold(false);
  ReportCalls();
  if (movement_) {
    static_cast<void>(host_.game.StepWith(this, {}, nullptr, nullptr));
  }

  // The game's own definitions come back, and the next instance writes its
  // build's changes again.
  tuning_.Undo();

  // Drop the movement, the subscriptions, the started service calls and
  // console variable queries, and the game state.
  service_calls_.Drop();
  DropConvarQueries();
  workers_.clear();
  host_.Notify([&](WasmHostObserver& observer) { observer.Halted(name_); });
  movement_.reset();
  hero_slots_.clear();
  Unsubscribe();
  wants_.Clear();
  game_.Clear();

  // Reset every player's interface.
  ui::Change reset;
  reset.set_reset(true);
  // Return outstanding documents before the forms and their ids disappear.
  for (const auto& [slot, control] : ui_.DocumentControls()) {
    host_.documents.Cancel(slot, control);
  }
  for (const auto slot : ui_.Clear()) {
    ShowUi(slot, reset);
  }

  // Release the instance last, since the steps above may still reach it.
  instance_.reset();
  halting_ = nested;
}

void WasmPlugin::Stop() {
  // Drop the build that would start next and the restart command.
  successor_.reset();
  offer_.Withdraw();
  restart_command_.Reset();

  // Stop the mod, hand on every player's metrics and drop the handoff state.
  world_.Reset();
  Halt();
  waiting_.reset();
  while (!tallies_.empty()) {
    HandOn(tallies_.begin()->first);
  }
  handoff_.Clear();
}

void WasmPlugin::Tick() {
  const Working working(*this);

  // Tell the mod about each of its documents that ran out of time.
  if (instance_) {
    for (const auto& expired :
         ui_.ExpireDocuments(host_.documents, wasm::UiDocuments::Clock::now())) {
      static_cast<void>(mod_.UiDocument(expired));
    }
  }

  // Replace the instance outside the mod's own calls.
  ReplaceInstance();
  FollowOffer();

  // Tell the mod of its world on the world's first frame: the server starts
  // a world before it can take the objects a mod creates there, and a
  // particle created from the startup crashes the server.
  if (std::exchange(world_due_, false)) {
    World();
  }

  // Report the mod's calls once a period.
  if (const auto now = std::chrono::steady_clock::now(); now - calls_reported_ >= kCallsPeriod) {
    ReportCalls();
  }

  // End the started service calls and console variable queries that
  // ended, which need no game.
  DeliverServiceReplies();
  DeliverConvarAnswers();

  // Run the game's frame work, and deliver the frame to a mod that wants it.
  if (GameOpen()) {
    const auto played = std::chrono::steady_clock::now();
    Play();
    play_.Add(std::chrono::steady_clock::now() - played);
  }

  // A mod that wants joins but not frames hears them on the frame they
  // happen; a frame reports them before the mod sees it.
  if (wants_.joins() && !wants_.frames()) {
    ReportPlayers();
  }
  if (WantsFrames()) {
    DeliverFrame();
  }
}

void WasmPlugin::ReplaceInstance() {
  // A build that waited for the hold's release replaces the running one.
  if (waiting_ && !held_) {
    auto build = std::move(*waiting_);
    waiting_.reset();
    if (auto reloaded = Reload(std::move(build)); !reloaded) {
      Log("the waiting build did not load: " + reloaded.error());
    }
  }
  if (successor_) {
    if (auto started = Arrive(); !started) {
      Log("did not start: " + started.error());
    }
  }
}

void WasmPlugin::DeliverFrame() {
  // A mod that runs past half of the engine thread skips frames, so no
  // player times out behind it. A mod reads the game clock, so a skipped
  // frame delays its work without losing it.
  const auto began = std::chrono::steady_clock::now();
  const bool due = pacer_.Due(began);
  skipped_.Due(!due);
  if (!due) {
    return;
  }
  wasm::FrameEvent frame;
  if (WorldOpen()) {
    Observe(frame);
    observe_.Add(std::chrono::steady_clock::now() - began);
  }
  frame.set_budget_microseconds(FrameBudget());
  static_cast<void>(mod_.Frame(frame));

  // Charge the frame to the frames after it, and report those it cost.
  const auto ended = std::chrono::steady_clock::now();
  const auto spent = ended - began;
  skipped_.Ran(spent, instance_.get());
  pacer_.Ran(spent, instance_ ? instance_->ProcessorTime() : spent);
  if (const auto report = skipped_.Take(ended)) {
    Log(report->text);
    host_.Notify([&](WasmHostObserver& observer) { observer.SlowFrame(name_, report->slowest); });
  }
}

void WasmPlugin::Play() {
  // Change the server's definitions once per world.
  tuning_.Apply(shipped_.manifest, [this](std::string_view text) { Log(text); });

  // Run the game's frame work.
  game_.Frame();
  Steer();
  DeliverDamaged();
  DeliverCombat();
  DeliverGameEvents();
}

void WasmPlugin::Observe(wasm::FrameEvent& frame) {
  // A host without a game has its own clock, and nothing else to observe.
  if (WithoutGame()) {
    const auto time = engine_->Time();
    frame.set_tick(time.tick);
    frame.set_time_seconds(time.seconds);
    return;
  }

  // A frame without a clock reads tick zero, which stalls every timer a mod
  // keeps, so log each new reason the clock is unreadable.
  if (auto server = host_.game.Server()) {
    if (auto clock = (*server)->ReadClock()) {
      frame.set_tick(static_cast<uint64_t>(clock->tick));
      frame.set_time_seconds(clock->current_time);
      clock_error_.clear();
    } else if (clock.error() != clock_error_) {
      clock_error_ = clock.error();
      Log("the server clock is unreadable: " + clock_error_);
    }
  }

  // Listen to combat once players move, and sample the watched heroes.
  if (map_ && game_.Moving()) {
    ListenToCombat();
  }
  Sample(frame);

  // List the watched controllers in every frame, not once per tick, since a
  // client streams faster than the server ticks.
  game_.Controllers(frame.mutable_controllers());
}

uint32_t WasmPlugin::FrameBudget() const {
  // A mod the flag leaves out gets none.
  if (!host_.budgets.Selects(name_, slug_)) {
    return 0;
  }

  // Share kFrameBudget among the mods that take frames, this one among
  // them. The count walks a handful of mods once a frame.
  const auto sharing = std::ranges::count_if(
      host_.plugins, [](const auto& entry) { return entry.second->WantsFrames(); });
  const auto share = std::max<std::chrono::microseconds>(
      kBudgetFloor, kFrameBudget / std::max<std::ptrdiff_t>(sharing, 1));
  return static_cast<uint32_t>(share.count());
}

bool WasmPlugin::GameOpen() const {
  return engine_ && engine_->Opened();
}

bool WasmPlugin::WithoutGame() const {
  return engine_ && engine_->WithoutGame();
}

std::optional<uint32_t> WasmPlugin::BoardVersion(std::string_view name) const {
  for (const auto& board : shipped_.manifest.boards()) {
    if (board.name() == name) {
      return board.version();
    }
  }
  return std::nullopt;
}

void WasmPlugin::Section::Add(std::chrono::steady_clock::duration spent) {
  ++frames;
  total += spent;
  slowest = std::max(slowest, spent);
}

void WasmPlugin::ReportCalls() {
  calls_reported_ = std::chrono::steady_clock::now();
  if (auto calls = calls_.Take()) {
    host_.Notify([&](WasmHostObserver& observer) { observer.Called(name_, *calls); });
  }

  // Log the host's own frame work around the mod since the last report.
  if (play_.frames > 0) {
    const auto ms = [](std::chrono::steady_clock::duration d) {
      return std::chrono::duration<double, std::milli>(d).count();
    };
    const auto mean = [&](const Section& s) {
      return s.frames == 0 ? 0.0 : ms(s.total) / s.frames;
    };
    log_->Line(name_, std::format("host frame work: play {} frames mean {:.2f} max {:.2f} ms, "
                                  "observe {} frames mean {:.2f} max {:.2f} ms",
                                  play_.frames, mean(play_), ms(play_.slowest), observe_.frames,
                                  mean(observe_), ms(observe_.slowest)));
  }
  play_ = {};
  observe_ = {};
}

void WasmPlugin::Log(std::string_view text) {
  if (const auto kept = log_->Line(name_, text)) {
    host_.Notify([&](WasmHostObserver& observer) { observer.Logged(name_, *kept); });
  }
}

void WasmPlugin::Show(const WasmMessage& message) {
  host_.Notify([&](WasmHostObserver& observer) { observer.Messaged(name_, message); });
}

void WasmPlugin::Failed(std::string_view error) {
  // The observers act on the stop, so they hear of every one.
  const auto reason = log_->Failure(name_, error);
  host_.Notify([&](WasmHostObserver& observer) { observer.Failed(name_, reason); });
}

}  // namespace modlock::wasm
