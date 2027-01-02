//go:build deps_only

#include "wasm/ui/ui_check.h"

#include <algorithm>
#include <cctype>
#include <cmath>
#include <cstdint>
#include <ranges>
#include <set>
#include <unordered_set>
#include <vector>

#include "modlock/gameinterop/connection_tracker.h"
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

// kMaxAbilities bounds an ability row's abilities, one for each slot the game's
// ability bar shows.
constexpr int kMaxAbilities = 4;

// kMaxMinimapMarkers, kMaxItemOverrides and kMaxBadgeText bound the stock-HUD
// overlays a root node may ask for.
constexpr int kMaxMinimapMarkers = 64;
constexpr int kMaxItemOverrides = 32;
constexpr int kMaxTopBarBadges = 4;
constexpr size_t kMaxBadgeText = 16;
constexpr float kMaxWorldCoord = 1e6f;
constexpr float kMinMarkerSize = 4;
constexpr float kMaxMarkerSize = 128;
constexpr int32_t kMaxMarkerZ = 1000;
constexpr float kMinBadgeSize = 8;
constexpr float kMaxBadgeSize = 40;
constexpr int32_t kMaxUnsecuredSouls = 100000000;

// kImageRoots lists where an image may come from: the game's own content.
constexpr std::string_view kImageRoots[] = {"file://{images}/", "s2r://panorama/images/"};

// IsAddonPath reports whether path names a file of kind extension inside the
// mod's addon: one or more segments of letters, digits, '_', '-' and '.', none
// of them "..", ending in extension. The renderer joins a layout's or a style
// sheet's path to the addon's directory, so a path that could leave that
// directory never reaches it.
bool IsAddonPath(std::string_view path, std::string_view extension) {
  if (!path.ends_with(extension)) {
    return false;
  }
  for (auto part : std::views::split(path, '/')) {
    std::string_view segment(part.begin(), part.end());
    if (segment.empty() || segment == "..") {
      return false;
    }
    for (char c : segment) {
      bool allowed =
          std::isalnum(static_cast<unsigned char>(c)) || c == '_' || c == '-' || c == '.';
      if (!allowed) {
        return false;
      }
    }
  }
  return true;
}

// IsWord reports whether text is one or more letters, digits, '_', and the
// characters in extra.
bool IsWord(std::string_view text, std::string_view extra) {
  return !text.empty() && text.size() <= kMaxName && std::ranges::all_of(text, [&](char c) {
    return std::isalnum(static_cast<unsigned char>(c)) || c == '_' || extra.contains(c);
  });
}

// Refuse returns why node cannot be drawn, naming it by its id.
std::unexpected<std::string> Refuse(const ui::Node& node, std::string_view why) {
  return std::unexpected("node " + node.id() + ": " + std::string(why));
}

// IsContentImage reports whether path is an image in the game's content.
bool IsContentImage(std::string_view path) {
  return std::ranges::any_of(kImageRoots, [&](auto root) { return path.starts_with(root); });
}

// CheckText returns why localized text cannot be drawn by what names it: a
// token is '#' then a word that may hold '-' and '.', and its variables are
// named by words and bounded.
std::expected<void, std::string> CheckText(
    std::string_view what, std::string_view token,
    const google::protobuf::Map<std::string, std::string>& variables) {
  if (!token.empty() && !(token.starts_with('#') && IsWord(token.substr(1), "-."))) {
    return std::unexpected(std::string(what) + ": a token is '#' then letters and digits");
  }
  if (variables.size() > kMaxVariables) {
    return std::unexpected(std::string(what) + ": too many variables");
  }
  for (const auto& [name, value] : variables) {
    if (!IsWord(name, "") || value.size() > kMaxText) {
      return std::unexpected(std::string(what) + ": a variable is a word and short text");
    }
  }
  return {};
}

// CheckClasses returns why classes cannot be drawn by what names them: each
// is a word that may hold '-', and there are a bounded number.
std::expected<void, std::string> CheckClasses(
    std::string_view what, const google::protobuf::RepeatedPtrField<std::string>& classes) {
  if (classes.size() > kMaxClasses) {
    return std::unexpected(std::string(what) + ": too many classes");
  }
  for (const auto& name : classes) {
    if (!IsWord(name, "-")) {
      return std::unexpected(std::string(what) + ": a class is letters, digits, '_' and '-'");
    }
  }
  return {};
}

// CheckBindings returns why a node's bindings cannot be drawn: only a layout
// holds them, a bounded number, each naming a different panel by a word that
// may hold '-' and '.', with text, a token, classes and an image held to a
// node's limits.
std::expected<void, std::string> CheckBindings(const ui::Node& node) {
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
      return std::unexpected(what + ": text is too long");
    }
    if (binding.has_image() && !IsContentImage(binding.image())) {
      return std::unexpected(what + ": images come from the game's content");
    }
    if (auto checked = CheckText(what, binding.token(), binding.variables()); !checked) {
      return checked;
    }
    if (auto checked = CheckClasses(what, binding.classes()); !checked) {
      return checked;
    }
  }
  return {};
}

