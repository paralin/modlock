#include <cstring>

#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/pawn_observer.h"
#include "modlock/gameinterop/virtual_slots.h"
#include "pawn_observer_internal.h"

namespace modlock::gameinterop {

namespace {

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
  reinterpret_cast<void (*)(void*, int, int)>(table[*slot])(pawn, old_team, 1);
  return pawn;
}

}  // namespace

PawnObserver::HeroIds PawnObserver::ReadHeroIds(const unsigned char* controller) const {
  HeroIds ids;
  if (layout_.player_hero_id) {
    std::memcpy(&ids.hero, controller + *layout_.player_hero_id, sizeof(ids.hero));
  }
  if (layout_.pregame_hero_id) {
    std::memcpy(&ids.pregame, controller + *layout_.pregame_hero_id, sizeof(ids.pregame));
  }
  return ids;
}

void PawnObserver::RestoreHeroIds(unsigned char* controller, const HeroIds& ids) const {
  const auto restore = [controller](const std::optional<size_t>& offset, uint32_t id) {
    uint32_t now = 0;
    if (offset && id) {
      std::memcpy(&now, controller + *offset, sizeof(now));
      if (!now) {
        std::memcpy(controller + *offset, &id, sizeof(id));
      }
    }
  };
  restore(layout_.player_hero_id, ids.hero);
  restore(layout_.pregame_hero_id, ids.pregame);
}

