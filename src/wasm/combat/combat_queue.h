#pragma once

#include <cstddef>
#include <cstdint>
#include <mutex>
#include <string>
#include <unordered_map>
#include <vector>

#include "modlock/gameinterop/combat_events.h"
#include "src/wasm/wasm.pb.h"
#include "wasm/movement/hero_movement.h"

namespace modlock::wasm {

// CombatQueue holds what one mod hears of the game's fights until a frame
// delivers it. The engine may report a fight off the engine thread, so every
// method takes the queue's lock. Each kind is kept in the order the game
// reported it, up to kLimit; the rest are dropped.
class CombatQueue {
 public:
  // kLimit bounds each kind of event queued between frames.
  static constexpr size_t kLimit = 1024;

  // Names maps a watched event's value in the running game to the names the
  // mod gave it.
  using Names = std::unordered_map<uint32_t, std::vector<std::string>>;

  // Fights is what a mod hears besides the damage.
  struct Fights {
    std::vector<gameinterop::AbilityExecutedEvent> casts;
    // typed holds the heals, levels, swings and parries.
    std::vector<gameinterop::CombatEvent> typed;
    std::vector<gameinterop::ModifierFiredEvent> fired;
    // watched names each event in fired.
    Names watched;
  };

  // Push queues what wants asks for in event, and its movement facts, which
  // the movement samples carry.
  void Push(const gameinterop::CombatEvent& event, const StartResult& wants);

  // Watch adds a name the mod gave the modifier event id, and reports whether
  // it is the event's first.
  bool Watch(uint32_t id, std::string name);

  // TakeHits takes the applied hits.
  std::vector<gameinterop::DamageTakenEvent> TakeHits();

  // TakeFights takes the casts, the typed events and the watched ones.
  Fights TakeFights();

  // TakeFacts takes the movement facts.
  std::vector<HeroMovement::MovementFact> TakeFacts();

  // Clear drops everything queued and every watch, and returns the ids of the
  // events that were watched.
  std::vector<uint32_t> Clear();

 private:
  std::mutex lock_;
  std::vector<gameinterop::DamageTakenEvent> hits_;
  Fights fights_;
  std::vector<HeroMovement::MovementFact> facts_;
};

}  // namespace modlock::wasm
