//go:build deps_only

// The parts of UiTrees that read what a player's game sends back about the
// interface it shows: presses, input values, placements and list windows.

#include <algorithm>
#include <cmath>
#include <format>
#include <optional>
#include <ranges>
#include <set>
#include <span>
#include <string>
#include <utility>
#include <vector>

#include "wasm/ui/client_text.h"
#include "wasm/ui/ui.h"
#include "wasm/ui/ui_check.h"

namespace modlock::wasm {
namespace {

// kMaxInput bounds the text a player sends an entry, in bytes, so its console
// line stays short of the engine's limit.
constexpr size_t kMaxInput = 240;

// kWheelPrefix, kRowPrefix and kRangePrefix start the input values that name
// their own kind.
constexpr std::string_view kWheelPrefix = "wheel:";
constexpr std::string_view kRowPrefix = "row:";
constexpr std::string_view kRangePrefix = "range:";

// kBoxWords is the words of a box: its x, y, width and height. A placement
// starts with kFrameWords, the screen's width and height and the HUD's box, and
// goes on with kMeasuredWords for each measured node, its name and its box.
constexpr size_t kBoxWords = 4;
constexpr size_t kFrameWords = 2 + kBoxWords;
constexpr size_t kMeasuredWords = 1 + kBoxWords;

// IsAbilityBarNode reports whether node is the reserved press of a click on
// the game's ability bar: "ability:" and a slot from 0 to 3.
bool IsAbilityBarNode(std::string_view node) {
  constexpr std::string_view kPrefix = "ability:";
  return node.size() == kPrefix.size() + 1 && node.starts_with(kPrefix) && node.back() >= '0' &&
         node.back() <= '3';
}

// Fit clamps value to [min, max], snapped to the nearest step from min when
// step is positive.
float Fit(float value, float min, float max, float step) {
  if (step > 0) {
    value = min + std::round((value - min) / step) * step;
  }
  return std::clamp(value, min, max);
}

// ReadUnits reads a distance in layout units, bounded either way.
std::optional<int32_t> ReadUnits(std::string_view word) {
  const auto units = ReadNumber<int32_t>(word);
  if (!units || *units < -UiTrees::kMaxPlacement || *units > UiTrees::kMaxPlacement) {
    return std::nullopt;
  }
  return units;
}

// ReadSize reads a width and a height from two words into box, and reports
// whether it could.
bool ReadSize(std::span<const std::string_view> words, ui::Bounds& box) {
  const auto width = ReadUnits(words[0]);
  const auto height = ReadUnits(words[1]);
  if (!width || !height || *width < 0 || *height < 0) {
    return false;
  }
  box.set_width(*width);
  box.set_height(*height);
  return true;
}

// ReadBox reads a box from kBoxWords words, and reports whether it could.
bool ReadBox(std::span<const std::string_view> words, ui::Bounds& box) {
  const auto x = ReadUnits(words[0]);
  const auto y = ReadUnits(words[1]);
  if (!x || !y || !ReadSize(words.subspan(2), box)) {
    return false;
  }
  box.set_x(*x);
  box.set_y(*y);
  return true;
}

}  // namespace

std::expected<ui::UiWindowEvent, std::string> UiTrees::Window(int32_t slot,
                                                              std::string_view line) const {
  // Read the list's id, two decimal numbers and the focused key, if any.
  const auto named = Cut(line, ' ');
  const auto started = Cut(named.after, ' ');
  if (!started.found) {
    return std::unexpected("a window is a list, its first row and its count");
  }
  const auto counted = Cut(started.after, ' ');
  const auto first = ReadNumber<uint64_t>(started.before);
  const auto count = ReadNumber<uint64_t>(counted.before);
  if (!first || !count || *first > kMaxRows || *count > kMaxWindow) {
    return std::unexpected("a window starts within the list and holds at most 256 rows");
  }
  std::string focus;
  if (counted.found) {
    const auto decoded = DecodeBase64Url(counted.after);
    if (!decoded || decoded->empty() || decoded->size() > kMaxId) {
      return std::unexpected("a window's focus is a row key of 1 to 64 bytes");
    }
    focus = *decoded;
  }

  // The list must be one the player's tree shows.
  if (!trees_.contains(slot)) {
    return std::unexpected("the player has no interface");
  }
  const auto* shown = Find(slot, named.before);
  if (!shown || shown->kind != ui::KIND_LIST) {
    return std::unexpected("node " + std::string(named.before) + " is not a list");
  }
  ui::UiWindowEvent window;
  window.set_player(slot);
  window.set_node(named.before);
  window.set_first(static_cast<uint32_t>(*first));
  window.set_count(static_cast<uint32_t>(*count));
  window.set_focus(std::move(focus));
  return window;
}

std::optional<ui::UiDocumentEvent> UiTrees::Document(int32_t slot, std::string_view node,
                                                     std::string_view frame, UiDocuments& documents,
                                                     UiDocuments::Clock::time_point now) {
  // Only the slot's current form takes frames.
  const auto control = DocumentControl(slot);
  if (!control) {
    return std::nullopt;
  }
  auto& tree = trees_.find(slot)->second;
  const auto found = tree.find(node);
  if (found == tree.end() || found->second.document_control != control) {
    return std::nullopt;
  }
  auto result = documents.Take(slot, control, found->second.last_submission, frame, now);
  if (!result) {
    return std::nullopt;
  }

  // The frame ended the submission: report its text or its failure.
  ui::UiDocumentEvent event;
  event.set_player(slot);
  event.set_node(node);
  if (*result) {
    event.mutable_delivered()->set_text(std::move(**result));
  } else {
    event.mutable_failed()->set_reason(result->error());
  }
  return event;
}

std::vector<ui::UiDocumentEvent> UiTrees::ExpireDocuments(UiDocuments& documents,
                                                          UiDocuments::Clock::time_point now) {
  // Name each expired submission by the form that holds its control.
  std::vector<ui::UiDocumentEvent> events;
  for (const auto slot : documents.Expire(now, document_controls_)) {
    auto& event = events.emplace_back();
    event.set_player(slot);
    event.mutable_failed()->set_reason(ui::DOCUMENT_FAILURE_EXPIRED);
    const auto control = document_controls_.at(slot);
    for (const auto& [id, shown] : trees_.at(slot)) {
      if (shown.document_control == control) {
        event.set_node(id);
        break;
      }
    }
  }
  return events;
}

bool UiTrees::IsButton(int32_t slot, std::string_view node) const {
  // A press on the game's ability bar counts while the root asks for them.
  if (IsAbilityBarNode(node)) {
    const auto* root = Find(slot, kRoot);
    return root && root->ability_bar;
  }
  const auto* shown = Find(slot, node);
  return shown && shown->kind == ui::KIND_BUTTON;
}

std::expected<ui::UiActionEvent, std::string> UiTrees::GameAction(int32_t slot,
                                                                  std::string_view line) const {
  // Read the action and the phase, each a small decimal number.
  const auto parts = Cut(line, ' ');
  if (!parts.found) {
    return std::unexpected("sent a game action without a phase");
  }
  const auto action = ReadNumber<int>(parts.before);
  const auto phase = ReadNumber<int>(parts.after);

  // A game action is pressed, released or cancelled; only a range moves.
  if (!action || !phase || !ui::ActionPhase_IsValid(*phase) || *phase == ui::ACTION_PHASE_UNKNOWN ||
      *phase == ui::ACTION_PHASE_MOVED) {
    return std::unexpected("sent a game action it cannot read");
  }

  // Refuse an action the player's root does not follow.
  const auto* root = Find(slot, kRoot);
  if (!root || !std::ranges::contains(root->game_actions, *action)) {
    return std::unexpected("follows no game action " + std::to_string(*action));
  }
  ui::UiActionEvent event;
  event.set_player(slot);
  event.set_action(static_cast<ui::GameAction>(*action));
  event.set_phase(static_cast<ui::ActionPhase>(*phase));
  return event;
}

std::expected<ui::UiOverlayEvent, std::string> UiTrees::Overlay(int32_t slot,
                                                                std::string_view line) const {
  // Read the overlay, a small decimal number.
  const auto overlay = ReadNumber<int>(line);
  if (!overlay || !ui::Overlay_IsValid(*overlay)) {
    return std::unexpected("sent an overlay it cannot read");
  }

  // Refuse an overlay for a root that does not follow them.
  const auto* root = Find(slot, kRoot);
  if (!root || !root->follows_overlay) {
    return std::unexpected("follows no overlay");
  }
  ui::UiOverlayEvent event;
  event.set_player(slot);
  event.set_overlay(static_cast<ui::Overlay>(*overlay));
  return event;
}

std::expected<ui::UiPlacementEvent, std::string> UiTrees::Placement(int32_t slot,
                                                                    std::string_view line) {
  // Refuse a placement for a root that does not follow it.
  const auto* root = Find(slot, kRoot);
  if (!root || !root->follows_placement) {
    return std::unexpected("follows no placement");
  }

  // Split the line into words, then read the screen's size and the HUD's box.
  std::vector<std::string_view> split;
  for (const auto word : std::views::split(line, ' ')) {
    split.emplace_back(word.begin(), word.end());
  }
  const std::span<const std::string_view> words(split);
  ui::UiPlacementEvent event;
  event.set_player(slot);
  if (words.size() < kFrameWords || (words.size() - kFrameWords) % kMeasuredWords != 0 ||
      !ReadSize(words, *event.mutable_screen()) ||
      !ReadBox(words.subspan(kFrameWords - kBoxWords), *event.mutable_hud())) {
    return std::unexpected("sent a placement it cannot read");
  }

  // Read each measured node's box, keeping only the names the tree measures:
  // the renderer may report a name from the tree it drew a frame ago.
  std::set<std::string_view> names;
  for (const auto& [id, node] : trees_.at(slot)) {
    if (!node.measure.empty()) {
      names.insert(node.measure);
    }
  }
  auto& layout = placements_[slot];
  for (size_t at = kFrameWords; at < words.size(); at += kMeasuredWords) {
    ui::Bounds box;
    if (!ReadBox(words.subspan(at + 1), box)) {
      return std::unexpected("sent a placement it cannot read");
    }
    if (names.contains(words[at])) {
      layout.measured[std::string(words[at])] = box;
    }
  }

  // The event holds the whole placement: the newest screen and HUD, and each
  // box the renderer reported for a name the tree still measures.
  std::erase_if(layout.measured, [&](const auto& each) { return !names.contains(each.first); });
  for (const auto& [name, box] : layout.measured) {
    auto* each = event.add_measured();
    each->set_name(name);
    *each->mutable_bounds() = box;
  }
  return event;
}

std::expected<ui::UiInputEvent, std::string> UiTrees::Input(int32_t slot, std::string_view node,
                                                            std::string_view value) const {
  // Find the input the player sees, which must take changes.
  const auto name = std::string(node);
  const auto* shown = Find(slot, node);
  if (shown && shown->kind == ui::KIND_LIST) {
    return ChooseRow(slot, name, *shown, value);
  }
  if (!shown || shown->input == ui::Node::INPUT_NOT_SET) {
    return std::unexpected("shows no input " + name);
  }
  if (shown->disabled) {
    return std::unexpected("input " + name + " is disabled");
  }

  // Read the value in the kind its control holds.
  ui::UiInputEvent event;
  event.set_player(slot);
  event.set_node(name);
  if (auto read = ReadValue(*shown, value, event); !read) {
    return std::unexpected("input " + name + " " + read.error());
  }
  return event;
}

std::expected<void, std::string> UiTrees::ReadValue(const Shown& shown, std::string_view value,
                                                    ui::UiInputEvent& event) {
  // Wheel input reaches only a visible, enabled slider that opted in.
  if (value.starts_with(kWheelPrefix)) {
    auto wheel = ReadWheel(shown, value.substr(kWheelPrefix.size()));
    if (!wheel) {
      return std::unexpected(wheel.error());
    }
    *event.mutable_wheel() = std::move(*wheel);
    return {};
  }

  // Any other value is what the control holds.
  switch (shown.input) {
    case ui::Node::kTextEntry: {
      const auto decoded = DecodeBase64Url(value);
      const auto text = decoded && decoded->size() <= kMaxInput ? CleanText(*decoded, shown.length)
                                                                : std::nullopt;
      if (!text) {
        return std::unexpected("takes short UTF-8 text");
      }
      event.set_text(*text);
      break;
    }
    case ui::Node::kSlider: {
      const auto number = ReadNumber<float>(value);
      if (!number) {
        return std::unexpected("takes a number");
      }
      event.set_number(Fit(*number, shown.min, shown.max, shown.step));
      break;
    }
    case ui::Node::kToggle:
      if (value != "0" && value != "1") {
        return std::unexpected("takes 1 or 0");
      }
      event.set_on(value == "1");
      break;
    case ui::Node::kDropdown: {
      const auto choice = ReadNumber<uint32_t>(value);
      if (!choice || *choice >= shown.options) {
        return std::unexpected("has no option " + std::string(value));
      }
      event.set_choice(*choice);
      break;
    }
    case ui::Node::kRange: {
      auto range = ReadRange(shown, value);
      if (!range) {
        return std::unexpected(range.error());
      }
      *event.mutable_range() = std::move(*range);
      break;
    }
    case ui::Node::INPUT_NOT_SET:
      break;
  }
  return {};
}

std::expected<ui::Wheel, std::string> UiTrees::ReadWheel(const Shown& shown,
                                                         std::string_view value) {
  // Refuse malformed numbers, and bound the pointer anchor.
  if (!shown.wheel) {
    return std::unexpected("does not take wheel events");
  }
  const auto parts = Cut(value, ':');
  const auto delta = ReadNumber<float>(parts.before);
  const auto fraction = ReadNumber<float>(parts.after);
  if (!delta || !fraction || (*delta != 1 && *delta != -1)) {
    return std::unexpected("takes a wheel step and pointer fraction");
  }
  ui::Wheel wheel;
  wheel.set_delta(*delta);
  wheel.set_fraction(std::clamp(*fraction, 0.0F, 1.0F));
  return wheel;
}

std::expected<ui::UiInputEvent, std::string> UiTrees::ChooseRow(int32_t slot,
                                                                const std::string& name,
                                                                const Shown& shown,
                                                                std::string_view value) {
  // Read "row:<key>", the key in base64url, and refuse a row the list does
  // not show, unless it is the focused row the list holds.
  if (!value.starts_with(kRowPrefix)) {
    return std::unexpected("list " + name + " takes the row a player chose");
  }
  const auto key = DecodeBase64Url(value.substr(kRowPrefix.size()));
  if (!key || key->empty() ||
      (*key != shown.held_focus && !std::ranges::contains(shown.rows, *key))) {
    return std::unexpected("list " + name + " has no such row");
  }
  ui::UiInputEvent event;
  event.set_player(slot);
  event.set_node(name);
  event.set_row(*key);
  return event;
}

std::expected<ui::RangeEvent, std::string> UiTrees::ReadRange(const Shown& shown,
                                                              std::string_view value) {
  // Split "range:<phase>:<handle>" and a move's or release's ":<values>".
  constexpr char kTakes[] = "takes a phase, a handle and a move's or release's values";
  if (!value.starts_with(kRangePrefix)) {
    return std::unexpected(kTakes);
  }
  const auto phased = Cut(value.substr(kRangePrefix.size()), ':');
  const auto handled = Cut(phased.after, ':');
  const auto digit = phased.before.size() == 1 ? ReadNumber<int>(phased.before) : std::nullopt;
  const auto phase = digit.value_or(ui::ACTION_PHASE_UNKNOWN);
  const auto valued = phase == ui::ACTION_PHASE_RELEASED || phase == ui::ACTION_PHASE_MOVED;
  if (!phased.found || phase == ui::ACTION_PHASE_UNKNOWN || !ui::ActionPhase_IsValid(phase) ||
      valued != handled.found) {
    return std::unexpected(kTakes);
  }

  // Refuse a handle the range does not show.
  if (!std::ranges::contains(shown.handles, handled.before)) {
    return std::unexpected("has no handle " + std::string(handled.before));
  }
  ui::RangeEvent event;
  event.set_phase(static_cast<ui::ActionPhase>(phase));
  event.set_handle(handled.before);
  if (!valued) {
    return event;
  }

  // A move or a release holds one finite value for each handle, in order once
  // fit to the range and its step.
  auto rest = handled.after;
  for (size_t i = 0; i < shown.handles.size(); ++i) {
    const auto parts = Cut(rest, ',');
    const auto number = ReadNumber<float>(parts.before);
    const auto last = i + 1 == shown.handles.size();
    if (last == parts.found || !number) {
      return std::unexpected("takes one value for each handle");
    }
    const auto fit = Fit(*number, shown.min, shown.max, shown.step);
    if (i > 0 && fit < event.values(static_cast<int>(i) - 1)) {
      return std::unexpected("takes its handles' values in order");
    }
    event.add_values(fit);
    rest = parts.after;
  }
  return event;
}

std::expected<ui::UiPressEvent, std::string> UiTrees::Action(
    int32_t slot, std::string_view line, std::chrono::steady_clock::time_point now) {
  // Split the line into the layout node, the action and the payload.
  const auto named = Cut(line, ' ');
  const auto pressed = Cut(named.after, ' ');
  const auto action = pressed.before;
  const auto encoded = pressed.after;
  const auto node = std::string(named.before);

  // Refuse a press from a layout the player's tree does not show.
  const auto* shown = Find(slot, node);
  if (!shown || shown->kind != ui::KIND_LAYOUT) {
    return std::unexpected("shows no layout " + node);
  }
  const auto layout = "layout " + node;
  if (!IsName(action)) {
    return std::unexpected(layout + " cannot press that name");
  }
  if (shown->bound && !std::ranges::contains(shown->presses, action)) {
    return std::unexpected(layout + " binds no press of " + std::string(action));
  }
  if (encoded.size() > Base64UrlSize(kActionPayload)) {
    return std::unexpected(layout + " sent a payload over " + std::to_string(kActionPayload) +
                           " bytes");
  }
  const auto payload = DecodeBase64Url(encoded);
  if (!payload || payload->size() > kActionPayload || !IsUtf8(*payload)) {
    return std::unexpected(layout + " sent a payload that is not short UTF-8");
  }
  if (!SpendPress(slot, now)) {
    return std::unexpected(layout + " pressed faster than " + std::format("{}", kActionsPerSecond) +
                           " a second");
  }

  // The engine named the player, so the press is theirs.
  ui::UiPressEvent event;
  event.set_player(slot);
  event.set_node(node);
  event.set_action(action);
  event.set_payload(*payload);
  return event;
}

bool UiTrees::SpendPress(int32_t slot, std::chrono::steady_clock::time_point now) {
  // Refill the player's presses for the time since their last, and spend one.
  auto& pace = paces_.try_emplace(slot, Pace{.when = now}).first->second;
  const std::chrono::duration<double> since = now - pace.when;
  pace.presses =
      std::min(kActionBurst, pace.presses + std::max(0.0, since.count()) * kActionsPerSecond);
  pace.when = std::max(now, pace.when);
  if (pace.presses < 1) {
    return false;
  }
  pace.presses -= 1;
  return true;
}

}  // namespace modlock::wasm