std::expected<void, std::string> PawnObserver::SelectPlayer(int32_t slot, uint64_t steam_id,
                                                            uint32_t generation, int32_t team,
                                                            void* definition,
                                                            const PlayerSelectionCalls& calls) {
  // Check the request and the layout.
  if (!IsPlayerSlot(slot) || !steam_id || team < 1 || team > 3 ||
      (team != 1 && (!definition || !calls.create_pawn || !calls.select_hero)) ||
      (team == 1 && (!calls.spawn_observer || !calls.set_pawn)) || !seams_.slot_state ||
      !seams_.entity_system) {
    return std::unexpected("player selection unavailable");
  }
  if (auto resolved = ResolveLayout(); !resolved) {
    return resolved;
  }
  if (!layout_.hero_pawn_handle) {
    return std::unexpected("native hero pawn handle unavailable");
  }

  // Borrow the controller again after each native call, and stop if the player changed.
  void* expected_controller = nullptr;
  auto borrow = [&]() -> std::expected<std::pair<void*, void*>, std::string> {
    // The connection must still be the same player's.
    const auto state = seams_.slot_state(slot);
    if (!state.occupied || state.is_bot || state.xuid != steam_id ||
        state.generation != generation) {
      return std::unexpected("player connection changed during selection");
    }

    // Find the controller, which must be the one seen before.
    auto system = seams_.entity_system();
    if (!system) {
      return std::unexpected(system.error());
    }
    auto* identity = IdentityOfIndex(EntityListOf(*system), slot + 1);
    if (!identity) {
      return std::unexpected("player controller unavailable");
    }
    void* controller = InstanceOf(identity);
    if (expected_controller && controller != expected_controller) {
      return std::unexpected("player controller changed during selection");
    }
    expected_controller = controller;
    return std::pair{controller, *system};
  };

  // Find the controller's team change.
  auto current = borrow();
  if (!current) {
    return std::unexpected(current.error());
  }
  const auto change_team = ResolveVirtualSlot("player-controller.change-team");
  if (!change_team) {
    return std::unexpected(change_team.error());
  }
  auto* table = *static_cast<void***>(current->first);
  if (!table || !table[*change_team]) {
    return std::unexpected("native team selection unavailable");
  }

  // Move to the spectators, or to the new team.
  uint8_t current_team = 0;
  std::memcpy(&current_team, static_cast<const char*>(current->first) + layout_.team, 1);
  if (current_team != team && team == 1) {
    // Strip the hero while it is still bound: the pawn's own reaction to a
    // team change removes its abilities and items and clears its hero, and it
    // finds the controller through the binding.
    auto* controller = static_cast<unsigned char*>(current->first);
    uint32_t hero = 0;
    std::memcpy(&hero, controller + *layout_.hero_pawn_handle, sizeof(hero));
    const HeroIds ids = ReadHeroIds(controller);
    auto* released = IdentityOfHandle(EntityListOf(current->second), hero);
    void* stripped = released ? StripHero(InstanceOf(released), current_team) : nullptr;
    if (stripped) {
      current = borrow();
      if (!current) {
        return std::unexpected(current.error());
      }
    }

    // The game's own move to the spectators releases the hero before the team
    // changes: it clears the hero handle and unbinds the pawn. A client whose
    // hero stays bound reads its hero's data after the change and crashes.
    // The client's own hero-changed handler also reads the record of the hero
    // ID its controller holds, without a null check, so the IDs the strip
    // cleared go back: stock play never shows a connected player hero 0.
    if (released) {
      hero = kInvalidEHandleIndex;
      std::memcpy(controller + *layout_.hero_pawn_handle, &hero, sizeof(hero));
      RestoreHeroIds(controller, ids);
      if (!NotifyEntityStateChanged(controller)) {
        return std::unexpected("player hero release unavailable");
      }
    }
    calls.set_pawn(controller, nullptr, true, false, false, false);
    current = borrow();
    if (!current) {
      return std::unexpected(current.error());
    }

    // Remove the stripped pawn so no body stays in the world. UTIL_Remove
    // defers it to the end of the frame, with the abilities and items the
    // strip removed, so clients never hold an owned entity without its pawn.
    // A hero that could not be stripped stays: removing it alone would strand
    // its abilities on clients.
    if (stripped && calls.remove) {
      calls.remove(stripped);
    }
  }
  if (current_team != team) {
    reinterpret_cast<void (*)(void*, int)>(table[*change_team])(current->first, team);
    current = borrow();
    if (!current) {
      return std::unexpected(current.error());
    }
  }

  // Find the pawn, creating it when the player has none.
  const size_t pawn_field = team == 1 ? layout_.pawn_handle : *layout_.hero_pawn_handle;
  uint32_t handle = 0;
  std::memcpy(&handle, static_cast<const char*>(current->first) + pawn_field, sizeof(handle));
  auto* identity = IdentityOfHandle(EntityListOf(current->second), handle);
  void* pawn = identity ? InstanceOf(identity) : nullptr;
  if (!pawn) {
    // Wait for a pawn this selection already asked for.
    const auto pending = pending_selections_.find(slot);
    if (pending != pending_selections_.end() && pending->second.steam_id == steam_id &&
        pending->second.generation == generation && pending->second.team == team) {
      return std::unexpected("native pawn creation awaiting controller publication");
    }

    // Create the pawn, or an observer for a spectator.
    void* created =
        team == 1 ? calls.spawn_observer(current->first) : calls.create_pawn(current->first, team);
    current = borrow();
    if (!current) {
      return std::unexpected(current.error());
    }
    if (!created) {
      return std::unexpected("native pawn creation failed");
    }
    pending_selections_.insert_or_assign(slot, PendingSelection{steam_id, generation, team});

    // Reborrow through the controller before writing to the created pawn. A
    // returned object alone does not prove that it is still this player's pawn.
    std::memcpy(&handle, static_cast<const char*>(current->first) + pawn_field, sizeof(handle));
    identity = IdentityOfHandle(EntityListOf(current->second), handle);
    pawn = identity ? InstanceOf(identity) : nullptr;
    if (!pawn) {
      return std::unexpected("native pawn creation awaiting controller publication");
    }
    if (pawn != created) {
      return std::unexpected("player pawn changed during creation");
    }
  }

  // Select the hero, then confirm the player is unchanged.
  pending_selections_.erase(slot);
  if (team != 1) {
    calls.select_hero(pawn, definition);
  }
  current = borrow();
  if (!current) {
    return std::unexpected(current.error());
  }

  // A spectator has finished joining without selecting a hero. Leaving the
  // initial awaiting-assignment state keeps the client's picker input active,
  // so the observer can move but the mouse cannot turn its camera.
  if (team == 1 && layout_.play_state) {
    // Read the state after the observer is ready and the connection is checked.
    constexpr int32_t kActive = 0;  // EPlayerPlayState::EPlayerActive
    int32_t state = 0;
    auto* play_state = static_cast<unsigned char*>(current->first) + *layout_.play_state;
    std::memcpy(&state, play_state, sizeof(state));
    if (state != kActive) {
      // Replicate the transition once; later spectator checks leave it alone.
      std::memcpy(play_state, &kActive, sizeof(kActive));
      if (!NotifyEntityStateChanged(current->first)) {
        // A missing notification call ran nothing in the engine. Restore the
        // previous state so the next request retries this transition.
        std::memcpy(play_state, &state, sizeof(state));
        return std::unexpected("spectator play state did not replicate");
      }
    }
  }
  return {};
}

