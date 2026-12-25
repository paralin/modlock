#include "gameinterop/entities/entity_list.h"

#include "gameinterop/live_memory.h"
#include "modlock/gameinterop/entity_abi.h"

namespace modlock::gameinterop {
namespace {

// IdentityOfIndex reproduces CEntitySystem::GetEntityIdentity(CEntityIndex)
// (sourcesdk entity2/entitysystem.cpp): chunk-table pick plus the identity's
// own index proof, so a stale identity slot never resolves.
unsigned char* IdentityOfIndex(unsigned char* entity_list, uint32_t index) {
  // Find the identity's slot in its chunk.
  if (index >= kMaxEntitiesInList * kMaxEntityLists) {
    return nullptr;
  }
  auto* chunks = reinterpret_cast<unsigned char**>(entity_list);
  unsigned char* chunk = chunks[index / kMaxEntitiesInList];
  if (chunk == nullptr) {
    return nullptr;
  }
  unsigned char* identity = chunk + (index % kMaxEntitiesInList) * kIdentitySize;

  // The identity must hold this index and a live instance.
  const auto ehandle = ReadAt<uint32_t>(identity, kIdentityEHandleOffset);
  if (EntityIndexOf(ehandle) != index) {
    return nullptr;
  }
  const auto instance = ReadAt<void*>(identity, kIdentityInstanceOffset);
  if (instance == nullptr) {
    return nullptr;
  }

  // CEntityInstance::m_pEntity must point back at the identity that produced
  // the instance (sourcesdk public/entity2/entityinstance.h).
  const auto back = ReadAt<void*>(instance, kIdentityOffset);
  if (back != identity) {
    return nullptr;
  }
  return identity;
}

}  // namespace

unsigned char* EntityListOf(void* entity_system) {
  return static_cast<unsigned char*>(entity_system) + kEntityListOffset;
}

unsigned char* IdentityOfHandle(unsigned char* entity_list, uint32_t handle) {
  // Find the identity at the handle's index.
  if (handle == kInvalidEHandleIndex) {
    return nullptr;
  }
  const uint32_t index = EntityIndexOf(handle);
  auto* identity = IdentityOfIndex(entity_list, index);
  if (identity == nullptr) {
    return nullptr;
  }

  // The identity must be live and carry the handle's serial.
  const auto ehandle = ReadAt<uint32_t>(identity, kIdentityEHandleOffset);
  const auto flags = ReadAt<uint32_t>(identity, kIdentityFlagsOffset);
  if (LiveHandleOf(ehandle, flags) != handle) {
    return nullptr;
  }
  return identity;
}

void* InstanceOf(unsigned char* identity) {
  return ReadAt<void*>(identity, kIdentityInstanceOffset);
}

void* EntityOfIndex(unsigned char* entity_list, uint32_t index) {
  auto* identity = IdentityOfIndex(entity_list, index);
  return identity ? InstanceOf(identity) : nullptr;
}

void* EntityOfHandle(unsigned char* entity_list, uint32_t handle) {
  auto* identity = IdentityOfHandle(entity_list, handle);
  return identity ? InstanceOf(identity) : nullptr;
}

}  // namespace modlock::gameinterop
