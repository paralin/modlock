#pragma once

// A loopback controller for tests of the control link, which speaks its framing
// through POSIX sockets, so tests that use it build everywhere but Windows.
#ifndef _WIN32
#include <netinet/in.h>
#include <poll.h>
#include <sys/socket.h>
#include <unistd.h>

#include <array>
#include <cstddef>
#include <cstdint>
#include <string>

#include "gtest/gtest.h"
#include "src/host_app/control/control.pb.h"

namespace modlock::testing {

// Controller is a loopback controller that one control link dials.
class Controller {
 public:
  Controller() {
    listener_ = ::socket(AF_INET, SOCK_STREAM, 0);
    sockaddr_in address{};
    address.sin_family = AF_INET;
    address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    socklen_t size = sizeof(address);
    ::bind(listener_, reinterpret_cast<sockaddr*>(&address), size);
    ::listen(listener_, 1);
    ::getsockname(listener_, reinterpret_cast<sockaddr*>(&address), &size);
    port_ = ntohs(address.sin_port);
  }

  ~Controller() {
    Hangup();
    ::close(listener_);
  }

  Controller(const Controller&) = delete;
  Controller& operator=(const Controller&) = delete;

  std::string Address() const { return "127.0.0.1:" + std::to_string(port_); }

  void Accept() { conn_ = ::accept(listener_, nullptr, nullptr); }

  void Hangup() {
    if (conn_ >= 0) {
      ::close(conn_);
      conn_ = -1;
    }
  }

  // Waiting reports whether an event from the link is waiting to be read.
  bool Waiting() const {
    pollfd ready{.fd = conn_, .events = POLLIN, .revents = 0};
    return ::poll(&ready, 1, 0) > 0;
  }

  // Next reads the link's next event.
  modlock::host_app::control::HostEvent Next() {
    std::array<unsigned char, 4> header{};
    Read(reinterpret_cast<char*>(header.data()), header.size());
    const uint32_t size = header[0] | header[1] << 8 | header[2] << 16 | header[3] << 24;
    std::string data(size, '\0');
    Read(data.data(), data.size());
    modlock::host_app::control::HostEvent event;
    event.ParseFromString(data);
    return event;
  }

  // Send writes one request to the link.
  void Send(const modlock::host_app::control::ControlRequest& request) {
    const auto data = request.SerializeAsString();
    const auto size = static_cast<uint32_t>(data.size());
    const std::array<char, 4> header{static_cast<char>(size), static_cast<char>(size >> 8),
                                     static_cast<char>(size >> 16), static_cast<char>(size >> 24)};
    ::send(conn_, header.data(), header.size(), 0);
    ::send(conn_, data.data(), data.size(), 0);
  }

 private:
  void Read(char* data, size_t size) {
    while (size > 0) {
      const auto got = ::recv(conn_, data, size, 0);
      ASSERT_GT(got, 0);
      data += got;
      size -= static_cast<size_t>(got);
    }
  }

  int listener_ = -1;
  int conn_ = -1;
  uint16_t port_ = 0;
};

}  // namespace modlock::testing
#endif
