#pragma once

#include <compare>
#include <cstdint>
#include <functional>
#include <map>
#include <set>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "modlock/gameinterop/ability_modifier.h"
#include "src/wasm/abilities/abilities.pb.h"
#include "src/wasm/entities/entities.pb.h"
#include "src/wasm/fields/fields.pb.h"
#include "try.h"
#include "wasm/core/module.h"
#include "wasm/host_service.gen.h"
#include "wasm/players/roster.h"
#include "wasm/world/world.h"

namespace modlock::wasm {

class GameServices;

// Holder is who holds a modifier: the player in a slot, whose hero gets it
// back after each respawn, or one entity by its handle. Slots order first.
struct Holder {
  enum class Kind : uint8_t { kSlot, kEntity };

  static constexpr Holder Slot(int32_t slot) { return {Kind::kSlot, static_cast<uint32_t>(slot)}; }

  static constexpr Holder Entity(uint32_t handle) { return {Kind::kEntity, handle}; }

  // IsSlot reports whether the player in slot is the holder.
  constexpr bool IsSlot(int32_t slot) const { return *this == Slot(slot); }

  auto operator<=>(const Holder&) const = default;

  Kind kind;
  uint32_t id;
};

// ModifierHolds answers a mod's modifier calls and keeps what it holds: the
// modifiers each player's hero or each entity keeps until released, given back
// each frame after the game removes them, and the modifier states set again
// each frame after the game recomputes them. Every hold ends with the world,
// when its player leaves or when the mod stops, and a stop takes the held
// modifiers off their entities, so an endless modifier never outlives the mod.
class ModifierHolds final : public Module, public ModifiersCalls {
 public:
  // services, players and world outlive the holds.
  ModifierHolds(GameServices& services, Roster& players, World& world)
      : services_(services), players_(players), world_(world) {}

  ModifierHolds(const ModifierHolds&) = delete;
  ModifierHolds& operator=(const ModifierHolds&) = delete;

  Result<> HoldModifier(const abilities::HoldModifierRequest& request) override;
  Result<> GiveModifier(const abilities::GiveModifierRequest& request) override;
  Result<> HoldEntityModifier(const abilities::HoldEntityModifierRequest& request) override;
  Result<> GiveEntityModifier(const abilities::GiveEntityModifierRequest& request) override;
  Result<abilities::ModifiersResponse> Modifiers(const entities::EntityRequest& request) override;
  Result<fields::FieldResponse> ReadModifierField(
      const fields::ReadModifierFieldRequest& request) override;
  Result<abilities::ActiveResponse> ModifierState(
      const abilities::ModifierStateRequest& request) override;
  Result<> HoldModifierState(const abilities::HoldModifierStateRequest& request) override;

  // Hold keeps the modifier key on holder until Release, resolved with no
  // expiry. A hold that cannot start now does not stay, except on a player
  // without a living hero, whose hold waits for one.
  Result<> Hold(Holder holder, const std::string& key);

  // Release ends holder's hold on key and gives the modifier its own duration
  // back once nothing holds it. The modifier stays on the entity.
  void Release(Holder holder, const std::string& key);

  // KeepState holds state on the entity with handle from the next frame on,
  // as free-for-all holds friendly fire.
  void KeepState(uint32_t handle, const std::string& state);

  // ForgetState drops the hold KeepState took, for an entity that is gone.
  void ForgetState(uint32_t handle, const std::string& state);

  // ReleaseState drops the hold and clears state on the entity when it was
  // held.
  void ReleaseState(uint32_t handle, const std::string& state);

  // Apply sets every held state again, since the game recomputes states each
  // frame and on teleport, and forgets a hold whose entity is gone. It gives
  // held modifiers back to the living heroes and entities that lost them. A
  // teleport calls it at once, and Frame once a frame.
  void Apply();

  void WorldReady() override;
  void Frame() override;

  void AfterWorldEnding() override;
  void AfterLeave(int32_t slot) override;
  void AfterClear() override;

 private:
  // SlotSource returns the ability that applies the modifier key to slot's live
  // hero: the ability before the key's slash when the hero owns it, and
  // otherwise, as for a top-level modifier, the hero's first ability.
  Result<gameinterop::PawnObserver::Ability> SlotSource(int32_t slot, std::string_view key);

  // EntitySource returns the handle of key's parent ability when handle is a
  // player's hero that owns it, or kInvalidEHandleIndex.
  uint32_t EntitySource(uint32_t handle, std::string_view key);

  // EntityModifiers returns the address of each modifier entity holds, in
  // the game's order, or none for an entity without a modifier property.
  Result<std::vector<unsigned char*>> EntityModifiers(void* entity);

  // EnsureHeldModifier resolves key with no expiry once for all active holds.
  Result<> EnsureHeldModifier(const std::string& key);

  // LivingEntity returns the entity that carries holder's modifier: the
  // player's hero, or the entity itself. It returns null while that is dead or
  // the player has no hero.
  Result<void*> LivingEntity(Holder holder, const gameinterop::AbilityModifier& modifier);

  // Renew gives holder the held modifier when it lacks it, and returns whether
  // holder is alive to carry it.
  Result<bool> Renew(Holder holder, const std::string& key);

  // ReleaseIf ends each modifier hold whose holder ends(holder) returns true
  // for.
  template <typename Ends>
  void ReleaseIf(Ends ends);

  // ReleaseModifiers ends every modifier hold.
  void ReleaseModifiers();

  GameServices& services_;
  Roster& players_;
  // world_ removes the held modifiers from their entities on Clear.
  World& world_;
  // states_ is the modifier states held, by entity handle and name; Frame
  // sets them again.
  std::set<std::pair<uint32_t, std::string>> states_;
  // held_ is the modifiers held, by holder and modifier key; modifiers_
  // resolves each key once with no expiry while anything holds it.
  std::set<std::pair<Holder, std::string>> held_;
  std::map<std::string, gameinterop::AbilityModifier, std::less<>> modifiers_;
};

}  // namespace modlock::wasm
