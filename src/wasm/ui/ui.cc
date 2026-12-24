//go:build deps_only

#include "wasm/ui/ui.h"

#include <algorithm>
#include <atomic>
#include <cmath>
#include <format>
#include <ranges>
#include <utility>

#include "wasm/ui/ui_check.h"
#include "wasm/ui/ui_text.h"

namespace modlock::wasm {
namespace {

// kMaxInput bounds the text a player sends an entry, in bytes, so its console
// line stays short of the engine's limit; kEntryLength is an entry's limit
// in characters when the mod sets none.
constexpr size_t kMaxInput = 240;
constexpr uint32_t kEntryLength = 100;

// IsAbilityBarNode reports whether node is the reserved press of a click on
// the game's ability bar: "ability:" and a slot from 0 to 3.
bool IsAbilityBarNode(std::string_view node) {
  const auto [name, slot] = Cut(node, ':');
  return name == "ability" && slot && slot->size() == 1 && *slot >= "0" && *slot <= "3";
}

// Fit clamps value to [min, max], snapped to the nearest step from min when
// step is positive.
float Fit(float value, float min, float max, float step) {
  if (step > 0) {
    value = min + std::round((value - min) / step) * step;
  }
  return std::clamp(value, min, max);
}

// NextDocumentControl gives each new form a host-unique identity, even if
// another player or another mod uses the same node id.
uint64_t NextDocumentControl() {
  static std::atomic<uint64_t> next{1};
  return next.fetch_add(1, std::memory_order_relaxed);
}

// Localized reports whether locales defines token, which is not a stock token
// of the game's (such as #Citadel_*).
bool Localized(const LocaleCatalog& locales, std::string_view token) {
  return token.starts_with('#') && locales.HasKey(token);
}

// HasTokens reports whether node's token, tooltip or bindings use locales.
bool HasTokens(const LocaleCatalog& locales, const ui::Node& node) {
  return Localized(locales, node.token()) || Localized(locales, node.tooltip()) ||
         std::ranges::any_of(node.bindings(), [&](const ui::Binding& binding) {
           return Localized(locales, binding.token());
         });
}

// Localize rewrites every token of node that locales defines for language,
// and leaves stock tokens for Panorama.
void Localize(const LocaleCatalog& locales, std::string_view language, ui::Node& node) {
  const auto resolve = [&](auto& holder) {
    if (Localized(locales, holder.token())) {
      holder.set_text(locales.Resolve(language, holder.token(), holder.variables(), holder.text()));
      holder.clear_token();
    }
  };
  resolve(node);
  if (Localized(locales, node.tooltip())) {
    node.set_tooltip(locales.Resolve(language, node.tooltip(), node.variables()));
  }
  std::ranges::for_each(*node.mutable_bindings(), resolve);
}

}  // namespace

const UiTrees::Shown* UiTrees::Find(int32_t slot, std::string_view node) const {
  const auto tree = trees_.find(slot);
  if (tree == trees_.end()) {
    return nullptr;
  }
  const auto found = tree->second.find(node);
  return found == tree->second.end() ? nullptr : &found->second;
}

Result<uint64_t> UiTrees::CheckTree(const Tree& tree) {
  // Bound the nodes, and the windows of every list together.
  if (tree.size() > kMaxNodes) {
    return std::unexpected("the interface has too many nodes");
  }
  size_t list_bytes = 0;
  for (const auto& [id, shown] : tree) {
    list_bytes += shown.window_bytes;
  }
  if (list_bytes > kMaxListBytes) {
    return std::unexpected("the interface's lists hold too many bytes");
  }

  // A player gets one form and one export per tree.
  auto form = tree.end();
  bool output = false;
  for (auto each = tree.begin(); each != tree.end(); ++each) {
    const auto kind = each->second.kind;
    if (kind == ui::KIND_DOCUMENT_INPUT && std::exchange(form, each) != tree.end()) {
      return std::unexpected("the interface has more than one document input");
    }
    if (kind == ui::KIND_DOCUMENT_OUTPUT && std::exchange(output, true)) {
      return std::unexpected("the interface has more than one document output");
    }
  }
  if (form == tree.end()) {
    return 0;
  }

  // Only an input reachable from the root may receive a document, even if a
  // native caller leaves an orphan node in its delta. Local menu visibility
  // is the renderer's job.
  std::vector<std::string_view> todo = {""};
  std::set<std::string_view> seen;
  while (!todo.empty()) {
    const auto id = todo.back();
    todo.pop_back();
    if (id == form->first) {
      return form->second.document_control;
    }
    const auto found = tree.find(id);
    if (seen.insert(id).second && found != tree.end() && found->second.kind != ui::KIND_LAYOUT &&
        found->second.children) {
      todo.insert(todo.end(), found->second.children->begin(), found->second.children->end());
    }
  }
  return std::unexpected("the document input is not reachable from the root");
}

Result<> UiTrees::Apply(int32_t slot, const ui::Change& change, std::optional<ui::Change>* stamped,
                        std::string_view language) {
  // The slot must be a player's; a player who left must reset.
  if (slot < 0 || slot > kMaxSlot) {
    return std::unexpected("no player has slot " + std::to_string(slot));
  }
  if (!change.reset() && left_.contains(slot)) {
    return std::unexpected("the player left; send their whole interface with a reset");
  }
  for (const auto& node : change.set()) {
    MODLOCK_CHECK(CheckNode(node));
  }

  // Apply the change to a copy, so a tree that grows too large stays as it was.
  Tree tree;
  if (auto found = trees_.find(slot); found != trees_.end() && !change.reset()) {
    tree = found->second;
  }
  bool stamps = false;
  for (const auto& node : change.set()) {
    auto kept = Keep(node);
    if (node.kind() == ui::KIND_DOCUMENT_INPUT) {
      kept.document_control = node.disabled() ? 0 : NextDocumentControl();
      stamps = true;
    }
    if (locales_ && HasTokens(*locales_, node)) {
      kept.localized_source = node;
      stamps = true;
    }
    tree[node.id()] = std::move(kept);
  }
  for (const auto& id : change.removed()) {
    tree.erase(id);
  }
  MODLOCK_TRY(control, CheckTree(tree));

  // Stamp the outgoing change with its form's control and the player's
  // language.
  if (stamped && stamps) {
    for (auto& node : *stamped->emplace(change).mutable_set()) {
      if (node.kind() == ui::KIND_DOCUMENT_INPUT) {
        const auto found = tree.find(node.id());
        node.mutable_document_input()->set_control(
            found == tree.end() ? 0 : found->second.document_control);
      }
      if (locales_) {
        Localize(*locales_, language, node);
      }
    }
  }

  // Store the tree and its form's control, dropping an empty one.
  document_controls_.erase(slot);
  if (*control) {
    document_controls_[slot] = *control;
  }
  left_.erase(slot);
  trees_.erase(slot);
  if (!tree.empty()) {
    trees_[slot] = std::move(tree);
  }
  return {};
}

std::optional<ui::Change> UiTrees::Relocalize(int32_t slot, std::string_view language) const {
  const auto found = trees_.find(slot);
  if (!locales_ || found == trees_.end()) {
    return std::nullopt;
  }
  ui::Change diff;
  for (const auto& [id, shown] : found->second) {
    if (shown.localized_source) {
      auto& node = *diff.add_set();
      node = *shown.localized_source;
      Localize(*locales_, language, node);
    }
  }
  return diff.set_size() == 0 ? std::nullopt : std::optional(std::move(diff));
}

Result<ui::UiWindowEvent> UiTrees::Window(int32_t slot, std::string_view line) const {
  // Read the list's id, two decimal numbers and the focused key, if any.
  const auto [node, run] = Cut(line, ' ');
  const auto [start, rest] = Cut(run.value_or(std::string_view()), ' ');
  if (!rest) {
    return std::unexpected("a window is a list, its first row and its count");
  }
  const auto [length, key] = Cut(*rest, ' ');
  const auto first = Number<uint64_t>(start);
  const auto count = Number<uint64_t>(length);
  if (!first || !count || *first > kMaxRows || *count > kMaxWindow) {
    return std::unexpected("a window starts within the list and holds at most 256 rows");
  }
  ui::UiWindowEvent window;
  if (key) {
    auto focus = DecodeBase64Url(*key);
    if (!focus || focus->empty() || focus->size() > kMaxId) {
      return std::unexpected("a window's focus is a row key of 1 to 64 bytes");
    }
    window.set_focus(std::move(*focus));
  }

  // The list must be one the player's tree shows.
  if (!trees_.contains(slot)) {
    return std::unexpected("the player has no interface");
  }
  const auto* shown = Find(slot, node);
  if (!shown || shown->kind != ui::KIND_LIST) {
    return std::unexpected("node " + std::string(node) + " is not a list");
  }
  window.set_player(slot);
  window.set_node(node);
  window.set_first(static_cast<uint32_t>(*first));
  window.set_count(static_cast<uint32_t>(*count));
  return window;
}

uint64_t UiTrees::DocumentControl(int32_t slot) const {
  const auto found = document_controls_.find(slot);
  return found == document_controls_.end() ? 0 : found->second;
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
    const auto* root = Find(slot, "");
    return root && root->ability_bar;
  }
  const auto* found = Find(slot, node);
  return found && found->kind == ui::KIND_BUTTON;
}

