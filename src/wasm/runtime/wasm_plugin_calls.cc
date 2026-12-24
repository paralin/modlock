#include <algorithm>
#include <utility>

#include "wasm/runtime/wasm_plugin.h"

// The mod's calls to the host, and what they reach beyond its game.
namespace modlock::wasm {

Reply WasmPlugin::Call(const wasm::Call& call) {
  // A mod that serves some players reaches only them. Without a game, only
  // the plugin answers.
  const auto began = std::chrono::steady_clock::now();
  Reply reply;
  auto refusal = mod_.scope.Refuse(call);
  const bool refused = !refusal.empty();
  if (refused) {
    reply.set_error(std::move(refusal));
  } else {
    const auto calls =
        mod_.WithoutGame()
            ? HostCalls{.plugin = this, .players = &stand_in_, .effects = &stand_in_, .absent = kNoGame}
            : (mod_.GameOpen() ? game_.Calls(*this)
                               : HostCalls{.plugin = this, .absent = kNoGame});
    reply = Dispatch(calls, call);
  }

  // Its player list holds only its players.
  if (mod_.scope.Limited() && call.method() == "Players" && reply.error().empty()) {
    players::PlayersResponse players;
    if (players.ParseFromString(reply.response())) {
      mod_.scope.Keep(*players.mutable_players());
      reply.set_response(players.SerializeAsString());
    }
  }

  // Count the call, clear game-only misses when running without a game, and
  // report a failed call in the server log too.
  meter_.Count(call, reply, refused, began);
  if (mod_.WithoutGame() && reply.error() == kNoGame) {
    if (absent_calls_.insert(call.method()).second) {
      mod_.Log(call.method() + " needs the game, which is not running; it answers empty");
    }
    reply.clear_error();
  }
  if (!reply.error().empty()) {
    mod_.Log(reply.error());
  }
  return reply;
}

void WasmPlugin::Describe(players::PlayersResponse& players) {
  // Stamp every player's normalized language tag before applying roles.
  const auto& host = mod_.host;
  for (auto& connection : *players.mutable_players()) {
    connection.set_language(std::string(host.Language(connection.player())));
  }

  // Give each human the roles this mod's table lists for its connection, or
  // the humans' roles when it lists none. A stale entry gives nothing.
  auto table = host.roles.find(mod_.slug);
  if (table == host.roles.end()) {
    table = host.roles.find("");
  }
  if (table == host.roles.end()) {
    return;
  }
  const auto& listed = table->second.connections();
  for (auto& connection : *players.mutable_players()) {
    if (connection.bot()) {
      continue;
    }
    const auto entry =
        std::ranges::find(listed, connection.steam_id(), &players::ConnectionRoles::steam_id);
    if (entry == listed.end()) {
      *connection.mutable_roles() = table->second.humans();
    } else if (entry->generation() == connection.generation()) {
      *connection.mutable_roles() = entry->roles();
    }
  }
}

void WasmPlugin::Impacted(const combat::ImpactEvent& event) {
  if (mod_.instance) {
    static_cast<void>(mod_.events.Impact(event));
  }
}

Result<> WasmPlugin::Log(const LogRequest& request) {
  mod_.Log(request.message());
  return {};
}

Result<> WasmPlugin::Ui(const ui::UiRequest& request) {
  return ui_.Apply(request);
}

Result<ServiceReply> WasmPlugin::CallService(const ServiceCall& request) {
  return services_.Call(request);
}

Result<ServiceCallStarted> WasmPlugin::StartServiceCall(const StartServiceCallRequest& request) {
  return services_.Start(request);
}

Result<players::ConvarQueryStarted> WasmPlugin::StartConvarQuery(
    const players::StartConvarQueryRequest& request) {
  if (mod_.WithoutGame()) {
    return std::unexpected(std::string(kNoGame));
  }
  return services_.StartQuery(request);
}

Result<settings::SettingResponse> WasmPlugin::PlayerSetting(
    const settings::PlayerSettingRequest& request) {
  MODLOCK_TRY(value, records_.Setting(request));
  settings::SettingResponse response;
  response.set_value(std::move(*value));
  return response;
}

Result<> WasmPlugin::SetPlayerSetting(const settings::SetPlayerSettingRequest& request) {
  return records_.SetSetting(request);
}

Result<> WasmPlugin::AddMetric(const metrics::AddMetricRequest& request) {
  return records_.AddMetric(request);
}

Result<> WasmPlugin::HoldReload(const abilities::HoldReloadRequest& request) {
  Hold(request.held());
  return {};
}

Result<> WasmPlugin::Handoff(const HandoffRequest& request) {
  return records_.Handoff(std::nullopt, request.text());
}

Result<HandedOffResponse> WasmPlugin::HandedOff() {
  HandedOffResponse response;
  response.set_text(records_.HandedOff(std::nullopt));
  return response;
}

Result<> WasmPlugin::PlayerHandoff(const HandoffPlayerRequest& request) {
  return records_.Handoff(request.player(), request.text());
}

Result<HandedOffResponse> WasmPlugin::PlayerHandedOff(const players::PlayerRequest& request) {
  HandedOffResponse response;
  response.set_text(records_.HandedOff(request.player()));
  return response;
}

// A file that neither the mod wrote nor its build ships leaves its text or
// bytes unset.
Result<ReadFileResponse> WasmPlugin::ReadFile(const ReadFileRequest& request) {
  MODLOCK_TRY(text, mod_.Files().Read(request.path()));
  ReadFileResponse response;
  if (*text) {
    response.set_text(std::move(**text));
  }
  return response;
}

Result<ReadFileBytesResponse> WasmPlugin::ReadFileBytes(const ReadFileRequest& request) {
  MODLOCK_TRY(data, mod_.Files().Read(request.path()));
  ReadFileBytesResponse response;
  if (*data) {
    response.set_data(std::move(**data));
  }
  return response;
}

Result<> WasmPlugin::WriteFile(const WriteFileRequest& request) {
  return mod_.Files().Write(request.path(), request.text());
}

Result<LocalizeResponse> WasmPlugin::Localize(const LocalizeRequest& request) {
  LocalizeResponse response;
  response.set_text(ui_.Localize(request));
  return response;
}

}  // namespace modlock::wasm
