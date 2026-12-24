#pragma once

#include <array>
#include <cstdint>
#include <optional>
#include <string>

#include "modlock/gameinterop/ability_input_hook.h"
#include "modlock/gameinterop/command_hook.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "try.h"
#include "wasm/core/services.h"
#include "wasm/core/sources.h"
#include "wasm/players/input_changes.h"
#include "wasm/players/movement_steps.h"

namespace modlock::wasm {

// InputHooks is the host-wide hooks on players' buttons and commands. The
// input hook applies every mod's presses, remaps and blocks to each hero's
// input. The command hook reads the players' cameras, sends driven bots'
// commands, and reports the buttons of players without a hero. Each is
// installed the first time a mod needs it.
class InputHooks : public Sources<InputChanges> {
 public:
  // services and steps outlive the hooks.
  InputHooks(GameServices& services, MovementSteps& steps) : services_(services), steps_(steps) {}

  // Want installs the input hook once a world has loaded, or marks it wanted
  // until then.
  void Want();

  void WorldReady();

  // Commands installs the command hook. One that cannot install is not tried
  // again, since pawn reads ask every frame.
  Result<> Commands();

  // CameraPosition is the camera position of the player in slot, as the
  // command hook last read it; the first call installs the hook.
  std::optional<std::array<float, 3>> CameraPosition(int32_t slot);

 private:
  // Recorded is a player's changes recorded since tick, so the input hook and
  // the commands record a press once between them.
  struct Recorded {
    int32_t tick = 0;
    uint64_t pressed = 0;
    uint64_t released = 0;
  };

  // Blocked merges every mod's blocks for the player in slot.
  uint64_t Blocked(int32_t slot) const;

  // Filter applies every mod's presses and remaps to one player's input, and
  // returns the buttons the mods block.
  uint64_t Filter(gameinterop::AbilityInputHook::Input& input);

  // Observed records a player's button changes from their commands, which
  // arrive whatever their hero does: dead, spectating, or parked while the
  // player watches through another camera. It returns the spectator buttons
  // the mods block for the player, which the commands then withhold.
  uint64_t Observed(int32_t slot, uint64_t pressed, uint64_t released);

  // Record queues a player's button changes for every mod, once: a change the
  // other hook recorded in the last two ticks is dropped, since both see the
  // same press.
  void Record(int32_t slot, uint64_t pressed, uint64_t released);

  // Tick is the server's simulation tick, or nothing when it cannot be read.
  std::optional<int32_t> Tick();

  GameServices& services_;
  MovementSteps& steps_;
  bool wanted_ = false;
  bool world_ready_ = false;
  // held_ is each player's held buttons before blocking, for blocked edges.
  std::array<uint64_t, gameinterop::kMaxPlayerSlots> held_{};
  std::array<Recorded, gameinterop::kMaxPlayerSlots> recorded_{};
  std::optional<gameinterop::AbilityInputHook> input_;
  std::optional<Result<gameinterop::CommandHook>> commands_;
};

}  // namespace modlock::wasm
