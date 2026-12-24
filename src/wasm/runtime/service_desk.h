#pragma once

#include <map>
#include <memory>
#include <string>

#include "modlock/wasm_host.h"
#include "src/wasm/players/players.pb.h"
#include "src/wasm/wasm.pb.h"
#include "try.h"
#include "wasm/core/service_calls.h"
#include "wasm/players/convar_queries.h"
#include "wasm/runtime/mods.h"
#include "wasm/runtime/worker.h"

namespace modlock::wasm {

// ServiceDesk passes a mod's calls to the services the host provides, to its
// own compute workers, and to players' clients for their console variables.
// What the mod starts here ends in a later frame with an event, or without
// one when the instance stops.
class ServiceDesk {
 public:
  // mod outlives the desk.
  explicit ServiceDesk(LoadedMod& mod) : mod_(mod) {}

  // Call answers the mod's call to a service the host provides.
  Result<ServiceReply> Call(const ServiceCall& call);

  // Start starts the mod's call to a service, which a later frame ends with a
  // ServiceReplied event. The service kWorkerService is the mod's own compute
  // worker: the call's method names the file of the worker's script and its
  // payload is the request.
  Result<ServiceCallStarted> Start(const StartServiceCallRequest& request);

  // StartQuery asks a player's client for one of its console variables, which
  // a later frame answers with a ConvarAnswered event.
  Result<players::ConvarQueryStarted> StartQuery(const players::StartConvarQueryRequest& request);

  // Deliver tells the mod of each call and query that ended.
  void Deliver();

  // Drop forgets what the instance started and stops its workers.
  void Drop();

 private:
  // Post hands payload to the worker that runs script, a file of the mod,
  // starting that worker on its first request, and ends reply with its
  // answer.
  void Post(const std::string& script, std::string payload, WasmReply reply);

  LoadedMod& mod_;
  ServiceCalls calls_;
  ModConvarQueries queries_;
  // workers_ holds the instance's compute workers by the file of their
  // script, started by the first call that names it.
  std::map<std::string, std::unique_ptr<Worker>> workers_;
};

}  // namespace modlock::wasm
