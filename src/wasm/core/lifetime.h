#pragma once

#include <cstdint>
#include <functional>
#include <map>
#include <optional>
#include <utility>

#include "wasm/core/module.h"

namespace modlock::wasm {

// Then is what an event does to a held value: keep it, forget it, or take it
// back out of the running game and forget it.
enum class Then : uint8_t { kUndecided, kKeep, kDrop, kUndo };
using enum Then;

// SlotLife is what each event does to a value held for a player's slot.
struct SlotLife {
  // leave is for the slot's own player; the others' values stay.
  Then leave{};
  Then world_ending{};
  Then clear{};
};

// WorldLife is what each event does to a value that belongs to no player.
struct WorldLife {
  Then world_ending{};
  Then clear{};
};

// ForSlot is life as a SlotLife that a leaving player does not end.
constexpr SlotLife ForSlot(WorldLife life) {
  return {.leave = kKeep, .world_ending = life.world_ending, .clear = life.clear};
}

// Decided reports whether life says what every event does.
constexpr bool Decided(SlotLife life) {
  return life.leave != kUndecided && life.world_ending != kUndecided && life.clear != kUndecided;
}

// Undoes reports whether some event takes the value back out of the game.
constexpr bool Undoes(SlotLife life) {
  return life.leave == kUndo || life.world_ending == kUndo || life.clear == kUndo;
}

// HeldMap holds values by key. It does not compile until its life decides
// every event, and one that undoes a value takes the undo function when it is
// built. An entry is gone before its undo runs, so the undo may call back into
// the module, and it must not hold a value again. Destroying the map runs no
// undo.
template <typename Key, typename T, SlotLife kLife>
  requires(Decided(kLife))
class HeldMap final : public Held {
 public:
  // Undo takes the value held for a key back out of the game.
  using Undo = std::function<void(Key, T&)>;

  explicit HeldMap(Module& module)
    requires(!Undoes(kLife))
      : Held(module) {}

  HeldMap(Module& module, Undo undo)
    requires(Undoes(kLife))
      : Held(module), undo_(std::move(undo)) {}

  // Hold stores value for key in place of any other, without undoing the old
  // one, and returns it.
  T& Hold(Key key, T value = {}) {
    return values_.insert_or_assign(key, std::move(value)).first->second;
  }

  // Edit returns the value held for key, holding a default one first when
  // there is none.
  T& Edit(Key key) { return values_[key]; }

  // Forget drops the value held for key without undoing it.
  void Forget(Key key) { values_.erase(key); }

  // ForgetIf drops each value that drop(key, value) returns true for.
  template <typename Drop>
  void ForgetIf(Drop drop) {
    std::erase_if(values_, [&](auto& entry) { return drop(entry.first, entry.second); });
  }

  // Release undoes the value held for key and drops it.
  void Release(Key key)
    requires(Undoes(kLife))
  {
    if (auto entry = values_.extract(key)) {
      undo_(entry.key(), entry.mapped());
    }
  }

  // Find returns the value held for key, or null.
  T* Find(Key key) {
    const auto found = values_.find(key);
    return found == values_.end() ? nullptr : &found->second;
  }

  const T* Find(Key key) const {
    const auto found = values_.find(key);
    return found == values_.end() ? nullptr : &found->second;
  }

  bool Contains(Key key) const { return values_.contains(key); }

  bool Empty() const { return values_.empty(); }

  // begin and end walk the held keys and values in key order.
  auto begin() const { return values_.begin(); }

  auto end() const { return values_.end(); }

  void WorldEnding() override { End<kLife.world_ending>(); }

  void Leave(int32_t slot) override {
    if constexpr (kLife.leave == kDrop) {
      Forget(slot);
    } else if constexpr (kLife.leave == kUndo) {
      Release(slot);
    }
  }

  void Clear() override { End<kLife.clear>(); }

 private:
  // End does what kThen says to every value, in key order.
  template <Then kThen>
  void End() {
    if constexpr (kThen == kDrop) {
      values_.clear();
    } else if constexpr (kThen == kUndo) {
      // An undo may release other entries, so find the next key each time.
      for (auto next = values_.begin(); next != values_.end();) {
        const Key key = next->first;
        Release(key);
        next = values_.upper_bound(key);
      }
    }
  }

  std::map<Key, T> values_;
  Undo undo_;
};

// PerSlot holds values by player slot.
template <typename T, SlotLife kLife>
using PerSlot = HeldMap<int32_t, T, kLife>;

// PerEntity holds values by entity handle.
template <typename T, WorldLife kLife>
using PerEntity = HeldMap<uint32_t, T, ForSlot(kLife)>;

// Single holds one value or none, under the same rules as HeldMap.
template <typename T, WorldLife kLife>
  requires(Decided(ForSlot(kLife)))
class Single final : public Held {
 public:
  // Undo takes the value back out of the game.
  using Undo = std::function<void(T&)>;

  explicit Single(Module& module)
    requires(!Undoes(ForSlot(kLife)))
      : Held(module) {}

  Single(Module& module, Undo undo)
    requires(Undoes(ForSlot(kLife)))
      : Held(module), undo_(std::move(undo)) {}

  // Hold stores value in place of any other, without undoing the old one, and
  // returns it.
  T& Hold(T value = {}) { return value_.emplace(std::move(value)); }

  // Edit returns the held value, holding a default one first when there is
  // none.
  T& Edit() { return value_ ? *value_ : value_.emplace(); }

  // Forget drops the value without undoing it.
  void Forget() { value_.reset(); }

  // Take returns the value and drops it.
  std::optional<T> Take() { return std::exchange(value_, std::nullopt); }

  // Release undoes the value and drops it.
  void Release()
    requires(Undoes(ForSlot(kLife)))
  {
    if (auto value = Take()) {
      undo_(*value);
    }
  }

  // Find returns the held value, or null.
  T* Find() { return value_ ? &*value_ : nullptr; }

  const T* Find() const { return value_ ? &*value_ : nullptr; }

  explicit operator bool() const { return value_.has_value(); }

  void WorldEnding() override { End<kLife.world_ending>(); }

  void Clear() override { End<kLife.clear>(); }

 private:
  // End does what kThen says to the value.
  template <Then kThen>
  void End() {
    if constexpr (kThen == kDrop) {
      Forget();
    } else if constexpr (kThen == kUndo) {
      Release();
    }
  }

  std::optional<T> value_;
  Undo undo_;
};

}  // namespace modlock::wasm
