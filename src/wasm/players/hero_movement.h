#pragma once

#include <array>
#include <cstdint>
#include <optional>
#include <span>
#include <string>
#include <variant>
#include <vector>

#include "modlock/gameinterop/command_hook.h"
#include "src/wasm/movement/movement.pb.h"
#include "try.h"
#include "wasm/combat/modifier_holds.h"
#include "wasm/core/lifetime.h"
#include "wasm/core/module.h"
#include "wasm/core/services.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/input_hooks.h"
#include "wasm/players/movement_steps.h"
#include "wasm/players/roster.h"
#include "wasm/world/world.h"

namespace modlock::wasm {

// HeroMovement answers a mod's calls that move its players' heroes: teleporting,
// warping onto a zipline, moving, steering along a recorded path, driving a
// bot with commands, and setting a velocity. It samples the heroes whose
// movement the mod watches, and tells the host-wide movement and command
// hooks which heroes it steers and drives.
class HeroMovement final : public Module, public MovementCalls {
 public:
  // MovementFact is one movement fact the game announced for the hero with
  // the pawn handle; an executed ability carries the ability's handle, and
  // a completed interaction, with no action, the interaction.
  struct MovementFact {
    uint32_t pawn = 0;
    movement::MovementAction action = movement::MOVEMENT_ACTION_UNKNOWN;
    uint32_t ability = 0;
    std::optional<movement::Interaction> interaction;
  };

  // services, steps, input, players, world and modifiers outlive the movement.
  // It stands among the steps' sources while it lives, and on destruction lets
  // the movement hook go when no other mod moves a hero.
  HeroMovement(GameServices& services, MovementSteps& steps, InputHooks& input, Roster& players,
               World& world, ModifierHolds& modifiers);
  ~HeroMovement() override;

  HeroMovement(const HeroMovement&) = delete;
  HeroMovement& operator=(const HeroMovement&) = delete;

  Result<> Teleport(const movement::TeleportRequest& request) override;
  Result<> Zipline(const movement::ZiplineRequest& request) override;
  Result<> MovePlayer(const movement::MovePlayerRequest& request) override;
  Result<> Steer(const movement::SteerRequest& request) override;
  Result<> Drive(const movement::DriveRequest& request) override;
  Result<> SetVelocity(const movement::SetVelocityRequest& request) override;
  Result<> WatchMovement(const movement::WatchMovementRequest& request) override;

  // Moving reports whether the mod watches any player's movement.
  bool Moving() const { return !movers_.Empty(); }

  // Samples returns a sample of each watched, live hero, with the facts that
  // name its pawn.
  std::vector<movement::MovementSample> Samples(std::span<const MovementFact> facts);

  // DriveOf returns the command the mod drives the player in slot with, or
  // null.
  gameinterop::CommandHook::Command* DriveOf(int32_t slot) { return drives_.Find(slot); }

  // SteerOf returns the recording the mod replays on the player in slot, or
  // null.
  movement::Steering* SteerOf(int32_t slot) { return steers_.Find(slot); }

  // Moves reports whether the mod drives, steers or watches any player's
  // movement, so the movement hook must stay installed.
  bool Moves() const { return !movers_.Empty() || !steers_.Empty() || !drives_.Empty(); }

  // Aim sets pawn's eye angles, as the drive or steering the mod gave it.
  void Aim(void* pawn, const std::array<float, 3>& angles);

 private:
  // AfterClear lets the movement hook go when no other mod moves a hero.
  void AfterClear() override;

  // NearestZiplineNode returns where the zipline node nearest near stands
  // among those on lane that pawn's team may ride.
  Result<std::array<float, 3>> NearestZiplineNode(void* pawn, int32_t lane,
                                                  const std::array<float, 3>& near);

  GameServices& services_;
  MovementSteps& steps_;
  InputHooks& input_;
  Roster& players_;
  // world_ finds the zipline nodes.
  World& world_;
  // modifiers_ gives a teleported hero its held modifiers back at once.
  ModifierHolds& modifiers_;
  // movers_ is the players whose movement the mod watches, which it goes on
  // watching in the next world.
  PerSlot<std::monostate, SlotLife{.leave = kDrop, .world_ending = kKeep, .clear = kDrop}> movers_{
      *this};
  // steers_ holds the recording each steered player's hero replays, and
  // drives_ the command each driven bot's hero runs.
  PerSlot<movement::Steering, SlotLife{.leave = kDrop, .world_ending = kDrop, .clear = kDrop}>
      steers_{*this};
  PerSlot<gameinterop::CommandHook::Command,
          SlotLife{.leave = kDrop, .world_ending = kDrop, .clear = kDrop}>
      drives_{*this};
};

}  // namespace modlock::wasm
