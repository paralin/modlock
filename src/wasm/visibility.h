#pragma once

#include <google/protobuf/repeated_field.h>

#include <algorithm>
#include <cstdint>
#include <expected>
#include <iterator>
#include <map>
#include <optional>
#include <set>
#include <string>

#include "modlock/gameinterop/transmit_hook.h"

namespace modlock::wasm {

// Visibility is one mod's limits on which players receive what it placed: the
// entities hidden from each player, and the entities shown only to an
// audience. A limit is kept under the handle the entity had when the mod
// created it, which is the number the mod names it by. A limit covers the
// entities parented below its entity too, such as a trail on a model, which
// the engine would otherwise send on their own. The shared transmit hook
// applies every mod's limits to each player's transmit set.
class Visibility {
 public:
  // Audience returns the slot bits of players, refusing a slot out of range.
  static std::expected<uint64_t, std::string> Audience(
      const google::protobuf::RepeatedField<int32_t>& players);

  // Hide withholds entity from the player in slot.
  void Hide(int32_t slot, uint32_t entity) { hidden_[slot].insert(entity); }

  // Unhide sends entity to the player in slot again.
  void Unhide(int32_t slot, uint32_t entity);

  // ShowOnlyTo sends entity only to the players in the slot bits.
  void ShowOnlyTo(uint32_t entity, uint64_t slots) { audiences_[entity] = slots; }

  // ShowToAll sends entity to every player again.
  void ShowToAll(uint32_t entity) { audiences_.erase(entity); }

  // Replace applies entity's limits to the entity replacement names from now
  // on, for a text the game had to build again.
  void Replace(uint32_t entity, uint32_t replacement) { replaced_[entity] = replacement; }

  // Remove folds a removed entity's limits into one audience, which holds
  // while the engine retires the entity and until Prune finds it gone, so a
  // player who could not see it does not receive it at its end.
  void Remove(uint32_t entity);

  // Leave forgets the player in slot, so whoever takes the slot next starts
  // outside every audience and sees every entity.
  void Leave(int32_t slot);

  // Prune drops the limits of each entity gone reports gone, so a new entity
  // that takes its index reaches every player. An entity returns reports true
  // for may be built again, so its limits stay and apply to nothing until
  // Replace names the new one.
  template <typename Gone, typename Returns>
  void Prune(Gone gone, Returns returns);

  // Withhold clears from set what its player must not receive.
  // for_each_descendant(handle, visit) visits the handle of each entity
  // parented below handle's.
  template <typename ForEachDescendant>
  void Withhold(gameinterop::TransmitSet& set, ForEachDescendant for_each_descendant) const;

  // Empty reports whether every player receives everything.
  bool Empty() const { return hidden_.empty() && audiences_.empty(); }

  // Clear forgets every limit.
  void Clear() { *this = {}; }

 private:
  // Current returns the handle entity's limits apply to, or nothing while the
  // entity is gone and may be built again.
  std::optional<uint32_t> Current(uint32_t entity) const;

  // hidden_ maps each player's slot to the entities hidden from them.
  std::map<int32_t, std::set<uint32_t>> hidden_;
  // audiences_ maps each entity shown only to some players to the bits of
  // their slots.
  std::map<uint32_t, uint64_t> audiences_;
  // replaced_ maps each entity the game built again to its current handle, or
  // to nothing while it is gone. It stays empty until that happens to a text,
  // so the transmit pass reads no map per entity.
  std::map<uint32_t, std::optional<uint32_t>> replaced_;
};

inline std::optional<uint32_t> Visibility::Current(uint32_t entity) const {
  if (!replaced_.empty()) {
    if (const auto found = replaced_.find(entity); found != replaced_.end()) {
      return found->second;
    }
  }
  return entity;
}

template <typename Gone, typename Returns>
void Visibility::Prune(Gone gone, Returns returns) {
  // Drop reports whether entity's limits go: it is gone for good.
  const auto drop = [&](uint32_t entity) {
    const auto current = Current(entity);
    if (current && !gone(*current)) {
      return false;
    }
    if (returns(entity)) {
      replaced_[entity] = std::nullopt;
      return false;
    }
    return true;
  };

  // Drop them from every player's hidden set and from the audiences.
  for (auto it = hidden_.begin(); it != hidden_.end();) {
    std::erase_if(it->second, drop);
    it = it->second.empty() ? hidden_.erase(it) : std::next(it);
  }
  std::erase_if(audiences_, [&](const auto& entry) { return drop(entry.first); });
}

template <typename ForEachDescendant>
void Visibility::Withhold(gameinterop::TransmitSet& set,
                          ForEachDescendant for_each_descendant) const {
  // Withholding an entity withholds what hangs below it.
  const auto below = [&](uint32_t handle) {
    for_each_descendant(handle, [&](uint32_t child) { set.Withhold(child); });
  };

  // Withhold each entity hidden from the set's player.
  if (const auto hidden = hidden_.find(set.Slot()); hidden != hidden_.end()) {
    for (const auto entity : hidden->second) {
      if (const auto current = Current(entity)) {
        set.Withhold(*current);
        below(*current);
      }
    }
  }

  // The engine's pass already set the bits of entities sent to every client,
  // TransmitAlways ones included, so clearing them here still withholds them.
  for (const auto& [entity, slots] : audiences_) {
    if (const auto current = Current(entity); current && set.WithholdUnlessIn(*current, slots)) {
      below(*current);
    }
  }
}

}  // namespace modlock::wasm
