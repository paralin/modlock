#include "wasm/runtime/worker.h"

#include <chrono>
#include <format>
#include <iostream>
#include <utility>

#include "try.h"
#include "wasm/host_service.gen.h"
#include "wasm/runtime/instance.h"

namespace modlock::wasm {
namespace {

using Clock = std::chrono::steady_clock;

// kWorkerMemory caps a worker's linear memory; a table of tens of megabytes
// and its decoded copy fit with room to spare.
constexpr int64_t kWorkerMemory = int64_t{512} << 20;

// kWorkerEvent bounds one request. A worker exists to run long work, so the
// limit stops only a runaway loop.
constexpr std::chrono::milliseconds kWorkerEvent{120'000};

// kSlowRequest is the time past which a request logs what it cost, so a mod
// that asks many small questions logs nothing.
constexpr std::chrono::milliseconds kSlowRequest{100};

// Milliseconds returns the time since began in milliseconds.
double Milliseconds(Clock::time_point began) {
  return std::chrono::duration<double, std::milli>(Clock::now() - began).count();
}

// kNoGame answers every call outside the plugin part: a worker has no game.
constexpr std::string_view kNoGame = "a worker has no game to call";

// Refused answers a plugin call a worker may not make, since each one reaches
// the mod's players, its saved state or another service.
std::unexpected<std::string> Refused() {
  return std::unexpected(std::string("a worker may only log and read the mod's files"));
}

// WorkerHost is everything a worker's script may call: it logs and reads the
// mod's files, and refuses the plugin's other calls.
class WorkerHost : public PluginCalls {
 public:
  WorkerHost(ModFiles files, std::function<void(const std::string&)> log)
      : files_(std::move(files)), log_(std::move(log)) {}

  Result<> Log(const LogRequest& request) override {
    log_(request.message());
    return {};
  }

  Result<ReadFileResponse> ReadFile(const ReadFileRequest& request) override {
    MODLOCK_TRY(text, files_.Read(request.path()));
    ReadFileResponse response;
    if (*text) {
      response.set_text(std::move(**text));
    }
    return response;
  }

  Result<ReadFileBytesResponse> ReadFileBytes(const ReadFileRequest& request) override {
    MODLOCK_TRY(data, files_.Read(request.path()));
    ReadFileBytesResponse response;
    if (*data) {
      response.set_data(std::move(**data));
    }
    return response;
  }

  Result<settings::SettingResponse> PlayerSetting(const settings::PlayerSettingRequest&) override {
    return Refused();
  }

  Result<> SetPlayerSetting(const settings::SetPlayerSettingRequest&) override { return Refused(); }

  Result<> AddMetric(const metrics::AddMetricRequest&) override { return Refused(); }

  Result<> WriteFile(const WriteFileRequest&) override { return Refused(); }

  Result<LocalizeResponse> Localize(const LocalizeRequest&) override { return Refused(); }

  Result<> HoldReload(const abilities::HoldReloadRequest&) override { return Refused(); }

  Result<> Handoff(const HandoffRequest&) override { return Refused(); }

  Result<HandedOffResponse> HandedOff() override { return Refused(); }

  Result<> PlayerHandoff(const HandoffPlayerRequest&) override { return Refused(); }

  Result<HandedOffResponse> PlayerHandedOff(const players::PlayerRequest&) override {
    return Refused();
  }

  Result<> Ui(const ui::UiRequest&) override { return Refused(); }

  Result<ServiceReply> CallService(const ServiceCall&) override { return Refused(); }

  Result<ServiceCallStarted> StartServiceCall(const StartServiceCallRequest&) override {
    return Refused();
  }

  Result<players::ConvarQueryStarted> StartConvarQuery(
      const players::StartConvarQueryRequest&) override {
    return Refused();
  }

  // Calls is the dispatch table: this plugin part, and no game.
  HostCalls Calls() { return {.plugin = this, .absent = kNoGame}; }

 private:
  ModFiles files_;
  std::function<void(const std::string&)> log_;
};

}  // namespace

Worker::Worker(Runtime& runtime, ModuleSource module, std::string script, ModFiles files,
               std::string name, std::shared_ptr<ModLog> log)
    : runtime_(runtime),
      module_(std::move(module)),
      script_(std::move(script)),
      files_(std::move(files)),
      name_(std::move(name)),
      log_(std::move(log)),
      thread_([this](std::stop_token stop) { Run(stop); }) {}

Worker::~Worker() {
  thread_.request_stop();
  wake_.notify_all();
  thread_.join();
  for (auto& request : queue_) {
    request.reply(std::unexpected("the worker stopped"));
  }
}

void Worker::Post(std::string payload, WasmReply reply) {
  std::unique_lock lock(mu_);
  if (failure_) {
    auto failure = *failure_;
    lock.unlock();
    reply(std::unexpected(std::move(failure)));
    return;
  }
  queue_.push_back({.payload = std::move(payload), .reply = std::move(reply)});
  lock.unlock();
  wake_.notify_one();
}

void Worker::Log(const std::string& text) const {
  log_->Line(name_, text);
}

bool Worker::Trapped() {
  std::lock_guard lock(mu_);
  return trapped_;
}

void Worker::Fail(const std::string& failure, bool trapped) {
  // The store is gone for good: refuse what waits and everything posted later.
  Log(failure);
  std::deque<Request> waiting;
  {
    std::lock_guard lock(mu_);
    failure_ = failure;
    trapped_ = trapped;
    waiting.swap(queue_);
  }
  for (auto& request : waiting) {
    request.reply(std::unexpected(failure));
  }
}

void Worker::Run(std::stop_token stop) {
  // Read the module and the script, load the store and start the script,
  // timing each step.
  const auto began = Clock::now();
  WorkerHost host(files_, [this](const std::string& text) { Log(text); });
  Limits limits;
  limits.memory_bytes = kWorkerMemory;
  limits.event_budget = kWorkerEvent;
  limits.slow_event = kWorkerEvent;
  limits.stop = stop;
  double loaded = 0;
  auto start = [&]() -> Result<std::unique_ptr<Instance>> {
    auto module = module_();
    if (!module) {
      return std::unexpected("the worker has no interpreter: " + module.error());
    }
    auto source = files_.Read(script_);
    if (!source || !*source) {
      return std::unexpected("the worker script " + script_ + " is not one of the mod's files");
    }
    auto instance = Instance::Load(
        runtime_, *module, limits,
        [calls = host.Calls()](const Call& call) { return Dispatch(calls, call); },
        [this](bool error, std::string_view bytes) {
          log_->Print(name_, error ? std::cerr : std::cout, bytes);
        });
    loaded = Milliseconds(began);
    if (!instance) {
      return std::unexpected("the worker did not load: " + instance.error());
    }
    StartEvent event;
    event.set_source(std::move(**source));
    Call call;
    call.set_method("Start");
    call.set_request(event.SerializeAsString());
    auto started = (*instance)->Deliver(call);
    if (!started) {
      return std::unexpected("the worker's script did not start: " + started.error());
    }
    if (!started->error().empty()) {
      return std::unexpected("the worker's script did not start: " + started->error());
    }
    return std::move(*instance);
  };
  auto instance = start();
  if (!instance) {
    // A stop during the start is the mod stopping, not a fault: the
    // destructor refuses what waits.
    if (!stop.stop_requested()) {
      Fail(instance.error(), false);
    }
    return;
  }
  Log(std::format("worker ready in {:.1f} ms ({:.1f} ms to load the store), memory {} KiB",
                  Milliseconds(began), loaded, (*instance)->MemoryBytes() >> 10));

  // Answer requests one at a time until the mod stops.
  uint64_t served = 0;
  for (;;) {
    Request request;
    {
      std::unique_lock lock(mu_);
      if (!wake_.wait(lock, stop, [this] { return !queue_.empty(); })) {
        return;
      }
      request = std::move(queue_.front());
      queue_.pop_front();
    }
    const auto requested = Clock::now();
    Call call;
    call.set_method("Request");
    const auto in = request.payload.size();
    call.set_request(std::move(request.payload));
    auto answered = (*instance)->Deliver(call);
    const double took = Milliseconds(requested);
    if (!answered) {
      request.reply(std::unexpected(answered.error()));
      if (!stop.stop_requested()) {
        Fail(std::format("request {} failed after {:.1f} ms: {}", ++served, took, answered.error()),
             true);
      }
      return;
    }
    ++served;
    if (took >= kSlowRequest.count()) {
      Log(std::format("request {}: {:.1f} ms, {} bytes in, {} bytes out, memory {} KiB", served,
                      took, in, answered->response().size(), (*instance)->MemoryBytes() >> 10));
    }
    if (!answered->error().empty()) {
      request.reply(std::unexpected(answered->error()));
    } else {
      request.reply(std::move(*answered->mutable_response()));
    }
  }
}

}  // namespace modlock::wasm
