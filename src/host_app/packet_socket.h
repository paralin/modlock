#pragma once

#include <cstdint>
#include <expected>
#include <string>
#include <string_view>

namespace modlock::host_app {

// PacketSocket is a TCP connection that carries packets: each is its size in
// four bytes, least first, and then its bytes. One thread may send while
// another receives.
class PacketSocket {
 public:
  // Connect connects to address, a host and port.
  static std::expected<PacketSocket, std::string> Connect(std::string_view address);

  PacketSocket(PacketSocket&& other) noexcept;
  PacketSocket& operator=(PacketSocket&&) = delete;
  ~PacketSocket();

  // Send sends one packet, or returns false when the connection ended.
  bool Send(std::string_view packet);

  // Receive waits for a packet and stores it in packet, or returns false when
  // the connection ended or the packet is larger than any the two ends send.
  bool Receive(std::string& packet);

  // Shutdown ends the connection both ways, which wakes a waiting Receive.
  void Shutdown();

 private:
  explicit PacketSocket(intptr_t socket) : socket_(socket) {}

  intptr_t socket_;
};

}  // namespace modlock::host_app
