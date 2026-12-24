//go:build deps_only

#include <cstdint>
#include <functional>
#include <iostream>
#include <memory>
#include <optional>
#include <string>
#include <string_view>
#include <tuple>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "wasm/wasm_plugin.h"

// What a mod hears of its players: who is there, what they say and choose, and
// when they leave.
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

}  // namespace

void WasmPlugin::ListenToPlayers() {
  // Listen once, while a mod runs.
  if (players_.Active() || !instance_) {
    return;
  }

  // Offer the mod every chat line it asked for, then every player command:
  // "/hello there" in chat arrives as "hello there", as does the console
  // command of the same line. Chat also accepts ".", "+" or "-" in place of
  // the slash, for players whose chat keeps a slash line to itself.
  // Each subscription stands alone: a hook that cannot install disables its
  // feature and leaves the others running.
  if (auto chats = engine_->OnChat([this](const gameinterop::NativeChatHook::Message& line) {
        if (wants_.chat()) {
          Chat(line);
        }
        const std::string_view text = line.text;
        if (!text.empty() && std::string_view("/.+-").contains(text.front())) {
          Command(line.slot, text.substr(1));
        }
      })) {
    players_.Add(std::move(*chats));
  } else {
    Log(std::string("chat commands are unavailable: ") + chats.error());
  }
  if (auto commands = engine_->OnCommand([this](int32_t slot, std::string_view line) {
        game_.ClientCommand(slot, line);
        return game_.ReportStepModule(slot, line) || Command(slot, line);
      })) {
    players_.Add(std::move(*commands));
  } else {
    Log(std::string("console commands are unavailable: ") + commands.error());
  }
  if (auto choices = engine_->OnTeamChoice([this](int32_t slot, int32_t& team) {
        return scope_.Serves(slot) && game_.RouteTeam(slot, team);
      })) {
    players_.Add(std::move(*choices));
  } else {
    Log(std::string("team choices are unavailable: ") + choices.error());
  }
  if (wants_.pings()) {
    if (auto pings =
            engine_->OnPing([this](const gameinterop::NativePingFilter::Ping& ping,
                                   uint64_t& voice_muted) { return Ping(ping, voice_muted); })) {
      players_.Add(std::move(*pings));
    } else {
      Log(std::string("pings are unavailable: ") + pings.error());
    }
  }
  if (auto departures = engine_->OnConnection(std::make_shared<Departures>(
          [this](int32_t slot) { Away(slot); },
          [this](int32_t slot, int32_t reason) { Leave(slot, reason); }))) {
    players_.Add(std::move(*departures));
  } else {
    Log(std::string("interfaces may outlive their players: ") + departures.error());
  }
  if (players_.Active()) {
    std::cerr << name_ << ": player commands ready\n";
  }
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

}  // namespace modlock::wasm