Result<ui::UiActionEvent> UiTrees::GameAction(int32_t slot, std::string_view line) const {
  // Read the action and its phase; a game action is pressed, released or
  // cancelled, and only a range moves.
  const auto [name, rest] = Cut(line, ' ');
  if (!rest) {
    return std::unexpected("sent a game action without a phase");
  }
  const auto action = Number<int>(name);
  const auto phase = Number<int>(*rest);
  if (!action || !phase || !ui::ActionPhase_IsValid(*phase) || *phase == ui::ACTION_PHASE_UNKNOWN ||
      *phase == ui::ACTION_PHASE_MOVED) {
    return std::unexpected("sent a game action it cannot read");
  }

  // Refuse an action the player's root does not follow.
  const auto* root = Find(slot, "");
  if (!root || !std::ranges::contains(root->game_actions, *action)) {
    return std::unexpected("follows no game action " + std::to_string(*action));
  }
  ui::UiActionEvent event;
  event.set_player(slot);
  event.set_action(static_cast<ui::GameAction>(*action));
  event.set_phase(static_cast<ui::ActionPhase>(*phase));
  return event;
}

Result<ui::UiOverlayEvent> UiTrees::Overlay(int32_t slot, std::string_view line) const {
  // Read the overlay, and refuse it for a root that does not follow them.
  const auto overlay = Number<int>(line);
  if (!overlay || !ui::Overlay_IsValid(*overlay)) {
    return std::unexpected("sent an overlay it cannot read");
  }
  const auto* root = Find(slot, "");
  if (!root || !root->follows_overlay) {
    return std::unexpected("follows no overlay");
  }
  ui::UiOverlayEvent event;
  event.set_player(slot);
  event.set_overlay(static_cast<ui::Overlay>(*overlay));
  return event;
}