std::expected<bool, std::string> PawnObserver::SeatForChoice(int32_t slot, uint64_t steam_id,
                                                             uint32_t generation, int32_t team,
                                                             const PlayerSelectionCalls& calls,
                                                             bool assigned) {
  // Check the request, the layout and the team change.
  if (!IsPlayerSlot(slot) || !steam_id || team < 2 || team > 3 || !calls.create_pawn ||
      !seams_.slot_state || !seams_.entity_system) {
    return std::unexpected("player seating unavailable");
  }
  if (auto resolved = ResolveLayout(); !resolved) {
    return std::unexpected(resolved.error());
  }
  if (!layout_.hero_pawn_handle) {
    return std::unexpected("native hero pawn handle unavailable");
  }
  if (!layout_.play_state) {
    return std::unexpected("native play state unavailable");
  }
  const auto change_team = ResolveVirtualSlot("player-controller.change-team");
  if (!change_team) {
    return std::unexpected(change_team.error());
  }

  // Borrow the controller again after each native call, and stop if the player changed.
  void* expected_controller = nullptr;
  auto borrow = [&]() -> std::expected<unsigned char*, std::string> {
    // The connection must still be the same player's.
    const auto state = seams_.slot_state(slot);
    if (!state.occupied || state.is_bot || state.xuid != steam_id ||
        state.generation != generation) {
      return std::unexpected("player connection changed during seating");
    }

    // Find the controller, which must be the one seen before.
    auto system = seams_.entity_system();
    if (!system) {
      return std::unexpected(system.error());
    }
    auto* identity = IdentityOfIndex(EntityListOf(*system), slot + 1);
    void* controller = identity ? InstanceOf(identity) : nullptr;
    if (!controller) {
      return std::unexpected("player controller unavailable");
    }
    if (expected_controller && controller != expected_controller) {
      return std::unexpected("player controller changed during seating");
    }
    expected_controller = controller;
    return static_cast<unsigned char*>(controller);
  };

  // Seat a new player or an observer who now has a playing seat.
  auto controller = borrow();
  if (!controller) {
    return std::unexpected(controller.error());
  }
  if ((*controller)[layout_.team] >= 2 && !assigned) {
    return false;
  }
  auto* table = *reinterpret_cast<void***>(*controller);
  if (!table || !table[*change_team]) {
    return std::unexpected("native team selection unavailable");
  }

  // The game's own join runs these three steps in order: ChangeTeam, the hero
  // pawn, then the play state. The client then leaves the team screen, but
  // its hero picker stays closed; something else in the stock join opens it.
  if ((*controller)[layout_.team] != team) {
    reinterpret_cast<void (*)(void*, int)>(table[*change_team])(*controller, team);
    controller = borrow();
    if (!controller) {
      return std::unexpected(controller.error());
    }
  }

  // Create the hero pawn unless the controller holds one.
  uint32_t hero = 0;
  std::memcpy(&hero, *controller + *layout_.hero_pawn_handle, sizeof(hero));
  auto system = seams_.entity_system();
  if (!system) {
    return std::unexpected(system.error());
  }
  if (!IdentityOfHandle(EntityListOf(*system), hero)) {
    // An assignment waits for the pawn already requested for this connection.
    const auto pending = pending_selections_.find(slot);
    if (assigned && pending != pending_selections_.end() && pending->second.steam_id == steam_id &&
        pending->second.generation == generation && pending->second.team == team) {
      return std::unexpected("native pawn creation awaiting controller publication");
    }
    void* created = calls.create_pawn(*controller, team);
    controller = borrow();
    if (!controller) {
      return std::unexpected(controller.error());
    }

    // Host seats confirm only after the controller publishes the created pawn.
    if (assigned) {
      // Borrow the published actor only after a successful creation request.
      if (!created) {
        return std::unexpected("native pawn creation failed");
      }
      pending_selections_.insert_or_assign(slot, PendingSelection{steam_id, generation, team});
      system = seams_.entity_system();
      if (!system) {
        return std::unexpected(system.error());
      }
      std::memcpy(&hero, *controller + *layout_.hero_pawn_handle, sizeof(hero));
      auto* published = IdentityOfHandle(EntityListOf(*system), hero);
      if (!published) {
        return std::unexpected("native pawn creation awaiting controller publication");
      }
      if (InstanceOf(published) != created) {
        return std::unexpected("player pawn changed during creation");
      }
    }
  }
  pending_selections_.erase(slot);

  // Mark the player as choosing a hero.
  constexpr int32_t kChoosingHero = 2;  // EPlayerPlayState::EPlayerChoosingHero
  std::memcpy(*controller + *layout_.play_state, &kChoosingHero, sizeof(kChoosingHero));
  if (!NotifyEntityStateChanged(*controller)) {
    return std::unexpected("player play state did not replicate");
  }
  return true;
}

}  // namespace modlock::gameinterop
