//go:build deps_only

#include "wasm/runtime/stand_in_calls.h"

#include <utility>

namespace modlock::wasm {

namespace {

// Absent fails a call that needs the game.
std::unexpected<std::string> Absent() {
  return std::unexpected(std::string(kNoGame));
}

}  // namespace

StandInCalls::StandInCalls(PlayersCalls& players, Show show, Log log)
    : players_(players), show_(std::move(show)), log_(std::move(log)) {}

std::expected<players::PlayersResponse, std::string> StandInCalls::Players() {
  return players_.Players();
}

std::expected<players::PawnResponse, std::string> StandInCalls::Pawn(
    const players::PlayerRequest&) {
  return players::PawnResponse();
}

std::expected<players::PawnsResponse, std::string> StandInCalls::Pawns() {
  return players::PawnsResponse();
}

std::expected<void, std::string> StandInCalls::ServerCommand(const ServerCommandRequest& request) {
  log_("server command: " + request.command());
  return {};
}

std::expected<void, std::string> StandInCalls::Chat(const effects::ChatRequest& request) {
  show_({.slot = request.player(), .kind = WasmMessage::Kind::kChat, .text = request.text()});
  return {};
}

std::expected<void, std::string> StandInCalls::CenterText(
    const effects::CenterTextRequest& request) {
  show_({.slot = request.player(), .kind = WasmMessage::Kind::kCenter, .text = request.text()});
  return {};
}

std::expected<void, std::string> StandInCalls::Announce(const effects::AnnounceRequest& request) {
  show_({.slot = request.player(),
         .kind = WasmMessage::Kind::kAnnouncement,
         .title = request.title(),
         .text = request.text()});
  return {};
}

std::expected<void, std::string> StandInCalls::Heal(const players::HealRequest&) {
  return Absent();
}

std::expected<effects::SoundResponse, std::string> StandInCalls::Sound(
    const effects::SoundRequest&) {
  return Absent();
}

std::expected<void, std::string> StandInCalls::ScreenEffect(const effects::ScreenEffectRequest&) {
  return Absent();
}

std::expected<void, std::string> StandInCalls::ClearScreenEffect(
    const effects::ClearScreenEffectRequest&) {
  return Absent();
}

std::expected<void, std::string> StandInCalls::Damage(const combat::HitOptions&) {
  return Absent();
}

std::expected<void, std::string> StandInCalls::KillEntity(const combat::KillOptions&) {
  return Absent();
}

std::expected<combat::TraceResult, std::string> StandInCalls::Trace(const combat::TraceOptions&) {
  return Absent();
}

std::expected<effects::SoundResponse, std::string> StandInCalls::EmitSound(
    const effects::EmitSoundRequest&) {
  return Absent();
}

std::expected<void, std::string> StandInCalls::AdjustSound(const effects::AdjustSoundRequest&) {
  return Absent();
}

std::expected<void, std::string> StandInCalls::StopSound(const effects::StopSoundRequest&) {
  return Absent();
}

std::expected<void, std::string> StandInCalls::StopSoundByName(
    const effects::StopSoundByNameRequest&) {
  return Absent();
}

}  // namespace modlock::wasm
