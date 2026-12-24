//go:build deps_only

#include "wasm/ui/ui_check.h"

#include <algorithm>
#include <set>
#include <string>
#include <unordered_set>
#include <vector>

#include "wasm/rules.gen.h"

namespace modlock::wasm {
namespace {

// kMaxNodeId is the bound inside rules::IsNodeId, in bytes. An id past it is
// refused in words of its own.
constexpr size_t kMaxNodeId = 64;

// The checks below hold a node, a binding and a step to one set of limits.
static_assert(rules::kBindingVariablesCount == rules::kNodeVariablesCount &&
              rules::kBindingVariablesMax == rules::kNodeVariablesMax &&
              rules::kBindingClassesCount == rules::kNodeClassesCount &&
              rules::kTimelineStepClassesCount == rules::kNodeClassesCount);

// Over reports whether entries holds more than most.
bool Over(const auto& entries, size_t most) {
  return static_cast<size_t>(entries.size()) > most;
}

// Refuse fails with why what cannot be drawn.
std::unexpected<std::string> Refuse(std::string_view what, std::string_view why) {
  return std::unexpected(std::string(what) + ": " + std::string(why));
}

std::unexpected<std::string> Refuse(const ui::Node& node, std::string_view why) {
  return Refuse("node " + node.id(), why);
}

// CheckText returns why localized text cannot be drawn by what names it: a
// token is '#' then a word that may hold '-' and '.', and its variables are
// named by words and bounded.
Result<> CheckText(std::string_view what, std::string_view token,
                   const google::protobuf::Map<std::string, std::string>& variables) {
  if (!token.empty() && !rules::IsTextToken(token)) {
    return Refuse(what, "a token is '#' then letters and digits");
  }
  if (Over(variables, rules::kNodeVariablesCount)) {
    return Refuse(what, "too many variables");
  }
  for (const auto& [name, value] : variables) {
    if (!rules::IsVariableName(name) || Over(value, rules::kNodeVariablesMax)) {
      return Refuse(what, "a variable is a word and short text");
    }
  }
  return {};
}

// CheckClasses returns why classes cannot be drawn by what names them: each
// is a word that may hold '-', and there are a bounded number.
Result<> CheckClasses(std::string_view what,
                      const google::protobuf::RepeatedPtrField<std::string>& classes) {
  if (Over(classes, rules::kNodeClassesCount)) {
    return Refuse(what, "too many classes");
  }
  for (const auto& name : classes) {
    if (!rules::IsClassName(name)) {
      return Refuse(what, "a class is letters, digits, '_' and '-'");
    }
  }
  return {};
}

// CheckBindings returns why a node's bindings cannot be drawn: only a layout
// holds them, a bounded number, each naming a different panel by a word that
// may hold '-' and '.', with text, a token, classes and an image held to a
// node's limits.
Result<> CheckBindings(const ui::Node& node) {
  // Only a layout holds bindings, and a bounded number of them.
  if (node.bindings_size() == 0) {
    return {};
  }
  if (node.kind() != ui::KIND_LAYOUT) {
    return Refuse(node, "only a layout holds bindings");
  }
  if (Over(node.bindings(), rules::kNodeBindingsCount)) {
    return Refuse(node, "too many bindings");
  }

  // Each names its own panel and holds short text.
  std::unordered_set<std::string_view> panels;
  for (const auto& binding : node.bindings()) {
    if (!rules::IsActionName(binding.panel())) {
      return Refuse(node, "a binding's panel is at most 64 letters, digits, '_', '-' and '.'");
    }
    if (!panels.insert(binding.panel()).second) {
      return Refuse(node, "two bindings name panel " + binding.panel());
    }
  }

  // Each holds what a node may.
  for (const auto& binding : node.bindings()) {
    const auto what = "node " + node.id() + ": binding " + binding.panel();
    if (Over(binding.text(), rules::kBindingTextMax)) {
      return Refuse(what, "text is too long");
    }
    if (binding.has_image() && !rules::IsContentImage(binding.image())) {
      return Refuse(what, "images come from the game's content");
    }
    MODLOCK_CHECK(CheckText(what, binding.token(), binding.variables()));
    MODLOCK_CHECK(CheckClasses(what, binding.classes()));
  }
  return {};
}

// CheckTimelines returns why a node's timelines cannot be run: they are
// bounded in number, each has its own id and a bounded run of steps, and
// each step's time, measure, classes and sound fit a node's limits.
Result<> CheckTimelines(const ui::Node& node) {
  if (Over(node.timelines(), rules::kNodeTimelinesCount)) {
    return Refuse(node, "too many timelines");
  }
  std::unordered_set<std::string_view> ids;
  for (const auto& timeline : node.timelines()) {
    const auto what = "node " + node.id() + ": timeline " + timeline.id();
    if (!rules::IsActionName(timeline.id())) {
      return Refuse(node, "a timeline id is at most 64 letters, digits, '_', '-' and '.'");
    }
    if (!ids.insert(timeline.id()).second) {
      return Refuse(what, "two timelines share the id");
    }
    if (!ui::TimelineClock_IsValid(timeline.clock())) {
      return Refuse(what, "invalid clock");
    }
    if (Over(timeline.steps(), rules::kTimelineStepsCount)) {
      return Refuse(what, "too many steps");
    }
    for (const auto& step : timeline.steps()) {
      if (!(step.at() >= rules::kTimelineStepAtLeast && step.at() <= rules::kTimelineStepAtMost)) {
        return Refuse(what, "a step's time is 0 to 60 seconds");
      }
      if (!step.measure().empty() && !rules::IsActionName(step.measure())) {
        return Refuse(what, "a step names its nodes by their measure");
      }
      if (Over(step.sound(), rules::kTimelineStepSoundMax) ||
          !(step.seconds() >= rules::kTimelineStepSecondsLeast)) {
        return Refuse(what, "a step's sound is a short name and a length");
      }
      MODLOCK_CHECK(CheckClasses(what, step.classes()));
    }
  }
  return {};
}

// CheckInput returns why an input cannot be drawn: it needs a control, an
// entry's placeholder and a dropdown's options are bounded, and a range holds
// one to eight handles with distinct names.
Result<> CheckInput(const ui::Node& node) {
  // An input names its control.
  if (node.kind() != ui::KIND_INPUT) {
    return {};
  }
  if (node.input_case() == ui::Node::INPUT_NOT_SET) {
    return Refuse(node, "an input needs a control");
  }

  // Its text fits the limits.
  if (Over(node.text_entry().placeholder(), rules::kTextEntryPlaceholderMax)) {
    return Refuse(node, "the placeholder is too long");
  }
  if (Over(node.dropdown().options(), rules::kDropdownOptionsCount)) {
    return Refuse(node, "too many options");
  }
  for (const auto& option : node.dropdown().options()) {
    if (Over(option, rules::kDropdownOptionsMax)) {
      return Refuse(node, "an option is too long");
    }
  }

  // A range's events name its handles, so each name is a distinct word.
  if (!node.has_range()) {
    return {};
  }
  const auto& handles = node.range().handles();
  if (static_cast<size_t>(handles.size()) < rules::kRangeHandlesLeast ||
      Over(handles, rules::kRangeHandlesCount)) {
    return Refuse(node, "a range holds one to eight handles");
  }
  for (int i = 0; i < handles.size(); ++i) {
    const auto& name = handles[i].name();
    const auto same = [&](const ui::RangeHandle& other) {
      return other.name() == name;
    };
    if (!rules::IsActionName(name) || std::any_of(handles.begin(), handles.begin() + i, same)) {
      return Refuse(node, "a range's handles have distinct names");
    }
  }
  return {};
}

// CheckAbilityDisplay returns why a node's ability display cannot be drawn:
// a row per player at most, four abilities a row, and short names, a hero
// that is a word, and pictures from the game's content.
Result<> CheckAbilityDisplay(const ui::Node& node) {
  // The rows fit the players.
  if (Over(node.ability_display(), rules::kNodeAbilityDisplayCount)) {
    return Refuse(node, "too many ability rows");
  }
  for (const auto& row : node.ability_display()) {
    // Each row names a player as the game's Tab row does.
    if (row.player() > rules::kAbilityRowPlayerMost ||
        Over(row.name(), rules::kAbilityRowNameMax) ||
        (!row.hero().empty() && !rules::IsVariableName(row.hero()))) {
      return Refuse(node, "an ability row names a player's slot, a short name and a hero");
    }

    // Each of its four abilities shows a picture from the game's content.
    if (Over(row.abilities(), rules::kAbilityRowAbilitiesCount)) {
      return Refuse(node, "an ability row holds four abilities");
    }
    for (const auto& shown : row.abilities()) {
      if (!shown.image().empty() && !rules::IsContentImage(shown.image())) {
        return Refuse(node, "images come from the game's content");
      }
    }
  }
  return {};
}

// Placeholder returns the field an image names as "{field}", or an empty
// view when it names none.
std::string_view Placeholder(std::string_view image) {
  return rules::IsImagePlaceholder(image) ? image.substr(1, image.size() - 2) : std::string_view{};
}

// CheckList returns why a list node cannot be drawn: its row template holds
// a few panels, labels and images with distinct ids, one of them the row's own
// panel, whose children name only template nodes, and a row's height is
// bounded. The node carries the window of rows the mod shows: a bounded number
// with distinct short keys and few short fields, an image field holding
// content, inside a bounded list whose focused row, when the list holds it,
// falls inside the list.
Result<> CheckList(const ui::Node& node) {
  if ((node.kind() == ui::KIND_LIST) != node.has_list()) {
    return Refuse(node, "a list node holds a list, and only it");
  }
  if (!node.has_list()) {
    return {};
  }
  const auto& list = node.list();
  if (list.total() > rules::kListTotalMost || Over(list.rows(), rules::kListRowsCount) ||
      list.first() + static_cast<uint64_t>(list.rows_size()) > list.total()) {
    return Refuse(node, "a list shows at most 256 of its rows, and holds at most 20000");
  }
  if (Over(list.focus(), rules::kListFocusMax) ||
      (list.has_focus_at() && list.focus_at() >= list.total())) {
    return Refuse(node, "a list's focus is a key it holds");
  }
  if (Over(list.selected(), rules::kListSelectedMax)) {
    return Refuse(node, "a list's selected key is at most 64 bytes");
  }
  if (!(list.row_height() >= rules::kListRowHeightLeast &&
        list.row_height() <= rules::kListRowHeightMost)) {
    return Refuse(node, "a list's row height is 1 to 1000");
  }
  if (Over(list.row(), rules::kListRowCount)) {
    return Refuse(node, "a list's row holds at most 16 nodes");
  }
  std::set<std::string_view> ids;
  for (const auto& part : list.row()) {
    if (part.kind() != ui::KIND_PANEL && part.kind() != ui::KIND_LABEL &&
        part.kind() != ui::KIND_IMAGE) {
      return Refuse(node, "a list's row holds panels, labels and images");
    }
    if (!ids.insert(part.id()).second) {
      return Refuse(node, "a list's row repeats node " + part.id());
    }
    ui::Node drawn = part;
    if (!Placeholder(part.image()).empty()) {
      drawn.clear_image();
    }
    MODLOCK_CHECK(CheckNode(drawn));
  }
  if (!ids.contains("")) {
    return Refuse(node, "a list's row has a node with an empty id");
  }
  for (const auto& part : list.row()) {
    for (const auto& child : part.children()) {
      if (child.empty() || !ids.contains(child)) {
        return Refuse(node, "a list's row names only its own nodes");
      }
    }
  }

  // Each row of the window has its own short key and short fields, and the
  // fields the template shows as images hold content.
  std::vector<std::string_view> images;
  for (const auto& part : list.row()) {
    if (const auto field = Placeholder(part.image()); !field.empty()) {
      images.push_back(field);
    }
  }
  std::set<std::string_view> keys;
  for (const auto& row : list.rows()) {
    if (row.key().empty() || Over(row.key(), rules::kRowKeyMax)) {
      return Refuse("list " + node.id(), "a row's key is 1 to 64 bytes");
    }
    if (!keys.insert(row.key()).second) {
      return std::unexpected("list " + node.id() + " shows row " + row.key() + " twice");
    }
    if (Over(row.fields(), rules::kRowFieldsCount)) {
      return Refuse("list " + node.id(), "a row holds at most 16 fields");
    }
    for (const auto& [name, value] : row.fields()) {
      if (!rules::IsVariableName(name) || Over(value, rules::kRowFieldsMax)) {
        return Refuse("list " + node.id(), "a row's field is a word and short text");
      }
      if (std::ranges::contains(images, name) && !value.empty() && !rules::IsContentImage(value)) {
        return Refuse("list " + node.id(), "images come from the game's content");
      }
    }
  }
  return {};
}

}  // namespace

Result<> CheckNode(const ui::Node& node) {
  // Each field must fit its limit.
  if (Over(node.id(), kMaxNodeId)) {
    return std::unexpected("a node id is too long");
  }
  if (!node.id().empty() && !rules::IsNodeId(node.id())) {
    return std::unexpected("a node id is letters, digits, '_', '-', '.' and ':'");
  }
  if (Over(node.text(), rules::kNodeTextMax)) {
    return Refuse(node, "text is too long");
  }
  if (Over(node.children(), rules::kNodeChildrenCount)) {
    return Refuse(node, "too many children");
  }
  if (Over(node.data(), rules::kNodeDataMax)) {
    return Refuse(node, "data is too long");
  }
  if (!node.measure().empty() && !rules::IsActionName(node.measure())) {
    return Refuse(node, "a measure is at most 64 letters, digits, '_', '-' and '.'");
  }
  if (node.kind() == ui::KIND_LAYOUT && !rules::IsLayoutPath(node.layout())) {
    return Refuse(node, "a layout is a path ending in .xml in the mod's addon");
  }

  // A class is a word that may hold '-', and a sheet a path in the addon.
  const auto what = "node " + node.id();
  MODLOCK_CHECK(CheckClasses(what, node.classes()));
  if (Over(node.sheets(), rules::kNodeSheetsCount)) {
    return Refuse(node, "too many style sheets");
  }
  for (const auto& sheet : node.sheets()) {
    if (!rules::IsSheetPath(sheet)) {
      return Refuse(node, "a style sheet is a path ending in .css in the mod's addon");
    }
  }

  // An image must come from the game's content.
  if (!node.image().empty() && !rules::IsContentImage(node.image())) {
    return Refuse(node, "images come from the game's content");
  }

  if ((node.kind() == ui::KIND_MENU) != node.has_menu() ||
      (node.has_menu() &&
       (node.id().empty() || Over(node.menu().open_label(), rules::kMenuOpenLabelMax) ||
        !ui::MenuMode_IsValid(node.menu().mode())))) {
    return Refuse(node, "invalid menu");
  }
  if ((node.kind() == ui::KIND_DOCUMENT_INPUT) != node.has_document_input() ||
      (node.has_document_input() &&
       (node.id().empty() ||
        Over(node.document_input().placeholder(), rules::kDocumentInputPlaceholderMax) ||
        Over(node.document_input().submit_label(), rules::kDocumentInputSubmitLabelMax) ||
        !node.children().empty()))) {
    return Refuse(node, "invalid document input");
  }
  if (node.kind() == ui::KIND_DOCUMENT_OUTPUT
          ? node.id().empty() || Over(node.document_text(), rules::kNodeDocumentTextMax) ||
                !node.children().empty() || node.document_text().contains('\0')
          : !node.document_text().empty()) {
    return Refuse(node, "invalid document output");
  }

  // Localized text, inputs and the ability display have their own limits.
  MODLOCK_CHECK(CheckText(what, node.token(), node.variables()));
  MODLOCK_CHECK(CheckAbilityDisplay(node));
  MODLOCK_CHECK(CheckBindings(node));
  MODLOCK_CHECK(CheckList(node));
  MODLOCK_CHECK(CheckTimelines(node));
  return CheckInput(node);
}

}  // namespace modlock::wasm
