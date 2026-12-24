#pragma once

#include <cstddef>
#include <cstdint>
#include <span>

#include "memory_access.h"

namespace modlock::gameinterop {

// CNetworkGameServer keeps its clients in a CUtlVector of CServerSideClient
// pointers indexed by slot: its count at kClientCountOffset and its elements
// at kClientsOffset. The server.clients and
// network-game-server.set-client-released signatures match code that reads
// both offsets as constants, so a game update that moves one fails those
// signatures.
inline constexpr size_t kClientCountOffset = 0x268;
inline constexpr size_t kClientsOffset = 0x270;

// ClientsOf returns the client list of server, a CNetworkGameServer, by slot.
// An empty slot holds null. The list is empty without a server, without
// elements, or with a negative count, which only a moved offset gives.
inline std::span<std::byte* const> ClientsOf(const void* server) {
  if (!server) {
    return {};
  }
  const auto count = ReadAt<int32_t>(server, kClientCountOffset);
  auto* const* clients = ReadAt<std::byte* const*>(server, kClientsOffset);
  if (!clients || count <= 0) {
    return {};
  }
  return {clients, static_cast<size_t>(count)};
}

}  // namespace modlock::gameinterop
