#include <array>
#include <cstdio>
#include <optional>
#include <span>
#include <string>

#include "gameinterop/entities/entity_list.h"
#include "gameinterop/live_memory.h"
#include "gameinterop/pawn/pawn_observer_internal.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "modlock/gameinterop/player_teams.h"
#include "modlock/gameinterop/virtual_slots.h"

namespace modlock::gameinterop {

namespace {

// The EPlayerPlayState values a join leaves a player in.
constexpr int32_t kPlayerActive = 0;
constexpr int32_t kPlayerChoosingHero = 2;

// kAwaitingPawn reports a pawn the game made but the controller does not hold
// yet. The caller asks again in a later frame.
constexpr char kAwaitingPawn[] = "native pawn creation awaiting controller publication";

// kHeroRefused reports a hero the game does not give the player.
constexpr char kHeroRefused[] = "the game refused that hero; another player may have it";

// StripHero runs pawn's own reaction to leaving old_team for the spectators,
// which removes its abilities and items through UTIL_Remove and clears its
// hero. It returns pawn once stripped, or nullptr when the reaction is not
// found in this game build, and the pawn keeps its hero.
void* StripHero(void* pawn, uint8_t old_team) {
  // Resolve the pawn's native reaction to changing teams.
  const auto slot = ResolveVirtualSlot("pawn.team-changed");
  auto** table = *static_cast<void***>(pawn);
  if (!slot || !table || !table[*slot]) {
    std::fprintf(stderr, "[modlock] spectating leaves the hero in the world: %s\n",
                 slot ? "pawn team change unavailable" : slot.error().c_str());
    return nullptr;
  }
  reinterpret_cast<void (*)(void*, int, int)>(table[*slot])(pawn, old_team, kSpectatorTeam);
  return pawn;
}

// HeroId is one of a controller's hero IDs, 0 where the schema lacks it.
struct HeroId {
  std::optional<size_t> offset;
  uint32_t value;
};

// HeroIdsOf reads the hero IDs controller holds.
std::array<HeroId, 2> HeroIdsOf(const EntityLayout& layout, const unsigned char* controller) {
  const auto read = [controller](const std::optional<size_t>& offset) {
    return HeroId{offset, offset ? ReadAt<uint32_t>(controller, *offset) : 0};
  };
  return {read(layout.player_hero_id), read(layout.pregame_hero_id)};
}

// RestoreHeroIds writes back each of ids that controller now holds as 0. The
// caller notifies.
void RestoreHeroIds(unsigned char* controller, std::span<const HeroId> ids) {
  for (const auto& id : ids) {
    if (id.value && !ReadAt<uint32_t>(controller, *id.offset)) {
      WriteAt(controller, *id.offset, id.value);
    }
  }
}

}  // namespace

// PlayerJoin holds a player's controller through a change the game makes in
// several native calls. Any of those calls can end the connection or replace
// the controller, so each step borrows the controller again after its call.
class PawnObserver::PlayerJoin {
 public:
  // task names the change in the errors about a player who changed during it.
  PlayerJoin(PawnObserver& observer, const PlayerSelectionCalls& calls, const char* task,
             int32_t slot, const PendingSelection& wanted)
      : observer_(observer), calls_(calls), task_(task), slot_(slot), wanted_(wanted) {}

  // Borrow finds the controller again and requires the same player and the
  // same controller as before.
  std::expected<void, std::string> Borrow();

  // Team returns the team the controller is on.
  uint8_t Team() const { return controller_[observer_.layout_.team]; }

  // FindTeamChange finds the controller's own team change at slot in its
  // virtual table.
  std::expected<void, std::string> FindTeamChange(size_t slot);

  // ChangeTeam moves the controller to the wanted team.
  std::expected<void, std::string> ChangeTeam();

  // LeaveHero takes a player's hero from them before they turn spectator.
  std::expected<void, std::string> LeaveHero();

