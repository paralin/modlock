//go:build deps_only

#include "wasm/wasm_plugin.h"

#include <algorithm>
#include <cctype>
#include <chrono>
#include <cstdlib>
#include <format>
#include <iostream>
#include <memory>
#include <ranges>
#include <string_view>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "wasm/definition_changes.h"
#include "wasm/frame_pacer.h"
#include "wasm/text_values.h"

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

// kShedLogPeriod is how often the log reports the frames a slow mod skipped.
constexpr auto kShedLogPeriod = std::chrono::minutes(1);

// Hottest describes the stack with the most samples for the log line that
// reports a slow frame, such as "; hottest hotLoop (mod.js:5), 8 of 9 samples".
// It returns nothing when the frame took no sample.
std::string Hottest(const profile::StackSamples& samples) {
  // A frame without a sampled leaf has nothing to attribute.
  if (samples.stacks().empty() || samples.stacks(0).frames().empty()) {
    return {};
  }
  const auto& stack = samples.stacks(0);
  const auto& leaf = stack.frames(0);
  std::string text =
      std::format("; hottest {}", leaf.function().empty() ? "<anonymous>" : leaf.function());
  if (!leaf.file().empty()) {
    text += std::format(" ({}", leaf.file());
    if (leaf.line() > 0) {
      text += std::format(":{}", leaf.line());
    }
    text += ')';
  }
  return text + std::format(", {} of {} samples", stack.samples(), samples.total());
}

// kRestartCommand is the chat command that restarts a stopped or slow mod,
// alone for every such mod or followed by one mod's name. kWarnPeriod is how
// often the players hear of it, and kOfferWindow how long a slow event keeps
// the restart offered.
constexpr std::string_view kRestartCommand = "restartmod";
constexpr auto kWarnPeriod = std::chrono::minutes(1);
// kCallsPeriod is how often a mod's host calls are reported while it runs.
constexpr auto kCallsPeriod = std::chrono::minutes(1);
constexpr auto kOfferWindow = std::chrono::minutes(5);

// kDepartWait bounds how long a new instance waits for the bots its
// predecessor removed to leave.
constexpr auto kDepartWait = std::chrono::seconds(5);

// Tune writes manifest's definition changes into the loaded server.dll,
// keeping what they overwrite in undo, and returns whether that is done.
// Definitions that have not loaded yet are tried again on a later call.
bool Tune(const wasm::Manifest& manifest, wasm::DefinitionUndo& undo,
          const std::function<void(std::string_view)>& log) {
  // A manifest without definition changes needs no tuning.
  if (manifest.definitions().empty()) {
    return true;
  }

  // Wait for the server and the schema system to load.
  auto image = gameinterop::MappedModuleImage::ForModule(L"server.dll");
  auto schema = gameinterop::ResolveSchemaSystem();
  if (!image || !schema) {
    return false;
  }

  // Change the definitions, log each problem, and report the result once, so
  // a log shows whether the changes reached the game.
  auto problems = wasm::ChangeDefinitions(*image, *schema, "server.dll", manifest.definitions(),
                                          undo, {.addon = ContentAddon(manifest)});
  if (!problems) {
    return false;
  }
  for (const auto& problem : *problems) {
    log("definition change: " + problem);
  }
  log(std::format("definition changes: {} in server.dll, {} problems",
                  manifest.definitions().size(), problems->size()));
  return true;
}

// Untune writes back the game's own definition values that undo keeps, while
// server.dll is still loaded.
void Untune(wasm::DefinitionUndo& undo) {
  // A server already unloaded took its definitions with it.
  if (!gameinterop::MappedModuleImage::ForModule(L"server.dll")) {
    undo = {};
    return;
  }
  undo.Restore();
}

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

std::expected<std::unique_ptr<wasm::Instance>, std::string> WasmPlugin::Instantiate(
    std::span<const uint8_t> module) {
  wasm::Limits limits;
  limits.sample_after = kFrameAllowance;
  return wasm::Instance::Load(host_.runtime, module, limits,
                              [this](const wasm::Call& call) { return Call(call); });
}

