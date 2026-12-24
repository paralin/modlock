#include "wasm/runtime/restart_offer.h"

#include <algorithm>
#include <cctype>
#include <cstdint>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"

namespace modlock::wasm {

namespace {

// kWarnPeriod is how often the players hear of the restart, and kOfferWindow
// how long a slow event keeps it offered.
constexpr auto kWarnPeriod = std::chrono::minutes(1);
constexpr auto kOfferWindow = std::chrono::minutes(5);

}  // namespace

void RestartOffer::Listen() {
  if (command_.Active()) {
    return;
  }
  auto chats = mod_.engine->OnChat(
      [this](const gameinterop::NativeChatHook::Message& line) { Heard(line.text); });
  if (!chats) {
    mod_.Log("the restart command is unavailable: " + chats.error());
    return;
  }
  command_ = std::move(*chats);
}

void RestartOffer::Heard(std::string_view text) {
  if (text.empty() || !std::string_view("/.+-").contains(text.front())) {
    return;
  }
  text.remove_prefix(1);
  static_cast<void>(HearCommand(text));
}

bool RestartOffer::HearCommand(std::string_view text) {
  // Accept only the restart command, for this mod or for all.
  constexpr std::string_view kCommand = "restartmod";
  if (text.size() < kCommand.size() ||
      !std::ranges::equal(text.substr(0, kCommand.size()), kCommand,
                          [](unsigned char a, unsigned char b) { return std::tolower(a) == b; })) {
    return false;
  }
  text.remove_prefix(kCommand.size());
  const auto named = text.find_first_not_of(' ');
  if (!text.empty() && (text.front() != ' ' ||
                        (named != std::string_view::npos && text.substr(named) != mod_.name))) {
    return false;
  }

  // Take the request while a restart is offered.
  if (state_ == State::kStopped ||
      (state_ == State::kSlow && std::chrono::steady_clock::now() < slow_until_)) {
    state_ = State::kAsked;
    return true;
  }
  return false;
}

void RestartOffer::Slowed() {
  const auto now = std::chrono::steady_clock::now();
  if (state_ == State::kNone || state_ == State::kSlow) {
    state_ = State::kSlow;
    slow_until_ = now + kOfferWindow;
  }
  if (now - warned_at_ >= kWarnPeriod) {
    Warn("is running slowly. If it seems stuck, type /restartmod to restart it.");
  }
}

void RestartOffer::Stopped() {
  // A restart already asked for still runs on the next frame.
  if (Pending()) {
    return;
  }
  state_ = State::kStopped;
  mod_.Log("stays stopped until a player types /restartmod");
  Warn("stopped. Type /restartmod to start it again.");
}

void RestartOffer::Remind() {
  if (state_ == State::kStopped && std::chrono::steady_clock::now() - warned_at_ >= kWarnPeriod) {
    Warn("stopped. Type /restartmod to start it again.");
  }
}

void RestartOffer::Request(bool force, bool held) {
  if (force || !held) {
    state_ = State::kAsked;
  } else if (state_ != State::kAsked) {
    state_ = State::kHeld;
  }
  mod_.Log(state_ == State::kHeld ? "restarts once it releases its hold"
                                  : "restarts on the next frame");
}

void RestartOffer::Drop() {
  Withdraw();
  command_.Reset();
}

void RestartOffer::Warn(std::string_view what) {
  warned_at_ = std::chrono::steady_clock::now();
  const auto& title = mod_.build.manifest.name();
  const auto text = (title.empty() ? mod_.name : title) + " " + std::string(what);
  if (mod_.WithoutGame()) {
    mod_.Tell(&WasmHostObserver::Messaged,
              WasmMessage{.slot = EngineHost::kStandInSlot,
                          .kind = WasmMessage::Kind::kChat,
                          .text = text});
    return;
  }
  auto messages = mod_.host.game.services.messages();
  if (!messages) {
    return;
  }
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const auto player = gameinterop::ConnectionTracker::StateForSlot(slot);
    if (player.occupied && !player.is_bot) {
      static_cast<void>((*messages)->Chat(slot, text));
    }
  }
}

}  // namespace modlock::wasm
