#pragma once

#include <expected>
#include <functional>
#include <string>
#include <string_view>

#include "modlock/wasm_host.h"
#include "wasm/host_service.gen.h"

namespace modlock::wasm {

// kNoGame is why a call that needs the game fails on a host that runs none.
inline constexpr std::string_view kNoGame = "no game is running";

// StandInCalls answers the Host calls a host without a game can: the player
// list, which it reads from the seated players, and the messages and server
// commands, which it reports where the game would show or run them. No player
// has a hero, and every other call fails with kNoGame.
class StandInCalls final : public PlayersCalls, public EffectsCalls {
 public:
  using Show = std::function<void(const WasmMessage& message)>;
  using Log = std::function<void(std::string_view text)>;

  // players answers the player list and outlives the calls. show takes each
  // message the mod shows a player, and log each server command it runs.
  StandInCalls(PlayersCalls& players, Show show, Log log);

  std::expected<players::PlayersResponse, std::string> Players() override;
  std::expected<players::PawnResponse, std::string> Pawn(
      const players::PlayerRequest& request) override;
  std::expected<players::PawnsResponse, std::string> Pawns() override;

  std::expected<void, std::string> ServerCommand(const ServerCommandRequest& request) override;
  std::expected<void, std::string> Chat(const effects::ChatRequest& request) override;
  std::expected<void, std::string> CenterText(const effects::CenterTextRequest& request) override;
  std::expected<void, std::string> Announce(const effects::AnnounceRequest& request) override;
  std::expected<void, std::string> Heal(const players::HealRequest& request) override;
  std::expected<effects::SoundResponse, std::string> Sound(
      const effects::SoundRequest& request) override;
  std::expected<void, std::string> ScreenEffect(
      const effects::ScreenEffectRequest& request) override;
  std::expected<void, std::string> ClearScreenEffect(
      const effects::ClearScreenEffectRequest& request) override;
  std::expected<void, std::string> Damage(const combat::HitOptions& request) override;
  std::expected<void, std::string> KillEntity(const combat::KillOptions& request) override;
  std::expected<combat::TraceResult, std::string> Trace(
      const combat::TraceOptions& request) override;
  std::expected<effects::SoundResponse, std::string> EmitSound(
      const effects::EmitSoundRequest& request) override;
  std::expected<void, std::string> AdjustSound(const effects::AdjustSoundRequest& request) override;
  std::expected<void, std::string> StopSound(const effects::StopSoundRequest& request) override;
  std::expected<void, std::string> StopSoundByName(
      const effects::StopSoundByNameRequest& request) override;

 private:
  PlayersCalls& players_;
  Show show_;
  Log log_;
};

}  // namespace modlock::wasm
