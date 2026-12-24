//go:build deps_only

#include "wasm/ui.h"

#include <algorithm>
#include <atomic>
#include <cmath>
#include <optional>
#include <string>
#include <utility>

#include "modlock/gameinterop/connection_tracker.h"
#include "wasm/ui_check.h"
#include "wasm/ui_locales.h"

namespace modlock::wasm {
namespace {

// kEntryLength is a text entry's limit in characters when the mod sets none.
constexpr uint32_t kEntryLength = 100;

// NextDocumentControl gives each new form a host-unique identity, even if
// another player or another mod uses the same node id.
uint64_t NextDocumentControl() {
  static std::atomic<uint64_t> next{1};
  return next.fetch_add(1, std::memory_order_relaxed);
}

}  // namespace

std::expected<void, std::string> UiTrees::Apply(int32_t slot, const ui::Change& change,
                                                std::optional<ui::Change>* stamped,
                                                std::string_view language) {
  // The slot must be a player's; a player who left must reset.
  if (!gameinterop::IsPlayerSlot(slot)) {
    return std::unexpected("no player has slot " + std::to_string(slot));
  }
  if (!change.reset() && left_.contains(slot)) {
    return std::unexpected("the player left; send their whole interface with a reset");
  }
  for (const auto& node : change.set()) {
    if (auto checked = CheckNode(node); !checked) {
      return checked;
    }
  }

  // Apply the change to a copy, so a tree that grows too large stays as it was.
  decltype(trees_)::mapped_type tree;
  if (auto found = trees_.find(slot); found != trees_.end() && !change.reset()) {
    tree = found->second;
  }
  const bool has_locales = locales_ != nullptr && !locales_->Empty();
  bool any_localized = false;
  for (const auto& node : change.set()) {
    auto kept = Keep(node);
    if (node.kind() == ui::KIND_DOCUMENT_INPUT && !node.disabled()) {
      kept.document_control = NextDocumentControl();
    }
    if (has_locales && HasModLocaleToken(node, *locales_)) {
      kept.localized_source = node;
      any_localized = true;
    }
    tree[node.id()] = std::move(kept);
  }
  for (const auto& id : change.removed()) {
    tree.erase(id);
  }
  if (tree.size() > kMaxNodes) {
    return std::unexpected("the interface has too many nodes");
  }

  // Bound the windows of every list of the tree together.
  size_t list_bytes = 0;
  for (const auto& [id, shown] : tree) {
    list_bytes += shown.window_bytes;
  }
  if (list_bytes > kMaxListBytes) {
    return std::unexpected("the interface's lists hold too many bytes");
  }

  // A player gets one form and one export per tree. Only an input reachable
  // from the root may receive a document, even if a native caller leaves an
  // orphan node in its delta. Local menu visibility is the renderer's job.
  const std::string* form = nullptr;
  bool output = false;
  for (const auto& [id, node] : tree) {
    if (node.kind == ui::KIND_DOCUMENT_INPUT) {
      if (form) {
        return std::unexpected("the interface has more than one document input");
      }
      form = &id;
    }
    if (node.kind == ui::KIND_DOCUMENT_OUTPUT && std::exchange(output, true)) {
      return std::unexpected("the interface has more than one document output");
    }
  }
  if (form) {
    std::vector<std::string_view> todo = {""};
    std::set<std::string_view> seen;
    bool reached = false;
    while (!todo.empty()) {
      const auto id = todo.back();
      todo.pop_back();
      if (id == *form) {
        reached = true;
        break;
      }
      if (!seen.insert(id).second) {
        continue;
      }
      const auto found = tree.find(id);
      if (found == tree.end() || !found->second.children || found->second.kind == ui::KIND_LAYOUT) {
        continue;
      }
      for (const auto& child : *found->second.children) {
        todo.emplace_back(child);
      }
    }
    if (!reached) {
      return std::unexpected("the document input is not reachable from the root");
    }
  }
  const bool needs_document_stamp = std::ranges::any_of(
      change.set(), [](const ui::Node& node) { return node.kind() == ui::KIND_DOCUMENT_INPUT; });
  if (stamped && (needs_document_stamp || any_localized)) {
    auto& outgoing = stamped->emplace(change);
    for (auto& node : *outgoing.mutable_set()) {
      if (node.kind() == ui::KIND_DOCUMENT_INPUT) {
        const auto found = tree.find(node.id());
        node.mutable_document_input()->set_control(
            found == tree.end() ? 0 : found->second.document_control);
      }
      if (any_localized && HasModLocaleToken(node, *locales_)) {
        ResolveNodeLocales(node, *locales_, language);
      }
    }
  }
  const auto control = form ? tree.find(*form)->second.document_control : 0;
  if (control) {
    document_controls_[slot] = control;
  } else {
    document_controls_.erase(slot);
  }

  // Store the tree, dropping an empty one.
  left_.erase(slot);
  if (tree.empty()) {
    trees_.erase(slot);
  } else {
    trees_[slot] = std::move(tree);
  }
  return {};
}

std::optional<ui::Change> UiTrees::Relocalize(int32_t slot, std::string_view language) const {
  if (!locales_ || locales_->Empty()) {
    return std::nullopt;
  }
  const auto found = trees_.find(slot);
  if (found == trees_.end()) {
    return std::nullopt;
  }
  ui::Change diff;
  for (const auto& [id, shown] : found->second) {
    if (!shown.localized_source) {
      continue;
    }
    auto* node = diff.add_set();
    *node = *shown.localized_source;
    ResolveNodeLocales(*node, *locales_, language);
  }
  if (diff.set_size() == 0) {
    return std::nullopt;
  }
  return diff;
}

uint64_t UiTrees::DocumentControl(int32_t slot) const {
  const auto found = document_controls_.find(slot);
  return found == document_controls_.end() ? 0 : found->second;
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
