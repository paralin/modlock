#include "wasm/seating/seating.h"

#include <array>
#include <iostream>
#include <map>
#include <set>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/player_squads.h"
#include "modlock/gameinterop/player_teams.h"
#include "wasm/game/game.h"

namespace modlock::wasm {

Seating::Seating(GameServices& services, Roster& players, ModifierHolds& modifiers, Serves serves)
    : services_(services), players_(players), modifiers_(modifiers), serves_(std::move(serves)) {}

void Seating::Frame() {
  SeatPlayers();
  if (free_for_all_) {
    KeepSquads();
    GatherSquads();
  }
  ApplyFreeForAll();
  services_.RivalsFrame();
}

void Seating::AfterWorldEnding() {
  // Drop the per-world player state and reapply host seats on the next map.
  assignments_.WorldEnding();
  ffa_held_.clear();
  heroes_.clear();
}

void Seating::AfterLeave(int32_t slot) {
  seat_failed_.erase(slot);
  if (gameinterop::IsPlayerSlot(slot)) {
    services_.SetMinimapHidden(slot, 0);
  }
}

void Seating::AfterClear() {
  free_for_all_ = false;
  team_seating_ = false;
  ReleaseFreeForAll();
  services_.ClearMinimapHidden();
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    gameinterop::SetSquad(slot, 0);
  }
  heroes_.clear();
  squad_teams_.clear();
  gather_failed_.clear();
}

void Seating::StartFreeForAll(bool enabled) {
  free_for_all_ = enabled;
  team_seating_ = false;
  if (free_for_all_) {
    EnableRelations();
  }
}

void Seating::WorldStarting() {
  if (free_for_all_) {
    EnableRelations();
  }
}

void Seating::WorldReady() {
  WorldStarting();
}

void Seating::EnableRelations() {
  // Ask once, when the modules the hooks need are there.
  if (relations_ || !services_.WorldStarted()) {
    return;
  }
  relations_ = true;

  // The shot hook lets a hero's bullets reach its teammates in free-for-all.
  // Without the relations, only bullets do; the match still runs.
  services_.GuardOwnShots();
  if (auto relations = services_.Relations()) {
    (*relations)->SetEnabled(true);
  } else {
    std::cerr << "free-for-all relations: " << relations.error() << '\n';
  }
  services_.ShowRivals(true);
}

std::expected<void, std::string> Seating::SetFreeForAll(const wasm::SetFreeForAllRequest& request) {
  if (free_for_all_ == request.enabled()) {
    return {};
  }
  free_for_all_ = request.enabled();
  if (free_for_all_) {
    EnableRelations();
  } else {
    ReleaseFreeForAll();
  }
  return {};
}

std::expected<void, std::string> Seating::SetSquad(const wasm::SetSquadRequest& request) {
  constexpr int32_t kMostSquads = 255;
  const auto slot = request.player();
  const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
  if (!state.occupied) {
    return std::unexpected("no player holds this slot");
  }
  if (request.squad() < 0 || request.squad() > kMostSquads) {
    return std::unexpected("a squad is a number from 0 to 255");
  }

  // The rules read the new squad from here on. The squad's team must follow in
  // the same tick, or the game would still see an enemy, and so must what each
  // client is sent.
  gameinterop::SetSquad(slot, static_cast<uint8_t>(request.squad()));
  squad_owners_[slot] = state.generation;
  gather_failed_.erase(slot);
  if (free_for_all_) {
    GatherSquads();
    services_.RivalsFrame();
  }
  return {};
}

std::expected<void, std::string> Seating::SetMinimapHidden(
    const wasm::SetMinimapHiddenRequest& request) {
  // Check the target slot and build the hidden viewer mask.
  const auto slot = request.player();
  const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
  if (!state.occupied) {
    return std::unexpected("no player holds this slot");
  }
  uint64_t mask = 0;
  if (request.all()) {
    mask = ~uint64_t{0};
  } else {
    for (const auto viewer : request.hidden_from()) {
      if (!gameinterop::IsPlayerSlot(viewer)) {
        return std::unexpected("no player has slot " + std::to_string(viewer));
      }
      mask |= uint64_t{1} << viewer;
    }
  }

  // Apply the mask and push any due full updates on the same tick.
  services_.SetMinimapHidden(slot, mask);
  services_.RivalsFrame();
  return {};
}

