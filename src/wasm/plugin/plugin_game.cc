#include "wasm/plugin/plugin_game.h"

#include <algorithm>
#include <map>
#include <optional>
#include <string>
#include <string_view>
#include <utility>

#include "wasm/plugin/wasm_plugin.h"

namespace modlock::wasm {

PluginGame::PluginGame(WasmPlugin& plugin, Mods& host, EngineHost* engine)
    : Game(host.game, engine),
      plugin_(plugin),
      host_(host),
      stand_in_(
          *Calls().players, [this](const WasmMessage& message) { plugin_.Show(message); },
          [this](std::string_view text) { plugin_.Log(text); }) {
  OnWarning([this](std::string_view text) { plugin_.Log(text); });
}

wasm::HostCalls PluginGame::Calls(bool game_open) {
  if (!game_open) {
    return {.plugin = this, .absent = kNoGame};
  }
  auto calls = Calls();
  calls.plugin = this;
  return calls;
}

wasm::HostCalls PluginGame::StandInCalls() {
  return {.plugin = this, .players = &stand_in_, .effects = &stand_in_, .absent = kNoGame};
}

bool PluginGame::Serves(int32_t slot) const {
  return plugin_.Scoped().Serves(slot);
}

std::string PluginGame::Mod() const {
  return plugin_.Name();
}

void PluginGame::Describe(wasm::players::PlayersResponse& players) {
  // Stamp every player's normalized language tag before applying roles.
  for (auto& connection : *players.mutable_players()) {
    connection.set_language(std::string(host_.Language(connection.player())));
  }

  // Give each human the roles this mod's table lists for its connection, or
  // the humans' roles when it lists none. A stale entry gives nothing.
  auto table = host_.roles.find(plugin_.Slug());
  if (table == host_.roles.end()) {
    table = host_.roles.find("");
  }
  if (table == host_.roles.end()) {
    return;
  }
  const auto& roles = table->second;
  for (auto& connection : *players.mutable_players()) {
    if (connection.bot()) {
      continue;
    }
    const auto& listed = roles.connections();
    const auto entry =
        std::ranges::find(listed, connection.steam_id(), &wasm::players::ConnectionRoles::steam_id);
    if (entry == listed.end()) {
      *connection.mutable_roles() = roles.humans();
    } else if (entry->generation() == connection.generation()) {
      *connection.mutable_roles() = entry->roles();
    }
  }
}

std::expected<void, std::string> PluginGame::Log(const wasm::LogRequest& request) {
  plugin_.Log(request.message());
  return {};
}

std::expected<void, std::string> PluginGame::Ui(const wasm::ui::UiRequest& request) {
  return plugin_.ApplyUi(request);
}

std::expected<wasm::ServiceReply, std::string> PluginGame::CallService(
    const wasm::ServiceCall& request) {
  return plugin_.CallService(request);
}

std::expected<wasm::ServiceCallStarted, std::string> PluginGame::StartServiceCall(
    const wasm::StartServiceCallRequest& request) {
  return plugin_.StartServiceCall(request);
}

std::expected<wasm::players::ConvarQueryStarted, std::string> PluginGame::StartConvarQuery(
    const wasm::players::StartConvarQueryRequest& request) {
  return plugin_.StartConvarQuery(request);
}

std::expected<wasm::settings::SettingResponse, std::string> PluginGame::PlayerSetting(
    const wasm::settings::PlayerSettingRequest& request) {
  // Read the setting and wrap it.
  auto value = plugin_.PlayerSetting(request.player(), request.key());
  if (!value) {
    return std::unexpected(value.error());
  }
  wasm::settings::SettingResponse response;
  response.set_value(std::move(*value));
  return response;
}

std::expected<void, std::string> PluginGame::SetPlayerSetting(
    const wasm::settings::SetPlayerSettingRequest& request) {
  return plugin_.SetPlayerSetting(request.player(), request.key(), request.value());
}

std::expected<void, std::string> PluginGame::AddMetric(
    const wasm::metrics::AddMetricRequest& request) {
  return plugin_.AddMetric(request.player(), request.name(), request.value(), request.label());
}

std::expected<void, std::string> PluginGame::HoldReload(
    const wasm::abilities::HoldReloadRequest& request) {
  plugin_.Hold(request.held());
  return {};
}

std::expected<void, std::string> PluginGame::Handoff(const wasm::HandoffRequest& request) {
  return plugin_.Handoff(std::nullopt, request.text());
}

std::expected<wasm::HandedOffResponse, std::string> PluginGame::HandedOff() {
  wasm::HandedOffResponse response;
  response.set_text(plugin_.HandedOff(std::nullopt));
  return response;
}

std::expected<void, std::string> PluginGame::PlayerHandoff(
    const wasm::HandoffPlayerRequest& request) {
  return plugin_.Handoff(request.player(), request.text());
}

std::expected<wasm::HandedOffResponse, std::string> PluginGame::PlayerHandedOff(
    const wasm::players::PlayerRequest& request) {
  wasm::HandedOffResponse response;
  response.set_text(plugin_.HandedOff(request.player()));
  return response;
}

std::expected<wasm::ReadFileResponse, std::string> PluginGame::ReadFile(
    const wasm::ReadFileRequest& request) {
  // Read the file and wrap it, leaving the text unset for a missing file.
  auto text = plugin_.Files().Read(request.path());
  if (!text) {
    return std::unexpected(text.error());
  }
  wasm::ReadFileResponse response;
  if (*text) {
    response.set_text(std::move(**text));
  }
  return response;
}

std::expected<wasm::ReadFileBytesResponse, std::string> PluginGame::ReadFileBytes(
    const wasm::ReadFileRequest& request) {
  // Read the file and wrap it, leaving the bytes unset for a missing file.
  auto data = plugin_.Files().Read(request.path());
  if (!data) {
    return std::unexpected(data.error());
  }
  wasm::ReadFileBytesResponse response;
  if (*data) {
    response.set_data(std::move(**data));
  }
  return response;
}

std::expected<void, std::string> PluginGame::WriteFile(const wasm::WriteFileRequest& request) {
  return plugin_.Files().Write(request.path(), request.text());
}

std::expected<wasm::LocalizeResponse, std::string> PluginGame::Localize(
    const wasm::LocalizeRequest& request) {
  const auto lang =
      request.player() >= 0 ? host_.Language(request.player()) : std::string_view("en");
  const std::string_view fallback =
      request.has_fallback() ? std::string_view(request.fallback()) : std::string_view{};
  std::map<std::string, std::string> vars;
  for (const auto& entry : request.variables()) {
    vars.emplace(entry.key(), entry.value());
  }
  wasm::LocalizeResponse response;
  response.set_text(plugin_.Locales().Resolve(lang, request.key(), vars, fallback));
  return response;
}

void PluginGame::Impacted(const wasm::combat::ImpactEvent& event) {
  plugin_.Impacted(event);
}

}  // namespace modlock::wasm
