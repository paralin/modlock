//go:build deps_only

#include <algorithm>
#include <array>
#include <cctype>
#include <format>
#include <string>
#include <string_view>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "wasm/build.h"
#include "wasm/wasm_plugin.h"

namespace modlock::wasm {

namespace {

// kPressCommand starts the console command a player's game sends when they
// press a mod's button: "modlockpress <mod> <node>". The engine names the
// player who sent it, so a press reaches the mod from any player's game.
constexpr std::string_view kPressCommand = "modlockpress ";

// kInputCommand starts the console command a player's game sends when they
// change an input in a mod's interface: "modlockinput <mod> <node> <value>",
// with the value as UiTrees::Input reads it.
constexpr std::string_view kInputCommand = "modlockinput ";

// kActionCommand starts the console command a mod's layout script sends to
// press back to its mod: "modlockaction <mod> <node> <action> [payload]",
// with the rest as UiTrees::Action reads it.
constexpr std::string_view kActionCommand = "modlockaction ";

// kGameActionCommand starts the console command a player's game sends at
// each phase of a game action the mod's root follows: "modlockgame <mod>
// <action> <phase>", as UiTrees::GameAction reads it.
constexpr std::string_view kGameActionCommand = "modlockgame ";

// kOverlayCommand starts the console command a player's game sends when a
// different stock overlay holds the player's input: "modlockoverlay <mod>
// <overlay>", as UiTrees::Overlay reads it.
constexpr std::string_view kOverlayCommand = "modlockoverlay ";

// kPlacementCommand starts the console command a player's game sends when the
// placement a mod's root follows changes: "modlockplacement <mod> <report>", as
// UiTrees::Placement reads the report.
constexpr std::string_view kPlacementCommand = "modlockplacement ";

// kWindowCommand starts the console command a player's game sends when the
// run of a list's rows near its visible box changes: "modlockwindow <mod>
// <node> <first> <count>", as UiTrees::Window reads the rest.
constexpr std::string_view kWindowCommand = "modlockwindow ";

// kLanguageCommand starts the console command a player's game sends when
// reporting its normalized BCP-47 language tag: "modlocklang <tag>".
constexpr std::string_view kLanguageCommand = "modlocklang ";

// kHandoffLimit is the most bytes of handoff state a mod holds for the game
// or for one player.
constexpr size_t kHandoffLimit = 64 * 1024;

}  // namespace

std::expected<wasm::Reply, std::string> WasmPlugin::Send(const wasm::Call& call) {
  // Every event after Start sees the current players, which the report
  // before it carries; a nested event is refused, so it reports nothing. The
  // report's own events go without one.
  if (!sending_ && call.method() != "Start" && call.method() != "PlayersChanged" &&
      call.method() != "PlayerJoined" && call.method() != "PlayerLeft" &&
      call.method() != "PlayerAway" && call.method() != "PlayerReturned") {
    ReportPlayers();
  }
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }

  // An event about a player the mod does not serve never reaches it.
  if (!scope_.Hears(call)) {
    return wasm::Reply();
  }
  const bool nested = std::exchange(sending_, true);
  auto reply = instance_->Deliver(call);
  sending_ = nested;
  if (!reply) {
    // A failed mod stops alone; a refused nested event leaves it running.
    if (instance_->Failure()) {
      Failed("stopped: " + reply.error());
      Halt();
      Stopped();
    }
    return reply;
  }

  // A handler's error goes to the service's caller, or else to the log. A
  // build from before PlayersChanged answers that it has no such method,
  // which it says at every report, so the report's error is not logged.
  if (!reply->error().empty() && call.method() != "Serve" && call.method() != "PlayersChanged") {
    Log(reply->error());
  }
  if (instance_->Slow()) {
    Slowed(instance_->Report());
  }
  return reply;
}