  // Pawn returns the pawn the wanted team gives the player, a camera for a
  // spectator and the hero pawn for anyone else, or null without one.
  void* Pawn() const;

  // RequestPawn asks the game for that pawn and returns what it made, which
  // may be null.
  std::expected<void*, std::string> RequestPawn();

  // CreatePawn requests the pawn once and returns it when the controller holds
  // it. Until then it returns an error, and asking again waits.
  std::expected<void*, std::string> CreatePawn();

  // SelectHero asks the game to give pawn the hero, and fails when the game
  // refuses it.
  std::expected<void, std::string> SelectHero(void* pawn, const HeroChoice& hero);

  // AskForHero reports whether the game will still give pawn the hero after a
  // team change strips the one it has. A refusal costs the player nothing here.
  std::expected<void, std::string> AskForHero(void* pawn, const HeroChoice& hero);

  // HeldHero returns the ID of pawn's hero, or of the one loading for it.
  uint32_t HeldHero(void* pawn) const;

  // FinishSpectator puts a new spectator in the state of a player who has
  // finished joining.
  std::expected<void, std::string> FinishSpectator();

  // AwaitHero leaves the player choosing a hero.
  std::expected<void, std::string> AwaitHero();

 private:
  // OthersHold reports whether another player has the hero with this ID.
  bool OthersHold(uint32_t hero_id) const;

