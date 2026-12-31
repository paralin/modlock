#include <algorithm>
#include <chrono>
#include <cstdint>
#include <expected>
#include <iterator>
#include <optional>
#include <string>
#include <string_view>

#include "wasm/core/lowercase.h"
#include "wasm/plugin/wasm_plugin.h"
#include "wasm/ui/client_text.h"

// The interface a mod shows its players, and the console commands their games
// send back from it.
namespace modlock::wasm {

namespace {

// UiCommand is a console command that a player's game sends from a mod's
// interface: name, the mod's build, and a report that deliver hands the mod.
// The engine names the player who sent it, so it reaches the mod from any
// player's game.
struct UiCommand {
  std::string_view name;
  std::expected<void, std::string> (WasmPlugin::*deliver)(int32_t slot, std::string_view report);
};

// kUiCommands lists them:
//
//   modlockpress <mod> <node>                    a press of a button
//   modlockinput <mod> <node> <value>            a change of an input
//   modlockaction <mod> <node> <action> [data]   a press a layout's script sent
//   modlockgame <mod> <action> <phase>           a phase of a game action
//   modlockoverlay <mod> <overlay>               the stock overlay that holds
//                                                the player's input
//   modlockplacement <mod> <report>              where the game placed the
//                                                interface
//   modlockwindow <mod> <node> <first> <count>   the rows of a list near its
//                                                visible box
//
// The mod's root chooses whether it hears of game actions, overlays and
// placement. UiTrees reads each report.
constexpr UiCommand kUiCommands[] = {
    {"modlockpress", &WasmPlugin::Press},     {"modlockinput", &WasmPlugin::Input},
    {"modlockaction", &WasmPlugin::Action},   {"modlockgame", &WasmPlugin::GameAction},
    {"modlockoverlay", &WasmPlugin::Overlay}, {"modlockplacement", &WasmPlugin::Placement},
    {"modlockwindow", &WasmPlugin::Window},
};

// kLanguageCommand starts the console command a player's game sends when
// reporting its normalized BCP-47 language tag: "modlocklang <tag>".
constexpr std::string_view kLanguageCommand = "modlocklang ";

// kDocumentPrefix starts the value of an input that carries part of a
// document.
constexpr std::string_view kDocumentPrefix = "d:";

}  // namespace

bool WasmPlugin::Command(int32_t slot, std::string_view raw_line) {
  // A command's name does not depend on case, so "/RESTART" is "/restart".
  // Only the name changes: its arguments keep the case the player typed.
  std::string lowered(raw_line);
  const auto name_end = std::min(lowered.find(' '), lowered.size());
  std::transform(lowered.begin(), lowered.begin() + name_end, lowered.begin(), LowerChar);
  const std::string_view line = lowered;

  // A player the mod does not serve neither presses its buttons nor reaches
  // its commands.
  if (!scope_.Serves(slot)) {
    return false;
  }

  // A report from an interface names its mod's build; the other mods leave it
  // alone and never see it. Instances of one build serve different players, so
  // the scope above already kept it to the player's own instance.
  const auto [name, rest, spaced] = Cut(line, ' ');
  const auto command = std::ranges::find(kUiCommands, name, &UiCommand::name);
  if (spaced && command != std::end(kUiCommands)) {
    const auto [build, report, reported] = Cut(rest, ' ');
    if (!reported || build != slug_) {
      return false;
    }
    if (auto refused = (this->*command->deliver)(slot, report); !refused) {
      Log(refused.error());
    }
    return true;
  }
  if (line.starts_with(kLanguageCommand)) {
    SpeakLanguage(slot, NormalizeLocale(line.substr(kLanguageCommand.size())));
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

void WasmPlugin::SpeakLanguage(int32_t slot, const std::string& language) {
  // The language applies to the player across every running mod.
  if (language.empty() || host_.Language(slot) == language) {
    return;
  }
  host_.languages[slot] = language;
  ++host_.languages_revision;
  for (const auto& [name, plugin] : host_.plugins) {
    if (plugin) {
      plugin->OnPlayerLanguageChanged(slot, language);
    }
  }
}

template <typename Read, typename Event>
std::expected<void, std::string> WasmPlugin::Report(
    Read read, std::expected<void, std::string> (wasm::ModClient::*send)(const Event&)) {
  if (!instance_) {
    return std::unexpected(name_ + " is not running");
  }
  const auto event = read();
  if (!event) {
    return std::unexpected(name_ + " " + event.error());
  }
  static_cast<void>((mod_.*send)(*event));
  return {};
}

std::expected<void, std::string> WasmPlugin::Press(int32_t slot, std::string_view node) {
  return Report(
      [&]() -> std::expected<wasm::ui::UiPressEvent, std::string> {
        if (!ui_.IsButton(slot, node)) {
          return std::unexpected("shows no button " + std::string(node));
        }
        wasm::ui::UiPressEvent event;
        event.set_player(slot);
        event.set_node(std::string(node));
        return event;
      },
      &wasm::ModClient::UiPress);
}

std::expected<void, std::string> WasmPlugin::Input(int32_t slot, std::string_view line) {
  // A document arrives in parts, whose end alone makes an event.
  const auto [node, value, _] = Cut(line, ' ');
  if (instance_ && value.starts_with(kDocumentPrefix)) {
    if (auto document = ui_.Document(slot, node, value.substr(kDocumentPrefix.size()),
                                     host_.documents, wasm::UiDocuments::Clock::now())) {
      static_cast<void>(mod_.UiDocument(*document));
    }
    return {};
  }
  return Report([&] { return ui_.Input(slot, node, value); }, &wasm::ModClient::UiInput);
}

std::expected<void, std::string> WasmPlugin::Action(int32_t slot, std::string_view line) {
  return Report([&] { return ui_.Action(slot, line, std::chrono::steady_clock::now()); },
                &wasm::ModClient::UiPress);
}

std::expected<void, std::string> WasmPlugin::GameAction(int32_t slot, std::string_view line) {
  return Report([&] { return ui_.GameAction(slot, line); }, &wasm::ModClient::UiAction);
}

std::expected<void, std::string> WasmPlugin::Overlay(int32_t slot, std::string_view line) {
  return Report([&] { return ui_.Overlay(slot, line); }, &wasm::ModClient::UiOverlay);
}

std::expected<void, std::string> WasmPlugin::Placement(int32_t slot, std::string_view line) {
  return Report([&] { return ui_.Placement(slot, line); }, &wasm::ModClient::UiPlacement);
}

std::expected<void, std::string> WasmPlugin::Window(int32_t slot, std::string_view line) {
  return Report([&] { return ui_.Window(slot, line); }, &wasm::ModClient::UiWindow);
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
  const auto& base = stamped ? *stamped : request.change();
  bool needs_bounds = false;
  for (const auto& node : base.set()) {
    if (node.id().empty() && node.minimap_markers_size() > 0 && !node.has_minimap_bounds()) {
      needs_bounds = true;
      break;
    }
  }
  if (needs_bounds) {
    if (const auto bounds = game_.MinimapBounds()) {
      if (!stamped) {
        stamped = request.change();
      }
      for (auto& node : *stamped->mutable_set()) {
        if (node.id().empty() && node.minimap_markers_size() > 0 && !node.has_minimap_bounds()) {
          auto* out = node.mutable_minimap_bounds();
          out->set_min_x(bounds->min_x);
          out->set_min_y(bounds->min_y);
          out->set_max_x(bounds->max_x);
          out->set_max_y(bounds->max_y);
        }
      }
    }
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
