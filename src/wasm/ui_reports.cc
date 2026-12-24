//go:build deps_only

// The parts of UiTrees that read what a player's game sends back about the
// interface it shows: presses, input values, placements and list windows.

#include <algorithm>
#include <cctype>
#include <charconv>
#include <cmath>
#include <format>
#include <optional>
#include <ranges>
#include <set>
#include <string>
#include <utility>

#include "wasm/client_text.h"
#include "wasm/ui.h"
#include "wasm/ui_check.h"

namespace modlock::wasm {
namespace {

// kMaxInput bounds the text a player sends an entry, in bytes, so its console
// line stays short of the engine's limit.
constexpr size_t kMaxInput = 240;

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

// IsActionName reports whether name can name a layout's press: one to 64
// letters, digits, '_', '-' and '.'.
bool IsActionName(std::string_view name) {
  return !name.empty() && name.size() <= 64 && std::ranges::all_of(name, [](unsigned char c) {
    return std::isalnum(c) != 0 || c == '_' || c == '-' || c == '.';
  });
}

}  // namespace

std::expected<ui::UiWindowEvent, std::string> UiTrees::Window(int32_t slot,
                                                              std::string_view line) const {
  // Read the list's id, two decimal numbers and the focused key, if any.
  const auto first_space = line.find(' ');
  const auto second_space =
      first_space == std::string_view::npos ? first_space : line.find(' ', first_space + 1);
  if (second_space == std::string_view::npos) {
    return std::unexpected("a window is a list, its first row and its count");
  }
  const auto third_space = line.find(' ', second_space + 1);
  const auto node = line.substr(0, first_space);
  const auto first = Decimal(line.substr(first_space + 1, second_space - first_space - 1));
  const auto count = Decimal(line.substr(second_space + 1, third_space - second_space - 1));
  if (!first || !count || *first > kMaxRows || *count > kMaxWindow) {
    return std::unexpected("a window starts within the list and holds at most 256 rows");
  }
  std::string focus;
  if (third_space != std::string_view::npos) {
    const auto decoded = DecodeBase64Url(line.substr(third_space + 1));
    if (!decoded || decoded->empty() || decoded->size() > kMaxId) {
      return std::unexpected("a window's focus is a row key of 1 to 64 bytes");
    }
    focus = *decoded;
  }

  // The list must be one the player's tree shows.
  const auto tree = trees_.find(slot);
  if (tree == trees_.end()) {
    return std::unexpected("the player has no interface");
  }
  const auto found = tree->second.find(node);
  if (found == tree->second.end() || found->second.kind != ui::KIND_LIST) {
    return std::unexpected("node " + std::string(node) + " is not a list");
  }
  ui::UiWindowEvent window;
  window.set_player(slot);
  window.set_node(std::string(node));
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
  auto tree = trees_.find(slot);
  if (tree == trees_.end()) {
    return false;
  }
  // A press on the game's ability bar counts while the root asks for them.
  if (IsAbilityBarNode(node)) {
    auto root = tree->second.find("");
    return root != tree->second.end() && root->second.ability_bar;
  }
  auto found = tree->second.find(node);
  return found != tree->second.end() && found->second.kind == ui::KIND_BUTTON;
}

std::expected<ui::UiActionEvent, std::string> UiTrees::GameAction(int32_t slot,
                                                                  std::string_view line) const {
  // Read the action and the phase, each a small decimal number.
  const auto space = line.find(' ');
  if (space == std::string_view::npos) {
    return std::unexpected("sent a game action without a phase");
  }
  int action = 0;
  int phase = 0;
  const auto read = [](std::string_view text, int& value) {
    const auto [end, error] = std::from_chars(text.data(), text.data() + text.size(), value);
    return error == std::errc() && end == text.data() + text.size();
  };
  // A game action is pressed, released or cancelled; only a range moves.
  if (!read(line.substr(0, space), action) || !read(line.substr(space + 1), phase) ||
      !ui::ActionPhase_IsValid(phase) || phase == ui::ACTION_PHASE_UNKNOWN ||
      phase == ui::ACTION_PHASE_MOVED) {
    return std::unexpected("sent a game action it cannot read");
  }

  // Refuse an action the player's root does not follow.
  const auto tree = trees_.find(slot);
  if (tree != trees_.end()) {
    const auto root = tree->second.find("");
    if (root != tree->second.end() &&
        std::ranges::find(root->second.game_actions, action) != root->second.game_actions.end()) {
      ui::UiActionEvent event;
      event.set_player(slot);
      event.set_action(static_cast<ui::GameAction>(action));
      event.set_phase(static_cast<ui::ActionPhase>(phase));
      return event;
    }
  }
  return std::unexpected("follows no game action " + std::to_string(action));
}

std::expected<ui::UiOverlayEvent, std::string> UiTrees::Overlay(int32_t slot,
                                                                std::string_view line) const {
  // Read the overlay, a small decimal number.
  int overlay = 0;
  const auto [end, error] = std::from_chars(line.data(), line.data() + line.size(), overlay);
  if (error != std::errc() || end != line.data() + line.size() || !ui::Overlay_IsValid(overlay)) {
    return std::unexpected("sent an overlay it cannot read");
  }

  // Refuse an overlay for a root that does not follow them.
  const auto tree = trees_.find(slot);
  if (tree != trees_.end()) {
    const auto root = tree->second.find("");
    if (root != tree->second.end() && root->second.follows_overlay) {
      ui::UiOverlayEvent event;
      event.set_player(slot);
      event.set_overlay(static_cast<ui::Overlay>(overlay));
      return event;
    }
  }
  return std::unexpected("follows no overlay");
}

std::expected<ui::UiPlacementEvent, std::string> UiTrees::Placement(int32_t slot,
                                                                    std::string_view line) {
  // Refuse a placement for a root that does not follow it.
  const auto tree = trees_.find(slot);
  if (tree == trees_.end()) {
    return std::unexpected("follows no placement");
  }
  const auto& nodes = tree->second;
  if (const auto root = nodes.find(""); root == nodes.end() || !root->second.follows_placement) {
    return std::unexpected("follows no placement");
  }

  // Split the line into words, then read the screen's size and the HUD's box.
  std::vector<std::string_view> words;
  for (const auto word : std::views::split(line, ' ')) {
    words.emplace_back(word.begin(), word.end());
  }
  const auto number = [](std::string_view text, int32_t& value) {
    const auto [end, error] = std::from_chars(text.data(), text.data() + text.size(), value);
    return error == std::errc() && end == text.data() + text.size() && value >= -kMaxPlacement &&
           value <= kMaxPlacement;
  };
  const auto bounds = [&](size_t at, ui::Bounds& box) {
    int32_t x = 0, y = 0, width = 0, height = 0;
    if (!number(words[at], x) || !number(words[at + 1], y) || !number(words[at + 2], width) ||
        !number(words[at + 3], height) || width < 0 || height < 0) {
      return false;
    }
    box.set_x(x);
    box.set_y(y);
    box.set_width(width);
    box.set_height(height);
    return true;
  };
  ui::Bounds screen;
  ui::Bounds hud;
  int32_t width = 0, height = 0;
  if (words.size() < 6 || (words.size() - 6) % 5 != 0 || !number(words[0], width) ||
      !number(words[1], height) || width < 0 || height < 0 || !bounds(2, hud)) {
    return std::unexpected("sent a placement it cannot read");
  }
  screen.set_width(width);
  screen.set_height(height);

  // Read each measured node's box, keeping only the names the tree measures:
  // the renderer may report a name from the tree it drew a frame ago.
  std::set<std::string_view> names;
  for (const auto& [id, node] : nodes) {
    if (!node.measure.empty()) {
      names.insert(node.measure);
    }
  }
  auto& layout = placements_[slot];
  for (size_t at = 6; at < words.size(); at += 5) {
    ui::Bounds box;
    if (!bounds(at + 1, box)) {
      return std::unexpected("sent a placement it cannot read");
    }
    if (names.contains(words[at])) {
      layout.measured[std::string(words[at])] = box;
    }
  }

  // The event holds the whole placement: the newest screen and HUD, and each
  // box the renderer reported for a name the tree still measures.
  std::erase_if(layout.measured, [&](const auto& each) { return !names.contains(each.first); });
  ui::UiPlacementEvent event;
  event.set_player(slot);
  *event.mutable_screen() = screen;
  *event.mutable_hud() = hud;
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
  const auto tree = trees_.find(slot);
  if (tree == trees_.end()) {
    return std::unexpected("shows no input " + name);
  }
  const auto found = tree->second.find(node);
  if (found != tree->second.end() && found->second.kind == ui::KIND_LIST) {
    return ChooseRow(slot, name, found->second, value);
  }
  if (found == tree->second.end() || found->second.input == ui::Node::INPUT_NOT_SET) {
    return std::unexpected("shows no input " + name);
  }
  const auto& shown = found->second;
  if (shown.disabled) {
    return std::unexpected("input " + name + " is disabled");
  }

  // Read the value in the kind its control holds.
  ui::UiInputEvent event;
  event.set_player(slot);
  event.set_node(name);
  if (value.starts_with("wheel:")) {
    // Wheel input reaches only a visible, enabled slider that opted in.
    if (!shown.wheel) {
      return std::unexpected("input " + name + " does not take wheel events");
    }
    value.remove_prefix(6);
    const auto separator = value.find(':');
    float delta = 0;
    float fraction = 0;
    if (separator == std::string_view::npos) {
      return std::unexpected("input " + name + " takes a wheel step and pointer fraction");
    }

    // Refuse malformed and nonfinite numbers, and bound the pointer anchor.
    const auto step = std::from_chars(value.data(), value.data() + separator, delta);
    const auto anchor =
        std::from_chars(value.data() + separator + 1, value.data() + value.size(), fraction);
    if (step.ec != std::errc() || step.ptr != value.data() + separator ||
        anchor.ec != std::errc() || anchor.ptr != value.data() + value.size() ||
        (delta != 1 && delta != -1) || !std::isfinite(fraction)) {
      return std::unexpected("input " + name + " takes a wheel step and pointer fraction");
    }
    event.mutable_wheel()->set_delta(delta);
    event.mutable_wheel()->set_fraction(std::clamp(fraction, 0.0F, 1.0F));
    return event;
  }
  if (shown.input == ui::Node::kRange) {
    auto range = ReadRange(shown, value);
    if (!range) {
      return std::unexpected("input " + name + " " + range.error());
    }
    *event.mutable_range() = std::move(*range);
    return event;
  }
  switch (shown.input) {
    case ui::Node::kTextEntry: {
      const auto decoded = DecodeBase64Url(value);
      const auto text = decoded && decoded->size() <= kMaxInput ? CleanText(*decoded, shown.length)
                                                                : std::nullopt;
      if (!text) {
        return std::unexpected("input " + name + " takes short UTF-8 text");
      }
      event.set_text(*text);
      break;
    }
    case ui::Node::kSlider: {
      float number = 0;
      const auto parsed = std::from_chars(value.data(), value.data() + value.size(), number);
      if (parsed.ec != std::errc() || parsed.ptr != value.data() + value.size() ||
          !std::isfinite(number)) {
        return std::unexpected("input " + name + " takes a number");
      }
      event.set_number(Fit(number, shown.min, shown.max, shown.step));
      break;
    }
    case ui::Node::kToggle:
      if (value != "0" && value != "1") {
        return std::unexpected("input " + name + " takes 1 or 0");
      }
      event.set_on(value == "1");
      break;
    case ui::Node::kDropdown: {
      uint32_t choice = 0;
      const auto parsed = std::from_chars(value.data(), value.data() + value.size(), choice);
      if (parsed.ec != std::errc() || parsed.ptr != value.data() + value.size() ||
          choice >= shown.options) {
        return std::unexpected("input " + name + " has no option " + std::string(value));
      }
      event.set_choice(choice);
      break;
    }
    case ui::Node::kRange:
    case ui::Node::INPUT_NOT_SET:
      break;
  }
  return event;
}

std::expected<ui::UiInputEvent, std::string> UiTrees::ChooseRow(int32_t slot,
                                                                const std::string& name,
                                                                const Shown& shown,
                                                                std::string_view value) {
  // Read "row:<key>", the key in base64url, and refuse a row the list does
  // not show, unless it is the focused row the list holds.
  if (!value.starts_with("row:")) {
    return std::unexpected("list " + name + " takes the row a player chose");
  }
  const auto key = DecodeBase64Url(value.substr(4));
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
  constexpr std::string_view kTakes = "takes a phase, a handle and a move's or release's values";
  if (!value.starts_with("range:")) {
    return std::unexpected(std::string(kTakes));
  }
  value.remove_prefix(6);
  const auto first = value.find(':');
  const auto phase = value.substr(0, first);
  const auto rest = first == std::string_view::npos ? std::string_view() : value.substr(first + 1);
  const auto second = rest.find(':');
  const auto handle = rest.substr(0, second);
  const auto values =
      second == std::string_view::npos ? std::string_view() : rest.substr(second + 1);
  const auto valued = phase == "2" || phase == "4";
  if (first == std::string_view::npos || (phase != "1" && !valued && phase != "3") ||
      valued != (second != std::string_view::npos)) {
    return std::unexpected(std::string(kTakes));
  }

  // Refuse a handle the range does not show.
  if (std::ranges::find(shown.handles, handle) == shown.handles.end()) {
    return std::unexpected("has no handle " + std::string(handle));
  }
  ui::RangeEvent event;
  event.set_phase(static_cast<ui::ActionPhase>(phase[0] - '0'));
  event.set_handle(std::string(handle));
  if (!valued) {
    return event;
  }

  // A move or a release holds one finite value for each handle, in order once fit to
  // the range and its step.
  auto rest_values = values;
  for (size_t i = 0; i < shown.handles.size(); ++i) {
    const auto comma = rest_values.find(',');
    const auto last = i + 1 == shown.handles.size();
    if (last != (comma == std::string_view::npos)) {
      return std::unexpected("takes one value for each handle");
    }
    const auto text = rest_values.substr(0, comma);
    float number = 0;
    const auto parsed = std::from_chars(text.data(), text.data() + text.size(), number);
    if (parsed.ec != std::errc() || parsed.ptr != text.data() + text.size() ||
        !std::isfinite(number)) {
      return std::unexpected("takes one value for each handle");
    }
    const auto fit = Fit(number, shown.min, shown.max, shown.step);
    if (i > 0 && fit < event.values(static_cast<int>(i) - 1)) {
      return std::unexpected("takes its handles' values in order");
    }
    event.add_values(fit);
    rest_values = last ? std::string_view() : rest_values.substr(comma + 1);
  }
  return event;
}

std::expected<ui::UiPressEvent, std::string> UiTrees::Action(
    int32_t slot, std::string_view line, std::chrono::steady_clock::time_point now) {
  // Split the line into the layout node, the action and the payload.
  const auto first = line.find(' ');
  const auto node = line.substr(0, first);
  const auto rest = first == std::string_view::npos ? std::string_view() : line.substr(first + 1);
  const auto second = rest.find(' ');
  const auto action = rest.substr(0, second);
  const auto encoded =
      second == std::string_view::npos ? std::string_view() : rest.substr(second + 1);

  // Refuse a press from a layout the player's tree does not show.
  auto tree = trees_.find(slot);
  if (tree == trees_.end()) {
    return std::unexpected("shows no layout " + std::string(node));
  }
  auto shown = tree->second.find(node);
  if (shown == tree->second.end() || shown->second.kind != ui::KIND_LAYOUT) {
    return std::unexpected("shows no layout " + std::string(node));
  }
  if (!IsActionName(action)) {
    return std::unexpected("layout " + std::string(node) + " cannot press that name");
  }
  if (shown->second.bound && !std::ranges::contains(shown->second.presses, action)) {
    return std::unexpected("layout " + std::string(node) + " binds no press of " +
                           std::string(action));
  }
  if (encoded.size() > (kActionPayload * 4 + 2) / 3) {
    return std::unexpected("layout " + std::string(node) + " sent a payload over " +
                           std::to_string(kActionPayload) + " bytes");
  }
  const auto payload = DecodeBase64Url(encoded);
  if (!payload || payload->size() > kActionPayload || !IsUtf8(*payload)) {
    return std::unexpected("layout " + std::string(node) +
                           " sent a payload that is not short UTF-8");
  }

  // Refill the player's presses for the time since their last, and spend one.
  auto [pace, fresh] = paces_.try_emplace(slot);
  if (fresh) {
    pace->second.when = now;
  }
  const std::chrono::duration<double> since = now - pace->second.when;
  pace->second.presses = std::min(
      kActionBurst, pace->second.presses + std::max(0.0, since.count()) * kActionsPerSecond);
  pace->second.when = std::max(now, pace->second.when);
  if (pace->second.presses < 1) {
    return std::unexpected("layout " + std::string(node) + " pressed faster than " +
                           std::format("{}", kActionsPerSecond) + " a second");
  }
  pace->second.presses -= 1;

  // The engine named the player, so the press is theirs.
  ui::UiPressEvent event;
  event.set_player(slot);
  event.set_node(std::string(node));
  event.set_action(std::string(action));
  event.set_payload(*payload);
  return event;
}

}  // namespace modlock::wasm
