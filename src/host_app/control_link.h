#pragma once

#include <atomic>
#include <chrono>
#include <condition_variable>
#include <cstdint>
#include <deque>
#include <expected>
#include <map>
#include <memory>
#include <mutex>
#include <string>
#include <string_view>
#include <thread>
#include <tuple>
#include <unordered_map>
#include <vector>

#include "host_app/packet_socket.h"
#include "modlock/engine_host.h"
#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/wasm_host.h"
#include "src/host_app/control/control.pb.h"

namespace modlock::host_app {

// ControlLink connects modlock-host to its controller process (e.g., `modlock
// dev`) over loopback using control.proto framing. The host streams mod
// lifecycle events, logs, errors, server readiness, player events, UI updates,
// and pause state, and receives reload commands, player roles, and forwarded
// service-call replies.
// Requests run on the engine thread through RunRequests. When the controller
// disconnects, events are dropped and the host keeps running.
class ControlLink final : public WasmHostObserver, public gameinterop::ConnectionEventSink {
 public:
  ~ControlLink() override;
  ControlLink(const ControlLink&) = delete;
  ControlLink& operator=(const ControlLink&) = delete;

  // Dial connects to address, a host and port, and starts the link.
  [[nodiscard]] static std::expected<std::unique_ptr<ControlLink>, std::string> Dial(
      std::string_view address);

  // Watch reports server readiness, player joins and chat from engine, from the
  // next world load on, and releases players through it. It runs once, before
  // the engine starts; engine must outlive the link.
  [[nodiscard]] std::expected<void, std::string> Watch(EngineHost& engine);

  // RunRequests applies the requests received since the last call to mods. It
  // runs on the engine thread.
  void RunRequests(WasmHost& mods);

  // Closed reports whether the controller disconnected. Any thread may ask.
  [[nodiscard]] bool Closed();

  // Flush waits until every event so far was sent, the controller disconnected
  // or timeout passed, so a host about to exit loses none.
  void Flush(std::chrono::milliseconds timeout);

  // Forward sends one mod's started service call to the controller, and ends
  // it with the controller's answer in a later RunRequests, or at once when
  // the controller is gone. It runs on the engine thread.
  void Forward(std::string_view mod, std::string_view service, std::string_view method,
               std::string_view payload, WasmReply reply);

  void Started(std::string_view mod, const std::filesystem::path& path, bool reloaded) override;
  void Logged(std::string_view mod, std::string_view text) override;
  void Failed(std::string_view mod, std::string_view error) override;
  void Ui(std::string_view mod, int32_t slot, const wasm::ui::Change& change) override;
  void Messaged(std::string_view mod, const WasmMessage& message) override;
  void Called(std::string_view mod, const wasm::profile::CallProfile& calls) override;
  void SlowFrame(std::string_view mod, const wasm::profile::SlowFrame& report) override;
  void ControllersWanted(const wasm::controllers::ControllerWants& wants) override;
  void OnConnected(int32_t slot, uint64_t xuid, bool bot, const char* name) override;
  void OnDisconnecting(int32_t slot, uint64_t xuid, int32_t reason) override;

 private:
  // ServiceReplies stores one mod's answer for each service method.
  using ServiceReplies = std::map<std::tuple<std::string, std::string, std::string>, std::string>;
  // replies_ outlives the control link when a host extension still holds it.
  // All access runs on the engine thread.
  std::shared_ptr<ServiceReplies> replies_ = std::make_shared<ServiceReplies>();
  // calls_ holds each forwarded call's reply by id until its answer comes,
  // and next_call_ numbers the next. Both are on the engine thread.
  std::map<uint64_t, WasmReply> calls_;
  uint64_t next_call_ = 0;

  explicit ControlLink(PacketSocket socket);

  // WatchPlayers reports the players' joins, leaves and chat.
  void WatchPlayers(EngineHost& engine);

  // Run applies one request to mods.
  void Run(const control::ControlRequest& request, WasmHost& mods);

  // ApplyService answers a mod's service with reply and restarts the mod on
  // it. A mod that does not start keeps its old answer.
  void ApplyService(const control::ServiceReply& reply, WasmHost& mods);

  // EndCall ends the forwarded call that answer names, unless it has ended.
  void EndCall(const control::ServiceAnswer& answer);

  // CallMod calls a service that a mod serves and reports its reply or error.
  void CallMod(const control::ModCall& call, WasmHost& mods);

  // SendCommand offers line to the mods as the first human's, and reports a
  // command nobody took.
  void SendCommand(const std::string& line, WasmHost& mods);

  // WatchPause reports the game's pause when it changes, while the world
  // the watch started in lasts. A pause that cannot be read stops the watch
  // until the next world. It runs on the engine thread.
  void WatchPause(WasmHost& mods);

  void Push(control::HostEvent event);
  void Send(std::stop_token stop);
  void Read();

  PacketSocket socket_;
  std::mutex mu_;
  std::condition_variable_any wake_;
  // events_ waits for the sender, and sending_ is true while it sends one it
  // took; sent_ wakes Flush when neither is left. closed_ is true once the
  // controller disconnected and events are dropped.
  std::deque<control::HostEvent> events_;
  bool sending_ = false;
  std::condition_variable sent_;
  bool closed_ = false;
  // requests_ holds the requests to run; pending_ is true while it has any.
  std::vector<control::ControlRequest> requests_;
  std::atomic<bool> pending_ = false;
  // engine_ is the engine Watch follows, or null before it.
  EngineHost* engine_ = nullptr;
  // world_, connections_ and chat_ follow the engine for the link's
  // lifetime; joining_ is true once connections_ subscribed.
  Subscription world_;
  Subscription connections_;
  Subscription chat_;
  bool joining_ = false;
  // watching_ is true from a world's load until its pause cannot be read,
  // and paused_ is the pause last reported. Both are on the engine thread.
  bool watching_ = false;
  bool paused_ = false;
  // names_ holds each joined human's name by slot, on the engine thread.
  std::unordered_map<int32_t, std::string> names_;
  // reader_ queues requests and sender_ sends events; the destructor stops
  // both before the connection closes.
  std::jthread reader_;
  std::jthread sender_;
};

}  // namespace modlock::host_app