Result<ui::UiPlacementEvent> UiTrees::Placement(int32_t slot, std::string_view line) {
  // Refuse a placement for a root that does not follow it.
  if (const auto* root = Find(slot, ""); !root || !root->follows_placement) {
    return std::unexpected("follows no placement");
  }

  // Split the line into words, then read the screen's size and the HUD's box.
  constexpr std::string_view kUnreadable = "sent a placement it cannot read";
  std::vector<std::string_view> words;
  for (const auto word : std::views::split(line, ' ')) {
    words.emplace_back(word.begin(), word.end());
  }
  const auto number = [&](size_t at, int32_t min) -> std::optional<int32_t> {
    const auto value = Number<int32_t>(words[at]);
    return value && *value >= min && *value <= kMaxPlacement ? value : std::nullopt;
  };
  const auto size = [&](size_t at, ui::Bounds& box) {
    const auto width = number(at, 0);
    const auto height = number(at + 1, 0);
    box.set_width(width.value_or(0));
    box.set_height(height.value_or(0));
    return width && height;
  };
  const auto bounds = [&](size_t at, ui::Bounds& box) {
    const auto x = number(at, -kMaxPlacement);
    const auto y = number(at + 1, -kMaxPlacement);
    box.set_x(x.value_or(0));
    box.set_y(y.value_or(0));
    return x && y && size(at + 2, box);
  };
  ui::UiPlacementEvent event;
  event.set_player(slot);
  if (words.size() < 6 || (words.size() - 6) % 5 != 0 || !size(0, *event.mutable_screen()) ||
      !bounds(2, *event.mutable_hud())) {
    return std::unexpected(std::string(kUnreadable));
  }

  // Read each measured node's box, keeping only the names the tree measures:
  // the renderer may report a name from the tree it drew a frame ago.
  std::set<std::string_view> names;
  for (const auto& [id, node] : trees_.at(slot)) {
    if (!node.measure.empty()) {
      names.insert(node.measure);
    }
  }
  auto& measured = placements_[slot];
  for (size_t at = 6; at < words.size(); at += 5) {
    ui::Bounds box;
    if (!bounds(at + 1, box)) {
      return std::unexpected(std::string(kUnreadable));
    }
    if (names.contains(words[at])) {
      measured[std::string(words[at])] = box;
    }
  }

  // The event holds the whole placement: the newest screen and HUD, and each
  // box the renderer reported for a name the tree still measures.
  std::erase_if(measured, [&](const auto& each) { return !names.contains(each.first); });
  for (const auto& [name, box] : measured) {
    auto& each = *event.add_measured();
    each.set_name(name);
    *each.mutable_bounds() = box;
  }
  return event;
}

