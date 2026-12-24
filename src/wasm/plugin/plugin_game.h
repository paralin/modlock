#pragma once

#include <cstdint>
#include <expected>
#include <string>

#include "modlock/engine_host.h"
#include "wasm/game/game.h"
#include "wasm/plugin/mods.h"
#include "wasm/plugin/stand_in_calls.h"

namespace modlock::wasm {

class WasmPlugin;

// PluginGame is one mod's game with the calls that reach its plugin: its log,
// its interface and the services the host provides.
class PluginGame final : public wasm::Game, public wasm::PluginCalls {
 public:
  PluginGame(WasmPlugin& plugin, Mods& host, EngineHost* engine);

  using Game::Calls;

  // Calls returns the parts that answer the mod's Host calls: the game's
  // modules and this plugin while a game is open, and only this plugin
  // without one, when every other call fails with kNoGame.
  wasm::HostCalls Calls(bool game_open);
  // StandInCalls returns the parts that answer them on a host without a game:
  // this plugin and what the stand-in player can see. The rest fail with
  // kNoGame.
  wasm::HostCalls StandInCalls();

 private:
  bool Serves(int32_t slot) const override;
  std::string Mod() const override;
  void Describe(wasm::players::PlayersResponse& players) override;
  std::expected<void, std::string> Log(const wasm::LogRequest& request) override;
  std::expected<void, std::string> Ui(const wasm::ui::UiRequest& request) override;
  std::expected<wasm::ServiceReply, std::string> CallService(
      const wasm::ServiceCall& request) override;
  std::expected<wasm::ServiceCallStarted, std::string> StartServiceCall(
      const wasm::StartServiceCallRequest& request) override;
  std::expected<wasm::players::ConvarQueryStarted, std::string> StartConvarQuery(
      const wasm::players::StartConvarQueryRequest& request) override;
  std::expected<wasm::settings::SettingResponse, std::string> PlayerSetting(
      const wasm::settings::PlayerSettingRequest& request) override;
  std::expected<void, std::string> SetPlayerSetting(
      const wasm::settings::SetPlayerSettingRequest& request) override;
  std::expected<void, std::string> AddMetric(
      const wasm::metrics::AddMetricRequest& request) override;
  std::expected<void, std::string> HoldReload(
      const wasm::abilities::HoldReloadRequest& request) override;
  std::expected<void, std::string> Handoff(const wasm::HandoffRequest& request) override;
  std::expected<wasm::HandedOffResponse, std::string> HandedOff() override;
  std::expected<void, std::string> PlayerHandoff(
      const wasm::HandoffPlayerRequest& request) override;
  std::expected<wasm::HandedOffResponse, std::string> PlayerHandedOff(
      const wasm::players::PlayerRequest& request) override;
  std::expected<wasm::ReadFileResponse, std::string> ReadFile(
      const wasm::ReadFileRequest& request) override;
  std::expected<wasm::ReadFileBytesResponse, std::string> ReadFileBytes(
      const wasm::ReadFileRequest& request) override;
  std::expected<void, std::string> WriteFile(const wasm::WriteFileRequest& request) override;
  std::expected<wasm::LocalizeResponse, std::string> Localize(
      const wasm::LocalizeRequest& request) override;
  void Impacted(const wasm::combat::ImpactEvent& event) override;

  // plugin_ owns the game; host_ holds the players' roles.
  WasmPlugin& plugin_;
  Mods& host_;
  // stand_in_ answers for the game on a host without one.
  wasm::StandInCalls stand_in_;
};

}  // namespace modlock::wasm
