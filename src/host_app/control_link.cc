#include "host_app/control_link.h"

#if defined(_WIN32)
#include <winsock2.h>
#include <ws2tcpip.h>
#else
#include <netdb.h>
#include <sys/socket.h>
#include <unistd.h>
#endif

#include <array>
#include <iostream>
#include <optional>
#include <string>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/engine_server.h"

namespace modlock::host_app {
namespace {

// kMaxPacket bounds one framed message.
constexpr uint32_t kMaxPacket = 10'000'000;

// kMaxEvents bounds the events waiting for a slow controller; later events
// are dropped.
constexpr size_t kMaxEvents = 10'000;

// FirstHuman returns the lowest slot of a human who has finished joining, or
// -1 when none has. It reads the engine's connections, so it runs on the
// engine thread.
int32_t FirstHuman() {
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
    if (state.occupied && state.fully_connected && !state.is_bot) {
      return slot;
    }
  }
  return -1;
}

// ReleaseHumans disconnects every human in the game with
// NETWORK_DISCONNECT_SHUTDOWN, which restores the console variables the
// server changed on each of them, and returns how many it disconnected. It
// runs on the engine thread. A host without a game releases its stand-in
// player.
int32_t ReleaseHumans(EngineHost* engine) {
  if (engine && engine->WithoutGame()) {
    return engine->ReleaseStandIn() ? 1 : 0;
  }
  auto server = gameinterop::EngineServer::Resolve();
  if (!server) {
    std::cerr << "control: release players: " << server.error() << '\n';
    return 0;
  }
  int32_t released = 0;
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
    if (state.occupied && !state.is_bot &&
        server->DisconnectClient(slot, gameinterop::kDisconnectShutdown, "server stopping")) {
      ++released;
    }
  }
  return released;
}

#if defined(_WIN32)
constexpr intptr_t kNoSocket = static_cast<intptr_t>(INVALID_SOCKET);

void CloseSocket(intptr_t socket) {
  closesocket(static_cast<SOCKET>(socket));
}

void ShutdownSocket(intptr_t socket) {
  shutdown(static_cast<SOCKET>(socket), SD_BOTH);
}
#else
constexpr intptr_t kNoSocket = -1;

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
    // Send what remains.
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
    // Receive what remains.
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

