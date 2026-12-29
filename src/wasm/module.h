#pragma once

#include <cstdint>
#include <expected>
#include <ranges>
#include <string>
#include <vector>

#include "modlock/gameinterop/world_entities.h"

namespace modlock::wasm {

class Module;

// Held is state a module keeps for its mod, which decides for itself what each
// event that ends a mod's hold does to it. It registers with its module when
// it is built, so the module releases it without naming it. core/lifetime.h has
// the containers that cover most state.
class Held {
 public:
  Held(const Held&) = delete;
  Held& operator=(const Held&) = delete;

  // WorldEnding runs before the world goes.
  virtual void WorldEnding() = 0;

  // Leave runs when the player in slot left.
  virtual void Leave(int32_t) {}

  // Clear runs as the mod stops or is replaced.
  virtual void Clear() = 0;

 protected:
  // module outlives the state, which is one of its members.
  explicit Held(Module& module);
  ~Held() = default;
};

// Module is one domain of a mod's game: it owns that domain's state and its
// part of the game's lifecycle. Game calls every event on every module it
// holds. A module keeps its state in Held members, and each event releases
// them, the last declared first, before it runs the module's own After hook.
// Everything runs on the engine thread.
class Module {
 public:
  Module() = default;
  Module(const Module&) = delete;
  Module& operator=(const Module&) = delete;
  virtual ~Module() = default;

  // Frame runs once per server frame while the mod runs.
  virtual void Frame() {}

  // WorldStarting runs when the engine starts a world, before its map spawns. A
  // mod that loads after that hears only of WorldReady.
  virtual void WorldStarting() {}

  // WorldReady runs when a map has loaded.
  virtual void WorldReady() {}

  // WorldEnding runs before the world goes; the module drops what the world
  // held and keeps what follows the mod into the next world.
  void WorldEnding() {
    for (auto* held : std::views::reverse(held_)) {
      held->WorldEnding();
    }
    AfterWorldEnding();
  }

  // Leave runs when the player in slot left, or the mod stops serving them, so
  // the next player there starts clear.
  void Leave(int32_t slot) {
    for (auto* held : std::views::reverse(held_)) {
      held->Leave(slot);
    }
    AfterLeave(slot);
  }

  // Clear releases everything the mod held through this module, as the mod
  // stops or is replaced.
  void Clear() {
    for (auto* held : std::views::reverse(held_)) {
      held->Clear();
    }
    AfterClear();
  }

 protected:
  // The After hooks do what an event needs beyond releasing the Held members,
  // such as resetting a cache or releasing state whose entries depend on each
  // other.
  virtual void AfterWorldEnding() {}

  virtual void AfterLeave(int32_t) {}

  virtual void AfterClear() {}

 private:
  friend class Held;

  // held_ lists the module's Held members in the order they are declared.
  std::vector<Held*> held_;
};

inline Held::Held(Module& module) {
  module.held_.push_back(this);
}

// WorldSource gives a module the loaded world's entity operations without
// naming the module that owns them.
class WorldSource {
 public:
  // Entities returns this world's entity operations, building them on first
  // use.
  virtual std::expected<gameinterop::WorldEntities*, std::string> Entities() = 0;

 protected:
  ~WorldSource() = default;
};

}  // namespace modlock::wasm
