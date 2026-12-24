//go:build deps_only

#include <algorithm>
#include <cctype>
#include <chrono>
#include <cstdint>
#include <expected>
#include <optional>
#include <string>
#include <string_view>
#include <utility>

#include "wasm/wasm_plugin.h"

// The interface a mod shows its players, and the console commands their games
// send back from it.
namespace modlock::wasm {

namespace {

// kPressCommand starts the console command a player's game sends when they
// press a mod's button: "modlockpress <mod> <node>". The engine names the
// player who sent it, so a press reaches the mod from any player's game.
constexpr std::string_view kPressCommand = "modlockpress ";

// kInputCommand starts the console command a player's game sends when they
// change an input in a mod's interface: "modlockinput <mod> <node> <value>",
// with the value as UiTrees::Input reads it.
constexpr std::string_view kInputCommand = "modlockinput ";

// kActionCommand starts the console command a mod's layout script sends to
// press back to its mod: "modlockaction <mod> <node> <action> [payload]",
// with the rest as UiTrees::Action reads it.
constexpr std::string_view kActionCommand = "modlockaction ";

// kGameActionCommand starts the console command a player's game sends at
// each phase of a game action the mod's root follows: "modlockgame <mod>
// <action> <phase>", as UiTrees::GameAction reads it.
constexpr std::string_view kGameActionCommand = "modlockgame ";

// kOverlayCommand starts the console command a player's game sends when a
// different stock overlay holds the player's input: "modlockoverlay <mod>
// <overlay>", as UiTrees::Overlay reads it.
constexpr std::string_view kOverlayCommand = "modlockoverlay ";

// kPlacementCommand starts the console command a player's game sends when the
// placement a mod's root follows changes: "modlockplacement <mod> <report>", as
// UiTrees::Placement reads the report.
constexpr std::string_view kPlacementCommand = "modlockplacement ";

// kWindowCommand starts the console command a player's game sends when the
// run of a list's rows near its visible box changes: "modlockwindow <mod>
// <node> <first> <count>", as UiTrees::Window reads the rest.
constexpr std::string_view kWindowCommand = "modlockwindow ";

// kLanguageCommand starts the console command a player's game sends when
// reporting its normalized BCP-47 language tag: "modlocklang <tag>".
constexpr std::string_view kLanguageCommand = "modlocklang ";

}  // namespace

bool WasmPlugin::Command(int32_t slot, std::string_view raw_line) {
  // A command's name does not depend on case, so "/RESTART" is "/restart".
  // Only the name changes: its arguments keep the case the player typed.
  std::string lowered(raw_line);
  const auto name_end = std::min(lowered.find(' '), lowered.size());
  std::transform(lowered.begin(), lowered.begin() + name_end, lowered.begin(),
                 [](unsigned char c) { return static_cast<char>(std::tolower(c)); });
  const std::string_view line = lowered;

  // A player the mod does not serve neither presses its buttons nor reaches
  // its commands.
  if (!scope_.Serves(slot)) {
    return false;
  }

  // A press names its mod's build; the other mods leave it alone and never
  // see it. Instances of one build serve different players, so the scope
  // above already kept the press to the player's own instance.
  if (line.starts_with(kPressCommand)) {
    // A press names this mod, then its command.
    const auto pressed = line.substr(kPressCommand.size());
    const auto space = pressed.find(' ');
    if (space == std::string_view::npos || pressed.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = Press(slot, pressed.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }
  if (line.starts_with(kInputCommand)) {
    // A change names this mod, then its input and the value.
    const auto changed = line.substr(kInputCommand.size());
    const auto space = changed.find(' ');
    if (space == std::string_view::npos || changed.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = Input(slot, changed.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }

  if (line.starts_with(kActionCommand)) {
    // A layout's press names this mod, then its layout, action and payload.
    const auto sent = line.substr(kActionCommand.size());
    const auto space = sent.find(' ');
    if (space == std::string_view::npos || sent.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = Action(slot, sent.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }

  if (line.starts_with(kGameActionCommand)) {
    // A game action names this mod, then the action and its phase.
    const auto sent = line.substr(kGameActionCommand.size());
    const auto space = sent.find(' ');
    if (space == std::string_view::npos || sent.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = GameAction(slot, sent.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }

  if (line.starts_with(kOverlayCommand)) {
    // An overlay report names this mod, then the overlay.
    const auto sent = line.substr(kOverlayCommand.size());
    const auto space = sent.find(' ');
    if (space == std::string_view::npos || sent.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = Overlay(slot, sent.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }

  if (line.starts_with(kPlacementCommand)) {
    // A placement report names this mod, then what changed.
    const auto sent = line.substr(kPlacementCommand.size());
    const auto space = sent.find(' ');
    if (space == std::string_view::npos || sent.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = Placement(slot, sent.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }

  if (line.starts_with(kWindowCommand)) {
    // A window names this mod, then the list and its rows.
    const auto sent = line.substr(kWindowCommand.size());
    const auto space = sent.find(' ');
    if (space == std::string_view::npos || sent.substr(0, space) != slug_) {
      return false;
    }
    if (auto refused = Window(slot, sent.substr(space + 1)); !refused) {
      Log(refused.error());
    }
    return true;
  }

  if (line.starts_with(kLanguageCommand)) {
    // A language report applies to the player across every running mod.
    const auto tag = NormalizeLocale(line.substr(kLanguageCommand.size()));
    if (!tag.empty() && host_.Language(slot) != tag) {
      host_.languages[slot] = tag;
      ++host_.languages_revision;
      for (const auto& [name, plugin] : host_.plugins) {
        if (plugin) {
          plugin->OnPlayerLanguageChanged(slot, tag);
        }
      }
    }
    return true;
  }

  // Then the free for all, then the mod, may claim the command.
  if (game_.FreeForAllCommand(line)) {
    return true;
  }
  wasm::CommandEvent event;
  event.set_player(slot);
  event.set_line(std::string(line));
  auto result = mod_.Command(event);
  return result && result->claimed();
}

std::expected<void, std::string> WasmPlugin::Press(int32_t slot, std::string_view node) {
  // Refuse a press the running mod does not show.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  if (!ui_.IsButton(slot, node)) {
    return std::unexpected(name_ + " shows no button " + std::string(node));
  }

  // Deliver the press to the mod.
  wasm::ui::UiPressEvent event;
  event.set_player(slot);
  event.set_node(std::string(node));
  static_cast<void>(mod_.UiPress(event));
  return {};
}

std::expected<void, std::string> WasmPlugin::Input(int32_t slot, std::string_view line) {
  // Refuse a change the running mod's input cannot hold.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  const auto space = line.find(' ');
  const auto node = line.substr(0, space);
  const auto value = space == std::string_view::npos ? std::string_view() : line.substr(space + 1);
  if (value.starts_with("d:")) {
    if (auto document = ui_.Document(slot, node, value.substr(2), host_.documents,
                                     wasm::UiDocuments::Clock::now())) {
      static_cast<void>(mod_.UiDocument(*document));
    }
    return {};
  }
  auto event = ui_.Input(slot, node, value);
  if (!event) {
    return std::unexpected(name_ + " " + event.error());
  }

  // Deliver the change to the mod.
  static_cast<void>(mod_.UiInput(*event));
  return {};
}

std::expected<void, std::string> WasmPlugin::Action(int32_t slot, std::string_view line) {
  // Refuse a press the running mod's layout did not send.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  auto event = ui_.Action(slot, line, std::chrono::steady_clock::now());
  if (!event) {
    return std::unexpected(name_ + " " + event.error());
  }

  // Deliver the press to the mod.
  static_cast<void>(mod_.UiPress(*event));
  return {};
}

std::expected<void, std::string> WasmPlugin::GameAction(int32_t slot, std::string_view line) {
  // Refuse an action the running mod's root does not follow.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  auto event = ui_.GameAction(slot, line);
  if (!event) {
    return std::unexpected(name_ + " " + event.error());
  }
  static_cast<void>(mod_.UiAction(*event));
  return {};
}

std::expected<void, std::string> WasmPlugin::Overlay(int32_t slot, std::string_view line) {
  // Refuse an overlay the running mod's root does not follow.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  auto event = ui_.Overlay(slot, line);
  if (!event) {
    return std::unexpected(name_ + " " + event.error());
  }
  static_cast<void>(mod_.UiOverlay(*event));
  return {};
}

std::expected<void, std::string> WasmPlugin::Placement(int32_t slot, std::string_view line) {
  // Refuse a placement the running mod's root does not follow.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  auto event = ui_.Placement(slot, line);
  if (!event) {
    return std::unexpected(name_ + " " + event.error());
  }
  static_cast<void>(mod_.UiPlacement(*event));
  return {};
}

std::expected<void, std::string> WasmPlugin::Window(int32_t slot, std::string_view line) {
  // Pass on a window only for a list the player's tree shows; the mod keeps
  // the rows and answers by drawing the window.
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  auto window = ui_.Window(slot, line);
  if (!window) {
    return std::unexpected(name_ + " " + window.error());
  }
  static_cast<void>(mod_.UiWindow(*window));
  return {};
}

std::expected<void, std::string> WasmPlugin::ApplyUi(const wasm::ui::UiRequest& request) {
  const auto slot = request.player();
  const auto previous = ui_.DocumentControl(slot);
  std::optional<ui::Change> stamped;
  if (auto applied = ui_.Apply(slot, request.change(), &stamped, host_.Language(slot)); !applied) {
    return applied;
  }
  if (previous != ui_.DocumentControl(slot)) {
    host_.documents.Cancel(slot, previous);
  }
  ShowUi(slot, stamped ? *stamped : request.change());
  return {};
}

void WasmPlugin::OnPlayerLanguageChanged(int32_t slot, std::string_view language) {
  if (auto diff = ui_.Relocalize(slot, language); diff.has_value()) {
    ShowUi(slot, *diff);
  }
  if (!instance_ || !WorldOpen()) {
    return;
  }
  wasm::players::PlayerLanguageChangedEvent event;
  event.set_player(slot);
  event.set_language(std::string(language));
  static_cast<void>(mod_.PlayerLanguageChanged(event));
}

void WasmPlugin::DropUi(int32_t slot) {
  // Forget the player's interface, and reset what observers drew of it.
  host_.documents.Cancel(slot, ui_.DocumentControl(slot));
  if (!ui_.Drop(slot)) {
    return;
  }
  ui::Change reset;
  reset.set_reset(true);
  ShowUi(slot, reset);
}

void WasmPlugin::ShowUi(int32_t slot, const ui::Change& change) {
  host_.Notify([&](WasmHostObserver& observer) { observer.Ui(name_, slot, change); });
}

}  // namespace modlock::wasm