UiTrees::Shown UiTrees::Keep(const ui::Node& node) {
  // Keep the kind, and an input's control and state.
  Shown shown;
  shown.kind = node.kind();
  if (!node.children().empty()) {
    shown.children = std::make_shared<const std::vector<std::string>>(node.children().begin(),
                                                                      node.children().end());
  }
  shown.ability_bar = node.id().empty() && node.ability_bar_presses();
  if (node.id().empty()) {
    for (const auto action : node.game_actions()) {
      shown.game_actions.push_back(static_cast<ui::GameAction>(action));
    }
    shown.follows_overlay = node.follows_overlay();
    shown.follows_placement = node.follows_placement();
  }
  shown.measure = node.measure();
  if (node.has_list()) {
    const auto& list = node.list();
    for (const auto& row : list.rows()) {
      shown.rows.push_back(row.key());
    }
    if (list.has_focus_at()) {
      shown.held_focus = list.focus();
    }
    shown.window_bytes = list.ByteSizeLong();
  }
  shown.bound = node.bindings_size() > 0;
  for (const auto& binding : node.bindings()) {
    if (binding.press()) {
      shown.presses.push_back(binding.panel());
    }
  }
  if (node.kind() != ui::KIND_INPUT) {
    return shown;
  }
  shown.input = node.input_case();
  shown.disabled = node.disabled();

  // Keep the bounds of its value; a slider or a range without them takes 0
  // to 1. A range also keeps its handles' names.
  const auto& slider = node.slider();
  shown.wheel = node.has_slider() && slider.wheel();
  const auto& range = node.range();
  const auto min = node.has_range() ? range.min() : slider.min();
  const auto max = node.has_range() ? range.max() : slider.max();
  const auto step = node.has_range() ? range.step() : slider.step();
  if (std::isfinite(min) && std::isfinite(max) && max > min) {
    shown.min = min;
    shown.max = max;
  }
  shown.step = std::isfinite(step) && step > 0 ? step : 0;
  for (const auto& handle : range.handles()) {
    shown.handles.push_back(handle.name());
  }
  shown.length = node.text_entry().max_length() ? node.text_entry().max_length() : kEntryLength;
  shown.options = static_cast<uint32_t>(node.dropdown().options_size());
  return shown;
}

