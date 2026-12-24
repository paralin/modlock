#pragma once

#include <google/protobuf/repeated_field.h>

#include <compare>
#include <cstdint>
#include <functional>
#include <map>
#include <memory>
#include <optional>
#include <string_view>
#include <utility>
#include <variant>
#include <vector>

#include "modlock/gameinterop/transmit_hook.h"
#include "modlock/render/world_effect_seam.h"
#include "modlock/render/world_text_seam.h"
#include "try.h"
#include "wasm/core/module.h"

namespace modlock::wasm {

// PlacedKey names a thing a mod placed: an object by the identifier its
// creation call returned, or an entity by its handle. Objects order first.
struct PlacedKey {
  enum class Kind : uint8_t { kObject, kEntity };

  static constexpr PlacedKey Object(uint32_t id) { return {Kind::kObject, id}; }

  static constexpr PlacedKey Entity(uint32_t handle) { return {Kind::kEntity, handle}; }

  auto operator<=>(const PlacedKey&) const = default;

  Kind kind;
  uint32_t id;
};

// PlacedThing is one thing a mod placed and who may receive it.
struct PlacedThing {
  // Body is the wrapper that moves and removes an object. A plain entity, unit
  // or pickup has none.
  using Body = std::variant<std::monostate, std::unique_ptr<render::WorldEffect>,
                            std::unique_ptr<render::WorldTextEntity>>;

  // Limited reports whether some player may not receive the thing.
  bool Limited() const { return audience || hidden != 0; }

  // Allowed returns the slot bits of the players who may receive it.
  uint64_t Allowed() const { return audience.value_or(~uint64_t{0}) & ~hidden; }

  Body body;
  // entity is the handle of the engine entity behind the thing now, or none
  // when the engine rejected it.
  std::optional<uint32_t> entity;
  // audience is the slot bits of the players the mod shows the thing to, or
  // none while every player may receive it.
  std::optional<uint64_t> audience;
  // hidden is the slot bits of the players the mod hides it from.
  uint64_t hidden = 0;
};

// SlotBits returns the slot bits of players, refusing a slot out of range.
Result<uint64_t> SlotBits(const google::protobuf::RepeatedField<int32_t>& players);

// AtIndex reports whether the entity that handle names, index and serial, is
// still at its index in entity_system. An entity stays there while the engine
// deletes it, though it no longer has a live handle.
bool AtIndex(const void* entity_system, uint32_t handle);

// Placed is every object, entity, unit and pickup a mod placed in the world,
// and who may receive each. It removes them all, objects first, when the world
// ends or the mod stops. An object's identifier is never used again, even in a
// later world, and a thing whose entity is gone stays until the mod removes
// it.
//
// A limit covers the entities parented below its entity too, such as a trail
// on a model, which the engine would otherwise send on their own. It outlives
// the thing: a limited entity stays withheld from the same players while the
// engine removes it.
class Placed final : public Held {
 public:
  // RemoveEntity takes a plain entity out of the world.
  using RemoveEntity = std::function<void(uint32_t handle)>;

  Placed(Module& module, RemoveEntity remove) : Held(module), remove_(std::move(remove)) {}

  // AddObject keeps the object of body and returns its identifier.
  uint32_t AddObject(PlacedThing::Body body);

  // AddEntity keeps the entity with handle.
  void AddEntity(uint32_t handle);

  // Find returns the thing key names, or an error that suits its kind.
  Result<PlacedThing*> Find(PlacedKey key);

  bool Contains(PlacedKey key) const { return things_.contains(key); }

  // ShowOnlyTo sends thing only to the players in the slot bits.
  void ShowOnlyTo(PlacedThing& thing, uint64_t slots);

  // ShowToAll lifts thing's audience. The players it is hidden from still do
  // not receive it.
  void ShowToAll(PlacedThing& thing);

  // SetHidden hides thing from the player in slot, or shows it to them again.
  // It ignores a slot out of range.
  void SetHidden(PlacedThing& thing, int32_t slot, bool hidden);

  // SetText replaces the words of the text object id. Its entity may change
  // with them. The new one takes over the identifier and the limits, and the
  // old one keeps the limits while the engine removes it.
  Result<> SetText(uint32_t id, std::string_view words);

  // RemoveObject takes the object id out of the world.
  Result<> RemoveObject(uint32_t id);

  // Retire forgets the thing key names, once its entity was told to go. A
  // limited entity stays withheld from the same players until it is gone.
  void Retire(PlacedKey key);

  // Prune forgets each retired entity that at_index reports gone from its
  // index, so a new entity there reaches every player.
  template <typename AtIndex>
  void Prune(AtIndex at_index) {
    std::erase_if(retiring_, [&](const auto& entry) { return !at_index(entry.first); });
  }

  // Withhold clears from set what its player must not receive. It reads only
  // the limited and retired things. at_index(handle) is AtIndex in the loaded
  // world, and for_each_descendant(handle, visit) visits the handle of each
  // entity parented below one.
  template <typename AtIndex, typename ForEachDescendant>
  void Withhold(gameinterop::TransmitSet& set, AtIndex at_index,
                ForEachDescendant for_each_descendant) const;

  void WorldEnding() override { RemoveAll(); }

  // Leave takes the slot out of every limit, so whoever takes it next is
  // outside every audience and hidden from nothing.
  void Leave(int32_t slot) override;

  void Clear() override { RemoveAll(); }

 private:
  // Relist keeps limited_ in step with thing after its limits changed.
  void Relist(const PlacedThing& thing);

  // Hide withholds a retired entity from every player not in allowed.
  void Hide(uint32_t entity, uint64_t allowed);

  // RemoveAll takes everything out of the world and forgets every limit.
  void RemoveAll();

  RemoveEntity remove_;
  std::map<PlacedKey, PlacedThing> things_;
  uint32_t next_object_ = 1;
  // limited_ is the things of things_ that are limited, so the transmit pass
  // does not walk the rest.
  std::vector<const PlacedThing*> limited_;
  // retiring_ maps each limited entity the engine was told to remove to the
  // slot bits of the players who may still receive it.
  std::map<uint32_t, uint64_t> retiring_;
};

template <typename AtIndex, typename ForEachDescendant>
void Placed::Withhold(gameinterop::TransmitSet& set, AtIndex at_index,
                      ForEachDescendant for_each_descendant) const {
  // The engine's pass already set the bits of entities sent to every client,
  // so clearing one here still withholds it. The set clears by index alone, so
  // an entity that left its index is skipped.
  const auto withhold = [&](uint32_t entity, uint64_t allowed) {
    if (at_index(entity) && set.WithholdUnlessIn(entity, allowed)) {
      for_each_descendant(entity, [&](uint32_t child) { set.Withhold(child); });
    }
  };
  for (const auto* thing : limited_) {
    if (thing->entity) {
      withhold(*thing->entity, thing->Allowed());
    }
  }
  for (const auto& [entity, allowed] : retiring_) {
    withhold(entity, allowed);
  }
}

}  // namespace modlock::wasm
