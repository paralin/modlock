#pragma once

#include <cstdint>

namespace modlock::gameinterop {

// The engine's list of live entities, for code that resolves many of them from
// one entity system. EntityInstance resolves a single handle.

// EntityListOf reads the concrete entity list out of one live CGameEntitySystem.
unsigned char* EntityListOf(void* entity_system);

// IdentityOfHandle reproduces CEntitySystem::GetEntityIdentity(CEntityHandle):
// same chunk-table pick, then GetRefEHandle proof where the stored serial is
// corrected by EF_IS_INVALID_EHANDLE before comparison.
unsigned char* IdentityOfHandle(unsigned char* entity_list, uint32_t handle);

// InstanceOf reads the entity instance an identity points to.
void* InstanceOf(unsigned char* identity);

// EntityOfIndex and EntityOfHandle return the live entity an index or a handle
// names, or null when there is none.
void* EntityOfIndex(unsigned char* entity_list, uint32_t index);
void* EntityOfHandle(unsigned char* entity_list, uint32_t handle);

}  // namespace modlock::gameinterop
