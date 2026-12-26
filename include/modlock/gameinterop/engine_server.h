#pragma once

#include <cstddef>
#include <cstdint>
#include <expected>
#include <optional>
#include <string>

#include "modlock/export.h"

namespace modlock::gameinterop {

// EngineToServerVersion is engine2.dll's IVEngineServer2 interface version
// (sourcesdk public/interfaces/interfaces.h:
// SOURCE2ENGINETOSERVER_INTERFACE_VERSION).
inline constexpr char kEngineToServerVersion[] = "Source2EngineToServer001";

// kDisconnectKicked is NETWORK_DISCONNECT_KICKED, the reason the console's kick
// gives.
inline constexpr int32_t kDisconnectKicked = 39;

// kDisconnectShutdown is NETWORK_DISCONNECT_SHUTDOWN, the reason a server
// that is stopping gives.
inline constexpr int32_t kDisconnectShutdown = 1;

// kDisconnectByUser is NETWORK_DISCONNECT_DISCONNECT_BY_USER, the reason a
// player who leaves on their own gives.
inline constexpr int32_t kDisconnectByUser = 2;

// kDisconnectTimedOut is NETWORK_DISCONNECT_TIMEDOUT, the reason a client
// whose packets stopped gets.
inline constexpr int32_t kDisconnectTimedOut = 29;

// EngineServer is a resolved live IVEngineServer2 instance. It issues console
// commands through the engine's own parser - identical to typing them at the
// server console - so automated setup rides exactly the path an operator would.
class MODLOCK_API EngineServer {
 public:
  // Resolve finds the mapped engine2.dll, requests the interface, and checks
  // that its dispatch table carries the ServerCommand slot. Failure names the
  // missing piece.
  static std::expected<EngineServer, std::string> Resolve();
  // Binds the factory's borrowed Source2EngineToServer001 instance. The engine
  // owns it; callers discard this view before unloading engine2.dll.
  static std::expected<EngineServer, std::string> Bind(void* instance);

  struct SimulationClock {
    float current_time;
    int32_t tick;
    float interval;
  };

  // Reads GetServerGlobals during the engine frame. Returned values are copied;
  // no globals pointer survives the call. Pauses follow simulation time.
  [[nodiscard]] std::expected<SimulationClock, std::string> ReadClock() const;

  // ServerCommand issues one command line through the engine's command parser
  // (IVEngineServer2::ServerCommand, sourcesdk public/eiface.h).
  // Returns false when the interface or command slot is unavailable.
  [[nodiscard]] bool ServerCommand(const char* command) const;

  // DisconnectClient ends the connection in slot with reason, an
  // ENetworkDisconnectionReason (network_connection.proto), and
  // internal_reason, the text the server logs
  // (IVEngineServer2::DisconnectClient). A client the engine is processing
  // leaves once that work ends, so the slot can stay held after the call.
  // The call frees the slot: it first clears the reservation the game may
  // hold there for the player's reconnect, so a removed player keeps no slot,
  // and on a slot still held for a player who already left it frees that
  // slot for anyone. It ends the slot's seat (ConnectionTracker::Release):
  // the player leaves every mod for good. Before the disconnect, a connected
  // player gets the default of each replicated console variable the server
  // changed, so none of the session's settings follows them into their own
  // local game. Returns false when the interface
  // or its slot is unavailable.
  [[nodiscard]] bool DisconnectClient(int32_t slot, int32_t reason,
                                      const char* internal_reason) const;

 private:
  void* instance_ = nullptr;
  // command_slot_ is ServerCommand's resolved dispatch table index.
  size_t command_slot_ = 0;
  // globals_slot_ is GetServerGlobals' index, when it resolved.
  std::optional<size_t> globals_slot_;
};

}  // namespace modlock::gameinterop