bool WasmPlugin::Start() {
  // The mod starts before it hears of any world: a world that is already
  // ready reaches it while it subscribes. Send has logged a failed start.
  if (!Begin(false)) {
    return false;
  }
  if (!WorldOpen()) {
    return true;
  }

  // Player commands need the network system, which loads with the first world.
  auto world = engine_->OnWorld(
      [this](std::string_view) {
        if (GameOpen()) {
          host_.game.WorldStarting();
        }
      },
      [this](std::string_view map) {
        // Record the map and start everything that waits for a world.
        // Hero definitions belong to the world, so the definition
        // changes are written again.
        map_ = std::string(map);
        tuned_ = false;
        combat_unavailable_ = false;

        // Attach game observers to the new world.
        if (GameOpen()) {
          host_.game.WorldReady();
          game_.WorldReady();
        }
        ListenForRestart();
        ListenToPlayers();
        ListenToCombat();
        world_due_ = true;
      });
  if (world) {
    world_.Add(std::move(*world));
  } else {
    Log(std::string("player commands are unavailable: ") + world.error());
  }
  if (auto ending = engine_->OnWorldEnding([this] {
        // The world's hero definitions end with it.
        untuned_.ForgetWorld();
        world_due_ = false;
        game_.WorldEnding();
      })) {
    world_.Add(std::move(*ending));
  } else {
    Log(std::string("world objects may outlive their world: ") + ending.error());
  }
  return true;
}

std::optional<uint32_t> WasmPlugin::BoardVersion(std::string_view name) const {
  for (const auto& board : manifest_.boards()) {
    if (board.name() == name) {
      return board.version();
    }
  }
  return std::nullopt;
}

std::expected<void, std::string> WasmPlugin::Reload(Build build) {
  if (held_) {
    waiting_ = std::move(build);
    Log("the new build waits until the running one releases its hold");
    return {};
  }

  // Load the new build first, so a broken one leaves the old one running.
  auto instance = Instantiate(build.module);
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

std::expected<void, std::string> WasmPlugin::Press(int32_t slot, std::string_view node) {
  // Refuse a press the running mod does not show.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  if (!ui_.IsButton(slot, node)) {
    return std::unexpected(name_ + " shows no button " + std::string(node));
  }

  // Deliver the press to the mod.
  wasm::ui::UiPressEvent event;
  event.set_player(slot);
  event.set_node(std::string(node));
  static_cast<void>(mod_.UiPress(event));
  return {};
}

std::expected<void, std::string> WasmPlugin::Input(int32_t slot, std::string_view line) {
  // Refuse a change the running mod's input cannot hold.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  const auto space = line.find(' ');
  const auto node = line.substr(0, space);
  const auto value = space == std::string_view::npos ? std::string_view() : line.substr(space + 1);
  if (value.starts_with("d:")) {
    if (auto document = ui_.Document(slot, node, value.substr(2), host_.documents,
                                     wasm::UiDocuments::Clock::now())) {
      static_cast<void>(mod_.UiDocument(*document));
    }
    return {};
  }
  auto event = ui_.Input(slot, node, value);
  if (!event) {
    return std::unexpected(name_ + " " + event.error());
  }

  // Deliver the change to the mod.
  static_cast<void>(mod_.UiInput(*event));
  return {};
}

std::expected<void, std::string> WasmPlugin::Action(int32_t slot, std::string_view line) {
  // Refuse a press the running mod's layout did not send.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  auto event = ui_.Action(slot, line, std::chrono::steady_clock::now());
  if (!event) {
    return std::unexpected(name_ + " " + event.error());
  }

  // Deliver the press to the mod.
  static_cast<void>(mod_.UiPress(*event));
  return {};
}

std::expected<void, std::string> WasmPlugin::GameAction(int32_t slot, std::string_view line) {
  // Refuse an action the running mod's root does not follow.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  auto event = ui_.GameAction(slot, line);
  if (!event) {
    return std::unexpected(name_ + " " + event.error());
  }
  static_cast<void>(mod_.UiAction(*event));
  return {};
}

std::expected<void, std::string> WasmPlugin::Overlay(int32_t slot, std::string_view line) {
  // Refuse an overlay the running mod's root does not follow.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  auto event = ui_.Overlay(slot, line);
  if (!event) {
    return std::unexpected(name_ + " " + event.error());
  }
  static_cast<void>(mod_.UiOverlay(*event));
  return {};
}

