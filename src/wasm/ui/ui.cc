//go:build deps_only

#include "wasm/ui/ui.h"

#include <atomic>
#include <cmath>
#include <optional>
#include <set>
#include <string>
#include <utility>
#include <vector>

#include "modlock/gameinterop/connection_tracker.h"
#include "wasm/ui/ui_check.h"
#include "wasm/ui/ui_locales.h"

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

  // Apply the change to a copy, so a tree that breaks a limit stays as it was.
  Tree tree = Changed(slot, change);
  const auto control = CheckTree(tree);
  if (!control) {
    return std::unexpected(control.error());
  }
  if (stamped) {
    *stamped = Stamp(change, tree, language);
  }

  // Store the tree and its form, dropping an empty one.
  if (*control) {
    document_controls_[slot] = *control;
  } else {
    document_controls_.erase(slot);
  }
  left_.erase(slot);
  if (tree.empty()) {
    trees_.erase(slot);
  } else {
    trees_[slot] = std::move(tree);
  }
  return {};
}

UiTrees::Tree UiTrees::Changed(int32_t slot, const ui::Change& change) const {
  Tree tree;
  if (const auto found = trees_.find(slot); found != trees_.end() && !change.reset()) {
    tree = found->second;
  }
  for (const auto& node : change.set()) {
    auto kept = Keep(node);
    if (node.kind() == ui::KIND_DOCUMENT_INPUT && !node.disabled()) {
      kept.document_control = NextDocumentControl();
    }
    if (Localized(node)) {
      kept.localized_source = node;
    }
    tree[node.id()] = std::move(kept);
  }
  for (const auto& id : change.removed()) {
    tree.erase(id);
  }
  return tree;
}

std::expected<uint64_t, std::string> UiTrees::CheckTree(const Tree& tree) {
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
  Tree::const_iterator form = tree.end();
  bool output = false;
  for (auto each = tree.begin(); each != tree.end(); ++each) {
    if (each->second.kind == ui::KIND_DOCUMENT_INPUT) {
      if (form != tree.end()) {
        return std::unexpected("the interface has more than one document input");
      }
      form = each;
    }
    if (each->second.kind == ui::KIND_DOCUMENT_OUTPUT && std::exchange(output, true)) {
      return std::unexpected("the interface has more than one document output");
    }
  }
  if (form == tree.end()) {
    return 0;
  }

  // Only an input reachable from the root may receive a document, even if a
  // native caller leaves an orphan node in its delta. Local menu visibility is
  // the renderer's job.
  if (!Reachable(tree, form->first)) {
    return std::unexpected("the document input is not reachable from the root");
  }
  return form->second.document_control;
}

bool UiTrees::Reachable(const Tree& tree, std::string_view id) {
  std::vector<std::string_view> todo = {kRoot};
  std::set<std::string_view> seen;
  while (!todo.empty()) {
    // Visit each node once, since a tree a mod sends may hold a cycle.
    const auto next = todo.back();
    todo.pop_back();
    if (next == id) {
      return true;
    }
    if (!seen.insert(next).second) {
      continue;
    }

    // A layout draws its own panels rather than the node's children.
    const auto found = tree.find(next);
    if (found == tree.end() || !found->second.children || found->second.kind == ui::KIND_LAYOUT) {
      continue;
    }
    todo.insert(todo.end(), found->second.children->begin(), found->second.children->end());
  }
  return false;
}

std::optional<ui::Change> UiTrees::Stamp(const ui::Change& change, const Tree& tree,
                                         std::string_view language) const {
  // Copy the change only once a node needs one, since most need none.
  std::optional<ui::Change> stamped;
  for (int i = 0; i < change.set_size(); ++i) {
    const auto& node = change.set(i);
    const bool form = node.kind() == ui::KIND_DOCUMENT_INPUT;
    const bool localized = Localized(node);
    if (!form && !localized) {
      continue;
    }
    if (!stamped) {
      stamped = change;
    }
    auto& outgoing = *stamped->mutable_set(i);
    if (form) {
      const auto found = tree.find(node.id());
      outgoing.mutable_document_input()->set_control(
          found == tree.end() ? 0 : found->second.document_control);
    }
    if (localized) {
      ResolveNodeLocales(outgoing, *locales_, language);
    }
  }
  return stamped;
}

bool UiTrees::Localized(const ui::Node& node) const {
  return locales_ && !locales_->Empty() && HasModLocaleToken(node, *locales_);
}

const UiTrees::Shown* UiTrees::Find(int32_t slot, std::string_view node) const {
  const auto tree = trees_.find(slot);
  if (tree == trees_.end()) {
    return nullptr;
  }
  const auto found = tree->second.find(node);
  return found == tree->second.end() ? nullptr : &found->second;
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
