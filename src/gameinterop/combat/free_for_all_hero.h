#pragma once

namespace modlock::gameinterop {

// IsFreeForAllHero returns whether entity is a hero while FreeForAllRelations
// is installed and enabled. A null entity is not one. Call it on the engine
// thread.
bool IsFreeForAllHero(void* entity);

// IsSquadOwn returns whether entity is a hero, or belongs to a hero, of
// shooter's own team whom free-for-all makes its ally, or belongs to shooter.
// Either may be null. Call it on the engine thread.
bool IsSquadOwn(void* shooter, void* entity);

}  // namespace modlock::gameinterop
