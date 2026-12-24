#include "entity_list.h"

#include <optional>
#include <vector>

#include "memory_access.h"
#include "modlock/gameinterop/entity_abi.h"

namespace modlock::gameinterop {
namespace {

// ChunkOf returns one chunk of the list, or null when the game has not filled
// it.
unsigned char* ChunkOf(unsigned char* entity_list, uint32_t chunk) {
  return ReadAt<unsigned char*>(entity_list, chunk * sizeof(void*));
}

// Occupied reports whether identity holds an entity at index: it carries that
// index, and its instance's m_pEntity points back at it (sourcesdk
// public/entity2/entityinstance.h).
bool Occupied(const unsigned char* identity, uint32_t index) {
  if (EntityIndexOf(ReadAt<uint32_t>(identity, kIdentityEHandleOffset)) != index) {
    return false;
  }
  const auto* instance = ReadAt<const void*>(identity, kIdentityInstanceOffset);
  return instance != nullptr && ReadAt<const void*>(instance, kIdentityOffset) == identity;
}

// HandleOf returns the live handle identity proves, or nothing for a deleted
// or deleting entity.
std::optional<uint32_t> HandleOf(const unsigned char* identity) {
  return LiveHandleOf(ReadAt<uint32_t>(identity, kIdentityEHandleOffset),
                      ReadAt<uint32_t>(identity, kIdentityFlagsOffset));
}

}  // namespace

unsigned char* EntityListOf(void* entity_system) {
  return static_cast<unsigned char*>(entity_system) + kEntityListOffset;
}

unsigned char* IdentitySlot(unsigned char* entity_list, uint32_t index) {
  if (index >= kMaxEntitiesInList * kMaxEntityLists) {
    return nullptr;
  }
  auto* chunk = ChunkOf(entity_list, index / kMaxEntitiesInList);
  return chunk ? chunk + index % kMaxEntitiesInList * kIdentitySize : nullptr;
}

unsigned char* IdentityOfIndex(unsigned char* entity_list, uint32_t index) {
  auto* identity = IdentitySlot(entity_list, index);
  return identity && Occupied(identity, index) ? identity : nullptr;
}

unsigned char* IdentityOfHandle(unsigned char* entity_list, uint32_t handle) {
  if (handle == kInvalidEHandleIndex) {
    return nullptr;
  }
  auto* identity = IdentityOfIndex(entity_list, EntityIndexOf(handle));
  return identity && HandleOf(identity) == handle ? identity : nullptr;
}

unsigned char* InstanceOf(unsigned char* identity) {
  return identity ? ReadAt<unsigned char*>(identity, kIdentityInstanceOffset) : nullptr;
}

void* EntityInstance(void* entity_system, uint32_t handle) {
  return entity_system ? InstanceOf(IdentityOfHandle(EntityListOf(entity_system), handle))
                       : nullptr;
}

std::vector<void*> EntityInstances(void* entity_system) {
  // An unresolved system has no entities.
  std::vector<void*> instances;
  if (!entity_system) {
    return instances;
  }

  // Pass over a missing chunk in one step, since a mod that watches
  // projectiles reads the whole list each frame.
  auto* list = EntityListOf(entity_system);
  for (uint32_t chunk = 0; chunk < kMaxEntityLists; ++chunk) {
    auto* identity = ChunkOf(list, chunk);
    if (!identity) {
      continue;
    }

    // Collect the chunk's live entities.
    for (uint32_t place = 0; place < kMaxEntitiesInList; ++place, identity += kIdentitySize) {
      if (Occupied(identity, chunk * kMaxEntitiesInList + place) && HandleOf(identity)) {
        instances.push_back(InstanceOf(identity));
      }
    }
  }
  return instances;
}

}  // namespace modlock::gameinterop
