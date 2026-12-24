#include "gameinterop/native_network_messages.h"

#include "modlock/gameinterop/mapped_module_image.h"

namespace modlock::gameinterop {

std::expected<void*, std::string> ResolveNetworkMessages() {
  return ResolveEngineInterface(L"networksystem.dll", "NetworkMessagesVersion001");
}

std::expected<EventSystem, std::string> ResolveEventSystem() {
  const auto events = ResolveEngineInterface(L"engine2.dll", "GameEventSystemServerV001");
  if (!events) {
    return std::unexpected(events.error());
  }
  const auto messages = ResolveNetworkMessages();
  if (!messages) {
    return std::unexpected(messages.error());
  }
  return EventSystem{*events, *messages};
}

}  // namespace modlock::gameinterop
