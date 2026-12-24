//go:build deps_only

#include <algorithm>
#include <chrono>
#include <cstdint>
#include <expected>
#include <format>
#include <memory>
#include <optional>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "modlock/gameinterop/connection_tracker.h"
#include "wasm/build.h"
#include "wasm/wasm_plugin.h"

// What a running mod asks of its plugin: the calls that need no game module,
// from services and workers to a player's settings, metrics and handoff state.
namespace modlock::wasm {

namespace {

// kHandoffLimit is the most bytes of handoff state a mod holds for the game
// or for one player.
constexpr size_t kHandoffLimit = 64 * 1024;

}  // namespace

wasm::Reply WasmPlugin::Call(const wasm::Call& call) {
  // A mod that serves some players reaches only them.
  const auto began = std::chrono::steady_clock::now();
  wasm::Reply reply;
  const auto refused = scope_.Refuse(call);
  if (!refused.empty()) {
    reply.set_error(refused);
  } else {
    reply = wasm::Dispatch(WithoutGame() ? game_.StandInCalls() : game_.Calls(GameOpen()), call);
  }

  // Its player list holds only its players.
  if (scope_.Limited() && call.method() == "Players" && reply.error().empty()) {
    players::PlayersResponse players;
    if (players.ParseFromString(reply.response())) {
      scope_.Keep(*players.mutable_players());
      reply.set_response(players.SerializeAsString());
    }
  }

  // Count the call with its elapsed microseconds, and report a failed one in
  // the server log too.
  const auto elapsed = std::chrono::duration_cast<std::chrono::microseconds>(
      std::chrono::steady_clock::now() - began);
  calls_.Count(call, reply, !refused.empty(),
               elapsed.count() > 0 ? static_cast<uint64_t>(elapsed.count()) : 0);
  if (WithoutGame() && reply.error() == kNoGame) {
    if (absent_calls_.insert(call.method()).second) {
      Log(call.method() + " needs the game, which is not running; it answers empty");
    }
    reply.clear_error();
  }
  if (!reply.error().empty()) {
    Log(reply.error());
  }
  return reply;
}

std::expected<wasm::ServiceReply, std::string> WasmPlugin::CallService(
    const wasm::ServiceCall& call) {
  // Find the service, ask it, and wrap its answer.
  auto found = host_.extensions.find(call.service());
  if (found == host_.extensions.end()) {
    if (host_.late_extensions.contains(call.service())) {
      return std::unexpected("the service " + call.service() +
                             " answers only calls started with StartServiceCall");
    }
    return std::unexpected("this host provides no service " + call.service());
  }
  auto answer = found->second(name_, call.method(), call.payload());
  if (!answer) {
    return std::unexpected(answer.error());
  }
  wasm::ServiceReply reply;
  reply.set_payload(std::move(*answer));
  return reply;
}

std::expected<wasm::ServiceCallStarted, std::string> WasmPlugin::StartServiceCall(
    const wasm::StartServiceCallRequest& request) {
  // Number the call; a mod holding too many is refused at once.
  auto started = service_calls_.Start(std::chrono::milliseconds(request.timeout_milliseconds()));
  if (!started) {
    return std::unexpected(started.error());
  }
  wasm::ServiceCallStarted reply;
  reply.set_call(started->call);

  // Hand the call to the service's late extension, or answer it now from
  // its extension. A service nobody provides is never asked.
  const auto& service = request.service();
  if (service == wasm::kWorkerService && host_.workers.Selects(name_, slug_)) {
    PostToWorker(request.method(), request.payload(), std::move(started->reply));
  } else if (auto late = host_.late_extensions.find(service); late != host_.late_extensions.end()) {
    late->second(name_, request.method(), request.payload(), std::move(started->reply));
  } else if (auto found = host_.extensions.find(service); found != host_.extensions.end()) {
    started->reply(found->second(name_, request.method(), request.payload()));
  } else {
    service_calls_.Fail(started->call, wasm::SERVICE_FAILURE_UNAVAILABLE,
                        "this host provides no service " + service);
  }
  return reply;
}

std::expected<wasm::players::ConvarQueryStarted, std::string> WasmPlugin::StartConvarQuery(
    const wasm::players::StartConvarQueryRequest& request) {
  if (WithoutGame()) {
    return std::unexpected(std::string(kNoGame));
  }

  // The host installs its queries on the first one a mod starts.
  auto queries = host_.game.ConvarQueries();
  if (!queries) {
    return std::unexpected(queries.error());
  }
  auto query =
      convar_queries_.Start(wasm::ConvarAsker::Of(**queries), request.player(), request.name(),
                            std::chrono::milliseconds(request.timeout_milliseconds()));
  if (!query) {
    return std::unexpected(query.error());
  }
  wasm::players::ConvarQueryStarted started;
  started.set_query(*query);
  return started;
}

void WasmPlugin::PostToWorker(const std::string& script, std::string payload, WasmReply reply) {
  // Start the worker the first request names, from the script the mod
  // ships, and again after its store trapped on a request.
  auto found = workers_.find(script);
  if (found != workers_.end() && found->second->Trapped()) {
    workers_.erase(found);
    found = workers_.end();
  }
  if (found == workers_.end()) {
    // A worker's script runs in the interpreter of the mod's language: the
    // mod's own module when it is interpreted, which the worker takes as a
    // copy, and QuickJS for a compiled mod, whose module runs no other
    // script. The worker reads the script and the interpreter on its thread.
    wasm::Worker::ModuleSource module;
    if (manifest_.runtime() == wasm::Manifest::RUNTIME_WASM) {
      module = [interpreters = host_.interpreters] {
        return wasm::ReadInterpreter(wasm::Manifest::RUNTIME_QUICKJS, interpreters);
      };
    } else {
      module = [copy = module_]() mutable -> std::expected<std::vector<uint8_t>, std::string> {
        return std::move(copy);
      };
    }
    found = workers_
                .emplace(script,
                         std::make_unique<wasm::Worker>(host_.runtime, std::move(module), script,
                                                        Files(), name_ + " worker " + script))
                .first;
  }
  found->second->Post(std::move(payload), std::move(reply));
}

std::expected<std::string, std::string> WasmPlugin::PlayerSetting(int32_t slot,
                                                                  std::string_view key) {
  const auto* setting = wasm::FindSetting(manifest_, key);
  if (!setting) {
    return std::unexpected("mod.json declares no setting " + std::string(key));
  }
  if (const auto steam_id = SteamId(slot); steam_id != 0) {
    if (auto kept = host_.settings->Value(name_, steam_id, key)) {
      if (auto value = wasm::Canonical(*setting, *kept)) {
        return *value;
      }
    }
  }
  return wasm::DefaultValue(*setting);
}

std::expected<void, std::string> WasmPlugin::SetPlayerSetting(int32_t slot, std::string_view key,
                                                              std::string_view value) {
  // Keep only a value the manifest declares, for a player with an account.
  const auto* setting = wasm::FindSetting(manifest_, key);
  if (!setting) {
    return std::unexpected("mod.json declares no setting " + std::string(key));
  }
  const auto canonical = wasm::Canonical(*setting, value);
  if (!canonical) {
    return std::unexpected(std::string(value) + " is not a value of setting " + std::string(key));
  }
  if (const auto steam_id = SteamId(slot); steam_id != 0) {
    host_.settings->Store(name_, steam_id, key, *canonical);
  }
  return {};
}

std::expected<void, std::string> WasmPlugin::AddMetric(int32_t slot, std::string_view name,
                                                       double value, std::string_view label) {
  // Count only a declared metric and label, for a player with an account.
  const auto* metric = wasm::FindMetric(manifest_, name);
  if (!metric) {
    return std::unexpected("mod.json declares no metric " + std::string(name));
  }
  if (!wasm::Labeled(*metric, label)) {
    return std::unexpected(std::string(label) + " is not a label of metric " + std::string(name));
  }
  const auto steam_id = SteamId(slot);
  if (steam_id == 0) {
    return {};
  }

  // A new player in the slot starts their own totals.
  if (auto found = tallies_.find(slot);
      found != tallies_.end() && found->second.first != steam_id) {
    HandOn(slot);
  }
  auto& [account, tally] = tallies_[slot];
  account = steam_id;
  tally.Add(*metric, label, value);
  return {};
}

void WasmPlugin::HandOn(int32_t slot) {
  // Take the player's tally.
  auto found = tallies_.find(slot);
  if (found == tallies_.end()) {
    return;
  }
  auto [steam_id, tally] = std::move(found->second);
  tallies_.erase(found);
  if (tally.Empty()) {
    return;
  }

  // Keep it, or log it without a metrics store.
  if (host_.metrics) {
    host_.metrics->Keep(name_, steam_id, tally.Totals());
  } else {
    Log("metrics for " + std::to_string(steam_id) + ": " + tally.Text());
  }
}

std::expected<void, std::string> WasmPlugin::Handoff(std::optional<int32_t> slot,
                                                     std::string text) {
  // Refuse state past the limit, which the mod's memory limit does not cover.
  if (text.size() > kHandoffLimit) {
    return std::unexpected(std::format("handoff state of {} bytes passes the limit of {}",
                                       text.size(), kHandoffLimit));
  }

  // Hold the game's state, or the player's with their account.
  if (!slot) {
    handoff_ = std::move(text);
    return {};
  }
  const auto steam_id = SteamId(*slot);
  if (steam_id == 0 || text.empty()) {
    handoff_players_.erase(*slot);
    return {};
  }
  handoff_players_.insert_or_assign(*slot, std::pair{steam_id, std::move(text)});
  return {};
}

std::string WasmPlugin::HandedOff(std::optional<int32_t> slot) const {
  // A player reads only what was handed off for their own account in the slot.
  if (!slot) {
    return handoff_;
  }
  const auto found = handoff_players_.find(*slot);
  if (found == handoff_players_.end() || found->second.first != SteamId(*slot)) {
    return {};
  }
  return found->second.second;
}

uint64_t WasmPlugin::SteamId(int32_t slot) {
  const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
  return state.occupied && !state.is_bot ? state.xuid : 0;
}

}  // namespace modlock::wasm
