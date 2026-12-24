#include "host_app/packet_socket.h"

#if defined(_WIN32)
#include <winsock2.h>
#include <ws2tcpip.h>
#else
#include <netdb.h>
#include <sys/socket.h>
#include <unistd.h>
#endif

#include <array>
#include <cstddef>
#include <utility>

namespace modlock::host_app {
namespace {

// kMaxPacket bounds one received packet, in bytes.
constexpr uint32_t kMaxPacket = 10'000'000;

// Header is a packet's size as it travels.
using Header = std::array<char, 4>;

#if defined(_WIN32)
constexpr intptr_t kNoSocket = static_cast<intptr_t>(INVALID_SOCKET);

// StartSockets readies the system's sockets, and reports whether it could.
bool StartSockets() {
  WSADATA data;
  return WSAStartup(MAKEWORD(2, 2), &data) == 0;
}

void CloseSocket(intptr_t socket) {
  closesocket(static_cast<SOCKET>(socket));
}

void ShutdownSocket(intptr_t socket) {
  shutdown(static_cast<SOCKET>(socket), SD_BOTH);
}
#else
constexpr intptr_t kNoSocket = -1;

bool StartSockets() {
  return true;
}

void CloseSocket(intptr_t socket) {
  close(static_cast<int>(socket));
}

void ShutdownSocket(intptr_t socket) {
  shutdown(static_cast<int>(socket), SHUT_RDWR);
}
#endif

// SendAll writes every byte of data, or returns false when the connection
// ended.
bool SendAll(intptr_t socket, const char* data, size_t size) {
  while (size > 0) {
#if defined(_WIN32)
    const int sent = send(static_cast<SOCKET>(socket), data, static_cast<int>(size), 0);
#else
    const ssize_t sent = send(static_cast<int>(socket), data, size, MSG_NOSIGNAL);
#endif
    if (sent <= 0) {
      return false;
    }
    data += sent;
    size -= static_cast<size_t>(sent);
  }
  return true;
}

// ReceiveAll reads exactly size bytes, or returns false when the connection
// ended.
bool ReceiveAll(intptr_t socket, char* data, size_t size) {
  while (size > 0) {
#if defined(_WIN32)
    const int received = recv(static_cast<SOCKET>(socket), data, static_cast<int>(size), 0);
#else
    const ssize_t received = recv(static_cast<int>(socket), data, size, 0);
#endif
    if (received <= 0) {
      return false;
    }
    data += received;
    size -= static_cast<size_t>(received);
  }
  return true;
}

// Dial opens a TCP connection to address, a host and port.
std::expected<intptr_t, std::string> Dial(std::string_view address) {
  // Split the address into host and port.
  const auto colon = address.rfind(':');
  if (colon == std::string_view::npos) {
    return std::unexpected("the control address must be a host and port");
  }
  const std::string host(address.substr(0, colon));
  const std::string port(address.substr(colon + 1));
  if (!StartSockets()) {
    return std::unexpected("cannot start Winsock");
  }

  // Try each address the name resolves to.
  addrinfo hints{};
  hints.ai_family = AF_UNSPEC;
  hints.ai_socktype = SOCK_STREAM;
  addrinfo* found = nullptr;
  if (getaddrinfo(host.c_str(), port.c_str(), &hints, &found) != 0) {
    return std::unexpected("cannot resolve the control address " + std::string(address));
  }

  // Connect to the first that accepts.
  intptr_t connected = kNoSocket;
  for (auto* candidate = found; candidate && connected == kNoSocket;
       candidate = candidate->ai_next) {
    const auto socket = static_cast<intptr_t>(
        ::socket(candidate->ai_family, candidate->ai_socktype, candidate->ai_protocol));
    if (socket == kNoSocket) {
      continue;
    }
    if (connect(socket, candidate->ai_addr, static_cast<int>(candidate->ai_addrlen)) == 0) {
      connected = socket;
    } else {
      CloseSocket(socket);
    }
  }
  freeaddrinfo(found);
  if (connected == kNoSocket) {
    return std::unexpected("cannot connect to the controller at " + std::string(address));
  }
  return connected;
}

}  // namespace

std::expected<PacketSocket, std::string> PacketSocket::Connect(std::string_view address) {
  auto socket = Dial(address);
  if (!socket) {
    return std::unexpected(socket.error());
  }
  return PacketSocket(*socket);
}

PacketSocket::PacketSocket(PacketSocket&& other) noexcept
    : socket_(std::exchange(other.socket_, kNoSocket)) {}

PacketSocket::~PacketSocket() {
  if (socket_ != kNoSocket) {
    CloseSocket(socket_);
  }
}

bool PacketSocket::Send(std::string_view packet) {
  Header header;
  for (size_t i = 0; i < header.size(); ++i) {
    header[i] = static_cast<char>(packet.size() >> (8 * i));
  }
  return SendAll(socket_, header.data(), header.size()) &&
         SendAll(socket_, packet.data(), packet.size());
}

bool PacketSocket::Receive(std::string& packet) {
  Header header{};
  if (!ReceiveAll(socket_, header.data(), header.size())) {
    return false;
  }
  uint32_t size = 0;
  for (size_t i = 0; i < header.size(); ++i) {
    size |= uint32_t{static_cast<unsigned char>(header[i])} << (8 * i);
  }
  if (size > kMaxPacket) {
    return false;
  }
  packet.resize(size);
  return ReceiveAll(socket_, packet.data(), packet.size());
}

void PacketSocket::Shutdown() {
  ShutdownSocket(socket_);
}

}  // namespace modlock::host_app
