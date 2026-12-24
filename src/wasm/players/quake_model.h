#pragma once

#include <cstdint>
#include <map>
#include <optional>

#include "quake/player_movement.h"
#include "wasm/runtime/mods.h"

namespace modlock::wasm {

// QuakeModel moves a mod's players with the QuakeWorld movement its manifest
// asks for, on the server, while a world is loaded.
class QuakeModel {
 public:
  // mod and game outlive the model.
  QuakeModel(LoadedMod& mod, Game& game) : mod_(mod), game_(game) {}

  // WorldReady installs the model once, for a running mod that asks for it.
  void WorldReady();

  // Frame tells the mod of last frame's landings and gives the model this
  // frame's heroes.
  void Frame();

  // Stop returns the players to the game's own movement.
  void Stop();

 private:
  // FindFloor names the world entity the heroes land on, once.
  void FindFloor();

  LoadedMod& mod_;
  Game& game_;
  // model_ steps the heroes while it is set.
  std::optional<quake::PlayerMovement> model_;
  // slots_ maps this frame's heroes to their slots.
  std::map<uint32_t, int32_t> slots_;
  bool floor_known_ = false;
};

}  // namespace modlock::wasm
