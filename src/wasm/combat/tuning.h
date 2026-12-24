#pragma once

#include "wasm/combat/definition_changes.h"
#include "wasm/runtime/mods.h"

namespace modlock::wasm {

// Tuning writes the definition changes of a mod's manifest into the loaded
// server, and the game's own values back when the instance stops.
class Tuning {
 public:
  // mod outlives the tuning.
  explicit Tuning(LoadedMod& mod) : mod_(mod) {}

  // Frame writes the changes once per world, waiting for definitions that have
  // not loaded yet.
  void Frame();

  // WorldReady writes the changes again, since hero definitions belong to the
  // world, and WorldEnding forgets the ones that end with it.
  void WorldReady() { written_ = false; }

  void WorldEnding() { undo_.ForgetWorld(); }

  // Undo gives the game its own definitions back.
  void Undo();

 private:
  LoadedMod& mod_;
  bool written_ = false;
  // undo_ keeps the game's own values the changes overwrote.
  DefinitionUndo undo_;
};

}  // namespace modlock::wasm
