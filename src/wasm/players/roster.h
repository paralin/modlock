#pragma once

#include <array>
#include <cstdint>
#include <functional>
#include <optional>
#include <string>
#include <vector>

#include "modlock/gameinterop/pawn_observer.h"
#include "src/wasm/players/players.pb.h"
#include "try.h"
#include "wasm/core/module.h"
#include "wasm/core/services.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/input_hooks.h"

namespace modlock::wasm {

// Roster is a mod's view of the seated players and their heroes. It owns the
// pawn observer, which samples each player's hero once per frame; the modules
// that act on heroes reach it through Observer. A world change drops the
// observer's cached pawns, since the engine frees them with the world.
class Roster final : public Module, public PlayersCalls {
 public:
  // Describe adds what the host knows of each player to the list Players
  // returns.
  using Describe = std::function<void(players::PlayersResponse&)>;

  // services and input outlive the roster.
  Roster(GameServices& services, InputHooks& input, Describe describe);

  // Hero is one live hero this frame. Velocity is absent when the game's
  // motion field cannot be read.
  struct Hero {
    int32_t slot = 0;
    uint32_t handle = 0;
    void* pawn = nullptr;
    std::array<float, 3> feet{};
    std::optional<std::array<float, 3>> velocity;
  };

  // Players returns every seated player, connected or away, with its
  // identity, readiness and presence, and what the host adds.
  Result<players::PlayersResponse> Players() override;

  // Pawn answers the player's hero, or no pawn for a slot without one or a
  // spectator; Pawns answers every live hero in slot order.
  Result<players::PawnResponse> Pawn(const players::PlayerRequest& request) override;
  Result<players::PawnsResponse> Pawns() override;

  // Live returns the observed pawn of slot for this frame.
  Result<gameinterop::PawnObserver::Sample> Live(int32_t slot);

  // LivePawn returns the pawn Live would observe for slot, without reading its
  // sample, for a call that only acts on the hero. The pointer is borrowed for
  // the call.
  Result<void*> LivePawn(int32_t slot) const;

  // SlotOfPawn returns the slot of the player whose hero the entity handle
  // names, or no value for any other entity.
  std::optional<int32_t> SlotOfPawn(uint32_t handle) const { return observer_.SlotOfPawn(handle); }

  // Heroes returns every live hero this frame.
  std::vector<Hero> Heroes();

  // Observer is the pawn observer the hero modules act through.
  gameinterop::PawnObserver& Observer() { return observer_; }

  const gameinterop::PawnObserver& Observer() const { return observer_; }

  // WorldReady prepares the observer's seams and the holding-idol state that
  // Pawn reads.
  void WorldReady() override;

  // AfterWorldEnding forgets the observer's cached pawns.
  void AfterWorldEnding() override;

 private:
  // FillPawn copies the player's sampled hero into pawn.
  void FillPawn(int32_t slot, const gameinterop::PawnObserver::Sample& sample, players::Pawn* pawn);

  GameServices& services_;
  InputHooks& input_;
  Describe describe_;
  gameinterop::PawnObserver observer_;
};

}  // namespace modlock::wasm
