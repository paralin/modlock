//go:build deps_only

#include "wasm/ui/ui_session.h"

#include <chrono>
#include <map>

namespace modlock::wasm {

namespace {

// ResetChange returns the change that clears a player's interface.
ui::Change ResetChange() {
  ui::Change reset;
  reset.set_reset(true);
  return reset;
}

}  // namespace

void UiSession::Attach() {
  const auto& data = mod_.build.data;
  locales_ = data.empty() ? LocaleCatalog()
                          : LocaleCatalog::Load(data.parent_path()).value_or(LocaleCatalog());
}

Result<> UiSession::Apply(const ui::UiRequest& request) {
  const auto slot = request.player();
  const auto previous = trees_.DocumentControl(slot);
  std::optional<ui::Change> stamped;
  MODLOCK_CHECK(trees_.Apply(slot, request.change(), &stamped, mod_.host.Language(slot)));
  if (previous != trees_.DocumentControl(slot)) {
    mod_.host.documents.Cancel(slot, previous);
  }
  Show(slot, stamped ? *stamped : request.change());
  return {};
}

std::string UiSession::Localize(const LocalizeRequest& request) const {
  std::map<std::string, std::string> variables;
  for (const auto& entry : request.variables()) {
    variables.emplace(entry.key(), entry.value());
  }
  return locales_.Resolve(request.player() >= 0 ? mod_.host.Language(request.player()) : "en",
                          request.key(), variables, request.fallback());
}

void UiSession::Relocalize(int32_t slot, std::string_view language) {
  if (const auto change = trees_.Relocalize(slot, language)) {
    Show(slot, *change);
  }
}

template <auto Read, auto Send>
Result<> UiSession::Deliver(int32_t slot, std::string_view line) {
  MODLOCK_TRY(event, (trees_.*Read)(slot, line));
  static_cast<void>((mod_.events.*Send)(*event));
  return {};
}

std::optional<bool> UiSession::Command(int32_t slot, std::string_view line) {
  // Each command's prefix, and what delivers the rest of its line. The engine
  // names the player who sent it.
  struct Handler {
    std::string_view command;
    Result<> (UiSession::*deliver)(int32_t slot, std::string_view line);
  };

  static constexpr Handler kHandlers[] = {
      {"modlockpress ", &UiSession::Press},
      {"modlockinput ", &UiSession::Input},
      {"modlockaction ", &UiSession::Action},
      {"modlockgame ", &UiSession::Deliver<&UiTrees::GameAction, &ModClient::UiAction>},
      {"modlockoverlay ", &UiSession::Deliver<&UiTrees::Overlay, &ModClient::UiOverlay>},
      {"modlockplacement ", &UiSession::Deliver<&UiTrees::Placement, &ModClient::UiPlacement>},
      {"modlockwindow ", &UiSession::Deliver<&UiTrees::Window, &ModClient::UiWindow>},
  };
  for (const auto& [command, deliver] : kHandlers) {
    if (!line.starts_with(command)) {
      continue;
    }

    // The command names a mod's build; instances of one build serve different
    // players, so the scope already kept it to the player's own instance.
    line.remove_prefix(command.size());
    const auto space = line.find(' ');
    if (space == std::string_view::npos || line.substr(0, space) != mod_.slug) {
      return false;
    }
    const auto delivered = mod_.instance ? (this->*deliver)(slot, line.substr(space + 1))
                                         : std::unexpected("is not running");
    if (!delivered) {
      mod_.Log(mod_.name + " " + delivered.error());
    }
    return true;
  }
  return std::nullopt;
}

Result<> UiSession::Press(int32_t slot, std::string_view node) {
  if (!trees_.IsButton(slot, node)) {
    return std::unexpected("shows no button " + std::string(node));
  }
  ui::UiPressEvent event;
  event.set_player(slot);
  event.set_node(std::string(node));
  static_cast<void>(mod_.events.UiPress(event));
  return {};
}

Result<> UiSession::Input(int32_t slot, std::string_view line) {
  // The line is the input's id, a space, and its value.
  const auto space = line.find(' ');
  const auto node = line.substr(0, space);
  const auto value = space == std::string_view::npos ? std::string_view() : line.substr(space + 1);

  // A value that starts with "d:" is a frame of a document.
  if (value.starts_with("d:")) {
    if (auto document = trees_.Document(slot, node, value.substr(2), mod_.host.documents,
                                        UiDocuments::Clock::now())) {
      static_cast<void>(mod_.events.UiDocument(*document));
    }
    return {};
  }
  MODLOCK_TRY(event, trees_.Input(slot, node, value));
  static_cast<void>(mod_.events.UiInput(*event));
  return {};
}

Result<> UiSession::Action(int32_t slot, std::string_view line) {
  MODLOCK_TRY(event, trees_.Action(slot, line, std::chrono::steady_clock::now()));
  static_cast<void>(mod_.events.UiPress(*event));
  return {};
}

void UiSession::Expire() {
  if (!mod_.instance) {
    return;
  }
  for (const auto& expired :
       trees_.ExpireDocuments(mod_.host.documents, UiDocuments::Clock::now())) {
    static_cast<void>(mod_.events.UiDocument(expired));
  }
}

void UiSession::Drop(int32_t slot) {
  mod_.host.documents.Cancel(slot, trees_.DocumentControl(slot));
  if (trees_.Drop(slot)) {
    Show(slot, ResetChange());
  }
}

void UiSession::Clear() {
  // Return outstanding documents before the forms and their ids disappear.
  for (const auto& [slot, control] : trees_.DocumentControls()) {
    mod_.host.documents.Cancel(slot, control);
  }
  for (const auto slot : trees_.Clear()) {
    Show(slot, ResetChange());
  }
}

}  // namespace modlock::wasm