Result<ui::UiInputEvent> UiTrees::Input(int32_t slot, std::string_view node,
                                        std::string_view value) const {
  // Find the input the player sees, which must take changes.
  const auto* shown = Find(slot, node);
  if (shown && shown->kind == ui::KIND_LIST) {
    return ChooseRow(slot, node, *shown, value);
  }
  if (!shown || shown->input == ui::Node::INPUT_NOT_SET) {
    return std::unexpected("shows no input " + std::string(node));
  }
  const auto refuse = [&](std::string_view why) {
    return std::unexpected("input " + std::string(node) + " " + std::string(why));
  };
  if (shown->disabled) {
    return refuse("is disabled");
  }
  ui::UiInputEvent event;
  event.set_player(slot);
  event.set_node(node);

  // Wheel input reaches only a visible, enabled slider that opted in. Its
  // step is one either way, and its pointer anchor is bounded.
  if (value.starts_with("wheel:")) {
    if (!shown->wheel) {
      return refuse("does not take wheel events");
    }
    const auto [step, anchor] = Cut(value.substr(6), ':');
    const auto delta = Number<float>(step);
    const auto fraction = Number<float>(anchor.value_or(std::string_view()));
    if (!delta || !fraction || std::abs(*delta) != 1) {
      return refuse("takes a wheel step and pointer fraction");
    }
    event.mutable_wheel()->set_delta(*delta);
    event.mutable_wheel()->set_fraction(std::clamp(*fraction, 0.0F, 1.0F));
    return event;
  }

  // Read the value in the kind its control holds.
  switch (shown->input) {
    case ui::Node::kTextEntry: {
      const auto decoded = DecodeBase64Url(value);
      auto text =
          decoded && decoded->size() <= kMaxInput ? Clean(*decoded, shown->length) : std::nullopt;
      if (!text) {
        return refuse("takes short UTF-8 text");
      }
      event.set_text(std::move(*text));
      break;
    }
    case ui::Node::kSlider: {
      const auto number = Number<float>(value);
      if (!number) {
        return refuse("takes a number");
      }
      event.set_number(Fit(*number, shown->min, shown->max, shown->step));
      break;
    }
    case ui::Node::kToggle:
      if (value != "0" && value != "1") {
        return refuse("takes 1 or 0");
      }
      event.set_on(value == "1");
      break;
    case ui::Node::kDropdown: {
      const auto choice = Number<uint32_t>(value);
      if (!choice || *choice >= shown->options) {
        return refuse("has no option " + std::string(value));
      }
      event.set_choice(*choice);
      break;
    }
    case ui::Node::kRange: {
      auto range = ReadRange(*shown, value);
      if (!range) {
        return refuse(range.error());
      }
      *event.mutable_range() = std::move(*range);
      break;
    }
    case ui::Node::INPUT_NOT_SET:
      break;
  }
  return event;
}

Result<ui::UiInputEvent> UiTrees::ChooseRow(int32_t slot, std::string_view node, const Shown& shown,
                                            std::string_view value) {
  // Read "row:<key>", the key in base64url, and refuse a row the list does
  // not show, unless it is the focused row the list holds.
  if (!value.starts_with("row:")) {
    return std::unexpected("list " + std::string(node) + " takes the row a player chose");
  }
  const auto key = DecodeBase64Url(value.substr(4));
  if (!key || key->empty() ||
      (*key != shown.held_focus && !std::ranges::contains(shown.rows, *key))) {
    return std::unexpected("list " + std::string(node) + " has no such row");
  }
  ui::UiInputEvent event;
  event.set_player(slot);
  event.set_node(node);
  event.set_row(*key);
  return event;
}

