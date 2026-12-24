#pragma once

#include <cstdint>

namespace modlock::gameinterop {

// The one reader of CConcreteEntityList, the table of every entity's identity
// in a live CGameEntitySystem. The table is 64 chunks of 512 identities, and
// an entity's index picks its chunk and its place there. A chunk the game has
// not filled is null. EntityInstance and EntityInstances in entity_abi.h read
// through it too.

// EntityListOf returns the entity list inside a live CGameEntitySystem.
unsigned char* EntityListOf(void* entity_system);

// IdentitySlot returns the place index has in the list, whatever it holds, or
// null when index is out of range or its chunk is missing.
unsigned char* IdentitySlot(unsigned char* entity_list, uint32_t index);

// IdentityOfIndex reproduces CEntitySystem::GetEntityIdentity(CEntityIndex)
// (sourcesdk entity2/entitysystem.cpp): the slot's identity, or null unless it
// carries its own index and an instance that points back at it, so a stale
// slot never resolves. An entity being deleted still resolves.
unsigned char* IdentityOfIndex(unsigned char* entity_list, uint32_t index);

// IdentityOfHandle reproduces CEntitySystem::GetEntityIdentity(CEntityHandle):
// IdentityOfIndex, then the GetRefEHandle proof, which corrects the stored
// serial by EF_IS_INVALID_EHANDLE. An entity being deleted resolves to null.
unsigned char* IdentityOfHandle(unsigned char* entity_list, uint32_t handle);

// InstanceOf reads the entity instance an identity points to, or is null
// without an identity.
unsigned char* InstanceOf(unsigned char* identity);

}  // namespace modlock::gameinterop
