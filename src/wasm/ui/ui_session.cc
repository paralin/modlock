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

std::optional<bool> UiSession::Command(int32_t slot, std::string_view line) {
  // The command names a mod's build; instances of one build serve different
  // players, so the scope already kept it to the player's own instance. The
  // engine names the player who sent it.
  return reports::Dispatch(line, mod_.slug, [&](const auto& report) {
    const Result<> delivered =
        mod_.instance ? Deliver(slot, report) : std::unexpected("is not running");
    if (!delivered) {
      mod_.Log(mod_.name + " " + delivered.error());
    }
  });
}

template <typename Event, typename Handler>
Result<> UiSession::Send(const Result<Event>& event, Handler handler) {
  if (!event) {
    return std::unexpected(event.error());
  }
  static_cast<void>((mod_.events.*handler)(*event));
  return {};
}

Result<> UiSession::Deliver(int32_t slot, const reports::PressReport& report) {
  if (!trees_.IsButton(slot, report.node)) {
    return std::unexpected("shows no button " + std::string(report.node));
  }
  ui::UiPressEvent event;
  event.set_player(slot);
  event.set_node(report.node);
  static_cast<void>(mod_.events.UiPress(event));
  return {};
}

Result<> UiSession::Deliver(int32_t slot, const reports::ActionReport& report) {
  return Send(trees_.Action(slot, report, std::chrono::steady_clock::now()), &ModClient::UiPress);
}

Result<> UiSession::Deliver(int32_t slot, const reports::InputReport& report) {
  // A value that starts with "d:" is a frame of a document.
  if (report.value.starts_with("d:")) {
    if (auto document = trees_.Document(slot, report.node, report.value.substr(2),
                                        mod_.host.documents, UiDocuments::Clock::now())) {
      static_cast<void>(mod_.events.UiDocument(*document));
    }
    return {};
  }
  return Send(trees_.Input(slot, report.node, report.value), &ModClient::UiInput);
}

Result<> UiSession::Deliver(int32_t slot, const reports::WindowReport& report) {
  return Send(trees_.Window(slot, report), &ModClient::UiWindow);
}

Result<> UiSession::Deliver(int32_t slot, const reports::GameActionReport& report) {
  return Send(trees_.GameAction(slot, report), &ModClient::UiAction);
}

Result<> UiSession::Deliver(int32_t slot, const reports::OverlayReport& report) {
  return Send(trees_.Overlay(slot, report), &ModClient::UiOverlay);
}

Result<> UiSession::Deliver(int32_t slot, const reports::PlacementReport& report) {
  return Send(trees_.Placement(slot, report), &ModClient::UiPlacement);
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