  PawnObserver& observer_;
  const PlayerSelectionCalls& calls_;
  const char* task_;
  int32_t slot_;
  PendingSelection wanted_;
  void (*change_team_)(void* controller, int team) = nullptr;
  // controller_ and entity_list_ are borrowed until the next native call.
  unsigned char* controller_ = nullptr;
  unsigned char* entity_list_ = nullptr;
};

std::expected<void, std::string> PawnObserver::PlayerJoin::Borrow() {
  // The connection must still be the same player's.
  const auto state = observer_.seams_.slot_state(slot_);
  if (!state.occupied || state.is_bot || state.xuid != wanted_.steam_id ||
      state.generation != wanted_.generation) {
    return std::unexpected(std::string("player connection changed during ") + task_);
  }

  // Find the controller, which must be the one seen before.
  auto system = observer_.seams_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  entity_list_ = EntityListOf(*system);
  auto* controller = static_cast<unsigned char*>(EntityOfIndex(entity_list_, slot_ + 1));
  if (!controller) {
    return std::unexpected("player controller unavailable");
  }
  if (controller_ && controller != controller_) {
    return std::unexpected(std::string("player controller changed during ") + task_);
  }
  controller_ = controller;
  return {};
}

std::expected<void, std::string> PawnObserver::PlayerJoin::FindTeamChange(size_t slot) {
  auto** table = ReadAt<void**>(controller_);
  if (!table || !table[slot]) {
    return std::unexpected("native team selection unavailable");
  }
  change_team_ = reinterpret_cast<decltype(change_team_)>(table[slot]);
  return {};
}

std::expected<void, std::string> PawnObserver::PlayerJoin::ChangeTeam() {
  change_team_(controller_, wanted_.team);
  return Borrow();
}

std::expected<void, std::string> PawnObserver::PlayerJoin::LeaveHero() {
  // Strip the hero while it is still bound: the pawn's own reaction to a
  // team change removes its abilities and items and clears its hero, and it
  // finds the controller through the binding.
  const auto& layout = observer_.layout_;
  const auto ids = HeroIdsOf(layout, controller_);
  void* hero =
      EntityOfHandle(entity_list_, ReadAt<uint32_t>(controller_, *layout.hero_pawn_handle));
  void* stripped = hero ? StripHero(hero, Team()) : nullptr;
  if (stripped) {
    if (auto borrowed = Borrow(); !borrowed) {
      return borrowed;
    }
  }

  // The game's own move to the spectators releases the hero before the team
  // changes: it clears the hero handle and unbinds the pawn. A client whose
  // hero stays bound reads its hero's data after the change and crashes.
  // The client's own hero-changed handler also reads the record of the hero
  // ID its controller holds, without a null check, so the IDs the strip
  // cleared go back: stock play never shows a connected player hero 0.
  if (hero) {
    WriteAt(controller_, *layout.hero_pawn_handle, kInvalidEHandleIndex);
    RestoreHeroIds(controller_, ids);
    if (!NotifyEntityStateChanged(controller_)) {
      return std::unexpected("player hero release unavailable");
    }
  }
  calls_.set_pawn(controller_, nullptr, true, false, false, false);
  if (auto borrowed = Borrow(); !borrowed) {
    return borrowed;
  }

  // Remove the stripped pawn so no body stays in the world. UTIL_Remove
  // defers it to the end of the frame, with the abilities and items the
  // strip removed, so clients never hold an owned entity without its pawn.
  // A hero that could not be stripped stays: removing it alone would strand
  // its abilities on clients.
  if (stripped && calls_.remove) {
    calls_.remove(stripped);
  }
  return {};
}

void* PawnObserver::PlayerJoin::Pawn() const {
  const auto& layout = observer_.layout_;
  const size_t field =
      wanted_.team == kSpectatorTeam ? layout.pawn_handle : *layout.hero_pawn_handle;
  return EntityOfHandle(entity_list_, ReadAt<uint32_t>(controller_, field));
}

std::expected<void*, std::string> PawnObserver::PlayerJoin::RequestPawn() {
  void* created = wanted_.team == kSpectatorTeam ? calls_.spawn_observer(controller_)
                                                 : calls_.create_pawn(controller_, wanted_.team);
  if (auto borrowed = Borrow(); !borrowed) {
    return std::unexpected(borrowed.error());
  }
  return created;
}

std::expected<void*, std::string> PawnObserver::PlayerJoin::CreatePawn() {
  // Wait for a pawn already requested for this connection.
  auto& pending = observer_.pending_selections_;
  if (const auto asked = pending.find(slot_); asked != pending.end() && asked->second == wanted_) {
    return std::unexpected(kAwaitingPawn);
  }
  const auto created = RequestPawn();
  if (!created) {
    return created;
  }
  if (!*created) {
    return std::unexpected("native pawn creation failed");
  }
  pending.insert_or_assign(slot_, wanted_);

  // Take the pawn through the controller before writing to it. A returned
  // object alone does not prove that it is still this player's pawn.
  void* pawn = Pawn();
  if (!pawn) {
    return std::unexpected(kAwaitingPawn);
  }
  if (pawn != *created) {
    return std::unexpected("player pawn changed during creation");
  }
  return pawn;
}

uint32_t PawnObserver::PlayerJoin::HeldHero(void* pawn) const {
  const auto& layout = observer_.layout_;
  const auto spawned = ReadAt<uint32_t>(pawn, layout.hero_id);
  if (spawned || !layout.loading_hero_id) {
    return spawned;
  }
  return ReadAt<uint32_t>(pawn, *layout.loading_hero_id);
}

bool PawnObserver::PlayerJoin::OthersHold(uint32_t hero_id) const {
  // The game looks at every controller, also that of a player who dropped or
  // left, which keeps its hero.
  const auto& layout = observer_.layout_;
  const auto& is_controller = observer_.seams_.player_controller;
  for (int32_t slot = 0; slot < kMaxPlayerSlots; ++slot) {
    void* controller = slot != slot_ ? EntityOfIndex(entity_list_, slot + 1) : nullptr;
    if (!controller || !is_controller || !is_controller(controller)) {
      continue;
    }
    void* pawn =
        EntityOfHandle(entity_list_, ReadAt<uint32_t>(controller, *layout.hero_pawn_handle));
    if (!pawn) {
      continue;
    }
    auto held = HeldHero(pawn);
    if (!held && layout.no_spawn_hero_id) {
      held = ReadAt<uint32_t>(pawn, *layout.no_spawn_hero_id);
    }
    if (held == hero_id) {
      return true;
    }
  }
  return false;
}

std::expected<void, std::string> PawnObserver::PlayerJoin::AskForHero(void* pawn,
                                                                      const HeroChoice& hero) {
  // The game answers a request for any other hero by its own rules, and starts
  // loading a hero it accepts.
  if (HeldHero(pawn) != hero.id) {
    return SelectHero(pawn, hero);
  }

  // It ignores a request for the hero the pawn has, so apply its rule here.
  if (calls_.duplicate_heroes_allowed && !calls_.duplicate_heroes_allowed() &&
      OthersHold(hero.id)) {
    return std::unexpected(kHeroRefused);
  }
  return {};
}

std::expected<void, std::string> PawnObserver::PlayerJoin::SelectHero(void* pawn,
                                                                      const HeroChoice& hero) {
  // The game takes the old hero and starts loading the new one in this call,
  // or returns having changed nothing.
  calls_.select_hero(pawn, hero.definition);
  if (auto borrowed = Borrow(); !borrowed) {
    return borrowed;
  }

  // Without the loading field an accepted hero reads as none until it spawns.
  if (observer_.layout_.loading_hero_id && (Pawn() != pawn || HeldHero(pawn) != hero.id)) {
    return std::unexpected(kHeroRefused);
  }
  return {};
}

std::expected<void, std::string> PawnObserver::PlayerJoin::FinishSpectator() {
  // Leaving the initial awaiting-assignment state keeps the client's picker
  // input active, so the observer can move but the mouse cannot turn its
  // camera. Later checks of the same spectator change nothing.
  const auto& field = observer_.layout_.play_state;
  if (!field) {
    return {};
  }
  const auto before = ReadAt<int32_t>(controller_, *field);
  if (before == kPlayerActive) {
    return {};
  }
  WriteAt(controller_, *field, kPlayerActive);
  if (!NotifyEntityStateChanged(controller_)) {
    // A missing notification call ran nothing in the engine. Restore the
    // previous state so the next request retries this transition.
    WriteAt(controller_, *field, before);
    return std::unexpected("spectator play state did not replicate");
  }
  return {};
}

std::expected<void, std::string> PawnObserver::PlayerJoin::AwaitHero() {
  WriteAt(controller_, *observer_.layout_.play_state, kPlayerChoosingHero);
  if (!NotifyEntityStateChanged(controller_)) {
    return std::unexpected("player play state did not replicate");
  }
  return {};
}

std::expected<void, std::string> PawnObserver::SelectPlayer(int32_t slot, uint64_t steam_id,
                                                            uint32_t generation, int32_t team,
                                                            const HeroChoice& hero,
                                                            const PlayerSelectionCalls& calls) {
  // Check the request, the calls it makes and the layout.
  const bool spectating = team == kSpectatorTeam;
  const bool callable = spectating ? calls.spawn_observer && calls.set_pawn
                                   : hero.definition && calls.create_pawn && calls.select_hero;
  if (!IsPlayerSlot(slot) || !steam_id || (!spectating && !IsPlayingTeam(team)) || !callable ||
      !seams_.slot_state || !seams_.entity_system) {
    return std::unexpected("player selection unavailable");
  }
  if (auto resolved = ResolveHeroLayout(); !resolved) {
    return resolved;
  }

  // Find the controller and its team change.
  PlayerJoin join(*this, calls, "selection", slot, {steam_id, generation, team});
  if (auto borrowed = join.Borrow(); !borrowed) {
    return borrowed;
  }
  const auto change_team = ResolveVirtualSlot("player-controller.change-team");
  if (!change_team) {
    return std::unexpected(change_team.error());
  }
  if (auto found = join.FindTeamChange(*change_team); !found) {
    return found;
  }

  // Move to the team, which a hero cannot follow to the spectators.
  if (join.Team() != team) {
    if (spectating) {
      if (auto left = join.LeaveHero(); !left) {
        return left;
      }
    } else if (void* standing = join.Pawn(); standing && join.HeldHero(standing)) {
      // The team change strips the hero, so ask for the new one while a
      // refusal still costs the player nothing. A client whose hero has no ID
      // left closes.
      if (auto accepted = join.AskForHero(standing, hero); !accepted) {
        return accepted;
      }
    }
    if (auto changed = join.ChangeTeam(); !changed) {
      return changed;
    }
  }

  // Find the pawn, creating it when the player has none.
  void* pawn = join.Pawn();
  if (!pawn) {
    const auto created = join.CreatePawn();
    if (!created) {
      return std::unexpected(created.error());
    }
    pawn = *created;
  }
  pending_selections_.erase(slot);

  // A spectator has finished joining without selecting a hero.
  if (spectating) {
    if (auto borrowed = join.Borrow(); !borrowed) {
      return borrowed;
    }
    return join.FinishSpectator();
  }

  // Bring a pawn the controller's change missed to the team, or the hero would
  // spawn on none. The move can strip a hero, so the selection follows it.
  if (static_cast<unsigned char*>(pawn)[layout_.team] != team && calls.change_pawn_team) {
    if (join.HeldHero(pawn)) {
      if (auto accepted = join.AskForHero(pawn, hero); !accepted) {
        return accepted;
      }
    }
    calls.change_pawn_team(pawn, team);
    if (auto borrowed = join.Borrow(); !borrowed) {
      return borrowed;
    }
    if (join.Pawn() != pawn) {
      return std::unexpected("player pawn changed during selection");
    }
  }
  return join.SelectHero(pawn, hero);
}

std::expected<bool, std::string> PawnObserver::SeatForChoice(int32_t slot, uint64_t steam_id,
                                                             uint32_t generation, int32_t team,
                                                             const PlayerSelectionCalls& calls,
                                                             bool assigned) {
  // Check the request, the layout and the team change.
  if (!IsPlayerSlot(slot) || !steam_id || !IsPlayingTeam(team) || !calls.create_pawn ||
      !seams_.slot_state || !seams_.entity_system) {
    return std::unexpected("player seating unavailable");
  }
  if (auto resolved = ResolveHeroLayout(); !resolved) {
    return std::unexpected(resolved.error());
  }
  if (!layout_.play_state) {
    return std::unexpected("native play state unavailable");
  }
  const auto change_team = ResolveVirtualSlot("player-controller.change-team");
  if (!change_team) {
    return std::unexpected(change_team.error());
  }

  // Seat a new player or an observer who now has a playing seat.
  PlayerJoin join(*this, calls, "seating", slot, {steam_id, generation, team});
  if (auto borrowed = join.Borrow(); !borrowed) {
    return std::unexpected(borrowed.error());
  }
  if (join.Team() >= kFirstPlayingTeam && !assigned) {
    return false;
  }
  if (auto found = join.FindTeamChange(*change_team); !found) {
    return std::unexpected(found.error());
  }

  // The game's own join runs these three steps in order: ChangeTeam, the hero
  // pawn, then the play state. The client then leaves the team screen, but
  // its hero picker stays closed; something else in the stock join opens it.
  if (join.Team() != team) {
    if (auto changed = join.ChangeTeam(); !changed) {
      return std::unexpected(changed.error());
    }
  }

  // A host's assignment confirms only once the controller holds the pawn. A
  // player's own choice goes on without waiting for it.
  if (!join.Pawn()) {
    if (auto pawn = assigned ? join.CreatePawn() : join.RequestPawn(); !pawn) {
      return std::unexpected(pawn.error());
    }
  }
  pending_selections_.erase(slot);

  if (auto awaiting = join.AwaitHero(); !awaiting) {
    return std::unexpected(awaiting.error());
  }
  return true;
}

}  // namespace modlock::gameinterop
