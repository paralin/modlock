#pragma once

#include <cstdint>
#include <expected>
#include <memory>
#include <string>

#include "modlock/export.h"
#include "modlock/gameinterop/game_symbols.h"

namespace modlock::gameinterop {

// TeamViews shows each player the rivals on their own team as enemies.
//
// A client takes another hero for a teammate when both pawns have the same team
// number, and then draws the hero's outline, name and health bar through walls.
// Heroes who fight each other on one team need the client to see two teams. The
// server keeps the one team its own rules work with. While enabled, TeamViews
// changes only what is sent: a client whose player is on team 2 receives a
// rival, and everything a rival owns, on team 3, and the other way around. The
// client's own hero stays on its real team, and so do the heroes of its player's
// squad (player_squads.h).
//
// The team entity's minimap list is changed the same way. A rival's entry there
// is out of sight and has no position, so the client never learns from the
// minimap where a rival is.
//
// Both team entities list their players and the players' pawns to match: a rival
// leaves the list of the client's own team and joins the other one. The game's
// top bar and scoreboard compare those lists with the teams of the players.
//
// A client on no playing team receives every real team, as do SourceTV and
// recordings the server makes.
//
// The engine encodes an entity once for all clients and then writes each client
// a part of it. TeamViews hooks that write, gives the engine a changed copy for
// the clients that need one, and never touches the shared encoding. It runs on
// the engine's snapshot threads.
//
// Install, SetEnabled and Frame belong to the engine thread. Retain the views
// until the engine stops; only one may be installed.
class MODLOCK_API TeamViews {
 public:
  static std::expected<TeamViews, std::string> Install(const ModuleImage& engine);
  TeamViews(TeamViews&&) noexcept;
  TeamViews& operator=(TeamViews&&) noexcept;
  ~TeamViews();

  // SetEnabled turns the views on or off. Every client takes a full update when
  // it changes, because a client keeps what it was sent until then.
  void SetEnabled(bool enabled);

  // SetMinimapHidden sets which viewer slots do not see slot's hero on their
  // minimap, including teammates. Zero restores normal minimap visibility.
  void SetMinimapHidden(int32_t slot, uint64_t hidden_from_mask);

  // ClearMinimapHidden restores normal minimap visibility for every player.
  void ClearMinimapHidden();

  // Frame requests the full updates that became due since the last call: one
  // for a client whose player changed teams, one for a player who changed squads
  // and for each member of both squads, one for each client on a team that a
  // player joined or left, and one for every client when a hero passed to another
  // player.
  void Frame();

 private:
  struct Impl;
  explicit TeamViews(std::unique_ptr<Impl> impl);
  std::unique_ptr<Impl> impl_;
};

}  // namespace modlock::gameinterop
