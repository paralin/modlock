#pragma once

namespace modlock::gameinterop {

// IsFreeForAllHero returns whether entity is a hero while FreeForAllRelations
// is installed and enabled. A null entity is not one. Call it on the engine
// thread.
bool IsFreeForAllHero(void* entity);

}  // namespace modlock::gameinterop
