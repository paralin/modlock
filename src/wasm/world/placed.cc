#include "wasm/world/placed.h"

#include <utility>

#include "gameinterop/entity_list.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/entity_abi.h"
#include "wasm/core/values.h"

namespace modlock::wasm {

Result<uint64_t> SlotBits(const google::protobuf::RepeatedField<int32_t>& players) {
  uint64_t slots = 0;
  for (const auto slot : players) {
    if (!gameinterop::IsPlayerSlot(slot)) {
      return std::unexpected("player slot out of range");
    }
    slots |= uint64_t{1} << slot;
  }
  return slots;
}

bool AtIndex(void* entity_system, uint32_t handle) {
  // Find the identity at the handle's index.
  if (entity_system == nullptr || handle == gameinterop::kInvalidEHandleIndex) {
    return false;
  }
  auto* identity = gameinterop::IdentitySlot(gameinterop::EntityListOf(entity_system),
                                             gameinterop::EntityIndexOf(handle));
  if (gameinterop::InstanceOf(identity) == nullptr) {
    return false;
  }

  // Compare its handle as LiveHandleOf does, past the marks of a deletion.
  const auto stored = ReadAt<uint32_t>(identity, gameinterop::kIdentityEHandleOffset);
  const auto flags = ReadAt<uint32_t>(identity, gameinterop::kIdentityFlagsOffset);
  return gameinterop::LiveHandleOf(stored, flags & ~gameinterop::kEfDeleteFlags) == handle;
}

Result<uint32_t> Placed::AddObject(PlacedThing::Body body) {
  // Read the entity behind the object; one that did not survive its spawn has
  // no handle to answer with.
  std::optional<uint32_t> handle;
  std::visit(
      [&](const auto& wrapper) {
        if constexpr (requires { wrapper->Handle(); }) {
          handle = wrapper->Handle();
        }
      },
      body);
  if (!handle) {
    return std::unexpected("the object did not survive its spawn");
  }

  // Store the object under its creation handle.
  things_.emplace(*handle, PlacedThing{.kind = PlacedThing::Kind::kObject,
                                       .body = std::move(body),
                                       .entity = *handle});
  return *handle;
}

void Placed::AddEntity(uint32_t handle, PlacedThing::Kind kind) {
  things_.try_emplace(handle, PlacedThing{.kind = kind, .entity = handle});
}

Result<PlacedThing*> Placed::Find(uint32_t handle, bool as_object) {
  const auto found = things_.find(handle);
  if (found == things_.end() || (as_object && found->second.kind != PlacedThing::Kind::kObject)) {
    return std::unexpected(as_object ? "no object has that identifier"
                                     : "the mod did not create the entity");
  }
  return &found->second;
}

void Placed::ShowOnlyTo(PlacedThing& thing, uint64_t slots) {
  thing.audience = slots;
  Relist(thing);
}

void Placed::ShowToAll(PlacedThing& thing) {
  thing.audience.reset();
  Relist(thing);
}

void Placed::SetHidden(PlacedThing& thing, int32_t slot, bool hidden) {
  if (!gameinterop::IsPlayerSlot(slot)) {
    return;
  }
  const uint64_t bit = uint64_t{1} << slot;
  thing.hidden = hidden ? thing.hidden | bit : thing.hidden & ~bit;
  Relist(thing);
}

Result<> Placed::SetText(uint32_t handle, std::string_view words) {
  // Find the object and check it is text.
  MODLOCK_TRY(thing, Find(handle, true));
  auto* text = std::get_if<std::unique_ptr<render::WorldTextEntity>>(&(*thing)->body);
  if (text == nullptr) {
    return std::unexpected("the object is not text");
  }

  // Replace the words. A failed rebuild leaves no new entity, and the object
  // keeps what it had.
  const auto before = (*text)->Handle();
  (*text)->SetMessage(words);
  const auto after = (*text)->Handle();
  if (!after || after == (*thing)->entity) {
    return {};
  }

  // Follow the new entity, and withhold the old one while it goes. One that
  // was gone already leaves nothing to withhold.
  if (before && (*thing)->Limited()) {
    Hide(*before, (*thing)->Allowed());
  }
  (*thing)->entity = after;
  return {};
}

Result<> Placed::RemoveObject(uint32_t handle) {
  MODLOCK_TRY(thing, Find(handle, true));
  std::visit(
      [](auto& wrapper) {
        if constexpr (requires { wrapper->Remove(); }) {
          wrapper->Remove();
        }
      },
      (*thing)->body);
  Retire(handle);
  return {};
}

void Placed::Retire(uint32_t handle) {
  const auto found = things_.find(handle);
  if (found == things_.end()) {
    return;
  }
  const auto& thing = found->second;
  if (thing.entity && thing.Limited()) {
    Hide(*thing.entity, thing.Allowed());
  }
  std::erase(limited_, &thing);
  things_.erase(found);
}

void Placed::Leave(int32_t slot) {
  if (!gameinterop::IsPlayerSlot(slot)) {
    return;
  }
  const uint64_t bit = uint64_t{1} << slot;
  for (auto& [key, thing] : things_) {
    if (thing.audience) {
      *thing.audience &= ~bit;
    }
    thing.hidden &= ~bit;
  }
  for (auto& [entity, allowed] : retiring_) {
    allowed &= ~bit;
  }
  std::erase_if(limited_, [](const auto* thing) { return !thing->Limited(); });
}

void Placed::Relist(const PlacedThing& thing) {
  std::erase(limited_, &thing);
  if (thing.Limited()) {
    limited_.push_back(&thing);
  }
}

void Placed::Hide(uint32_t entity, uint64_t allowed) {
  retiring_.try_emplace(entity, ~uint64_t{0}).first->second &= allowed;
}

void Placed::RemoveAll() {
  // Remove wrapped objects first, then plain entities, units and pickups.
  for (auto& [key, thing] : things_) {
    std::visit(
        [](auto& wrapper) {
          if constexpr (requires { wrapper->Remove(); }) {
            wrapper->Remove();
          }
        },
        thing.body);
  }
  for (auto& [key, thing] : things_) {
    if (std::holds_alternative<std::monostate>(thing.body)) {
      remove_(key);
    }
  }
  limited_.clear();
  things_.clear();
  retiring_.clear();
}

}  // namespace modlock::wasm
