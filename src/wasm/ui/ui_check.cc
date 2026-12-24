//go:build deps_only

#include "wasm/ui/ui_check.h"

#include <algorithm>
#include <cctype>
#include <ranges>
#include <set>
#include <string>
#include <unordered_set>
#include <vector>

#include "wasm/ui/ui.h"

namespace modlock::wasm {
namespace {

// kMaxText bounds a node's text, in bytes.
constexpr size_t kMaxText = 1024;

// kMaxData bounds the data a layout reads, in bytes. A layout that holds more,
// such as a whole inventory, splits it across several layout nodes.
constexpr size_t kMaxData = 8192;

// kMaxName bounds a token, a variable's name and a dropdown's option, in
// bytes, and kMaxVariables and kMaxOptions bound how many a node holds.
constexpr size_t kMaxName = 128;
constexpr int kMaxVariables = 16;
constexpr int kMaxOptions = 64;

// kMaxHandles bounds a range's handles, so a release's values fit a console
// line.
constexpr int kMaxHandles = 8;

// kMaxTimelines bounds a root's timelines, kMaxSteps each one's steps, and
// kMaxStepAt a step's time in seconds, so a redraw stays cheap.
constexpr int kMaxTimelines = 16;
constexpr int kMaxSteps = 64;
constexpr float kMaxStepAt = 60;

// kMaxClasses bounds a node's classes, and kMaxSheets the root's style sheets.
constexpr int kMaxClasses = 16;
constexpr int kMaxSheets = 16;

// kMaxBindings bounds a layout's bindings.
constexpr int kMaxBindings = 64;

// kMaxTemplate bounds a list's row template, kMaxFields a row's fields, and
// kMaxRowHeight a row's height in layout pixels.
constexpr int kMaxTemplate = 16;
constexpr int kMaxFields = 16;
constexpr float kMaxRowHeight = 1000;

// kImageRoots lists where an image may come from: the game's own content.
constexpr std::string_view kImageRoots[] = {"file://{images}/", "s2r://panorama/images/"};

// HasOnly reports whether text holds only letters, digits, '_', and the
// characters in extra.
bool HasOnly(std::string_view text, std::string_view extra) {
  return std::ranges::all_of(text, [&](char c) {
    return std::isalnum(static_cast<unsigned char>(c)) || c == '_' || extra.contains(c);
  });
}

// IsWord reports whether text is short, not empty, and holds only letters,
// digits, '_', and the characters in extra.
bool IsWord(std::string_view text, std::string_view extra) {
  return !text.empty() && text.size() <= kMaxName && HasOnly(text, extra);
}

// IsAddonPath reports whether path names a file of kind extension inside the
// mod's addon: one or more segments of letters, digits, '_', '-' and '.', none
// of them "..", ending in extension. The renderer joins a layout's or a style
// sheet's path to the addon's directory, so a path that could leave that
// directory never reaches it.
bool IsAddonPath(std::string_view path, std::string_view extension) {
  return path.ends_with(extension) &&
         std::ranges::all_of(std::views::split(path, '/'), [](auto part) {
           const std::string_view segment(part.begin(), part.end());
           return !segment.empty() && segment != ".." && HasOnly(segment, "-.");
         });
}

// Refuse fails with why what cannot be drawn.
std::unexpected<std::string> Refuse(std::string_view what, std::string_view why) {
  return std::unexpected(std::string(what) + ": " + std::string(why));
}

std::unexpected<std::string> Refuse(const ui::Node& node, std::string_view why) {
  return Refuse("node " + node.id(), why);
}

// IsContentImage reports whether path is an image in the game's content.
bool IsContentImage(std::string_view path) {
  return std::ranges::any_of(kImageRoots, [&](auto root) { return path.starts_with(root); });
}

// CheckText returns why localized text cannot be drawn by what names it: a
// token is '#' then a word that may hold '-' and '.', and its variables are
// named by words and bounded.
Result<> CheckText(std::string_view what, std::string_view token,
                   const google::protobuf::Map<std::string, std::string>& variables) {
  if (!token.empty() && !(token.starts_with('#') && IsWord(token.substr(1), "-."))) {
    return Refuse(what, "a token is '#' then letters and digits");
  }
  if (variables.size() > kMaxVariables) {
    return Refuse(what, "too many variables");
  }
  for (const auto& [name, value] : variables) {
    if (!IsWord(name, "") || value.size() > kMaxText) {
      return Refuse(what, "a variable is a word and short text");
    }
  }
  return {};
}

// CheckClasses returns why classes cannot be drawn by what names them: each
// is a word that may hold '-', and there are a bounded number.
Result<> CheckClasses(std::string_view what,
                      const google::protobuf::RepeatedPtrField<std::string>& classes) {
  if (classes.size() > kMaxClasses) {
    return Refuse(what, "too many classes");
  }
  for (const auto& name : classes) {
    if (!IsWord(name, "-")) {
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
  if (node.bindings_size() > kMaxBindings) {
    return Refuse(node, "too many bindings");
  }

  // Each names its own panel and holds short text.
  std::unordered_set<std::string_view> panels;
  for (const auto& binding : node.bindings()) {
    if (!IsName(binding.panel())) {
      return Refuse(node, "a binding's panel is at most 64 letters, digits, '_', '-' and '.'");
    }
    if (!panels.insert(binding.panel()).second) {
      return Refuse(node, "two bindings name panel " + binding.panel());
    }
  }

  // Each holds what a node may.
  for (const auto& binding : node.bindings()) {
    const auto what = "node " + node.id() + ": binding " + binding.panel();
    if (binding.text().size() > kMaxText) {
      return Refuse(what, "text is too long");
    }
    if (binding.has_image() && !IsContentImage(binding.image())) {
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
  if (node.timelines_size() > kMaxTimelines) {
    return Refuse(node, "too many timelines");
  }
  std::unordered_set<std::string_view> ids;
  for (const auto& timeline : node.timelines()) {
    const auto what = "node " + node.id() + ": timeline " + timeline.id();
    if (!IsName(timeline.id())) {
      return Refuse(node, "a timeline id is at most 64 letters, digits, '_', '-' and '.'");
    }
    if (!ids.insert(timeline.id()).second) {
      return Refuse(what, "two timelines share the id");
    }
    if (!ui::TimelineClock_IsValid(timeline.clock())) {
      return Refuse(what, "invalid clock");
    }
    if (timeline.steps_size() > kMaxSteps) {
      return Refuse(what, "too many steps");
    }
    for (const auto& step : timeline.steps()) {
      if (!(step.at() >= 0 && step.at() <= kMaxStepAt)) {
        return Refuse(what, "a step's time is 0 to 60 seconds");
      }
      if (!step.measure().empty() && !IsName(step.measure())) {
        return Refuse(what, "a step names its nodes by their measure");
      }
      if (step.sound().size() > kMaxName || !(step.seconds() >= 0)) {
        return Refuse(what, "a step's sound is a short name and a length");
      }
      MODLOCK_CHECK(CheckClasses(what, step.classes()));
    }
  }
  return {};
}

// CheckInput returns why an input cannot be drawn: it needs a control, an
// entry's placeholder and a dropdown's options are bounded, and a range holds
// one to kMaxHandles handles with distinct names.
Result<> CheckInput(const ui::Node& node) {
  // An input names its control.
  if (node.kind() != ui::KIND_INPUT) {
    return {};
  }
  if (node.input_case() == ui::Node::INPUT_NOT_SET) {
    return Refuse(node, "an input needs a control");
  }

  // Its text fits the limits.
  if (node.text_entry().placeholder().size() > kMaxText) {
    return Refuse(node, "the placeholder is too long");
  }
  if (node.dropdown().options_size() > kMaxOptions) {
    return Refuse(node, "too many options");
  }
  for (const auto& option : node.dropdown().options()) {
    if (option.size() > kMaxName) {
      return Refuse(node, "an option is too long");
    }
  }

  // A range's events name its handles, so each name is a distinct word.
  if (!node.has_range()) {
    return {};
  }
  const auto& handles = node.range().handles();
  if (handles.empty() || handles.size() > kMaxHandles) {
    return Refuse(node, "a range holds one to eight handles");
  }
  for (int i = 0; i < handles.size(); ++i) {
    const auto& name = handles[i].name();
    const auto same = [&](const ui::RangeHandle& other) {
      return other.name() == name;
    };
    if (!IsName(name) || std::any_of(handles.begin(), handles.begin() + i, same)) {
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
  if (node.ability_display_size() > kMaxSlot + 1) {
    return Refuse(node, "too many ability rows");
  }
  for (const auto& row : node.ability_display()) {
    // Each row names a player as the game's Tab row does.
    if (row.player() > static_cast<uint32_t>(kMaxSlot) || row.name().size() > kMaxName ||
        (!row.hero().empty() && (row.hero().size() > kMaxName || !IsWord(row.hero(), "")))) {
      return Refuse(node, "an ability row names a player's slot, a short name and a hero");
    }

    // Each of its four abilities shows a picture from the game's content.
    if (row.abilities_size() > 4) {
      return Refuse(node, "an ability row holds four abilities");
    }
    for (const auto& shown : row.abilities()) {
      if (!shown.image().empty() && !IsContentImage(shown.image())) {
        return Refuse(node, "images come from the game's content");
      }
    }
  }
  return {};
}

// Placeholder returns the field an image names as "{field}", or an empty
// view when it names none.
std::string_view Placeholder(std::string_view image) {
  if (image.size() < 3 || image.front() != '{' || image.back() != '}') {
    return {};
  }
  const auto field = image.substr(1, image.size() - 2);
  return IsWord(field, "") ? field : std::string_view{};
}

// CheckList returns why a list node cannot be drawn: its row template holds
// at most kMaxTemplate panels, labels and images with distinct ids, one of
// them the row's own panel, whose children name only template nodes, and a
// row's height is bounded. The node carries the window of rows the mod
// shows: at most kMaxWindow rows with distinct short keys and few short
// fields, an image field holding content, inside a list of at most kMaxRows
// whose focused row, when the list holds it, falls inside the list.
Result<> CheckList(const ui::Node& node) {
  if ((node.kind() == ui::KIND_LIST) != node.has_list()) {
    return Refuse(node, "a list node holds a list, and only it");
  }
  if (!node.has_list()) {
    return {};
  }
  const auto& list = node.list();
  if (list.total() > UiTrees::kMaxRows || list.rows_size() > UiTrees::kMaxWindow ||
      list.first() + static_cast<uint64_t>(list.rows_size()) > list.total()) {
    return Refuse(node, "a list shows at most 256 of its rows, and holds at most 20000");
  }
  if (list.focus().size() > kMaxId || (list.has_focus_at() && list.focus_at() >= list.total())) {
    return Refuse(node, "a list's focus is a key it holds");
  }
  if (list.selected().size() > kMaxId) {
    return Refuse(node, "a list's selected key is at most 64 bytes");
  }
  if (!(list.row_height() >= 1 && list.row_height() <= kMaxRowHeight)) {
    return Refuse(node, "a list's row height is 1 to 1000");
  }
  if (list.row_size() > kMaxTemplate) {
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
    if (row.key().empty() || row.key().size() > kMaxId) {
      return Refuse("list " + node.id(), "a row's key is 1 to 64 bytes");
    }
    if (!keys.insert(row.key()).second) {
      return std::unexpected("list " + node.id() + " shows row " + row.key() + " twice");
    }
    if (row.fields_size() > kMaxFields) {
      return Refuse("list " + node.id(), "a row holds at most 16 fields");
    }
    for (const auto& [name, value] : row.fields()) {
      if (!IsWord(name, "") || value.size() > kMaxText) {
        return Refuse("list " + node.id(), "a row's field is a word and short text");
      }
      if (std::ranges::contains(images, name) && !value.empty() && !IsContentImage(value)) {
        return Refuse("list " + node.id(), "images come from the game's content");
      }
    }
  }
  return {};
}

}  // namespace

bool IsName(std::string_view text) {
  return text.size() <= kMaxId && IsWord(text, "-.");
}

Result<> CheckNode(const ui::Node& node) {
  // Each field must fit its limit.
  if (node.id().size() > kMaxId) {
    return std::unexpected("a node id is too long");
  }
  if (!node.id().empty() && !IsWord(node.id(), "-.:")) {
    return std::unexpected("a node id is letters, digits, '_', '-', '.' and ':'");
  }
  if (node.text().size() > kMaxText) {
    return Refuse(node, "text is too long");
  }
  if (node.children_size() > static_cast<int>(kMaxNodes)) {
    return Refuse(node, "too many children");
  }
  if (node.data().size() > kMaxData) {
    return Refuse(node, "data is too long");
  }
  if (!node.measure().empty() && !IsName(node.measure())) {
    return Refuse(node, "a measure is at most 64 letters, digits, '_', '-' and '.'");
  }
  if (node.kind() == ui::KIND_LAYOUT && !IsAddonPath(node.layout(), ".xml")) {
    return Refuse(node, "a layout is a path ending in .xml in the mod's addon");
  }

  // A class is a word that may hold '-', and a sheet a path in the addon.
  const auto what = "node " + node.id();
  MODLOCK_CHECK(CheckClasses(what, node.classes()));
  if (node.sheets_size() > kMaxSheets) {
    return Refuse(node, "too many style sheets");
  }
  for (const auto& sheet : node.sheets()) {
    if (!IsAddonPath(sheet, ".css")) {
      return Refuse(node, "a style sheet is a path ending in .css in the mod's addon");
    }
  }

  // An image must come from the game's content.
  if (!node.image().empty() && !IsContentImage(node.image())) {
    return Refuse(node, "images come from the game's content");
  }

  if ((node.kind() == ui::KIND_MENU) != node.has_menu() ||
      (node.has_menu() && (node.id().empty() || node.menu().open_label().size() > kMaxName ||
                           !ui::MenuMode_IsValid(node.menu().mode())))) {
    return Refuse(node, "invalid menu");
  }
  if ((node.kind() == ui::KIND_DOCUMENT_INPUT) != node.has_document_input() ||
      (node.has_document_input() &&
       (node.id().empty() || node.document_input().placeholder().size() > kMaxText ||
        node.document_input().submit_label().size() > kMaxName || !node.children().empty()))) {
    return Refuse(node, "invalid document input");
  }
  if (node.kind() == ui::KIND_DOCUMENT_OUTPUT
          ? node.id().empty() || node.document_text().size() > UiDocuments::kLimit ||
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