void Seating::KeepSquads() {
  if (!gameinterop::HasSquads()) {
    heroes_.clear();
    return;
  }

  // A hero that passed to another connection brings its squad along.
  std::map<uint32_t, Holder> held;
  for (const auto& hero : players_.Heroes()) {
    const auto generation = gameinterop::ConnectionTracker::StateForSlot(hero.slot).generation;
    const auto last = heroes_.find(hero.handle);
    const bool passed = last != heroes_.end() &&
                        (last->second.slot != hero.slot || last->second.generation != generation);
    const bool named =
        gameinterop::SquadOf(hero.slot) != 0 && squad_owners_[hero.slot] == generation;
    if (passed && !named) {
      gameinterop::SetSquad(hero.slot, last->second.squad);
      squad_owners_[hero.slot] = generation;
    }
    held[hero.handle] = {hero.slot, generation, gameinterop::SquadOf(hero.slot)};
  }
  heroes_ = std::move(held);

  // A new player in a slot starts alone.
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
    if (state.occupied && squad_owners_[slot] != state.generation) {
      gameinterop::SetSquad(slot, 0);
    }
  }
}

int Seating::SquadTeam(uint8_t squad) const {
  const auto found = squad_teams_.find(squad);
  return found != squad_teams_.end() ? found->second : 0;
}

void Seating::GatherSquads() {
  if (!gameinterop::HasSquads()) {
    squad_teams_.clear();
    return;
  }

  // A squad keeps its team while any member stands there. Otherwise the first
  // member on a playing team decides.
  std::map<uint8_t, int> stands;
  std::vector<std::pair<int32_t, int>> members;
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const auto squad = gameinterop::SquadOf(slot);
    const auto team = squad != 0 ? players_.Observer().ControllerTeam(slot) : std::nullopt;
    if (!team || !gameinterop::IsPlayingTeam(*team)) {
      continue;
    }
    members.emplace_back(slot, *team);
    const auto [found, first] = stands.try_emplace(squad, *team);
    if (!first && *team == SquadTeam(squad)) {
      found->second = *team;
    }
  }
  squad_teams_ = std::move(stands);

  for (const auto& [slot, team] : members) {
    const int wanted = SquadTeam(gameinterop::SquadOf(slot));
    if (team == wanted) {
      continue;
    }
    const auto generation = gameinterop::ConnectionTracker::StateForSlot(slot).generation;
    const auto change = services_.ChangeTeam();
    const auto moved = change ? players_.Observer().MovePlayer(slot, generation, wanted, *change)
                              : std::expected<void, std::string>(std::unexpected(change.error()));
    // A player still choosing a hero is moved in a later frame.
    if (!moved && gather_failed_.insert(slot).second) {
      std::cerr << "[modlock] squads: player " << slot
                << " is not on the squad's team yet: " << moved.error() << '\n';
    } else if (moved) {
      gather_failed_.erase(slot);
    }
  }
}

std::expected<void, std::string> Seating::SetTeamSeating(
    const wasm::SetTeamSeatingRequest& request) {
  team_seating_ = request.enabled();
  return {};
}

bool Seating::FreeForAllCommand(std::string_view line) const {
  // Only changeteam is blocked, and only in free-for-all.
  if (!free_for_all_) {
    return false;
  }
  const auto name = line.substr(0, line.find_first_of(" \t"));
  return name == "changeteam";
}

bool Seating::RouteTeam(int32_t slot, int32_t& team) const {
  // Free-for-all drops changeteam and seats players itself.
  if (free_for_all_ || !assignments_.TeamScreen()) {
    return false;
  }
  const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
  const auto assigned = assignments_.Assigned(state.xuid);
  if (!state.occupied || state.is_bot || !assigned || *assigned < 2) {
    return false;
  }
  team = *assigned;
  return true;
}

void Seating::SeatPlayers() {
  SeatAssignedPlayers();

  // Seat players only while seating or free-for-all is on.
  if (!free_for_all_ && !team_seating_) {
    return;
  }
  auto selection = services_.Selection();
  if (selection) {
    // Seat each player with no team on the side with fewer players.
    std::array<int, 4> sides{};
    std::vector<int32_t> unseated;
    for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
      // Count each side and collect the humans without a team.
      const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
      if (!state.occupied || !serves_(slot)) {
        continue;
      }
      const auto team = players_.Observer().ControllerTeam(slot);
      if (!team) {
        continue;
      }
      if (*team == 0 && !state.is_bot && state.xuid != 0 && !assignments_.Contains(state.xuid)) {
        unseated.push_back(slot);
      } else if (*team < sides.size()) {
        ++sides[*team];
      }
    }
    for (const auto slot : unseated) {
      const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
      // A squad stands together, wherever its first member was seated.
      const auto squad = free_for_all_ ? gameinterop::SquadOf(slot) : uint8_t{0};
      const int stands = SquadTeam(squad);
      const int team = stands != 0 ? stands : sides[3] < sides[2] ? 3 : 2;
      auto seated =
          players_.Observer().SeatForChoice(slot, state.xuid, state.generation, team, **selection);
      if (seated && *seated) {
        ++sides[team];
        if (squad != 0) {
          squad_teams_.try_emplace(squad, team);
        }
        seat_failed_.erase(slot);
      } else if (!seated && seat_failed_.insert(slot).second) {
        std::cerr << "team seating: " << seated.error() << '\n';
      }
    }
  } else if (seat_failed_.insert(-1).second) {
    std::cerr << "team seating: " << selection.error() << '\n';
  }
}

