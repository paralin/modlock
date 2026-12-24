#include "host_app/control_link.h"

#include <iostream>
#include <optional>
#include <string>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "modlock/gameinterop/engine_server.h"

namespace modlock::host_app {
namespace {

// kMaxEvents bounds the events waiting for a slow controller; later events
// are dropped.
constexpr size_t kMaxEvents = 10'000;

// kUnanswered ends a forwarded call that the controller can no longer answer.
constexpr char kUnanswered[] = "the program that answers this service has gone";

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

}  // namespace

ControlLink::ControlLink(PacketSocket socket)
    : socket_(std::move(socket)),
      reader_([this] { Read(); }),
      sender_([this](std::stop_token stop) { Send(stop); }) {}

ControlLink::~ControlLink() {
  // Unblock the reader and stop the sender before the connection closes.
  socket_.Shutdown();
  reader_.join();
  sender_.request_stop();
  sender_.join();
}

std::expected<std::unique_ptr<ControlLink>, std::string> ControlLink::Dial(
    std::string_view address) {
  auto socket = PacketSocket::Connect(address);
  if (!socket) {
    return std::unexpected(socket.error());
  }
  return std::unique_ptr<ControlLink>(new ControlLink(std::move(*socket)));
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
    if (!joining_) {
      WatchPlayers(engine);
    }
  });
  if (!world) {
    return std::unexpected(world.error());
  }
  world_ = std::move(*world);
  return {};
}

void ControlLink::WatchPlayers(EngineHost& engine) {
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
    Run(request, mods);
  }

  // Once the controller is gone, no answer comes for the calls it holds.
  if (closed) {
    for (auto& [id, reply] : std::exchange(calls_, {})) {
      reply(std::unexpected(std::string(kUnanswered)));
    }
  }
}

void ControlLink::Run(const control::ControlRequest& request, WasmHost& mods) {
  switch (request.body_case()) {
    case control::ControlRequest::kReload:
      // A reload that does not load leaves the previous build running.
      if (auto reloaded = mods.Reload(request.reload().path()); !reloaded) {
        std::cerr << "control: " << reloaded.error() << '\n';
        Failed(request.reload().path(), reloaded.error());
      }
      break;
    case control::ControlRequest::kService:
      ApplyService(request.service(), mods);
      break;
    case control::ControlRequest::kRoles:
      mods.SetRoles(request.roles());
      break;
    case control::ControlRequest::kControllers: {
      const auto& frames = request.controllers();
      mods.ApplyControllers(frames.player(), frames.frames(), frames.ended());
      break;
    }
    case control::ControlRequest::kAnswer:
      EndCall(request.answer());
      break;
    case control::ControlRequest::kCall:
      CallMod(request.call(), mods);
      break;
    case control::ControlRequest::kCommand:
      SendCommand(request.command(), mods);
      break;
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

void ControlLink::ApplyService(const control::ServiceReply& reply, WasmHost& mods) {
  // Install the answer before the mod starts again and reads it.
  const auto key = std::make_tuple(reply.mod(), reply.service(), reply.method());
  const auto previous = replies_->find(key);
  const auto old = previous == replies_->end() ? std::nullopt : std::optional(previous->second);
  replies_->insert_or_assign(key, reply.payload());
  mods.Provide(reply.service(),
               [replies = replies_, service = reply.service()](
                   std::string_view mod, std::string_view method,
                   std::string_view) -> std::expected<std::string, std::string> {
                 const auto found = replies->find({std::string(mod), service, std::string(method)});
                 if (found == replies->end()) {
                   return std::unexpected("This mod has no controller-provided service answer");
                 }
                 return found->second;
               });

  // Restart the mod on it, or put the old answer back.
  control::HostEvent result;
  result.mutable_service_applied()->set_id(reply.id());
  if (auto reloaded = mods.Reload(reply.path()); !reloaded) {
    if (old) {
      replies_->insert_or_assign(key, *old);
    } else {
      replies_->erase(key);
    }
    result.mutable_service_applied()->set_error(reloaded.error());
    Failed(reply.mod(), reloaded.error());
  }
  Push(std::move(result));
}

void ControlLink::EndCall(const control::ServiceAnswer& answer) {
  auto call = calls_.extract(answer.id());
  if (call.empty()) {
    return;
  }
  if (answer.error().empty()) {
    call.mapped()(answer.payload());
  } else {
    call.mapped()(std::unexpected(answer.error()));
  }
}

void ControlLink::CallMod(const control::ModCall& call, WasmHost& mods) {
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
}

void ControlLink::SendCommand(const std::string& line, WasmHost& mods) {
  std::string reason;
  if (const auto slot = FirstHuman(); slot < 0) {
    reason = "no player is in the game to send the command";
  } else if (!mods.Command(slot, line)) {
    reason = "no mod handled the command";
  } else {
    return;
  }
  control::HostEvent event;
  event.mutable_command_failed()->set_line(line);
  event.mutable_command_failed()->set_reason(std::move(reason));
  Push(std::move(event));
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
      reply(std::unexpected(std::string(kUnanswered)));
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

    // Send it outside the lock.
    const bool sent = socket_.Send(event.SerializeAsString());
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
  control::ControlRequest request;
  while (socket_.Receive(packet) && request.ParseFromString(packet)) {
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