Result<ui::RangeEvent> UiTrees::ReadRange(const Shown& shown, std::string_view value) {
  // Split "range:<phase>:<handle>" and a move's or release's ":<values>".
  const auto [kind, body] = Cut(value, ':');
  const auto [phase, rest] = Cut(body.value_or(std::string_view()), ':');
  auto [handle, values] = Cut(rest.value_or(std::string_view()), ':');
  const bool valued = phase == "2" || phase == "4";
  if (kind != "range" || !rest || (!valued && phase != "1" && phase != "3") ||
      valued != values.has_value()) {
    return std::unexpected("takes a phase, a handle and a move's or release's values");
  }

  // Refuse a handle the range does not show.
  if (!std::ranges::contains(shown.handles, handle)) {
    return std::unexpected("has no handle " + std::string(handle));
  }
  ui::RangeEvent event;
  event.set_phase(static_cast<ui::ActionPhase>(phase[0] - '0'));
  event.set_handle(handle);
  if (!valued) {
    return event;
  }

  // A move or a release holds one finite value for each handle, in order once
  // fit to the range and its step.
  for (size_t i = 0; i < shown.handles.size(); ++i) {
    const auto [text, next] = Cut(*values, ',');
    const auto number = Number<float>(text);
    if (next.has_value() != (i + 1 < shown.handles.size()) || !number) {
      return std::unexpected("takes one value for each handle");
    }
    const auto fit = Fit(*number, shown.min, shown.max, shown.step);
    if (i > 0 && fit < event.values(static_cast<int>(i) - 1)) {
      return std::unexpected("takes its handles' values in order");
    }
    event.add_values(fit);
    values = next;
  }
  return event;
}

Result<ui::UiPressEvent> UiTrees::Action(int32_t slot, std::string_view line,
                                         std::chrono::steady_clock::time_point now) {
  // Split the line into the layout node, the action and the payload.
  const auto [node, rest] = Cut(line, ' ');
  const auto [action, sent] = Cut(rest.value_or(std::string_view()), ' ');
  const auto encoded = sent.value_or(std::string_view());

  // Refuse a press from a layout the player's tree does not show.
  const auto* shown = Find(slot, node);
  if (!shown || shown->kind != ui::KIND_LAYOUT) {
    return std::unexpected("shows no layout " + std::string(node));
  }
  const auto refuse = [&](std::string_view why) {
    return std::unexpected("layout " + std::string(node) + " " + std::string(why));
  };
  if (!IsName(action)) {
    return refuse("cannot press that name");
  }
  if (shown->bound && !std::ranges::contains(shown->presses, action)) {
    return refuse("binds no press of " + std::string(action));
  }
  if (encoded.size() > (kActionPayload * 4 + 2) / 3) {
    return refuse("sent a payload over " + std::to_string(kActionPayload) + " bytes");
  }
  auto payload = DecodeBase64Url(encoded);
  if (!payload || payload->size() > kActionPayload || !IsUtf8(*payload)) {
    return refuse("sent a payload that is not short UTF-8");
  }

  // Refill the player's presses for the time since their last, and spend one.
  auto& pace = paces_.try_emplace(slot, Pace{.when = now}).first->second;
  const std::chrono::duration<double> since = now - pace.when;
  pace.presses =
      std::min(kActionBurst, pace.presses + std::max(0.0, since.count()) * kActionsPerSecond);
  pace.when = std::max(now, pace.when);
  if (pace.presses < 1) {
    return refuse(std::format("pressed faster than {} a second", kActionsPerSecond));
  }
  pace.presses -= 1;

  // The engine named the player, so the press is theirs.
  ui::UiPressEvent event;
  event.set_player(slot);
  event.set_node(node);
  event.set_action(action);
  event.set_payload(std::move(*payload));
  return event;
}

bool UiTrees::Drop(int32_t slot) {
  paces_.erase(slot);
  placements_.erase(slot);
  document_controls_.erase(slot);
  if (trees_.erase(slot) == 0) {
    return false;
  }
  left_.insert(slot);
  return true;
}

std::vector<int32_t> UiTrees::Clear() {
  // Name each slot that held a tree, then drop them all.
  std::vector<int32_t> slots;
  for (const auto& [slot, tree] : trees_) {
    slots.push_back(slot);
  }
  trees_.clear();
  document_controls_.clear();
  left_.clear();
  paces_.clear();
  placements_.clear();
  return slots;
}

}  // namespace modlock::wasm