void Seating::ApplyFreeForAll() {
  // Hold friendly fire only in free-for-all.
  if (!free_for_all_) {
    return;
  }
  static constexpr const char* kFriendlyFire = "MODIFIER_STATE_FRIENDLY_FIRE_ENABLED";

  // Hold friendly fire on each living hero, and let a gone hero's hold go.
  std::set<uint32_t> living;
  for (const auto& hero : players_.Heroes()) {
    living.insert(hero.handle);
    if (ffa_held_.insert(hero.handle).second) {
      modifiers_.KeepState(hero.handle, kFriendlyFire);
    }
  }
  std::erase_if(ffa_held_, [&](uint32_t handle) {
    if (living.contains(handle)) {
      return false;
    }
    modifiers_.ForgetState(handle, kFriendlyFire);
    return true;
  });
}

void Seating::ReleaseFreeForAll() {
  // Release native relations before clearing the per-entity overrides.
  services_.DisableRelations();
  services_.ShowRivals(false);
  relations_ = false;
  static constexpr const char* kFriendlyFire = "MODIFIER_STATE_FRIENDLY_FIRE_ENABLED";
  for (const auto handle : ffa_held_) {
    modifiers_.ReleaseState(handle, kFriendlyFire);
  }
  ffa_held_.clear();
  seat_failed_.clear();
}

std::expected<void, std::string> Seating::AssignTeams(const wasm::TeamAssignments& request) {
  return assignments_.Assign(request);
}

std::expected<void, std::string> Seating::SeatAssignedPlayer(int32_t slot, uint32_t generation,
                                                             uint64_t steam_id, int32_t team) {
  // Wait for the controller, then move a hero without replacing it.
  const auto current = players_.Observer().ControllerTeam(slot);
  if (!current) {
    return std::unexpected("player controller unavailable");
  }

  // On the team screen the player chooses, and RouteTeam sends the choice to
  // this side: wait while they choose, and confirm once they are there. A
  // choice that could not be routed is moved below.
  if (team >= gameinterop::kFirstPlayingTeam && assignments_.TeamScreen() && !free_for_all_ &&
      (*current == 0 || *current == team)) {
    return {};
  }
  const bool playing = *current >= gameinterop::kFirstPlayingTeam;
  const auto hero = team != gameinterop::kSpectatorTeam && playing
                        ? players_.Observer().Observe(slot)
                        : std::nullopt;
  if (hero && hero->team >= gameinterop::kFirstPlayingTeam && hero->hero_id != 0) {
    if (*current == team && hero->team == team) {
      return {};
    }
    auto change = services_.ChangeTeam();
    if (!change) {
      return std::unexpected(change.error());
    }
    return players_.Observer().MovePlayer(slot, generation, team, *change);
  }

  // An observer needs a camera; a new player joins with the hero picker.
  auto selection = services_.Selection();
  if (!selection) {
    return std::unexpected(selection.error());
  }
  if (team == gameinterop::kSpectatorTeam) {
    return players_.Observer().SelectPlayer(slot, steam_id, generation, team, {}, **selection);
  }
  auto seated =
      players_.Observer().SeatForChoice(slot, steam_id, generation, team, **selection, true);
  if (!seated) {
    return std::unexpected(seated.error());
  }
  return {};
}

void Seating::SeatAssignedPlayers() {
  // Only pending humans touch the engine. The scan is bounded by the server's
  // player slots, with indexed roster lookups and no world scan.
  if (assignments_.Empty()) {
    return;
  }
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    // A connection without a host seat continues under the mod's rules.
    const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
    const auto assignment = assignments_.Pending(state.xuid, slot, state.generation);
    if (!state.occupied || state.is_bot || !state.fully_connected || !assignment ||
        !serves_(slot)) {
      continue;
    }

    // Retry a missing controller or delayed pawn on the next engine frame.
    auto seated = SeatAssignedPlayer(slot, state.generation, state.xuid, *assignment);
    const auto current = gameinterop::ConnectionTracker::StateForSlot(slot);
    const bool same_connection =
        current.occupied && current.xuid == state.xuid && current.generation == state.generation;
    if (seated && same_connection && players_.Observer().ControllerTeam(slot) == *assignment) {
      assignments_.Confirm(state.xuid, slot, state.generation, *assignment);
      seat_failed_.erase(slot);
    } else if (!seated && seat_failed_.insert(slot).second) {
      std::cerr << "team assignment: " << seated.error() << '\n';
    }
  }
}

}  // namespace modlock::wasm
