//go:build deps_only

#include <algorithm>
#include <cctype>
#include <chrono>
#include <cstdint>
#include <format>
#include <functional>
#include <optional>
#include <string>
#include <string_view>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "wasm/wasm_plugin.h"

// How players restart a mod that stopped or runs slowly.
namespace modlock::wasm {

namespace {

// kRestartCommand is the chat command that restarts a stopped or slow mod,
// alone for every such mod or followed by one mod's name. kWarnPeriod is how
// often the players hear of it, and kOfferWindow how long a slow event keeps
// the restart offered.
constexpr std::string_view kRestartCommand = "restartmod";
constexpr auto kWarnPeriod = std::chrono::minutes(1);
constexpr auto kOfferWindow = std::chrono::minutes(5);

}  // namespace

void WasmPlugin::ListenForRestart() {
  // Hear "/restartmod" or "/restartmod <mod>", with the prefixes the mod's
  // own commands take.
  if (restart_command_.Active()) {
    return;
  }
  auto chats = engine_->OnChat([this](const gameinterop::NativeChatHook::Message& line) {
    // Read this chat line without retaining the engine callback storage.
    const std::string_view text = line.text;
    if (text.empty() || !std::string_view("/.+-").contains(text.front())) {
      return;
    }
    HearRestart(text.substr(1));
  });
  if (!chats) {
    Log("the restart command is unavailable: " + chats.error());
    return;
  }
  restart_command_ = std::move(*chats);
}

bool WasmPlugin::HearRestart(std::string_view line) {
  // Match the command's name in any case, alone or before a mod's name.
  if (line.size() < kRestartCommand.size() ||
      !std::ranges::equal(line.substr(0, kRestartCommand.size()), kRestartCommand,
                          [](unsigned char a, unsigned char b) { return std::tolower(a) == b; })) {
    return false;
  }
  line.remove_prefix(kRestartCommand.size());
  if (!line.empty() && line.front() != ' ') {
    return false;
  }
  const auto named = line.find_first_not_of(' ');
  return (named == std::string_view::npos || line.substr(named) == name_) && AskRestart();
}

bool WasmPlugin::AskRestart() {
  // Take the request while a restart is offered.
  const auto* slow = std::get_if<SlowOffer>(&offer_);
  const bool offered = std::holds_alternative<StoppedOffer>(offer_) ||
                       std::holds_alternative<RestartAsked>(offer_) ||
                       (slow && std::chrono::steady_clock::now() < slow->until);
  if (offered) {
    offer_ = RestartAsked{};
  }
  return offered;
}

void WasmPlugin::RequestRestart(bool force) {
  // A hold delays the restart unless forced, and force stops a pending one
  // waiting.
  if (force || !held_) {
    offer_ = RestartAsked{};
  } else if (!std::holds_alternative<RestartAsked>(offer_)) {
    offer_ = RestartHeld{};
  }
  Log(std::holds_alternative<RestartHeld>(offer_) ? "restarts once it releases its hold"
                                                  : "restarts on the next frame");
}

void WasmPlugin::Withdraw() {
  offer_ = std::monostate{};
}

void WasmPlugin::Slowed(std::string_view report) {
  // A slow event holds the server's tick, so the players hear of it at once
  // and may restart a mod that stays stuck.
  Log(std::string("slow: ") + std::string(report));
  host_.Notify([&](WasmHostObserver& observer) { observer.Slowed(name_, report); });
  const auto now = std::chrono::steady_clock::now();
  if (std::holds_alternative<std::monostate>(offer_) || std::holds_alternative<SlowOffer>(offer_)) {
    offer_ = SlowOffer{now + kOfferWindow};
  }
  if (now - warned_at_ >= kWarnPeriod) {
    Warn(std::format("is running slowly. If it seems stuck, type /{} to restart it.",
                     kRestartCommand));
  }
}

void WasmPlugin::Stopped() {
  // A restart runs the mod's start on the engine thread, which a mod that
  // keeps failing would hold, so the players choose when it happens. A
  // restart already asked for still runs on the next frame.
  if (Restarting()) {
    return;
  }
  offer_ = StoppedOffer{};
  Log(std::format("stays stopped until a player types /{}", kRestartCommand));
  Warn(std::format("stopped. Type /{} to start it again.", kRestartCommand));
}

void WasmPlugin::Warn(std::string_view what) {
  // Address each player, since the game's chat goes to one slot at a time.
  warned_at_ = std::chrono::steady_clock::now();
  std::function<void(int32_t, const std::string&)> say;
  if (WithoutGame()) {
    say = [this](int32_t slot, const std::string& text) {
      Show({.slot = slot, .text = text});
    };
  } else if (auto messages = host_.game.Messages()) {
    say = [messages = *messages](int32_t slot, const std::string& text) {
      static_cast<void>(messages->Chat(slot, text));
    };
  } else {
    return;
  }
  const auto& title = manifest_.name().empty() ? name_ : manifest_.name();
  const auto text = std::format("{} {}", title, what);
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    const auto player = gameinterop::ConnectionTracker::StateForSlot(slot);
    if (player.occupied && !player.is_bot) {
      say(slot, text);
    }
  }
}

void WasmPlugin::FollowOffer() {
  if (std::holds_alternative<RestartAsked>(offer_) ||
      (std::holds_alternative<RestartHeld>(offer_) && !held_)) {
    Restart();
  } else if (std::holds_alternative<StoppedOffer>(offer_) &&
             std::chrono::steady_clock::now() - warned_at_ >= kWarnPeriod) {
    Warn(std::format("stopped. Type /{} to start it again.", kRestartCommand));
  }
}

void WasmPlugin::Restart() {
  // A successor already on its way is the restart.
  Withdraw();
  if (successor_) {
    return;
  }

  // A build that waits for a forced-out hold starts in its place, so the mod
  // starts once and runs its newest build.
  if (waiting_) {
    auto build = std::move(*waiting_);
    waiting_.reset();
    auto instance = Instantiate(build.module);
    if (instance) {
      if (auto started = Succeed(std::move(*instance), std::move(build)); !started) {
        Log("did not restart: " + started.error());
      }
      return;
    }
    Log("the waiting build did not load: " + instance.error());
  }

  // A build that no longer instantiates stays stopped, still offered, and
  // clears what a running instance placed and shows, as a reload does.
  auto instance = Instantiate(module_);
  if (!instance) {
    if (instance_) {
      Halt();
    }
    Failed("did not restart: " + instance.error());
    Stopped();
    return;
  }

  // Start it in the running world; Send stops it again if it fails.
  if (auto started = Succeed(std::move(*instance), std::nullopt); !started) {
    Log("did not restart: " + started.error());
  }
}

}  // namespace modlock::wasm
