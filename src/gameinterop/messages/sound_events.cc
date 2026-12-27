#include "modlock/gameinterop/sound_events.h"

#include <cstddef>

#include "gameinterop/live_memory.h"
#include "gameinterop/native_network_messages.h"
#include "gameinterop/string_hash.h"
#include "modlock/gameinterop/mapped_module_image.h"
#include "modlock/gameinterop/virtual_slots.h"

namespace modlock::gameinterop {

std::expected<SoundEvents, std::string> SoundEvents::Resolve() {
  // The sound system derives from its interface, which holds only a dispatch
  // table, and then from the event manager, which follows that table. The
  // manager's own table there names the sound system as its class.
  const auto system = ResolveEngineInterface(L"soundsystem.dll", "SoundOpSystem001");
  if (!system) {
    return std::unexpected(system.error());
  }
  auto* manager = static_cast<std::byte*>(*system) + sizeof(void*);
  if (ObjectClassName(manager) != "CSoundOpSystem") {
    return std::unexpected("the sound system does not hold its event manager where it did");
  }

  // Take the lookup from the manager's table.
  const auto slot = ResolveVirtualSlot("sound-event-manager.event-by-hash");
  if (!slot) {
    return std::unexpected(slot.error());
  }
  SoundEvents events;
  events.manager_ = manager;
  events.find_ = ReadAt<Find>(ReadAt<const void*>(manager, 0), *slot * sizeof(void*));
  return events;
}

bool SoundEvents::Has(std::string_view name) const {
  return find_(manager_, MurmurHash2(name, kSoundNameSeed), false) != nullptr;
}

}  // namespace modlock::gameinterop
