#include <algorithm>
#include <array>
#include <cctype>
#include <functional>
#include <iostream>
#include <memory>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "wasm/core/locales.h"
#include "wasm/reports.gen.h"
#include "wasm/runtime/wasm_plugin.h"

// The events that reach the mod, and the players they come from.
namespace modlock::wasm {

namespace {

// Departures forwards player departures to a plugin, which owns the
// subscription that holds it: each disconnect, which leaves the seat away,
// and each seat's end.
class Departures final : public gameinterop::ConnectionEventSink {
 public:
  Departures(std::function<void(int32_t)> away, std::function<void(int32_t, int32_t)> leave)
      : away_(std::move(away)), leave_(std::move(leave)) {}

  void OnConnected(int32_t, uint64_t, bool, const char*) override {}

  void OnDisconnecting(int32_t slot, uint64_t, int32_t) override { away_(slot); }

  void OnSeatEnded(int32_t slot, uint64_t, int32_t reason) override { leave_(slot, reason); }

 private:
  std::function<void(int32_t)> away_;
  std::function<void(int32_t, int32_t)> leave_;
};

// KindOf returns a ping's kind as the mod reads it.
PingKind KindOf(gameinterop::NativePingFilter::Kind kind) {
  using enum gameinterop::NativePingFilter::Kind;
  switch (kind) {
    case kMap:
      return PING_KIND_MAP;
    case kWheel:
      return PING_KIND_WHEEL;
    case kQuickResponse:
      return PING_KIND_QUICK_RESPONSE;
    case kAbility:
      return PING_KIND_ABILITY;
  }
  return PingEvent().kind();
}

}  // namespace

Result<Reply> WasmPlugin::Send(const wasm::Call& call) {
  const Working working(*this);
  // Every event after Start sees the current players, which the report
  // before it carries; a nested event is refused, so it reports nothing. The
  // report's own events go without one.
  static constexpr std::array<std::string_view, 6> kUnreported = {
      "Start", "PlayersChanged", "PlayerJoined", "PlayerLeft", "PlayerAway", "PlayerReturned"};
  if (!sending_ && !std::ranges::contains(kUnreported, call.method())) {
    roster_.Report();
  }
  if (!mod_.instance) {
    return std::unexpected(mod_.name + " is not running");
  }

  // An event about a player the mod does not serve never reaches it.
  if (!mod_.scope.Hears(call)) {
    return Reply();
  }
  const bool nested = std::exchange(sending_, true);
  auto reply = mod_.instance->Deliver(call);
  sending_ = nested;
  if (!reply) {
    // A failed mod stops alone; a refused nested event leaves it running.
    if (mod_.instance->Failure()) {
      Failed("stopped: " + reply.error());
      Halt();
      restart_.Stopped();
    }
    return reply;
  }

  // A handler's error goes to the service's caller, or else to the log. A
  // build from before PlayersChanged answers that it has no such method,
  // which it says at every report, so the report's error is not logged.
  if (!reply->error().empty() && call.method() != "Serve" && call.method() != "PlayersChanged") {
    mod_.Log(reply->error());
  }
  if (mod_.instance->Slow()) {
    const auto report = mod_.instance->Report();
    mod_.Log("slow: " + report);
    mod_.Tell(&WasmHostObserver::Slowed, report);
    restart_.Slowed();
  }
  return reply;
}

Result<std::string> WasmPlugin::Serve(const ServiceCall& call) {
  MODLOCK_TRY(reply, mod_.events.Serve(call));
  return std::move(*reply->mutable_payload());
}

bool WasmPlugin::Command(int32_t slot, std::string_view raw_line) {
  // A player the mod does not serve neither presses its buttons nor reaches
  // its commands.
  if (!Serves(slot)) {
    return false;
  }

  // A command's name does not depend on case, so "/RESTART" is "/restart".
  // Only the name changes: its arguments keep the case the player typed.
  std::string line(raw_line);
  std::ranges::transform(line.begin(), std::ranges::find(line, ' '), line.begin(),
                         [](unsigned char c) { return static_cast<char>(std::tolower(c)); });
  if (const auto taken = ui_.Command(slot, line)) {
    return *taken;
  }

  // The player's game reports its language, "modlocklang <tag>", which applies
  // to the player across every running mod.
  if (const auto report = reports::ReadLanguage(line)) {
    auto& host = mod_.host;
    const auto tag = NormalizeLocale(report->tag);
    if (!tag.empty() && host.Language(slot) != tag) {
      host.languages[slot] = tag;
      ++host.languages_revision;
      for (const auto& [name, plugin] : host.plugins) {
        plugin->LanguageChanged(slot, tag);
      }
    }
    return true;
  }

  // Then the free for all, then the mod, may claim the command.
  if (game_.seating.FreeForAllCommand(line)) {
    return true;
  }
  CommandEvent event;
  event.set_player(slot);
  event.set_line(line);
  auto result = mod_.events.Command(event);
  return result && result->claimed();
}

void WasmPlugin::LanguageChanged(int32_t slot, std::string_view language) {
  ui_.Relocalize(slot, language);
  if (!mod_.instance || !mod_.WorldOpen()) {
    return;
  }
  players::PlayerLanguageChangedEvent event;
  event.set_player(slot);
  event.set_language(std::string(language));
  static_cast<void>(mod_.events.PlayerLanguageChanged(event));
}

void WasmPlugin::ListenToPlayers() {
  if (players_.Active() || !mod_.instance) {
    return;
  }
  auto& engine = *mod_.engine;
  Keep(players_,
       engine.OnChat([this](const gameinterop::NativeChatHook::Message& line) { Chat(line); }),
       "chat commands are unavailable: ");
  Keep(players_, engine.OnCommand([this](int32_t slot, std::string_view line) {
    game_.heroes.ClientCommand(slot, line);
    return game_.stepping.Report(slot, line) || Command(slot, line);
  }),
       "console commands are unavailable: ");
  Keep(players_, engine.OnTeamChoice([this](int32_t slot, int32_t& team) {
    return Serves(slot) && game_.seating.RouteTeam(slot, team);
  }),
       "team choices are unavailable: ");
  if (mod_.wants.pings()) {
    Keep(players_,
         engine.OnPing([this](const gameinterop::NativePingFilter::Ping& ping,
                              uint64_t& voice_muted) { return Ping(ping, voice_muted); }),
         "pings are unavailable: ");
  }

  // An away player's client lost its interface; the mod draws it again when
  // they return. The seat keeps everything else.
  Keep(players_,
       engine.OnConnection(std::make_shared<Departures>(
           [this](int32_t slot) { ui_.Drop(slot); },
           [this](int32_t slot, int32_t reason) { Leave(slot, reason); })),
       "interfaces may outlive their players: ");
  if (players_.Active()) {
    std::cerr << mod_.name << ": player commands ready\n";
  }
}

void WasmPlugin::Chat(const gameinterop::NativeChatHook::Message& line) {
  if (mod_.wants.chat()) {
    ChatEvent event;
    event.set_player(line.slot);
    event.set_text(line.text);
    event.set_all(line.all);
    event.set_lane(line.lane);
    static_cast<void>(mod_.events.Chat(event));
  }

  // "/hello there" in chat arrives as "hello there", as does the console
  // command of the same line. Chat also accepts ".", "+" or "-" in place of
  // the slash, for players whose chat keeps a slash line to itself.
  const std::string_view text = line.text;
  if (!text.empty() && std::string_view("/.+-").contains(text.front())) {
    Command(line.slot, text.substr(1));
  }
}

bool WasmPlugin::Ping(const gameinterop::NativePingFilter::Ping& ping, uint64_t& voice_muted) {
  PingEvent event;
  event.set_player(ping.slot);
  event.set_kind(KindOf(ping.kind));
  event.set_option(ping.option);
  event.set_concept_(ping.concept_value);

  // A ping that arrives while the mod runs, or that a mod which cannot
  // answer hears, goes out unchanged.
  auto result = mod_.events.Ping(event);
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

void WasmPlugin::Leave(int32_t slot, std::optional<int32_t> reason) {
  const Working working(*this);
  // The mod hears the leave while the player's slot and hero still read.
  roster_.Leave(slot, reason, sending_);
  records_.Leave(slot);
  game_.Leave(slot);
  ui_.Drop(slot);
}

void WasmPlugin::Scope(WasmScope scope) {
  // Each seat the old scope served and the new one does not leaves the mod.
  PlayerScope next;
  next.Limit(std::move(scope));
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
    if (Serves(slot) && !next.Serves(slot) && (state.occupied || state.away)) {
      Leave(slot, std::nullopt);
    }
  }

  // The mod hears its new players before its next event, and steps them
  // from the next tick.
  mod_.scope = std::move(next);
  roster_.Rescope();
  auto& steps = mod_.host.game.steps;
  if (mod_.scope.Limited()) {
    steps.Scope(&mod_.scope, mod_.name, [this](int32_t slot) { return Serves(slot); });
  } else {
    steps.Scope(&mod_.scope, {}, nullptr);
  }
  steps.Rescope();

  // Hide its players if it plays apart, and hear combat in the new scope.
  if (auto apart = game_.apart.Set(mod_.scope.Apart()); !apart) {
    mod_.Log("players cannot be kept apart: " + apart.error());
  }
  combat_.Rescope();
  if (map_) {
    combat_.Listen();
  }
}

}  // namespace modlock::wasm
