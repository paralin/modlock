#include "wasm/runtime/service_desk.h"

#include <chrono>
#include <cstdint>
#include <format>
#include <iostream>
#include <utility>
#include <vector>

#include "wasm/runtime/build.h"

namespace modlock::wasm {

Result<ServiceReply> ServiceDesk::Call(const ServiceCall& call) {
  const auto found = mod_.host.extensions.find(call.service());
  if (found == mod_.host.extensions.end()) {
    return std::unexpected(mod_.host.late_extensions.contains(call.service())
                               ? "the service " + call.service() +
                                     " answers only calls started with StartServiceCall"
                               : "this host provides no service " + call.service());
  }
  MODLOCK_TRY(answer, found->second(mod_.name, call.method(), call.payload()));
  ServiceReply reply;
  reply.set_payload(std::move(*answer));
  return reply;
}

Result<ServiceCallStarted> ServiceDesk::Start(const StartServiceCallRequest& request) {
  // Number the call; a mod holding too many is refused at once.
  MODLOCK_TRY(started, calls_.Start(std::chrono::milliseconds(request.timeout_milliseconds())));
  ServiceCallStarted reply;
  reply.set_call(started->call);

  // Hand the call to the service's late extension, or answer it now from
  // its extension. A service nobody provides is never asked.
  const auto& host = mod_.host;
  const auto& service = request.service();
  if (service == kWorkerService && host.workers.Selects(mod_.name, mod_.slug)) {
    Post(request.method(), request.payload(), std::move(started->reply));
  } else if (auto late = host.late_extensions.find(service); late != host.late_extensions.end()) {
    late->second(mod_.name, request.method(), request.payload(), std::move(started->reply));
  } else if (auto found = host.extensions.find(service); found != host.extensions.end()) {
    started->reply(found->second(mod_.name, request.method(), request.payload()));
  } else {
    calls_.Fail(started->call, SERVICE_FAILURE_UNAVAILABLE,
                "this host provides no service " + service);
  }
  return reply;
}

Result<players::ConvarQueryStarted> ServiceDesk::StartQuery(
    const players::StartConvarQueryRequest& request) {
  // The host installs its queries on the first one a mod starts.
  MODLOCK_TRY(queries, mod_.host.game.services.ConvarQueries());
  MODLOCK_TRY(query, queries_.Start(ConvarAsker::Of(**queries), request.player(), request.name(),
                                    std::chrono::milliseconds(request.timeout_milliseconds())));
  players::ConvarQueryStarted started;
  started.set_query(*query);
  return started;
}

void ServiceDesk::Post(const std::string& script, std::string payload, WasmReply reply) {
  // Start the worker the first request names, from the script the mod
  // ships, and again after its store trapped on a request.
  auto& worker = workers_[script];
  if (!worker || worker->Trapped()) {
    // A worker's script runs in the interpreter of the mod's language: the
    // mod's own module when it is interpreted, which the worker takes as a
    // copy, and QuickJS for a compiled mod, whose module runs no other
    // script. The worker reads the script and the interpreter on its thread.
    Worker::ModuleSource module;
    if (mod_.build.manifest.runtime() == Manifest::RUNTIME_WASM) {
      module = [interpreters = mod_.host.interpreters] {
        return ReadInterpreter(Manifest::RUNTIME_QUICKJS, interpreters);
      };
    } else {
      module = [copy = mod_.build.module]() mutable -> Result<std::vector<uint8_t>> {
        return std::move(copy);
      };
    }
    worker.reset();
    worker = std::make_unique<Worker>(mod_.host.runtime, std::move(module), script, mod_.Files(),
                                      mod_.name + " worker " + script, mod_.log);
  }
  worker->Post(std::move(payload), std::move(reply));
}

void ServiceDesk::Deliver() {
  // Each event may stop the mod, which ends the delivery.
  for (const auto& replied : calls_.Take(std::chrono::steady_clock::now())) {
    if (!mod_.instance) {
      return;
    }
    const auto delivered = std::chrono::steady_clock::now();
    static_cast<void>(mod_.events.ServiceReplied(replied));
    if (replied.payload().size() > (64 << 10)) {
      std::cerr << std::format(
          "[modlock] delivered a {} KiB service reply in {:.1f} ms\n",
          replied.payload().size() >> 10,
          std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - delivered)
              .count());
    }
  }

  // A mod with a waiting query has installed the host's queries.
  if (queries_.Empty() || !mod_.instance) {
    return;
  }
  auto queries = mod_.host.game.services.ConvarQueries();
  if (!queries) {
    return;
  }
  for (const auto& answered : queries_.Take(ConvarAsker::Of(**queries))) {
    if (!mod_.instance) {
      return;
    }
    static_cast<void>(mod_.events.ConvarAnswered(answered));
  }
}

void ServiceDesk::Drop() {
  calls_.Drop();
  if (!queries_.Empty()) {
    const auto asker = mod_.host.game.services.ConvarQueries().transform(
        [](auto* q) { return ConvarAsker::Of(*q); });
    queries_.Drop(asker ? &*asker : nullptr);
  }
  workers_.clear();
}

}  // namespace modlock::wasm