void WasmPlugin::ReportPlayers() {
  // Leaves that came during an event go first, since the players are gone.
  for (auto& left : std::exchange(deferred_leaves_, {})) {
    static_cast<void>(mod_.PlayerLeft(left));
  }

  // Report only a changed set of players.
  if (!WorldOpen() || !instance_) {
    return;
  }
  const auto revision = std::tuple(gameinterop::ConnectionTracker::Revision(), host_.roles_revision,
                                   host_.languages_revision);
  if (reported_ == revision) {
    return;
  }

  // Mark it heard first, so a build that refuses the report gets it once
  // per change rather than before every event.
  reported_ = revision;

  // The report lists the players as the mod's Players call does.
  auto players = game_.Calls().players->Players();
  if (!players) {
    return;
  }
  scope_.Keep(*players->mutable_players());

  // When join events are subscribed, emit PlayerLeft before PlayersChanged (so
  // leaves precede the snapshot that removes the player), and emit joins,
  // aways, and returns afterward (so they follow the snapshot that reflects
  // them).
  Attendance::Changes changes;
  if (wants_.joins()) {
    changes = attendance_.Reconcile(players->players());
  }
  for (const auto& left : changes.left) {
    static_cast<void>(mod_.PlayerLeft(left));
  }
  wasm::players::PlayersChangedEvent event;
  *event.mutable_players() = std::move(*players->mutable_players());
  static_cast<void>(mod_.PlayersChanged(event));
  for (const auto& joined : changes.joined) {
    static_cast<void>(mod_.PlayerJoined(joined));
  }
  for (const auto& away : changes.away) {
    static_cast<void>(mod_.PlayerAway(away));
  }
  for (const auto& returned : changes.returned) {
    static_cast<void>(mod_.PlayerReturned(returned));
  }
}

