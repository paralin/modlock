#include "wasm/heroes/heroes.h"

#include <array>
#include <chrono>
#include <optional>
#include <span>
#include <utility>

#include "modlock/gameinterop/console_variables.h"
#include "wasm/game/game.h"
#include "wasm/game/game_internal.h"

namespace modlock::wasm {

namespace {

// SteadySeconds is the time on a clock that never pauses or steps, in seconds.
double SteadySeconds() {
  return std::chrono::duration<double>(std::chrono::steady_clock::now().time_since_epoch()).count();
}

}  // namespace

Heroes::Heroes(GameServices& services, Roster& players) : services_(services), players_(players) {
  services_.PurchaseSources().Add(this);
}

Heroes::~Heroes() {
  services_.PurchaseSources().Remove(this);
}

void Heroes::ClientCommand(int32_t slot, std::string_view line) {
  // Read the hero a selecthero pick names, as the client sends it.
  constexpr std::string_view kSelectHero = "selecthero ";
  if (!line.starts_with(kSelectHero)) {
    return;
  }
  auto name = line.substr(kSelectHero.size());
  while (!name.empty() && (name.front() == ' ' || name.front() == '"')) {
    name.remove_prefix(1);
  }
  while (!name.empty() && (name.back() == ' ' || name.back() == '"')) {
    name.remove_suffix(1);
  }

  // Note the pick for the player's connection.
  auto heroes = services_.Heroes();
  if (!heroes) {
    return;
  }
  const auto hero = (*heroes)->Find(name);
  const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
  if (!hero || hero->id <= 0 || !state.occupied || state.is_bot) {
    return;
  }
  picks_.Picked(slot, state.generation, static_cast<uint32_t>(hero->id), SteadySeconds());
}

std::expected<players::HeroResponse, std::string> Heroes::SelectHero(
    const players::SelectHeroRequest& request) {
  // Resolve the hero and the selection service.
  auto heroes = services_.Heroes();
  if (!heroes) {
    return std::unexpected(heroes.error());
  }
  auto hero = FindHero(**heroes, request);
  if (!hero) {
    return std::unexpected(hero.error());
  }
  auto selection = services_.Selection();
  if (!selection) {
    return std::unexpected(selection.error());
  }

  // Select the hero for the player in that slot.
  const auto state = gameinterop::ConnectionTracker::StateForSlot(request.player());
  if (!state.occupied) {
    return std::unexpected("no player is in that slot");
  }
  if (state.is_bot) {
    return std::unexpected("a bot keeps the hero AddBot gave it");
  }

  // The game's Change Hero removes the player's hero before it spawns the
  // one they picked. Their pick wins over a seat asked for in that gap.
  const auto live = players_.Live(request.player());
  const uint32_t current = live ? live->hero_id : 0;
  if (const auto arriving =
          picks_.Arriving(request.player(), state.generation, current, SteadySeconds())) {
    if (*arriving != static_cast<uint32_t>(hero->id)) {
      return std::unexpected("the player is changing to a hero they picked");
    }
    players::HeroResponse response;
    response.set_hero(*arriving);
    return response;
  }
  auto selected = players_.Observer().SelectPlayer(
      request.player(), state.xuid, state.generation, request.team(),
      {.definition = hero->native_definition_pointer, .id = static_cast<uint32_t>(hero->id)},
      **selection);
  if (!selected) {
    return std::unexpected(selected.error());
  }

  // Answer the hero selected.
  players::HeroResponse response;
  response.set_hero(static_cast<uint32_t>(hero->id));
  return response;
}

std::expected<void, std::string> Heroes::Respawn(const players::PlayerRequest& request) {
  // Resolve the respawn call and the player's live pawn.
  auto respawn = services_.Respawn();
  if (!respawn) {
    return std::unexpected(respawn.error());
  }
  auto sample = players_.Live(request.player());
  if (!sample) {
    return std::unexpected(sample.error());
  }

  // Without the team change a hero on its player's team still respawns.
  const auto change_team = services_.ChangeTeam();
  return players_.Observer().RespawnPlayer(
      request.player(), sample->session_generation, *respawn,
      change_team.value_or(gameinterop::ChangeTeamKeepingHero{}));
}

std::expected<void, std::string> Heroes::ChangeTeam(const players::ChangeTeamRequest& request) {
  // Resolve the team change and the player's connection.
  auto change_team = services_.ChangeTeam();
  if (!change_team) {
    return std::unexpected(change_team.error());
  }
  const auto state = gameinterop::ConnectionTracker::StateForSlot(request.player());
  if (!state.occupied) {
    return std::unexpected("no player is in that slot");
  }
  return players_.Observer().MovePlayer(request.player(), state.generation, request.team(),
                                        *change_team);
}

std::expected<void, std::string> Heroes::ClearItems(const players::PlayerRequest& request) {
  // Resolve the item tables and the player's live pawn.
  auto abilities = services_.Abilities();
  if (!abilities) {
    return std::unexpected(abilities.error());
  }
  auto items = services_.Items();
  if (!items) {
    return std::unexpected(items.error());
  }
  if (auto pawn = players_.LivePawn(request.player()); !pawn) {
    return std::unexpected(pawn.error());
  }
  return players_.Observer().ReconcileItems(request.player(), {}, **abilities, **items);
}

std::expected<void, std::string> Heroes::Freeze(const players::FreezeRequest& request) {
  // Check the player's hero is live, then freeze or release it.
  const auto slot = request.player();
  const bool frozen = !request.has_frozen() || request.frozen();
  if (auto pawn = players_.LivePawn(slot); !pawn) {
    return std::unexpected(pawn.error());
  }
  if (auto done = players_.Observer().SetPreparationFrozen(slot, frozen); !done) {
    return done;
  }

  // Remember the frozen heroes, so Clear can release them.
  if (frozen) {
    frozen_.Hold(slot);
  } else {
    frozen_.Forget(slot);
  }
  return {};
}

std::expected<void, std::string> Heroes::RestoreStamina(const players::PlayerRequest& request) {
  auto now = LatchTime();
  if (!now) {
    return std::unexpected(now.error());
  }
  if (auto pawn = players_.LivePawn(request.player()); !pawn) {
    return std::unexpected(pawn.error());
  }
  return players_.Observer().SetPracticeStamina(request.player(), *now);
}

std::expected<void, std::string> Heroes::SetStamina(const players::SetStaminaRequest& request) {
  auto now = LatchTime();
  if (!now) {
    return std::unexpected(now.error());
  }
  if (auto pawn = players_.LivePawn(request.player()); !pawn) {
    return std::unexpected(pawn.error());
  }
  return players_.Observer().SetPracticeStamina(request.player(), *now, request.stamina());
}

std::expected<float, std::string> Heroes::LatchTime() {
  // The simulation time keeps running through a pause, so a latch written
  // with it after a pause sits in the future of a clock without the paused
  // ticks, and the hero shows empty stamina until that clock catches up. A
  // latch without the paused ticks fills the hero under either clock. Without
  // game rules no pause has happened, and the two clocks agree.
  auto server = services_.Server();
  if (!server) {
    return std::unexpected(server.error());
  }

  // Read the server clock.
  auto now = (*server)->ReadClock();
  if (!now) {
    return std::unexpected(now.error());
  }

  // Without a match clock, the server time is the game time.
  auto clock = services_.Clock();
  if (!clock) {
    return now->current_time;
  }
  return (*clock)->GameTime(now->current_time, now->interval).value_or(now->current_time);
}

std::expected<void, std::string> Heroes::AdjustSouls(const players::AdjustSoulsRequest& request) {
  // Adjust the live player's souls.
  auto currency = services_.Currency();
  if (!currency) {
    return std::unexpected(currency.error());
  }
  if (auto pawn = players_.LivePawn(request.player()); !pawn) {
    return std::unexpected(pawn.error());
  }
  auto adjusted = players_.Observer().AdjustCurrency(request.player(), 0, request.delta(),
                                                     request.silent(), *currency);
  if (!adjusted) {
    return std::unexpected(adjusted.error());
  }
  return {};
}

std::expected<void, std::string> Heroes::AdjustUnsecuredSouls(
    const players::AdjustUnsecuredSoulsRequest& request) {
  // Adjust the live player's unsecured souls.
  auto currency = services_.Currency();
  if (!currency) {
    return std::unexpected(currency.error());
  }
  if (auto pawn = players_.LivePawn(request.player()); !pawn) {
    return std::unexpected(pawn.error());
  }
  auto adjusted = players_.Observer().AdjustUnsecuredSouls(
      request.player(), request.delta(), request.silent(), request.keep_total(), *currency);
  if (!adjusted) {
    return std::unexpected(adjusted.error());
  }
  return {};
}

std::expected<void, std::string> Heroes::AdjustAbilityPoints(
    const players::AdjustAbilityPointsRequest& request) {
  // Check that the live player holds every spend before changing either.
  auto currency = services_.Currency();
  if (!currency) {
    return std::unexpected(currency.error());
  }
  if (auto pawn = players_.LivePawn(request.player()); !pawn) {
    return std::unexpected(pawn.error());
  }
  const auto sample = players_.Observer().Observe(request.player());
  if (!sample || !sample->currencies) {
    return std::unexpected("native wallet unavailable");
  }
  // EAbilityPoints=1, EAbilityUnlocks=2.
  const std::array changes{std::pair{1u, request.points()}, std::pair{2u, request.unlocks()}};
  for (const auto [type, delta] : changes) {
    if (delta < 0 && (*sample->currencies)[type] < -delta) {
      return std::unexpected("the player holds fewer ability points or unlocks than the spend");
    }
  }

  // Apply each change silently.
  for (const auto [type, delta] : changes) {
    if (auto adjusted =
            players_.Observer().AdjustCurrency(request.player(), type, delta, true, *currency);
        !adjusted) {
      return std::unexpected(adjusted.error());
    }
  }
  return {};
}

std::expected<void, std::string> Heroes::StartingSouls(
    const players::StartingSoulsRequest& request) {
  // Set the live player's starting souls.
  auto currency = services_.Currency();
  if (!currency) {
    return std::unexpected(currency.error());
  }
  if (auto pawn = players_.LivePawn(request.player()); !pawn) {
    return std::unexpected(pawn.error());
  }
  auto prepared =
      players_.Observer().PrepareStartingSouls(request.player(), request.souls(), *currency);
  if (!prepared) {
    return std::unexpected(prepared.error());
  }
  return {};
}

std::expected<void, std::string> Heroes::ResetHero(const players::ResetHeroRequest& request) {
  // Reset the live player's hero to fresh starting souls.
  auto currency = services_.Currency();
  if (!currency) {
    return std::unexpected(currency.error());
  }
  auto reset = services_.ResetHero();
  if (!reset) {
    return std::unexpected(reset.error());
  }
  if (auto pawn = players_.LivePawn(request.player()); !pawn) {
    return std::unexpected(pawn.error());
  }
  auto fresh =
      players_.Observer().ResetStartingSouls(request.player(), request.souls(), *currency, *reset);
  if (!fresh) {
    return std::unexpected(fresh.error());
  }
  return {};
}

std::expected<void, std::string> Heroes::HoldLevelSouls(int32_t slot, int32_t level) {
  // Resolve the native calls and the souls progression leaves out of a level.
  auto required = services_.RequiredSouls();
  if (!required) {
    return std::unexpected(required.error());
  }
  auto currency = services_.Currency();
  if (!currency) {
    return std::unexpected(currency.error());
  }
  auto variables = gameinterop::ConsoleVariables::Resolve();
  if (!variables) {
    return std::unexpected(variables.error());
  }
  auto starting = variables->ReadInt32("citadel_player_starting_gold");
  if (!starting) {
    return std::unexpected(starting.error());
  }

  // Move the hero's souls into the level's band.
  auto held = players_.Observer().HoldLevelSouls(slot, level, *starting, *required, *currency);
  if (!held) {
    return std::unexpected(held.error());
  }
  return {};
}

std::expected<void, std::string> Heroes::Kill(const players::PlayerRequest& request) {
  // Kill the live player's hero unless it is already dead.
  auto damage = services_.Damage();
  if (!damage) {
    return std::unexpected(damage.error());
  }
  auto sample = players_.Live(request.player());
  if (!sample) {
    return std::unexpected(sample.error());
  }
  return (*damage)->Kill(sample->pawn);
}

}  // namespace modlock::wasm