// Connect opens a TCP connection to address, a host and port.
std::expected<intptr_t, std::string> Connect(std::string_view address) {
  // Split the address into host and port, and start Winsock.
  const auto colon = address.rfind(':');
  if (colon == std::string_view::npos) {
    return std::unexpected("the control address must be a host and port");
  }
  const std::string host(address.substr(0, colon));
  const std::string port(address.substr(colon + 1));
#if defined(_WIN32)
  WSADATA data;
  if (WSAStartup(MAKEWORD(2, 2), &data) != 0) {
    return std::unexpected("cannot start Winsock");
  }
#endif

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

ControlLink::ControlLink(intptr_t socket)
    : socket_(socket),
      reader_([this] { Read(); }),
      sender_([this](std::stop_token stop) { Send(stop); }) {}

ControlLink::~ControlLink() {
  // Unblock the reader and stop the sender before closing the connection.
  ShutdownSocket(socket_);
  reader_.join();
  sender_.request_stop();
  sender_.join();
  CloseSocket(socket_);
}

std::expected<std::unique_ptr<ControlLink>, std::string> ControlLink::Dial(
    std::string_view address) {
  auto socket = Connect(address);
  if (!socket) {
    return std::unexpected(socket.error());
  }
  return std::unique_ptr<ControlLink>(new ControlLink(*socket));
}

std::expected<void, std::string> ControlLink::Watch(EngineHost& engine) {
  engine_ = &engine;

  // Player joins need the network system, which loads with the first world.
  auto world = engine.OnWorld(nullptr, [this, &engine](std::string_view map) {
    // Report the ready world, and watch its pause.
    control::HostEvent event;
    event.mutable_ready()->set_map(std::string(map));
    Push(std::move(event));
    watching_ = engine.Opened();
    if (joining_) {
      return;
    }

    // The link owns this subscription, so the sink does not own the link.
    auto connections = engine.OnConnection(
        std::shared_ptr<gameinterop::ConnectionEventSink>(std::shared_ptr<void>(), this));
    if (!connections) {
      std::cerr << "control: player joins are unavailable: " << connections.error() << '\n';
      return;
    }
    connections_ = std::move(*connections);
    joining_ = true;

    // Report chat; the session plays on without it.
    auto chat = engine.OnChat([this](const gameinterop::NativeChatHook::Message& said) {
      control::HostEvent event;
      auto* line = event.mutable_chat();
      line->set_slot(said.slot);
      line->set_name(names_[said.slot]);
      line->set_text(said.text);
      Push(std::move(event));
    });
    if (!chat) {
      std::cerr << "control: chat is unavailable: " << chat.error() << '\n';
      return;
    }
    chat_ = std::move(*chat);
  });
  if (!world) {
    return std::unexpected(world.error());
  }
  world_ = std::move(*world);
  return {};
}

void ControlLink::RunRequests(WasmHost& mods) {
  WatchPause(mods);
  if (!pending_.load(std::memory_order_acquire)) {
    return;
  }
  std::vector<control::ControlRequest> requests;
  bool closed = false;
  {
    std::lock_guard lock(mu_);
    requests.swap(requests_);
    pending_.store(false, std::memory_order_release);
    closed = closed_;
  }

  for (const auto& request : requests) {
    switch (request.body_case()) {
      case control::ControlRequest::kReload: {
        // Report a reload that did not load; the previous build keeps running.
        const auto& path = request.reload().path();
        if (auto reloaded = mods.Reload(path); !reloaded) {
          // Report the failed reload to the controller.
          std::cerr << "control: " << reloaded.error() << '\n';
          control::HostEvent event;
          event.mutable_failed()->set_mod(path);
          event.mutable_failed()->set_error(reloaded.error());
          Push(std::move(event));
        }
        break;
      }
      case control::ControlRequest::kService: {
        // Install the answer before the mod starts again and reads it.
        const auto& reply = request.service();
        const auto key = std::make_tuple(reply.mod(), reply.service(), reply.method());
        const auto previous = replies_->find(key);
        const auto old = previous == replies_->end() ? std::optional<std::string>()
                                                     : std::optional(previous->second);
        replies_->insert_or_assign(key, reply.payload());
        mods.Provide(
            reply.service(),
            [replies = replies_, service = reply.service()](
                std::string_view mod, std::string_view method,
                std::string_view) -> std::expected<std::string, std::string> {
              const auto found = replies->find({std::string(mod), service, std::string(method)});
              if (found == replies->end()) {
                return std::unexpected("This mod has no controller-provided service answer");
              }
              return found->second;
            });
        auto reloaded = mods.Reload(reply.path());
        control::HostEvent result;
        result.mutable_service_applied()->set_id(reply.id());
        if (!reloaded) {
          if (old) {
            replies_->insert_or_assign(key, *old);
          } else {
            replies_->erase(key);
          }
          result.mutable_service_applied()->set_error(reloaded.error());
          control::HostEvent event;
          event.mutable_failed()->set_mod(reply.mod());
          event.mutable_failed()->set_error(reloaded.error());
          Push(std::move(event));
        }
        Push(std::move(result));
        break;
      }
      case control::ControlRequest::kRoles:
        mods.SetRoles(request.roles());
        break;
      case control::ControlRequest::kControllers: {
        const auto& frames = request.controllers();
        mods.ApplyControllers(frames.player(), frames.frames(), frames.ended());
        break;
      }
      case control::ControlRequest::kAnswer: {
        // End the forwarded call the answer names; an unknown id has ended.
        const auto& answer = request.answer();
        const auto found = calls_.find(answer.id());
        if (found == calls_.end()) {
          break;
        }
        auto reply = std::move(found->second);
        calls_.erase(found);
        if (!answer.error().empty()) {
          reply(std::unexpected(answer.error()));
        } else {
          reply(answer.payload());
        }
        break;
      }
      case control::ControlRequest::kCall: {
        // Call the mod's service and answer with its reply or its error.
        const auto& call = request.call();
        control::HostEvent event;
        auto* result = event.mutable_called();
        result->set_id(call.id());
        result->set_mod(call.mod());
        if (auto reply = mods.Call(call.mod(), call.service(), call.method(), call.payload())) {
          result->set_payload(std::move(*reply));
        } else {
          result->set_error(reply.error());
        }
        Push(std::move(event));
        break;
      }
      case control::ControlRequest::kCommand: {
        // Offer the command to the mods as the first human's, and report a
        // command nobody took.
        const auto& line = request.command();
        std::string reason;
        if (const auto slot = FirstHuman(); slot < 0) {
          reason = "no player is in the game to send the command";
        } else if (!mods.Command(slot, line)) {
          reason = "no mod handled the command";
        }
        if (!reason.empty()) {
          control::HostEvent event;
          auto* failed = event.mutable_command_failed();
          failed->set_line(line);
          failed->set_reason(std::move(reason));
          Push(std::move(event));
        }
        break;
      }
      case control::ControlRequest::kRelease: {
        control::HostEvent event;
        event.mutable_released()->set_count(ReleaseHumans(engine_));
        Push(std::move(event));
        break;
      }
      default:
        break;
    }
  }

  // Once the controller is gone, no answer comes for the calls it holds.
  if (closed) {
    auto calls = std::move(calls_);
    calls_.clear();
    for (auto& [id, reply] : calls) {
      reply(std::unexpected(std::string("the program that answers this service has gone")));
    }
  }
}

bool ControlLink::Closed() {
  std::lock_guard lock(mu_);
  return closed_;
}

void ControlLink::Flush(std::chrono::milliseconds timeout) {
  std::unique_lock lock(mu_);
  sent_.wait_for(lock, timeout, [this] { return closed_ || (events_.empty() && !sending_); });
}

void ControlLink::Forward(std::string_view mod, std::string_view service, std::string_view method,
                          std::string_view payload, WasmReply reply) {
  // A call with nobody to answer it ends at once.
  {
    std::lock_guard lock(mu_);
    if (closed_) {
      reply(std::unexpected(std::string("the program that answers this service has gone")));
      return;
    }
  }

  // Keep the reply, then ask the controller.
  const auto id = ++next_call_;
  calls_.insert_or_assign(id, std::move(reply));
  control::HostEvent event;
  auto* call = event.mutable_service_call();
  call->set_id(id);
  call->set_mod(std::string(mod));
  call->set_service(std::string(service));
  call->set_method(std::string(method));
  call->set_payload(std::string(payload));
  Push(std::move(event));
}

void ControlLink::Started(std::string_view mod, const std::filesystem::path&, bool reloaded) {
  control::HostEvent event;
  event.mutable_started()->set_mod(std::string(mod));
  event.mutable_started()->set_reloaded(reloaded);
  Push(std::move(event));
}

void ControlLink::Logged(std::string_view mod, std::string_view text) {
  control::HostEvent event;
  event.mutable_log()->set_mod(std::string(mod));
  event.mutable_log()->set_text(std::string(text));
  Push(std::move(event));
}

void ControlLink::Failed(std::string_view mod, std::string_view error) {
  control::HostEvent event;
  event.mutable_failed()->set_mod(std::string(mod));
  event.mutable_failed()->set_error(std::string(error));
  Push(std::move(event));
}

void ControlLink::Called(std::string_view mod, const wasm::profile::CallProfile& calls) {
  control::HostEvent event;
  event.mutable_calls()->set_mod(std::string(mod));
  *event.mutable_calls()->mutable_profile() = calls;
  Push(std::move(event));
}

void ControlLink::SlowFrame(std::string_view mod, const wasm::profile::SlowFrame& report) {
  control::HostEvent event;
  event.mutable_slow_frame()->set_mod(std::string(mod));
  *event.mutable_slow_frame()->mutable_report() = report;
  Push(std::move(event));
}

void ControlLink::WatchPause(WasmHost& mods) {
  // Read the pause while the watch lasts; a failed read ends it, resuming.
  if (!watching_) {
    return;
  }
  auto paused = mods.Paused();
  if (!paused) {
    std::cerr << "control: the game's pause is unavailable: " << paused.error() << '\n';
    watching_ = false;
    paused = false;
  }

  // Report a change.
  if (*paused == paused_) {
    return;
  }
  paused_ = *paused;
  control::HostEvent event;
  event.mutable_paused()->set_paused(paused_);
  Push(std::move(event));
}

void ControlLink::ControllersWanted(const wasm::controllers::ControllerWants& wants) {
  control::HostEvent event;
  *event.mutable_controllers_wanted() = wants;
  Push(std::move(event));
}

void ControlLink::Ui(std::string_view mod, int32_t slot, const wasm::ui::Change& change) {
  // Report the mod's interface change.
  control::HostEvent event;
  auto* ui = event.mutable_ui();
  ui->set_mod(std::string(mod));
  ui->set_slot(slot);
  *ui->mutable_change() = change;
  Push(std::move(event));
}

void ControlLink::Messaged(std::string_view mod, const WasmMessage& message) {
  control::HostEvent event;
  auto* shown = event.mutable_message();
  shown->set_mod(std::string(mod));
  shown->set_slot(message.slot);
  switch (message.kind) {
    case WasmMessage::Kind::kChat:
      shown->set_kind(control::MESSAGE_KIND_CHAT);
      break;
    case WasmMessage::Kind::kCenter:
      shown->set_kind(control::MESSAGE_KIND_CENTER);
      break;
    case WasmMessage::Kind::kAnnouncement:
      shown->set_kind(control::MESSAGE_KIND_ANNOUNCEMENT);
      break;
  }
  shown->set_title(std::string(message.title));
  shown->set_text(std::string(message.text));
  Push(std::move(event));
}

void ControlLink::OnConnected(int32_t slot, uint64_t xuid, bool bot, const char* name) {
  // Report a human's join.
  if (bot) {
    return;
  }
  control::HostEvent event;
  auto* joined = event.mutable_joined();
  joined->set_slot(slot);
  joined->set_name(name ? name : "");
  joined->set_steam_id(xuid);
  // The tracker recorded this connection before calling, so its generation
  // is the one mods see in the slot's Connection, and its address the one
  // the client connected from.
  const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
  joined->set_generation(state.generation);
  joined->set_address(state.address);
  names_[slot] = joined->name();
  Push(std::move(event));
}

void ControlLink::OnDisconnecting(int32_t slot, uint64_t, int32_t) {
  names_.erase(slot);
  control::HostEvent event;
  event.mutable_left()->set_slot(slot);
  Push(std::move(event));
}

void ControlLink::Push(control::HostEvent event) {
  {
    std::lock_guard lock(mu_);
    if (closed_ || events_.size() >= kMaxEvents) {
      return;
    }
    events_.push_back(std::move(event));
  }
  wake_.notify_one();
}

void ControlLink::Send(std::stop_token stop) {
  // Send events in order until the link closes or the host stops.
  std::unique_lock lock(mu_);
  while (wake_.wait(lock, stop, [this] { return !events_.empty() || closed_; }) && !closed_) {
    // Take the next event.
    auto event = std::move(events_.front());
    events_.pop_front();
    sending_ = true;
    lock.unlock();

    // Send it, length first, outside the lock.
    const auto data = event.SerializeAsString();
    const auto size = static_cast<uint32_t>(data.size());
    const std::array<char, 4> header{static_cast<char>(size), static_cast<char>(size >> 8),
                                     static_cast<char>(size >> 16), static_cast<char>(size >> 24)};
    const bool sent = SendAll(socket_, header.data(), header.size()) &&
                      SendAll(socket_, data.data(), data.size());
    lock.lock();
    sending_ = false;
    if (!sent) {
      closed_ = true;
    }
    if (events_.empty() || closed_) {
      sent_.notify_all();
    }
  }
  events_.clear();
}

void ControlLink::Read() {
  // Queue each request for the engine thread until the controller disconnects.
  std::string packet;
  for (;;) {
    // Read the length header.
    std::array<unsigned char, 4> header{};
    if (!ReceiveAll(socket_, reinterpret_cast<char*>(header.data()), header.size())) {
      break;
    }
    const uint32_t size = static_cast<uint32_t>(header[0]) | static_cast<uint32_t>(header[1]) << 8 |
                          static_cast<uint32_t>(header[2]) << 16 |
                          static_cast<uint32_t>(header[3]) << 24;
    if (size > kMaxPacket) {
      break;
    }

    // Read the request.
    packet.resize(size);
    if (!ReceiveAll(socket_, packet.data(), packet.size())) {
      break;
    }
    control::ControlRequest request;
    if (!request.ParseFromString(packet)) {
      break;
    }

    // Queue it.
    std::lock_guard lock(mu_);
    requests_.push_back(std::move(request));
    pending_.store(true, std::memory_order_release);
  }
  {
    // Wake the engine thread too, so it ends the calls left unanswered.
    std::lock_guard lock(mu_);
    closed_ = true;
    pending_.store(true, std::memory_order_release);
  }
  wake_.notify_one();
  sent_.notify_all();
}

}  // namespace modlock::host_app
