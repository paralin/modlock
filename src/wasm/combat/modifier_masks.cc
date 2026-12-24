//go:build deps_only

#include "wasm/combat/modifier_masks.h"

#include <cstddef>

#include "try.h"
#include "wasm/core/services.h"
#include "wasm/core/values.h"

namespace modlock::wasm {

Result<std::optional<ModifierWord>> FindModifierWord(GameServices& services, void* entity,
                                                     const std::string& state) {
  // Resolve the mask layout and the state's bit.
  MODLOCK_TRY(layout, services.Modifiers());
  MODLOCK_TRY(value, services.ModifierState(state));
  if (*value < 0 || static_cast<size_t>(*value) >= layout->mask_size * 8) {
    return std::unexpected(state + " is outside the modifier state masks");
  }

  // Read the entity's modifier property.
  unsigned char* property = nullptr;
  if (!TryRead(entity, layout->property, property)) {
    return std::unexpected("cannot read the entity's modifiers");
  }
  if (property == nullptr) {
    return std::nullopt;
  }

  // Point at the word that holds the state in each mask.
  const auto word = static_cast<size_t>(*value / 32) * sizeof(uint32_t);
  return ModifierWord{
      .ordinary = property + layout->mask + word,
      .predicted = property + layout->predicted_mask + word,
      .bit = uint32_t{1} << (*value % 32),
  };
}

Result<bool> ReadModifierState(GameServices& services, uint32_t handle, const std::string& state) {
  // Find the entity and the mask word that holds the state.
  MODLOCK_TRY(entity, LiveEntity(handle));
  MODLOCK_TRY(word, FindModifierWord(services, *entity, state));
  if (!*word) {
    return false;
  }

  // Either mask holding the bit makes the state active.
  uint32_t ordinary = 0;
  uint32_t predicted = 0;
  if (!TryRead((*word)->ordinary, 0, ordinary) || !TryRead((*word)->predicted, 0, predicted)) {
    return std::unexpected("cannot read the entity's modifier states");
  }
  return ((ordinary | predicted) & (*word)->bit) != 0;
}

Result<> SetModifierState(GameServices& services, uint32_t handle, const std::string& state,
                          bool active) {
  // Find the entity and the mask word that holds the state.
  MODLOCK_TRY(entity, LiveEntity(handle));
  MODLOCK_TRY(word, FindModifierWord(services, *entity, state));
  if (!*word) {
    return std::unexpected("the entity has no modifiers");
  }

  // Read the ordinary mask and set or clear the state's bit.
  uint32_t current = 0;
  if (!TryRead((*word)->ordinary, 0, current)) {
    return std::unexpected("cannot read the entity's modifier states");
  }
  const uint32_t desired = active ? current | (*word)->bit : current & ~(*word)->bit;
  if (desired == current) {
    return {};
  }

  // Friendly fire lifts the check that keeps a hero's bullets off itself.
  if (active && state == "MODIFIER_STATE_FRIENDLY_FIRE_ENABLED") {
    services.GuardOwnShots();
  }

  // Write the mask back and send it.
  if (!TryWrite((*word)->ordinary, 0, desired)) {
    return std::unexpected("cannot write the entity's modifier states");
  }
  if (!gameinterop::NotifyEntityStateChanged(*entity)) {
    return std::unexpected("cannot replicate the entity's modifier states");
  }
  return {};
}

}  // namespace modlock::wasm
