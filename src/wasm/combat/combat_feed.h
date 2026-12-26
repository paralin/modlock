#pragma once

#include <cstdint>
#include <functional>
#include <mutex>
#include <optional>
#include <string>
#include <unordered_map>
#include <vector>

#include "modlock/engine_host.h"
#include "modlock/gameinterop/combat_events.h"
#include "src/wasm/wasm.pb.h"
#include "wasm/players/hero_movement.h"
#include "wasm/players/player_scope.h"
#include "wasm/runtime/mods.h"

namespace modlock::wasm {

// CombatFeed delivers the game's combat to a mod: each hit as it lands, for
// the mod to rule, and then the applied hits, kills, casts, heals, levels,
// swings, parries and watched modifier events, queued until the next frame. It
// also samples the watched heroes' movement with the facts the game announced
// about it. The engine may report off the engine thread, so a lock guards the
// queues.
class CombatFeed {
 public:
  static constexpr size_t kMaxQueued = 1024;

  // mod and game outlive the feed.
  CombatFeed(LoadedMod& mod, Game& game) : mod_(mod), game_(game) {}

  // Listen subscribes once, while the running mod wants combat, moves players
  // or serves only some.
  void Listen();

  // NewWorld lets Listen try again in a new world after its hook failed.
  void NewWorld() { unavailable_ = false; }

  // Rescope drops the subscription, since a limited mod rules hits even when
  // it wants none; Listen subscribes again with the new scope.
  void Rescope();

  // Deliver tells the mod what the game queued since the last frame.
  void Deliver();

  // Sample fills a frame that starts a new tick with the watched heroes'
  // movement and the facts queued since the last one.
  void Sample(FrameEvent& frame);

  // Drop ends the subscription and forgets the queues and watched events.
  void Drop();

 private:
  friend struct CombatQueueTestPeer;

  // Queues is what the game reported since the last frame, beside the applied
  // hits. typed holds heals, levels, swings and parries in the order the game
  // fired them.
  struct Queues {
    std::vector<gameinterop::AbilityExecutedEvent> casts;
    std::vector<gameinterop::CombatEvent> typed;
    std::vector<gameinterop::ModifierFiredEvent> fired;
  };

  // Hit rules one hit before it lands, and reports whether to block it.
  bool Hit(const gameinterop::DamageContactEvent& contact);

  // Contact returns what the mod does with a hit between the entities with
  // the handles attacker and victim.
  PlayerScope::Contact Contact(uint32_t attacker, uint32_t victim) const;

  // Queue takes one report of the game for a mod whose wants ask for it, and
  // a movement fact or completed interaction for the movement samples.
  void Queue(const gameinterop::CombatEvent& event, const StartResult& wants);

  // Watch asks the game for the modifier events the mod named.
  void Watch();

  void DeliverDamaged(const gameinterop::DamageTakenEvent& hit);
  void DeliverTyped(const gameinterop::CombatEvent& fact);
  void DeliverFired(const gameinterop::ModifierFiredEvent& fact,
                    const std::vector<std::string>& names);

  // Serves reports whether the mod hears about the entity with this handle:
  // any entity for a mod that serves everyone, and only its players' heroes
  // for a limited one.
  bool Serves(uint32_t entity) const;

  // SlotOf returns the slot of the player whose hero has this handle, or -1.
  int32_t SlotOf(uint32_t handle) const { return game_.roster.SlotOfPawn(handle).value_or(-1); }

  LoadedMod& mod_;
  Game& game_;
  // unavailable_ is true once the combat hook failed to install in this
  // world; the next world and a new scope try again.
  bool unavailable_ = false;
  // adjusted_ carries the amount the mod chose for the hit being decided,
  // from suppression to adjustment, which the engine runs back to back.
  std::optional<float> adjusted_;
  // sampled_ is the last tick the movement samples went out on.
  std::optional<uint64_t> sampled_;

  // lock_ guards the state below. watched_ holds, by the running game's value
  // for each watched modifier event, the names the mod gave it.
  std::mutex lock_;
  std::vector<gameinterop::DamageTakenEvent> damaged_;
  Queues queued_;
  std::vector<HeroMovement::MovementFact> facts_;
  std::unordered_map<uint32_t, std::vector<std::string>> watched_;

  // subscription_ is last, so its callbacks stop before the queues go.
  Subscription subscription_;
};

}  // namespace modlock::wasm
