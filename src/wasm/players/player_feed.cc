//go:build deps_only

#include "wasm/players/player_feed.h"

#include <utility>

#include "modlock/gameinterop/connection_tracker.h"

namespace modlock::wasm {

void PlayerFeed::Report() {
  // Leaves that came during an event go first, since the players are gone.
  for (const auto& left : std::exchange(deferred_, {})) {
    static_cast<void>(mod_.events.PlayerLeft(left));
  }

  // Report only a changed set of players. Mark it heard first, so a build
  // that refuses the report gets it once per change rather than before every
  // event.
  if (!mod_.WorldOpen() || !mod_.instance) {
    return;
  }
  const std::tuple revision(gameinterop::ConnectionTracker::Revision(), mod_.host.roles_revision,
                            mod_.host.languages_revision);
  if (reported_ == revision) {
    return;
  }
  reported_ = revision;

  // The report lists the players as the mod's Players call does.
  auto players = game_.roster.Players();
  if (!players) {
    return;
  }
  mod_.scope.Keep(*players->mutable_players());

  // Leaves precede the list that drops their players, and joins, absences and
  // returns follow the one that shows them.
  const auto changes =
      mod_.wants.joins() ? attendance_.Reconcile(players->players()) : Attendance::Changes{};
  for (const auto& left : changes.left) {
    static_cast<void>(mod_.events.PlayerLeft(left));
  }
  players::PlayersChangedEvent event;
  *event.mutable_players() = std::move(*players->mutable_players());
  static_cast<void>(mod_.events.PlayersChanged(event));
  for (const auto& joined : changes.joined) {
    static_cast<void>(mod_.events.PlayerJoined(joined));
  }
  for (const auto& away : changes.away) {
    static_cast<void>(mod_.events.PlayerAway(away));
  }
  for (const auto& returned : changes.returned) {
    static_cast<void>(mod_.events.PlayerReturned(returned));
  }
}

void PlayerFeed::Leave(int32_t slot, std::optional<int32_t> reason, bool during_event) {
  auto left = attendance_.Leave(slot, reason);
  if (!left) {
    return;
  }
  if (during_event) {
    deferred_.push_back(std::move(*left));
  } else {
    static_cast<void>(mod_.events.PlayerLeft(*left));
  }
}

void PlayerFeed::Reset() {
  reported_.reset();
  attendance_.Clear();
  deferred_.clear();
}

}  // namespace modlock::wasm
