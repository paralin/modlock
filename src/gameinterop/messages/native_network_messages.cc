#include "gameinterop/native_network_messages.h"

#include <google/protobuf/io/coded_stream.h>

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

bool ParseFramed(std::span<const uint8_t> serialized, google::protobuf::MessageLite& message) {
  if (serialized.empty() || serialized.size() > kMaxUserMessageSize) {
    return false;
  }
  google::protobuf::io::CodedInputStream input(serialized.data(),
                                               static_cast<int>(serialized.size()));
  uint32_t size = 0;
  if (!input.ReadVarint32(&size) || size != serialized.size() - input.CurrentPosition()) {
    return false;
  }
  return message.ParseFromArray(serialized.data() + input.CurrentPosition(),
                                static_cast<int>(size));
}

}  // namespace modlock::gameinterop
