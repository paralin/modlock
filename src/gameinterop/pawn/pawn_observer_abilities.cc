#include <algorithm>
#include <cmath>
#include <cstring>
#include <span>

#include "gameinterop/entities/entity_list.h"
#include "gameinterop/finite.h"
#include "gameinterop/live_memory.h"
#include "gameinterop/pawn/pawn_observer_internal.h"
#include "gameinterop/utl_vector.h"
#include "modlock/gameinterop/entity_abi.h"
#include "modlock/gameinterop/pawn_observer.h"

namespace modlock::gameinterop {

namespace {

// ReadFinite reads the float at an optional offset, or is empty when the
// offset did not resolve or the value is not finite.
std::optional<float> ReadFinite(const unsigned char* entity, std::optional<size_t> offset) {
  // An unresolved offset has no value.
  if (!offset) {
    return std::nullopt;
  }

  // Read the value and keep it when finite.
  const auto value = ReadAt<float>(entity, *offset);
  if (!std::isfinite(value)) {
    return std::nullopt;
  }
  return value;
}

// ReadFiniteVector reads the vector at an optional offset, or is empty when
// the offset did not resolve or a component is not finite.
std::optional<std::array<float, 3>> ReadFiniteVector(const unsigned char* entity,
                                                     std::optional<size_t> offset) {
  // An unresolved offset has no value.
  if (!offset) {
    return std::nullopt;
  }

  // Read the value and keep it when finite.
  std::array<float, 3> value{};
  std::memcpy(value.data(), entity + *offset, sizeof(value));
  if (!AllFinite(value)) {
    return std::nullopt;
  }
  return value;
}

// ReadMovementSlotState reads the channel state every ability carries and the
// mantle, slide, wall jump and zipline state its movement slot carries.
void ReadMovementSlotState(const AbilityLayout& layout, const unsigned char* entity,
                           PawnObserver::Ability& ability) {
  // Read the channel, mantle and slide state.
  if (layout.channeling) {
    ability.channeling = entity[*layout.channeling] == 1;
  }
  if (ability.slot == layout.slots.mantle) {
    ability.mantle_start_time = ReadFinite(entity, layout.mantle_start_time);
  }
  if (ability.slot == layout.slots.slide && layout.sliding) {
    ability.sliding = entity[*layout.sliding] == 1;
  }
  if (ability.slot != layout.slots.jump) {
    return;
  }

  // The jump slot carries the wall jump count and the wall and zipline state.
  if (layout.consecutive_wall_jumps) {
    const auto count = ReadAt<int8_t>(entity, *layout.consecutive_wall_jumps);
    if (count >= 0) {
      ability.consecutive_wall_jumps = count;
    }
  }
  ability.current_wall_normal = ReadFiniteVector(entity, layout.current_wall_normal);
  ability.wall_contact_position = ReadFiniteVector(entity, layout.wall_contact_position);
  ability.wall_jump_normal_used = ReadFiniteVector(entity, layout.wall_jump_normal_used);
  if (layout.wall_jump_facing) {
    const auto facing = ReadAt<uint16_t>(entity, *layout.wall_jump_facing);
    ability.wall_jump_facing = facing;
  }
  ability.last_time_on_zipline = ReadFinite(entity, layout.last_time_on_zipline);
}

// ReadOwnedAbility reads the ability entity with handle. It fails unless the
// ability's timers are finite, pawn_handle owns it and it has a subclass.
std::expected<PawnObserver::Ability, std::string> ReadOwnedAbility(const AbilityLayout& layout,
                                                                   const unsigned char* entity,
                                                                   uint32_t handle,
                                                                   uint32_t pawn_handle) {
  // Read its owner, identity, slot, upgrades and charges.
  PawnObserver::Ability ability{.handle = handle};
  const auto owner = ReadAt<uint32_t>(entity, layout.owner);
  std::memcpy(&ability.subclass_id, entity + layout.subclass, sizeof(ability.subclass_id));
  std::memcpy(&ability.slot, entity + layout.slot, sizeof(ability.slot));
  std::memcpy(&ability.upgrade_info, entity + layout.upgrade_info, sizeof(ability.upgrade_info));
  std::memcpy(&ability.charges, entity + layout.charges, sizeof(ability.charges));

  // Read its timers; each must be finite.
  std::memcpy(&ability.cooldown_end, entity + layout.cooldown_end, sizeof(ability.cooldown_end));
  std::memcpy(&ability.cooldown_start, entity + layout.cooldown_start,
              sizeof(ability.cooldown_start));
  std::memcpy(&ability.charge_recharge_start, entity + layout.charge_recharge_start,
              sizeof(ability.charge_recharge_start));
  std::memcpy(&ability.charge_recharge_end, entity + layout.charge_recharge_end,
              sizeof(ability.charge_recharge_end));
  const float timers[] = {ability.cooldown_end, ability.cooldown_start,
                          ability.charge_recharge_start, ability.charge_recharge_end};
  if (!AllFinite(timers)) {
    return std::unexpected("ability timer is not finite");
  }

  // It must belong to this pawn and have a subclass.
  if (owner != pawn_handle) {
    return std::unexpected("ability owner does not match the pawn");
  }
  if (!ability.subclass_id) {
    return std::unexpected("owned ability has no subclass identity");
  }
  ReadMovementSlotState(layout, entity, ability);
  return ability;
}

}  // namespace

std::expected<std::vector<PawnObserver::Ability>, std::string>
PawnObserver::CurrentAbilitiesForSlot(int32_t slot) {
  const auto here = Locate(slot);
  if (!here) {
    return std::unexpected(here.error());
  }
  return AbilitiesOf(*here);
}

std::expected<std::vector<PawnObserver::Ability>, std::string> PawnObserver::PinnedAbilities(
    int32_t slot, const Located& before) {
  const auto here = Relocate(slot, before);
  if (!here) {
    return std::unexpected(here.error());
  }
  return AbilitiesOf(*here);
}

std::expected<AbilitySlotNumbers, std::string> PawnObserver::SlotNumbers() {
  // Resolve the ability layout once.
  if (!ability_layout_) {
    if (!seams_.ability_layout) {
      return std::unexpected("ability schema resolver is unavailable");
    }
    auto layout = seams_.ability_layout();
    if (!layout) {
      return std::unexpected(layout.error());
    }
    ability_layout_ = *layout;
  }
  return ability_layout_->slots;
}

std::expected<std::vector<PawnObserver::Ability>, std::string> PawnObserver::AbilitiesOf(
    const Located& here) {
  // The slots resolve with the layout.
  if (const auto slots = SlotNumbers(); !slots) {
    return std::unexpected(slots.error());
  }
  const auto& layout = *ability_layout_;

  // Read the ability handle vector.
  const auto handles = ReadUtlVector<const uint32_t>(
      static_cast<const unsigned char*>(here.pawn) + layout.handles, kMaxAbilities);
  if (!handles) {
    return std::unexpected("invalid ability handle vector");
  }

  // Read each owned ability.
  std::vector<Ability> abilities;
  abilities.reserve(handles->count);
  for (int32_t i = 0; i < handles->count; ++i) {
    // Skip an empty handle; a live one must resolve.
    const uint32_t handle = handles->data[i];
    if (handle == kInvalidEHandleIndex) {
      continue;
    }
    auto* identity = IdentityOfHandle(here.entity_list, handle);
    if (!identity) {
      return std::unexpected("owned ability handle is unresolved");
    }
    const auto* entity = static_cast<const unsigned char*>(InstanceOf(identity));
    if (!entity) {
      return std::unexpected("owned ability has no live instance");
    }

    // Read it, and check that it belongs to this pawn.
    auto ability = ReadOwnedAbility(layout, entity, handle, here.pawn_handle);
    if (!ability) {
      return std::unexpected(ability.error());
    }

    // Keep it unless its handle repeats.
    if (std::any_of(abilities.begin(), abilities.end(),
                    [handle](const auto& a) { return a.handle == handle; })) {
      return std::unexpected("duplicate owned ability handle");
    }
    abilities.push_back(*ability);
  }
  return abilities;
}

void* PawnObserver::AbilityInstance(int32_t slot, uint32_t handle) {
  // The located pawn must own the ability.
  const auto here = Locate(slot);
  if (!here) {
    return nullptr;
  }
  const auto owned = AbilitiesOf(*here);
  if (!owned || std::none_of(owned->begin(), owned->end(),
                             [&](const auto& ability) { return ability.handle == handle; })) {
    return nullptr;
  }
  return InstanceOf(IdentityOfHandle(here->entity_list, handle));
}

}  // namespace modlock::gameinterop
