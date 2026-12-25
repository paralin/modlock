#pragma once

#include <functional>
#include <string_view>

#include "src/wasm/manifest.pb.h"
#include "wasm/definitions/definition_changes.h"

namespace modlock::wasm {

// DefinitionTuning keeps a mod's definition changes in the loaded server.dll:
// written once in each world and for each build, and undone when the instance
// that brought them halts.
class DefinitionTuning {
 public:
  using Log = std::function<void(std::string_view)>;

  // Apply writes manifest's changes unless they are already in place, keeping
  // what they overwrite. Definitions that have not loaded yet are tried again
  // on a later call. log hears of each problem and of the result.
  void Apply(const Manifest& manifest, const Log& log);

  // Renew has the next Apply write the changes again, for a new world or a
  // new build.
  void Renew() { applied_ = false; }

  // ForgetWorld drops the kept values that end with the world.
  void ForgetWorld() { undo_.ForgetWorld(); }

  // Undo writes the game's own values back while server.dll is still loaded.
  void Undo();

 private:
  // applied_ is true once the changes are written in the current world.
  bool applied_ = false;
  // undo_ keeps the game's own values that the changes overwrote.
  DefinitionUndo undo_;
};

}  // namespace modlock::wasm