// CheckTimelines returns why a node's timelines cannot be run: they are
// bounded in number, each has its own id and a bounded run of steps, and
// each step's time, measure, classes and sound fit a node's limits.
std::expected<void, std::string> CheckTimelines(const ui::Node& node) {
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
      return std::unexpected(what + ": two timelines share the id");
    }
    if (!ui::TimelineClock_IsValid(timeline.clock())) {
      return std::unexpected(what + ": invalid clock");
    }
    if (timeline.steps_size() > kMaxSteps) {
      return std::unexpected(what + ": too many steps");
    }
    for (const auto& step : timeline.steps()) {
      if (!(step.at() >= 0 && step.at() <= kMaxStepAt)) {
        return std::unexpected(what + ": a step's time is 0 to 60 seconds");
      }
      if (!step.measure().empty() && !IsName(step.measure())) {
        return std::unexpected(what + ": a step names its nodes by their measure");
      }
      if (step.sound().size() > kMaxName || !(step.seconds() >= 0)) {
        return std::unexpected(what + ": a step's sound is a short name and a length");
      }
      if (auto checked = CheckClasses(what, step.classes()); !checked) {
        return checked;
      }
    }
  }
  return {};
}

// CheckInput returns why an input cannot be drawn: it needs a control, an
// entry's placeholder and a dropdown's options are bounded, and a range holds
// one to kMaxHandles handles with distinct names.
std::expected<void, std::string> CheckInput(const ui::Node& node) {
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
std::expected<void, std::string> CheckAbilityDisplay(const ui::Node& node) {
  // The rows fit the players.
  if (node.ability_display_size() > gameinterop::kMaxPlayerSlots) {
    return Refuse(node, "too many ability rows");
  }
  for (const auto& row : node.ability_display()) {
    // Each row names a player as the game's Tab row does.
    if (row.player() >= static_cast<uint32_t>(gameinterop::kMaxPlayerSlots) ||
        row.name().size() > kMaxName ||
        (!row.hero().empty() && (row.hero().size() > kMaxName || !IsWord(row.hero(), "")))) {
      return Refuse(node, "an ability row names a player's slot, a short name and a hero");
    }

    // Each of its abilities shows a picture from the game's content.
    if (row.abilities_size() > kMaxAbilities) {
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

// CheckMinimapMarkers returns why a node's minimap markers or bounds cannot be
// drawn: bounded count, distinct word ids, finite coordinates, content images,
// and bounded sizes and stacking order.
std::expected<void, std::string> CheckMinimapMarkers(const ui::Node& node) {
  if (node.minimap_markers_size() > kMaxMinimapMarkers) {
    return Refuse(node, "too many minimap markers");
  }
  std::unordered_set<std::string_view> seen;
  for (const auto& marker : node.minimap_markers()) {
    if (marker.id().empty() || !IsName(marker.id()) || !seen.insert(marker.id()).second) {
      return Refuse(node, "minimap markers need distinct short ids");
    }
    if (!std::isfinite(marker.x()) || !std::isfinite(marker.y()) ||
        std::abs(marker.x()) > kMaxWorldCoord || std::abs(marker.y()) > kMaxWorldCoord) {
      return Refuse(node, "minimap marker coordinates are out of range");
    }
    if (!marker.image().empty() && !IsContentImage(marker.image())) {
      return Refuse(node, "images come from the game's content");
    }
    if (marker.size() != 0 && (!std::isfinite(marker.size()) || marker.size() < kMinMarkerSize ||
                               marker.size() > kMaxMarkerSize)) {
      return Refuse(node, "minimap marker size is 4 to 128");
    }
    if (marker.z_index() < -kMaxMarkerZ || marker.z_index() > kMaxMarkerZ) {
      return Refuse(node, "minimap marker z_index is out of range");
    }
  }
  if (node.has_minimap_bounds()) {
    const auto& bounds = node.minimap_bounds();
    if (!std::isfinite(bounds.min_x()) || !std::isfinite(bounds.min_y()) ||
        !std::isfinite(bounds.max_x()) || !std::isfinite(bounds.max_y()) ||
        bounds.max_x() <= bounds.min_x() || bounds.max_y() <= bounds.min_y() ||
        std::abs(bounds.min_x()) > kMaxWorldCoord || std::abs(bounds.min_y()) > kMaxWorldCoord ||
        std::abs(bounds.max_x()) > kMaxWorldCoord || std::abs(bounds.max_y()) > kMaxWorldCoord) {
      return Refuse(node, "minimap bounds must be finite and non-empty");
    }
  }
  return {};
}

// CheckTopBarBadge returns why one top-bar portrait badge cannot be drawn.
std::expected<void, std::string> CheckTopBarBadge(const ui::Node& node,
                                                  const ui::TopBarBadge& badge) {
  if (!badge.image().empty() && !IsContentImage(badge.image())) {
    return Refuse(node, "images come from the game's content");
  }
  if (badge.text().size() > kMaxBadgeText) {
    return Refuse(node, "top bar badge text is too long");
  }
  if (badge.size() != 0 && (!std::isfinite(badge.size()) || badge.size() < kMinBadgeSize ||
                            badge.size() > kMaxBadgeSize)) {
    return Refuse(node, "top bar badge size is 8 to 40");
  }
  return {};
}

// CheckTopBarDisplay returns why a node's top-bar portrait overrides cannot be
// drawn: bounded rows, valid player slots, short names, word heroes, content
// images and bounded badges.
std::expected<void, std::string> CheckTopBarDisplay(const ui::Node& node) {
  if (node.top_bar_display_size() > gameinterop::kMaxPlayerSlots) {
    return Refuse(node, "too many top bar rows");
  }
  for (const auto& row : node.top_bar_display()) {
    if (row.player() >= static_cast<uint32_t>(gameinterop::kMaxPlayerSlots) ||
        row.name().size() > kMaxName ||
        (!row.hero().empty() && (row.hero().size() > kMaxName || !IsWord(row.hero(), "")))) {
      return Refuse(node, "a top bar row names a player's slot, a short name and a hero");
    }
    if (!row.portrait().empty() && !IsContentImage(row.portrait())) {
      return Refuse(node, "images come from the game's content");
    }
    const int badge_count = (row.has_badge() ? 1 : 0) + row.badges_size();
    if (badge_count > kMaxTopBarBadges) {
      return Refuse(node, "too many top bar badges");
    }
    if (row.has_badge()) {
      if (auto ok = CheckTopBarBadge(node, row.badge()); !ok) {
        return ok;
      }
    }
    for (const auto& badge : row.badges()) {
      if (auto ok = CheckTopBarBadge(node, badge); !ok) {
        return ok;
      }
    }
  }
  return {};
}

// CheckHudOverrides returns why a node's unsecured-souls readout or custom item
// overrides cannot be drawn.
std::expected<void, std::string> CheckHudOverrides(const ui::Node& node) {
  if (node.has_unsecured_souls() &&
      (node.unsecured_souls() < 0 || node.unsecured_souls() > kMaxUnsecuredSouls)) {
    return Refuse(node, "unsecured souls must be 0 to 100000000");
  }
  if (node.item_display_size() > kMaxItemOverrides) {
    return Refuse(node, "too many item overrides");
  }
  for (const auto& item : node.item_display()) {
    if (!IsWord(item.item(), "")) {
      return Refuse(node, "an item override names a base item");
    }
    if (!item.css_class().empty() && !IsWord(item.css_class(), "-")) {
      return Refuse(node, "an item override css_class is a word");
    }
    if (!item.image().empty() && !IsContentImage(item.image())) {
      return Refuse(node, "images come from the game's content");
    }
    if (item.name().size() > kMaxName || item.description().size() > kMaxText) {
      return Refuse(node, "item override text is too long");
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

// CheckListLimits returns why a list's own numbers and keys cannot be drawn:
// its rows are bounded, its window and its focused row fall inside it, its keys
// are short, and a row's height and template are bounded.
std::expected<void, std::string> CheckListLimits(const ui::Node& node) {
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
  return {};
}

// CheckRowTemplate returns why a list's row template cannot be drawn: it
// holds panels, labels and images with distinct ids, one of them the row's
// own panel, whose children name only template nodes.
std::expected<void, std::string> CheckRowTemplate(const ui::Node& node) {
  // Each part is a node that can be drawn, once a row's field fills its image.
  std::set<std::string_view> ids;
  for (const auto& part : node.list().row()) {
    if (part.kind() != ui::KIND_PANEL && part.kind() != ui::KIND_LABEL &&
        part.kind() != ui::KIND_IMAGE) {
      return Refuse(node, "a list's row holds panels, labels and images");
    }
    if (!ids.insert(part.id()).second) {
      return Refuse(node, "a list's row repeats node " + part.id());
    }
    ui::Node checked = part;
    if (!Placeholder(part.image()).empty()) {
      checked.clear_image();
    }
    if (auto result = CheckNode(checked); !result) {
      return result;
    }
  }

  // The parts form one tree below the row's own panel.
  if (!ids.contains("")) {
    return Refuse(node, "a list's row has a node with an empty id");
  }
  for (const auto& part : node.list().row()) {
    for (const auto& child : part.children()) {
      if (child.empty() || !ids.contains(child)) {
        return Refuse(node, "a list's row names only its own nodes");
      }
    }
  }
  return {};
}

// CheckRows returns why the window of rows a list carries cannot be drawn:
// each row has its own short key and few short fields, and the fields the
// template shows as images hold content.
std::expected<void, std::string> CheckRows(const ui::Node& node) {
  // Name the fields the template shows as images.
  std::vector<std::string_view> images;
  for (const auto& part : node.list().row()) {
    if (const auto field = Placeholder(part.image()); !field.empty()) {
      images.push_back(field);
    }
  }

  // Check each row's key and fields.
  const auto list = "list " + node.id();
  std::set<std::string_view> keys;
  for (const auto& row : node.list().rows()) {
    if (row.key().empty() || row.key().size() > kMaxId) {
      return std::unexpected(list + ": a row's key is 1 to 64 bytes");
    }
    if (!keys.insert(row.key()).second) {
      return std::unexpected(list + " shows row " + row.key() + " twice");
    }
    if (row.fields_size() > kMaxFields) {
      return std::unexpected(list + ": a row holds at most 16 fields");
    }
    for (const auto& [name, value] : row.fields()) {
      if (!IsWord(name, "") || value.size() > kMaxText) {
        return std::unexpected(list + ": a row's field is a word and short text");
      }
      if (std::ranges::contains(images, name) && !value.empty() && !IsContentImage(value)) {
        return std::unexpected(list + ": images come from the game's content");
      }
    }
  }
  return {};
}

// CheckList returns why a list node cannot be drawn, by its limits, its row
// template and the window of rows it carries.
std::expected<void, std::string> CheckList(const ui::Node& node) {
  if ((node.kind() == ui::KIND_LIST) != node.has_list()) {
    return Refuse(node, "a list node holds a list, and only it");
  }
  if (!node.has_list()) {
    return {};
  }
  if (auto checked = CheckListLimits(node); !checked) {
    return checked;
  }
  if (auto checked = CheckRowTemplate(node); !checked) {
    return checked;
  }
  return CheckRows(node);
}

// CheckFields returns why a node's own fields cannot be drawn: its id and
// measure are short names, its text, children and data are bounded, and a
// layout names a file in the mod's addon.
std::expected<void, std::string> CheckFields(const ui::Node& node) {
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
  return {};
}

// CheckStyle returns why a node's looks cannot be drawn: its classes are
// words, a style sheet is a file in the mod's addon, and an image comes from
// the game's content.
std::expected<void, std::string> CheckStyle(const ui::Node& node) {
  if (auto checked = CheckClasses("node " + node.id(), node.classes()); !checked) {
    return checked;
  }
  if (node.sheets_size() > kMaxSheets) {
    return Refuse(node, "too many style sheets");
  }
  for (const auto& sheet : node.sheets()) {
    if (!IsAddonPath(sheet, ".css")) {
      return Refuse(node, "a style sheet is a path ending in .css in the mod's addon");
    }
  }
  if (!node.image().empty() && !IsContentImage(node.image())) {
    return Refuse(node, "images come from the game's content");
  }
  return {};
}

// CheckMenu returns why a node's menu cannot be drawn: only a menu node with
// an id holds one, with a short label and a known mode.
std::expected<void, std::string> CheckMenu(const ui::Node& node) {
  if ((node.kind() == ui::KIND_MENU) != node.has_menu() ||
      (node.has_menu() && (node.id().empty() || node.menu().open_label().size() > kMaxName ||
                           !ui::MenuMode_IsValid(node.menu().mode())))) {
    return Refuse(node, "invalid menu");
  }
  return {};
}

// CheckDocument returns why a node's document form or export cannot be drawn:
// each is a childless node with an id and bounded text.
std::expected<void, std::string> CheckDocument(const ui::Node& node) {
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
  return {};
}

// CheckNodeText returns why a node's localized text cannot be drawn.
std::expected<void, std::string> CheckNodeText(const ui::Node& node) {
  return CheckText("node " + node.id(), node.token(), node.variables());
}

}  // namespace

bool IsName(std::string_view text) {
  return text.size() <= kMaxId && IsWord(text, "-.");
}

std::expected<void, std::string> CheckNode(const ui::Node& node) {
  for (const auto check :
       {CheckFields, CheckStyle, CheckMenu, CheckDocument, CheckNodeText, CheckAbilityDisplay,
        CheckMinimapMarkers, CheckTopBarDisplay, CheckHudOverrides, CheckBindings, CheckList,
        CheckTimelines, CheckInput}) {
    if (auto checked = check(node); !checked) {
      return checked;
    }
  }
  return {};
}

}  // namespace modlock::wasm