bool WasmPlugin::Command(int32_t slot, std::string_view raw_line) {
  // A command's name does not depend on case, so "/RESTART" is "/restart".
  // Only the name changes: its arguments keep the case the player typed.
  std::string lowered(raw_line);
  const auto name_end = std::min(lowered.find(' '), lowered.size());
  std::transform(lowered.begin(), lowered.begin() + name_end, lowered.begin(),
                 [](unsigned char c) { return static_cast<char>(std::tolower(c)); });
  const std::string_view line = lowered;

  // A player the mod does not serve neither presses its buttons nor reaches
  // its commands.
  if (!scope_.Serves(slot)) {
    return false;
  }

  // A press names its mod's build; the other mods leave it alone and never
  // see it. Instances of one build serve different players, so the scope
  // above already kept the press to the player's own instance.
  if (line.starts_with(kPressCommand)) {
    // A press names this mod, then its command.
    const auto pressed = line.substr(kPressCommand.size());
    const auto space = pressed.find(' ');
    if (space == std::string_view::npos || pressed.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = Press(slot, pressed.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }
  if (line.starts_with(kInputCommand)) {
    // A change names this mod, then its input and the value.
    const auto changed = line.substr(kInputCommand.size());
    const auto space = changed.find(' ');
    if (space == std::string_view::npos || changed.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = Input(slot, changed.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }

  if (line.starts_with(kActionCommand)) {
    // A layout's press names this mod, then its layout, action and payload.
    const auto sent = line.substr(kActionCommand.size());
    const auto space = sent.find(' ');
    if (space == std::string_view::npos || sent.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = Action(slot, sent.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }

  if (line.starts_with(kGameActionCommand)) {
    // A game action names this mod, then the action and its phase.
    const auto sent = line.substr(kGameActionCommand.size());
    const auto space = sent.find(' ');
    if (space == std::string_view::npos || sent.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = GameAction(slot, sent.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }

  if (line.starts_with(kOverlayCommand)) {
    // An overlay report names this mod, then the overlay.
    const auto sent = line.substr(kOverlayCommand.size());
    const auto space = sent.find(' ');
    if (space == std::string_view::npos || sent.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = Overlay(slot, sent.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }

  if (line.starts_with(kPlacementCommand)) {
    // A placement report names this mod, then what changed.
    const auto sent = line.substr(kPlacementCommand.size());
    const auto space = sent.find(' ');
    if (space == std::string_view::npos || sent.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = Placement(slot, sent.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }

  if (line.starts_with(kWindowCommand)) {
    // A window names this mod, then the list and its rows.
    const auto sent = line.substr(kWindowCommand.size());
    const auto space = sent.find(' ');
    if (space == std::string_view::npos || sent.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = Window(slot, sent.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }

  if (line.starts_with(kLanguageCommand)) {
    // A language report applies to the player across every running mod.
    const auto tag = NormalizeLocale(line.substr(kLanguageCommand.size()));
    if (!tag.empty() && host_.Language(slot) != tag) {
      host_.languages[slot] = tag;
      ++host_.languages_revision;
      for (const auto& [name, plugin] : host_.plugins) {
        if (plugin) {
          plugin->OnPlayerLanguageChanged(slot, tag);
        }
      }
    }
    return true;
  }

  // Then the free for all, then the mod, may claim the command.
  if (game_.FreeForAllCommand(line)) {
    return true;
  }
  wasm::CommandEvent event;
  event.set_player(slot);
  event.set_line(std::string(line));
  auto result = mod_.Command(event);
  return result && result->claimed();
}

void WasmPlugin::Chat(const gameinterop::NativeChatHook::Message& line) {
  wasm::ChatEvent event;
  event.set_player(line.slot);
  event.set_text(line.text);
  event.set_all(line.all);
  event.set_lane(line.lane);
  static_cast<void>(mod_.Chat(event));
}

bool WasmPlugin::Ping(const gameinterop::NativePingFilter::Ping& ping, uint64_t& voice_muted) {
  wasm::PingEvent event;
  event.set_player(ping.slot);
  switch (ping.kind) {
    case gameinterop::NativePingFilter::Kind::kMap:
      event.set_kind(wasm::PING_KIND_MAP);
      break;
    case gameinterop::NativePingFilter::Kind::kWheel:
      event.set_kind(wasm::PING_KIND_WHEEL);
      break;
    case gameinterop::NativePingFilter::Kind::kQuickResponse:
      event.set_kind(wasm::PING_KIND_QUICK_RESPONSE);
      break;
    case gameinterop::NativePingFilter::Kind::kAbility:
      event.set_kind(wasm::PING_KIND_ABILITY);
      break;
  }
  event.set_option(ping.option);
  event.set_concept_(ping.concept_value);

  // A ping that arrives while the mod runs, or that a mod which cannot
  // answer hears, goes out unchanged.
  auto result = mod_.Ping(event);
  if (!result) {
    return false;
  }
  for (const auto slot : result->mute_voice()) {
    if (gameinterop::IsPlayerSlot(slot)) {
      voice_muted |= uint64_t{1} << slot;
    }
  }
  return result->block();
}

void WasmPlugin::ShowUi(int32_t slot, const ui::Change& change) {
  host_.Notify([&](WasmHostObserver& observer) { observer.Ui(name_, slot, change); });
}

void WasmPlugin::Leave(int32_t slot, std::optional<int32_t> reason) {
  // The mod hears the leave while the player's slot and hero still read,
  // or after its current event, which a nested event cannot interrupt.
  if (auto left = attendance_.Leave(slot, reason)) {
    if (sending_) {
      deferred_leaves_.push_back(std::move(*left));
    } else {
      static_cast<void>(mod_.PlayerLeft(*left));
    }
  }

  // Hand on the player's metrics and drop their state.
  HandOn(slot);
  handoff_players_.erase(slot);
  game_.Leave(slot);
  DropUi(slot);
}

void WasmPlugin::Away(int32_t slot) {
  // An away player's client lost its interface; the mod draws it again when
  // they return. The seat keeps everything else.
  DropUi(slot);
}

void WasmPlugin::DropUi(int32_t slot) {
  // Forget the player's interface, and reset what observers drew of it.
  host_.documents.Cancel(slot, ui_.DocumentControl(slot));
  if (!ui_.Drop(slot)) {
    return;
  }
  ui::Change reset;
  reset.set_reset(true);
  ShowUi(slot, reset);
}

bool PluginGame::Serves(int32_t slot) const {
  return plugin_.Scoped().Serves(slot);
}

std::string PluginGame::Mod() const {
  return plugin_.Name();
}

void WasmPlugin::Scope(WasmScope scope) {
  // Each seat the old scope served and the new one does not leaves the mod.
  PlayerScope next;
  next.Limit(std::move(scope));
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
    if (scope_.Serves(slot) && !next.Serves(slot) && (state.occupied || state.away)) {
      Leave(slot, std::nullopt);
    }
  }

  // The mod hears its new players before its next event, and steps them
  // from the next tick.
  scope_ = std::move(next);
  reported_.reset();
  if (scope_.Limited()) {
    host_.game.ScopeMovement(&scope_, name_, [this](int32_t slot) { return scope_.Serves(slot); });
  } else {
    host_.game.ScopeMovement(&scope_, {}, nullptr);
  }
  host_.game.Rescope();

  // Hide its players if it plays apart.
  if (auto apart = game_.Apart(scope_.Apart()); !apart) {
    Log("players cannot be kept apart: " + apart.error());
  }

  // A limited mod rules hits even when it wants none, so listen again with
  // the new scope.
  combat_.Reset();
  combat_unavailable_ = false;
  adjusted_.reset();
  if (map_) {
    ListenToCombat();
  }
}

wasm::Reply WasmPlugin::Call(const wasm::Call& call) {
  // A mod that serves some players reaches only them.
  const auto began = std::chrono::steady_clock::now();
  wasm::Reply reply;
  const auto refused = scope_.Refuse(call);
  if (!refused.empty()) {
    reply.set_error(refused);
  } else {
    reply = wasm::Dispatch(WithoutGame() ? game_.StandInCalls() : game_.Calls(GameOpen()), call);
  }

  // Its player list holds only its players.
  if (scope_.Limited() && call.method() == "Players" && reply.error().empty()) {
    players::PlayersResponse players;
    if (players.ParseFromString(reply.response())) {
      scope_.Keep(*players.mutable_players());
      reply.set_response(players.SerializeAsString());
    }
  }

  // Count the call with its elapsed microseconds, and report a failed one in
  // the server log too.
  const auto elapsed = std::chrono::duration_cast<std::chrono::microseconds>(
      std::chrono::steady_clock::now() - began);
  calls_.Count(call, reply, !refused.empty(),
               elapsed.count() > 0 ? static_cast<uint64_t>(elapsed.count()) : 0);
  if (WithoutGame() && reply.error() == kNoGame) {
    if (absent_calls_.insert(call.method()).second) {
      Log(call.method() + " needs the game, which is not running; it answers empty");
    }
    reply.clear_error();
  }
  if (!reply.error().empty()) {
    Log(reply.error());
  }
  return reply;
}

void WasmPlugin::OnPlayerLanguageChanged(int32_t slot, std::string_view language) {
  if (auto diff = ui_.Relocalize(slot, language); diff.has_value()) {
    ShowUi(slot, *diff);
  }
  if (!instance_ || !WorldOpen()) {
    return;
  }
  wasm::players::PlayerLanguageChangedEvent event;
  event.set_player(slot);
  event.set_language(std::string(language));
  static_cast<void>(mod_.PlayerLanguageChanged(event));
}

std::expected<void, std::string> WasmPlugin::ApplyUi(const wasm::ui::UiRequest& request) {
  const auto slot = request.player();
  const auto previous = ui_.DocumentControl(slot);
  std::optional<ui::Change> stamped;
  if (auto applied = ui_.Apply(slot, request.change(), &stamped, host_.Language(slot)); !applied) {
    return applied;
  }
  if (previous != ui_.DocumentControl(slot)) {
    host_.documents.Cancel(slot, previous);
  }
  ShowUi(slot, stamped ? *stamped : request.change());
  return {};
}

std::expected<wasm::ServiceReply, std::string> WasmPlugin::CallService(
    const wasm::ServiceCall& call) {
  // Find the service, ask it, and wrap its answer.
  auto found = host_.extensions.find(call.service());
  if (found == host_.extensions.end()) {
    if (host_.late_extensions.contains(call.service())) {
      return std::unexpected("the service " + call.service() +
                             " answers only calls started with StartServiceCall");
    }
    return std::unexpected("this host provides no service " + call.service());
  }
  auto answer = found->second(name_, call.method(), call.payload());
  if (!answer) {
    return std::unexpected(answer.error());
  }
  wasm::ServiceReply reply;
  reply.set_payload(std::move(*answer));
  return reply;
}

std::expected<wasm::ServiceCallStarted, std::string> WasmPlugin::StartServiceCall(
    const wasm::StartServiceCallRequest& request) {
  // Number the call; a mod holding too many is refused at once.
  auto started = service_calls_.Start(std::chrono::milliseconds(request.timeout_milliseconds()));
  if (!started) {
    return std::unexpected(started.error());
  }
  wasm::ServiceCallStarted reply;
  reply.set_call(started->call);

  // Hand the call to the service's late extension, or answer it now from
  // its extension. A service nobody provides is never asked.
  const auto& service = request.service();
  if (service == wasm::kWorkerService && host_.workers.Selects(name_, slug_)) {
    PostToWorker(request.method(), request.payload(), std::move(started->reply));
  } else if (auto late = host_.late_extensions.find(service); late != host_.late_extensions.end()) {
    late->second(name_, request.method(), request.payload(), std::move(started->reply));
  } else if (auto found = host_.extensions.find(service); found != host_.extensions.end()) {
    started->reply(found->second(name_, request.method(), request.payload()));
  } else {
    service_calls_.Fail(started->call, wasm::SERVICE_FAILURE_UNAVAILABLE,
                        "this host provides no service " + service);
  }
  return reply;
}

std::expected<wasm::players::ConvarQueryStarted, std::string> WasmPlugin::StartConvarQuery(
    const wasm::players::StartConvarQueryRequest& request) {
  if (WithoutGame()) {
    return std::unexpected(std::string(kNoGame));
  }

  // The host installs its queries on the first one a mod starts.
  auto queries = host_.game.ConvarQueries();
  if (!queries) {
    return std::unexpected(queries.error());
  }
  auto query =
      convar_queries_.Start(wasm::ConvarAsker::Of(**queries), request.player(), request.name(),
                            std::chrono::milliseconds(request.timeout_milliseconds()));
  if (!query) {
    return std::unexpected(query.error());
  }
  wasm::players::ConvarQueryStarted started;
  started.set_query(*query);
  return started;
}

void WasmPlugin::PostToWorker(const std::string& script, std::string payload, WasmReply reply) {
  // Start the worker the first request names, from the script the mod
  // ships, and again after its store trapped on a request.
  auto found = workers_.find(script);
  if (found != workers_.end() && found->second->Trapped()) {
    workers_.erase(found);
    found = workers_.end();
  }
  if (found == workers_.end()) {
    // A worker's script runs in the interpreter of the mod's language: the
    // mod's own module when it is interpreted, which the worker takes as a
    // copy, and QuickJS for a compiled mod, whose module runs no other
    // script. The worker reads the script and the interpreter on its thread.
    wasm::Worker::ModuleSource module;
    if (manifest_.runtime() == wasm::Manifest::RUNTIME_WASM) {
      module = [interpreters = host_.interpreters] {
        return wasm::ReadInterpreter(wasm::Manifest::RUNTIME_QUICKJS, interpreters);
      };
    } else {
      module = [copy = module_]() mutable -> std::expected<std::vector<uint8_t>, std::string> {
        return std::move(copy);
      };
    }
    found = workers_
                .emplace(script,
                         std::make_unique<wasm::Worker>(host_.runtime, std::move(module), script,
                                                        Files(), name_ + " worker " + script))
                .first;
  }
  found->second->Post(std::move(payload), std::move(reply));
}

std::expected<std::string, std::string> WasmPlugin::PlayerSetting(int32_t slot,
                                                                  std::string_view key) {
  const auto* setting = wasm::FindSetting(manifest_, key);
  if (!setting) {
    return std::unexpected("mod.json declares no setting " + std::string(key));
  }
  if (const auto steam_id = SteamId(slot); steam_id != 0) {
    if (auto kept = host_.settings->Value(name_, steam_id, key)) {
      if (auto value = wasm::Canonical(*setting, *kept)) {
        return *value;
      }
    }
  }
  return wasm::DefaultValue(*setting);
}

std::expected<void, std::string> WasmPlugin::SetPlayerSetting(int32_t slot, std::string_view key,
                                                              std::string_view value) {
  // Keep only a value the manifest declares, for a player with an account.
  const auto* setting = wasm::FindSetting(manifest_, key);
  if (!setting) {
    return std::unexpected("mod.json declares no setting " + std::string(key));
  }
  const auto canonical = wasm::Canonical(*setting, value);
  if (!canonical) {
    return std::unexpected(std::string(value) + " is not a value of setting " + std::string(key));
  }
  if (const auto steam_id = SteamId(slot); steam_id != 0) {
    host_.settings->Store(name_, steam_id, key, *canonical);
  }
  return {};
}

void WasmPlugin::SettingChanged(uint64_t steam_id, std::string_view key, std::string_view value) {
  // Deliver only a declared value to a running mod.
  const auto* setting = wasm::FindSetting(manifest_, key);
  if (!instance_ || !setting || steam_id == 0) {
    return;
  }
  const auto canonical = wasm::Canonical(*setting, value);
  if (!canonical) {
    return;
  }

  // Tell the mod for each slot the player holds.
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    // Send the change to this slot when the player holds it.
    if (SteamId(slot) != steam_id) {
      continue;
    }
    wasm::settings::SettingChangedEvent event;
    event.set_player(slot);
    event.set_key(std::string(key));
    event.set_value(*canonical);
    static_cast<void>(mod_.SettingChanged(event));
  }
}

std::expected<void, std::string> WasmPlugin::AddMetric(int32_t slot, std::string_view name,
                                                       double value, std::string_view label) {
  // Count only a declared metric and label, for a player with an account.
  const auto* metric = wasm::FindMetric(manifest_, name);
  if (!metric) {
    return std::unexpected("mod.json declares no metric " + std::string(name));
  }
  if (!wasm::Labeled(*metric, label)) {
    return std::unexpected(std::string(label) + " is not a label of metric " + std::string(name));
  }
  const auto steam_id = SteamId(slot);
  if (steam_id == 0) {
    return {};
  }

  // A new player in the slot starts their own totals.
  if (auto found = tallies_.find(slot);
      found != tallies_.end() && found->second.first != steam_id) {
    HandOn(slot);
  }
  auto& [account, tally] = tallies_[slot];
  account = steam_id;
  tally.Add(*metric, label, value);
  return {};
}

std::expected<void, std::string> WasmPlugin::Handoff(std::optional<int32_t> slot,
                                                     std::string text) {
  // Refuse state past the limit, which the mod's memory limit does not cover.
  if (text.size() > kHandoffLimit) {
    return std::unexpected(std::format("handoff state of {} bytes passes the limit of {}",
                                       text.size(), kHandoffLimit));
  }

  // Hold the game's state, or the player's with their account.
  if (!slot) {
    handoff_ = std::move(text);
    return {};
  }
  const auto steam_id = SteamId(*slot);
  if (steam_id == 0 || text.empty()) {
    handoff_players_.erase(*slot);
    return {};
  }
  handoff_players_.insert_or_assign(*slot, std::pair{steam_id, std::move(text)});
  return {};
}

std::string WasmPlugin::HandedOff(std::optional<int32_t> slot) const {
  // A player reads only what was handed off for their own account in the slot.
  if (!slot) {
    return handoff_;
  }
  const auto found = handoff_players_.find(*slot);
  if (found == handoff_players_.end() || found->second.first != SteamId(*slot)) {
    return {};
  }
  return found->second.second;
}

void WasmPlugin::HandOn(int32_t slot) {
  // Take the player's tally.
  auto found = tallies_.find(slot);
  if (found == tallies_.end()) {
    return;
  }
  auto [steam_id, tally] = std::move(found->second);
  tallies_.erase(found);
  if (tally.Empty()) {
    return;
  }

  // Keep it, or log it without a metrics store.
  if (host_.metrics) {
    host_.metrics->Keep(name_, steam_id, tally.Totals());
  } else {
    Log("metrics for " + std::to_string(steam_id) + ": " + tally.Text());
  }
}

uint64_t WasmPlugin::SteamId(int32_t slot) {
  const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
  return state.occupied && !state.is_bot ? state.xuid : 0;
}

PluginGame::PluginGame(WasmPlugin& plugin, Mods& host, EngineHost* engine)
    : Game(host.game, engine),
      plugin_(plugin),
      host_(host),
      stand_in_(
          *Calls().players, [this](const WasmMessage& message) { plugin_.Show(message); },
          [this](std::string_view text) { plugin_.Log(text); }) {}

wasm::HostCalls PluginGame::Calls(bool game_open) {
  if (!game_open) {
    return {.plugin = this, .absent = kNoGame};
  }
  auto calls = Calls();
  calls.plugin = this;
  return calls;
}

wasm::HostCalls PluginGame::StandInCalls() {
  return {.plugin = this, .players = &stand_in_, .effects = &stand_in_, .absent = kNoGame};
}

void PluginGame::Describe(wasm::players::PlayersResponse& players) {
  // Stamp every player's normalized language tag before applying roles.
  for (auto& connection : *players.mutable_players()) {
    connection.set_language(std::string(host_.Language(connection.player())));
  }

  // Give each human the roles this mod's table lists for its connection, or
  // the humans' roles when it lists none. A stale entry gives nothing.
  auto table = host_.roles.find(plugin_.Slug());
  if (table == host_.roles.end()) {
    table = host_.roles.find("");
  }
  if (table == host_.roles.end()) {
    return;
  }
  const auto& roles = table->second;
  for (auto& connection : *players.mutable_players()) {
    if (connection.bot()) {
      continue;
    }
    const auto& listed = roles.connections();
    const auto entry =
        std::ranges::find(listed, connection.steam_id(), &wasm::players::ConnectionRoles::steam_id);
    if (entry == listed.end()) {
      *connection.mutable_roles() = roles.humans();
    } else if (entry->generation() == connection.generation()) {
      *connection.mutable_roles() = entry->roles();
    }
  }
}

std::expected<void, std::string> PluginGame::Log(const wasm::LogRequest& request) {
  plugin_.Log(request.message());
  return {};
}

std::expected<void, std::string> PluginGame::Ui(const wasm::ui::UiRequest& request) {
  return plugin_.ApplyUi(request);
}

std::expected<wasm::ServiceReply, std::string> PluginGame::CallService(
    const wasm::ServiceCall& request) {
  return plugin_.CallService(request);
}

std::expected<wasm::ServiceCallStarted, std::string> PluginGame::StartServiceCall(
    const wasm::StartServiceCallRequest& request) {
  return plugin_.StartServiceCall(request);
}

std::expected<wasm::players::ConvarQueryStarted, std::string> PluginGame::StartConvarQuery(
    const wasm::players::StartConvarQueryRequest& request) {
  return plugin_.StartConvarQuery(request);
}

std::expected<wasm::settings::SettingResponse, std::string> PluginGame::PlayerSetting(
    const wasm::settings::PlayerSettingRequest& request) {
  // Read the setting and wrap it.
  auto value = plugin_.PlayerSetting(request.player(), request.key());
  if (!value) {
    return std::unexpected(value.error());
  }
  wasm::settings::SettingResponse response;
  response.set_value(std::move(*value));
  return response;
}

std::expected<void, std::string> PluginGame::SetPlayerSetting(
    const wasm::settings::SetPlayerSettingRequest& request) {
  return plugin_.SetPlayerSetting(request.player(), request.key(), request.value());
}

std::expected<void, std::string> PluginGame::AddMetric(
    const wasm::metrics::AddMetricRequest& request) {
  return plugin_.AddMetric(request.player(), request.name(), request.value(), request.label());
}

std::expected<void, std::string> PluginGame::HoldReload(
    const wasm::abilities::HoldReloadRequest& request) {
  plugin_.Hold(request.held());
  return {};
}

std::expected<void, std::string> PluginGame::Handoff(const wasm::HandoffRequest& request) {
  return plugin_.Handoff(std::nullopt, request.text());
}

std::expected<wasm::HandedOffResponse, std::string> PluginGame::HandedOff() {
  wasm::HandedOffResponse response;
  response.set_text(plugin_.HandedOff(std::nullopt));
  return response;
}

std::expected<void, std::string> PluginGame::PlayerHandoff(
    const wasm::HandoffPlayerRequest& request) {
  return plugin_.Handoff(request.player(), request.text());
}

std::expected<wasm::HandedOffResponse, std::string> PluginGame::PlayerHandedOff(
    const wasm::players::PlayerRequest& request) {
  wasm::HandedOffResponse response;
  response.set_text(plugin_.HandedOff(request.player()));
  return response;
}

std::expected<wasm::ReadFileResponse, std::string> PluginGame::ReadFile(
    const wasm::ReadFileRequest& request) {
  // Read the file and wrap it, leaving the text unset for a missing file.
  auto text = plugin_.Files().Read(request.path());
  if (!text) {
    return std::unexpected(text.error());
  }
  wasm::ReadFileResponse response;
  if (*text) {
    response.set_text(std::move(**text));
  }
  return response;
}

std::expected<wasm::ReadFileBytesResponse, std::string> PluginGame::ReadFileBytes(
    const wasm::ReadFileRequest& request) {
  // Read the file and wrap it, leaving the bytes unset for a missing file.
  auto data = plugin_.Files().Read(request.path());
  if (!data) {
    return std::unexpected(data.error());
  }
  wasm::ReadFileBytesResponse response;
  if (*data) {
    response.set_data(std::move(**data));
  }
  return response;
}

std::expected<void, std::string> PluginGame::WriteFile(const wasm::WriteFileRequest& request) {
  return plugin_.Files().Write(request.path(), request.text());
}

std::expected<wasm::LocalizeResponse, std::string> PluginGame::Localize(
    const wasm::LocalizeRequest& request) {
  const auto lang =
      request.player() >= 0 ? host_.Language(request.player()) : std::string_view("en");
  const std::string_view fallback =
      request.has_fallback() ? std::string_view(request.fallback()) : std::string_view{};
  std::map<std::string, std::string> vars;
  for (const auto& entry : request.variables()) {
    vars.emplace(entry.key(), entry.value());
  }
  wasm::LocalizeResponse response;
  response.set_text(plugin_.Locales().Resolve(lang, request.key(), vars, fallback));
  return response;
}

void PluginGame::Impacted(const wasm::combat::ImpactEvent& event) {
  plugin_.Impacted(event);
}

}  // namespace modlock::wasm