std::expected<void, std::string> WasmPlugin::Placement(int32_t slot, std::string_view line) {
  // Refuse a placement the running mod's root does not follow.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  auto event = ui_.Placement(slot, line);
  if (!event) {
    return std::unexpected(name_ + " " + event.error());
  }
  static_cast<void>(mod_.UiPlacement(*event));
  return {};
}

std::expected<void, std::string> WasmPlugin::Window(int32_t slot, std::string_view line) {
  // Pass on a window only for a list the player's tree shows; the mod keeps
  // the rows and answers by drawing the window.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  auto window = ui_.Window(slot, line);
  if (!window) {
    return std::unexpected(name_ + " " + window.error());
  }
  static_cast<void>(mod_.UiWindow(*window));
  return {};
}

std::expected<std::string, std::string> WasmPlugin::Serve(const wasm::ServiceCall& call) {
  auto reply = mod_.Serve(call);
  if (!reply) {
    return std::unexpected(reply.error());
  }
  return std::move(*reply->mutable_payload());
}

std::expected<void, std::string> WasmPlugin::Begin(bool reloaded) {
  // A mod whose needed service nobody here provides does not start, and the
  // error names the service.
  for (const auto& service : manifest_.services()) {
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
  game_.StartFreeForAll(manifest_.free_for_all());
  game_.StartContentAddon(ContentAddon(manifest_));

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

void WasmPlugin::Halt() {
  // The hold ends with the instance that took it, and its calls are reported
  // before the next build makes any.
  Hold(false);
  ReportCalls();
  if (movement_) {
    static_cast<void>(host_.game.StepWith(this, {}, nullptr, nullptr));
  }

  // The game's own definitions come back, and the next instance writes its
  // build's changes again.
  Untune(untuned_);
  tuned_ = false;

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
}

void WasmPlugin::ListenForRestart() {
  // Hear "/restartmod" or "/restartmod <mod>", with the prefixes the mod's
  // own commands take.
  if (restart_command_.Active()) {
    return;
  }
  auto chats = engine_->OnChat([this](const gameinterop::NativeChatHook::Message& line) {
    // Read this chat line without retaining the engine callback storage.
    const std::string_view text = line.text;
    if (text.empty() || !std::string_view("/.+-").contains(text.front())) {
      return;
    }
    HearRestart(text.substr(1));
  });
  if (!chats) {
    Log("the restart command is unavailable: " + chats.error());
    return;
  }
  restart_command_ = std::move(*chats);
}

bool WasmPlugin::HearRestart(std::string_view line) {
  // Match the command's name in any case, alone or before a mod's name.
  if (line.size() < kRestartCommand.size() ||
      !std::ranges::equal(line.substr(0, kRestartCommand.size()), kRestartCommand,
                          [](unsigned char a, unsigned char b) { return std::tolower(a) == b; })) {
    return false;
  }
  line.remove_prefix(kRestartCommand.size());
  if (!line.empty() && line.front() != ' ') {
    return false;
  }
  const auto named = line.find_first_not_of(' ');
  return (named == std::string_view::npos || line.substr(named) == name_) && AskRestart();
}

void WasmPlugin::Slowed(std::string_view report) {
  // A slow event holds the server's tick, so the players hear of it at once
  // and may restart a mod that stays stuck.
  Log(std::string("slow: ") + std::string(report));
  host_.Notify([&](WasmHostObserver& observer) { observer.Slowed(name_, report); });
  const auto now = std::chrono::steady_clock::now();
  if (std::holds_alternative<std::monostate>(offer_) || std::holds_alternative<SlowOffer>(offer_)) {
    offer_ = SlowOffer{now + kOfferWindow};
  }
  if (now - warned_at_ >= kWarnPeriod) {
    Warn(std::format("is running slowly. If it seems stuck, type /{} to restart it.",
                     kRestartCommand));
  }
}

void WasmPlugin::Stopped() {
  // A restart runs the mod's start on the engine thread, which a mod that
  // keeps failing would hold, so the players choose when it happens. A
  // restart already asked for still runs on the next frame.
  if (Restarting()) {
    return;
  }
  offer_ = StoppedOffer{};
  Log(std::format("stays stopped until a player types /{}", kRestartCommand));
  Warn(std::format("stopped. Type /{} to start it again.", kRestartCommand));
}

void WasmPlugin::Warn(std::string_view what) {
  // Address each player, since the game's chat goes to one slot at a time.
  warned_at_ = std::chrono::steady_clock::now();
  std::function<void(int32_t, const std::string&)> say;
  if (WithoutGame()) {
    say = [this](int32_t slot, const std::string& text) {
      Show({.slot = slot, .text = text});
    };
  } else if (auto messages = host_.game.Messages()) {
    say = [messages = *messages](int32_t slot, const std::string& text) {
      static_cast<void>(messages->Chat(slot, text));
    };
  } else {
    return;
  }
  const auto& title = manifest_.name().empty() ? name_ : manifest_.name();
  const auto text = std::format("{} {}", title, what);
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const auto player = gameinterop::ConnectionTracker::StateForSlot(slot);
    if (player.occupied && !player.is_bot) {
      say(slot, text);
    }
  }
}

bool WasmPlugin::AskRestart() {
  // Take the request while a restart is offered.
  const auto* slow = std::get_if<SlowOffer>(&offer_);
  const bool offered = std::holds_alternative<StoppedOffer>(offer_) ||
                       std::holds_alternative<RestartAsked>(offer_) ||
                       (slow && std::chrono::steady_clock::now() < slow->until);
  if (offered) {
    offer_ = RestartAsked{};
  }
  return offered;
}

void WasmPlugin::RequestRestart(bool force) {
  // A hold delays the restart unless forced, and force stops a pending one
  // waiting.
  if (force || !held_) {
    offer_ = RestartAsked{};
  } else if (!std::holds_alternative<RestartAsked>(offer_)) {
    offer_ = RestartHeld{};
  }
  Log(std::holds_alternative<RestartHeld>(offer_) ? "restarts once it releases its hold"
                                                  : "restarts on the next frame");
}

void WasmPlugin::Withdraw() {
  offer_ = std::monostate{};
}

void WasmPlugin::Restart() {
  // A successor already on its way is the restart.
  Withdraw();
  if (successor_) {
    return;
  }

  // A build that waits for a forced-out hold starts in its place, so the mod
  // starts once and runs its newest build.
  if (waiting_) {
    auto build = std::move(*waiting_);
    waiting_.reset();
    auto instance = Instantiate(build.module);
    if (instance) {
      if (auto started = Succeed(std::move(*instance), std::move(build)); !started) {
        Log("did not restart: " + started.error());
      }
      return;
    }
    Log("the waiting build did not load: " + instance.error());
  }

  // A build that no longer instantiates stays stopped, still offered, and
  // clears what a running instance placed and shows, as a reload does.
  auto instance = Instantiate(module_);
  if (!instance) {
    if (instance_) {
      Halt();
    }
    Failed("did not restart: " + instance.error());
    Stopped();
    return;
  }

  // Start it in the running world; Send stops it again if it fails.
  if (auto started = Succeed(std::move(*instance), std::nullopt); !started) {
    Log("did not restart: " + started.error());
  }
}

void WasmPlugin::World() {
  // Restart movement and tell the mod the world began.
  Move();
  floor_known_ = false;
  wasm::WorldEvent event;
  event.set_map(*map_);
  static_cast<void>(mod_.World(event));
}

bool WasmPlugin::GameOpen() const {
  return engine_ && engine_->Opened();
}

bool WasmPlugin::WithoutGame() const {
  return engine_ && engine_->WithoutGame();
}

void WasmPlugin::Play() {
  // Change the server's definitions once per world.
  if (!tuned_) {
    tuned_ = Tune(manifest_, untuned_, [this](std::string_view text) { Log(text); });
  }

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

void WasmPlugin::Tick() {
  // Tell the mod about each of its documents that ran out of time.
  if (instance_) {
    for (const auto& expired :
         ui_.ExpireDocuments(host_.documents, wasm::UiDocuments::Clock::now())) {
      static_cast<void>(mod_.UiDocument(expired));
    }
  }

  // A build that waited for the hold's release replaces the running one
  // outside the mod's own calls.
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

  // Restart the mod when asked and no hold delays it, or remind players a
  // stopped mod stopped.
  if (std::holds_alternative<RestartAsked>(offer_) ||
      (std::holds_alternative<RestartHeld>(offer_) && !held_)) {
    Restart();
  } else if (std::holds_alternative<StoppedOffer>(offer_) &&
             std::chrono::steady_clock::now() - warned_at_ >= kWarnPeriod) {
    Warn(std::format("stopped. Type /{} to start it again.", kRestartCommand));
  }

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
  if (!wants_.frames() || !instance_) {
    return;
  }

  // A mod that runs past half of the engine thread skips frames, so no
  // player times out behind it. A mod reads the game clock, so a skipped
  // frame delays its work without losing it.
  const auto began = std::chrono::steady_clock::now();
  ++paced_;
  if (!pacer_.Due(began)) {
    ++skipped_;
    return;
  }
  wasm::FrameEvent frame;
  if (WorldOpen()) {
    Observe(frame);
    observe_.Add(std::chrono::steady_clock::now() - began);
  }
  frame.set_budget_microseconds(FrameBudget());
  static_cast<void>(mod_.Frame(frame));

  // Charge the frame to the frames after it. The slowest frame keeps its
  // processor time report, since time the engine thread spent waiting, as
  // on a page fault or a lock, is in the frame but not in its report.
  const auto ended = std::chrono::steady_clock::now();
  const auto spent = ended - began;
  if (spent > slowest_ && instance_) {
    slowest_ = spent;
    slowest_report_ = instance_->Report();
    slowest_frame_ = instance_->Describe();
  }
  pacer_.Ran(spent);

  // Log the skipped frames at most once a period.
  if (skipped_ > 0 && ended - shed_logged_ >= kShedLogPeriod) {
    // Report the count and the slowest frame, then count afresh.
    const auto slowest = std::chrono::duration_cast<std::chrono::milliseconds>(slowest_);
    slowest_frame_.set_skipped(skipped_);
    slowest_frame_.set_frames(paced_);
    Log(std::format("skipped {} of {} frames to repay slow ones; the slowest took {} ms: {}{}",
                    skipped_, paced_, slowest.count(), slowest_report_,
                    Hottest(slowest_frame_.samples())));
    host_.Notify([&](WasmHostObserver& observer) { observer.SlowFrame(name_, slowest_frame_); });
    slowest_frame_.Clear();
    skipped_ = 0;
    paced_ = 0;
    slowest_ = {};
    shed_logged_ = ended;
  }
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

void WasmPlugin::Stop() {
  // Drop the waiting builds and the restart command.
  waiting_.reset();
  successor_.reset();
  Withdraw();
  restart_command_.Reset();

  // Stop the mod, hand on every player's metrics and drop the handoff state.
  world_.Reset();
  Halt();
  while (!tallies_.empty()) {
    HandOn(tallies_.begin()->first);
  }
  handoff_.clear();
  handoff_players_.clear();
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
    std::cerr << std::format(
        "[{}] host frame work: play {} frames mean {:.2f} max {:.2f} ms, observe {} frames mean "
        "{:.2f} max {:.2f} ms\n",
        name_, play_.frames, mean(play_), ms(play_.slowest), observe_.frames, mean(observe_),
        ms(observe_.slowest));
  }
  play_ = {};
  observe_ = {};
}

void WasmPlugin::Log(std::string_view text) {
  std::cerr << '[' << name_ << "] " << text << '\n';
  host_.Notify([&](WasmHostObserver& observer) { observer.Logged(name_, text); });
}

void WasmPlugin::Show(const WasmMessage& message) {
  host_.Notify([&](WasmHostObserver& observer) { observer.Messaged(name_, message); });
}

void WasmPlugin::Failed(std::string_view error) {
  std::cerr << '[' << name_ << "] " << error << '\n';
  host_.Notify([&](WasmHostObserver& observer) { observer.Failed(name_, error); });
}

}  // namespace modlock::wasm
