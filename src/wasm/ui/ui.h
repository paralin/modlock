#pragma once

#include <chrono>
#include <cstdint>
#include <expected>
#include <map>
#include <memory>
#include <optional>
#include <set>
#include <string>
#include <string_view>
#include <vector>

#include "src/wasm/ui/ui.pb.h"
#include "wasm/ui/locales.h"
#include "wasm/ui/ui_documents.h"

namespace modlock::wasm {

// UiTrees follows the interface trees one mod shows its players, one tree per
// player slot. It checks each change against the limits a renderer can draw
// and remembers which nodes are buttons and inputs, so only a press on a
// button the player sees, and only a value an input they see can hold, reach
// the mod. When a player leaves, the next change for
// their slot must reset it, so a mod that missed the departure does not send
// the next player a partial tree. It runs on the engine thread.
class UiTrees {
 public:
  // SetLocales attaches the mod's immutable localization catalog for resolving
  // mod-scoped #tokens during Apply and Relocalize. Null or empty disables it.
  void SetLocales(const LocaleCatalog* locales) { locales_ = locales; }

  // Apply checks change and applies it to slot's tree. A change that breaks
  // a limit, or that does not reset a departed player's slot, leaves the
  // tree as it was.
  [[nodiscard]] std::expected<void, std::string> Apply(int32_t slot, const ui::Change& change,
                                                       std::optional<ui::Change>* stamped = nullptr,
                                                       std::string_view language = "en");

  // Relocalize re-projects every node in slot's active tree that carries a
  // mod catalog token for language, returning a non-reset delta or nullopt
  // when no node in slot's tree uses the mod's catalog.
  std::optional<ui::Change> Relocalize(int32_t slot, std::string_view language) const;

  // DocumentControl is the host-issued lifetime of the slot's enabled form.
  uint64_t DocumentControl(int32_t slot) const;

  // DocumentControls lists the form lifetimes to cancel when this mod stops.
  const std::map<int32_t, uint64_t>& DocumentControls() const { return document_controls_; }

  // Document takes one renderer frame only for the current reachable form,
  // and returns the event that ends its submission.
  std::optional<ui::UiDocumentEvent> Document(int32_t slot, std::string_view node,
                                              std::string_view frame, UiDocuments& documents,
                                              UiDocuments::Clock::time_point now);

  // ExpireDocuments ends this mod's submissions that passed their deadline
  // and returns an expiry event for each.
  std::vector<ui::UiDocumentEvent> ExpireDocuments(UiDocuments& documents,
                                                   UiDocuments::Clock::time_point now);

  // IsButton reports whether slot's tree holds a button named node.
  bool IsButton(int32_t slot, std::string_view node) const;

  // GameAction reads a game action's phase as a player's game sends it,
  // "<action> <phase>" with each as its enum's number, and returns the event
  // the mod hears from slot while slot's root follows that action.
  [[nodiscard]] std::expected<ui::UiActionEvent, std::string> GameAction(
      int32_t slot, std::string_view line) const;

  // Overlay reads the stock overlay a player's game reports, its enum's
  // number, and returns the event the mod hears from slot while slot's root
  // follows overlays.
  [[nodiscard]] std::expected<ui::UiOverlayEvent, std::string> Overlay(int32_t slot,
                                                                       std::string_view line) const;

  // Placement reads where a player's game placed the mod's interface, as the
  // game sends it: the screen's width and height, the HUD's x, y, width and
  // height, and then each measured node's name, x, y, width and height, all
  // in layout units and separated by single spaces. A report holds only the
  // boxes that changed, so Placement merges it into what slot reported
  // before and returns the whole placement the mod hears, while slot's root
  // follows placement. It keeps a box only for a name slot's tree measures.
  [[nodiscard]] std::expected<ui::UiPlacementEvent, std::string> Placement(int32_t slot,
                                                                           std::string_view line);

  // kMaxPlacement is the largest distance, in layout units, a report holds.
  static constexpr int32_t kMaxPlacement = 1 << 20;

  // Input checks value, as a player's game sends it, against the input named
  // node in slot's tree and returns the event the mod hears. A text entry's
  // value is its UTF-8 text in unpadded base64url, a slider's a decimal
  // number, a toggle's "1" or "0" and a dropdown's the option's index. Text
  // loses control characters and what passes the entry's length, and a
  // slider's number is clamped to its range and snapped to its step.
  // A slider that opted in to wheel input accepts "wheel:direction:fraction",
  // with direction 1 or -1 and a finite fraction clamped from 0 to 1. A
  // range's value is "range:<phase>:<handle>", with phase 1 for a press, 2
  // for a release and 3 for a cancel; a release adds ":" and every handle's
  // value, comma-separated, each clamped and snapped as a slider's, and is
  // refused when they fall out of order. A list's value is "row:" and the
  // chosen row's key in base64url, refused unless the list's window holds
  // that row or it is the focused row the list holds.
  [[nodiscard]] std::expected<ui::UiInputEvent, std::string> Input(int32_t slot,
                                                                   std::string_view node,
                                                                   std::string_view value) const;

  // Action checks a press a layout's script sent, as a player's game sends
  // it: "<node> <action>" and then the payload's UTF-8 in unpadded
  // base64url, which an empty payload leaves off. It returns the event the
  // mod hears from slot, the player the engine names, while slot's tree shows
  // the layout node and the player keeps under kActionsPerSecond presses a
  // second after a burst of kActionBurst. A name, a payload or a pace past
  // those is refused, and so is every press once the tree is gone. A layout
  // that holds bindings takes only the presses its bindings let through.
  [[nodiscard]] std::expected<ui::UiPressEvent, std::string> Action(
      int32_t slot, std::string_view line, std::chrono::steady_clock::time_point now);

  // kActionPayload is the most bytes of payload a layout's press carries.
  static constexpr size_t kActionPayload = 180;

  // kActionBurst and kActionsPerSecond bound the presses one player's
  // layouts send: a burst, then a steady pace.
  static constexpr double kActionBurst = 8;
  static constexpr double kActionsPerSecond = 4;

  // Window reads the run of a list's rows a player's renderer asks for, as
  // the game sends it: "<node> <first> <count>", decimal, then the key of
  // the row the player has focused, in base64url, when one is. It returns
  // the event the mod hears from slot while slot's tree shows node as a list
  // and count is at most kMaxWindow.
  [[nodiscard]] std::expected<ui::UiWindowEvent, std::string> Window(int32_t slot,
                                                                     std::string_view line) const;

  // kMaxWindow is the most rows one window asks for, and one list node
  // holds.
  static constexpr uint32_t kMaxWindow = 256;

  // kMaxRows bounds the rows a list holds, which its node's total counts,
  // and kMaxListBytes the encoded window rows of all of one tree's lists.
  static constexpr size_t kMaxRows = 20000;
  static constexpr size_t kMaxListBytes = 2 << 20;

  // Drop forgets slot's tree when its player leaves, and reports whether it
  // held any node.
  bool Drop(int32_t slot);

  // Clear forgets every tree and returns the slots that held a node.
  std::vector<int32_t> Clear();

 private:
  // Shown is what the host keeps of one node: its kind, and for an input
  // whether it is disabled and the bounds of the value it holds. length is a
  // text entry's limit in characters, min, max and step a slider's range,
  // options a dropdown's count, wheel a slider's wheel opt-in, and handles a
  // range's handles' names in order.
  struct Shown {
    ui::Kind kind = ui::KIND_PANEL;
    ui::Node::InputCase input = ui::Node::INPUT_NOT_SET;
    bool disabled = false;
    bool wheel = false;
    uint64_t document_control = 0;
    uint64_t last_submission = 0;
    std::shared_ptr<const std::vector<std::string>> children;
    uint32_t length = 0;
    float min = 0;
    float max = 1;
    float step = 0;
    uint32_t options = 0;
    std::vector<std::string> handles;
    // ability_bar is the root's ask for presses on the game's ability bar.
    bool ability_bar = false;
    // game_actions is the root's list of game actions it follows.
    std::vector<ui::GameAction> game_actions;
    // follows_overlay is the root's ask for each change of stock overlay.
    bool follows_overlay = false;
    // follows_placement is the root's ask for each change of its placement.
    bool follows_placement = false;
    // measure is the name the node's bounds are reported by, or empty.
    std::string measure;
    // bound marks a layout that holds bindings, which takes presses only
    // from presses, the panels its bindings let press.
    bool bound = false;
    std::vector<std::string> presses;
    // rows are the keys of a list's window, held_focus its focused key
    // while the list holds that row, and window_bytes the window's encoded
    // size.
    std::vector<std::string> rows;
    std::string held_focus;
    size_t window_bytes = 0;
    // localized_source stores the original node only when it references at
    // least one key in locales_, so Relocalize can re-project on language
    // switch without a WASM round trip.
    std::optional<ui::Node> localized_source;
  };

  // kRoot is the id of the node that holds a tree's others.
  static constexpr std::string_view kRoot = "";

  // Tree is what the host keeps of one player's nodes, by id.
  using Tree = std::map<std::string, Shown, std::less<>>;

  // Keep returns what the host keeps of node.
  static Shown Keep(const ui::Node& node);

  // Changed returns slot's tree with change applied, giving each enabled form
  // in it a new control.
  Tree Changed(int32_t slot, const ui::Change& change) const;

  // CheckTree returns the control of tree's document input, or zero without
  // one, and fails when the tree as a whole breaks a limit.
  static std::expected<uint64_t, std::string> CheckTree(const Tree& tree);

  // Reachable reports whether the root of tree draws the node named id.
  static bool Reachable(const Tree& tree, std::string_view id);

  // Stamp returns change as the renderer takes it, with the controls tree gave
  // its forms and the mod's own tokens in language, or nullopt when the
  // renderer takes it as it is.
  std::optional<ui::Change> Stamp(const ui::Change& change, const Tree& tree,
                                  std::string_view language) const;

  // Localized reports whether node holds a token of the mod's own catalog.
  bool Localized(const ui::Node& node) const;

  // Find returns what slot's tree keeps of the node named node, or null.
  const Shown* Find(int32_t slot, std::string_view node) const;

  // ChooseRow reads the row a player chose in a list, as Input describes.
  static std::expected<ui::UiInputEvent, std::string> ChooseRow(int32_t slot,
                                                                const std::string& name,
                                                                const Shown& shown,
                                                                std::string_view value);

  // ReadValue reads value, as Input describes, into event in the kind the
  // input's control holds. Its error says what the input takes instead.
  static std::expected<void, std::string> ReadValue(const Shown& shown, std::string_view value,
                                                    ui::UiInputEvent& event);

  // ReadWheel reads a slider's wheel step and pointer fraction, as Input
  // describes, after their "wheel:".
  static std::expected<ui::Wheel, std::string> ReadWheel(const Shown& shown,
                                                         std::string_view value);

  // ReadRange reads a range's value, as Input describes, against what the
  // host keeps of the range.
  static std::expected<ui::RangeEvent, std::string> ReadRange(const Shown& shown,
                                                              std::string_view value);

  // SpendPress takes one press from what slot's layouts have left, and reports
  // whether they had one.
  bool SpendPress(int32_t slot, std::chrono::steady_clock::time_point now);

  // trees_ holds each slot's tree.
  std::map<int32_t, Tree> trees_;
  // left_ holds the slots whose player left since their last reset.
  std::set<int32_t> left_;
  std::map<int32_t, uint64_t> document_controls_;

  // Pace is what one player's layouts have left of their presses: the
  // presses they may still send, as of when.
  struct Pace {
    double presses = kActionBurst;
    std::chrono::steady_clock::time_point when;
  };

  // paces_ maps each slot that pressed through a layout to its pace.
  std::map<int32_t, Pace> paces_;

  // Reported is the box of each measured name one player's game reported.
  // The screen and HUD come whole in every report, so only boxes are kept.
  struct Reported {
    std::map<std::string, ui::Bounds, std::less<>> measured;
  };

  // placements_ maps each slot whose game reported a placement to its boxes.
  std::map<int32_t, Reported> placements_;
  // locales_ points to the owning mod's immutable LocaleCatalog, or nullptr.
  const LocaleCatalog* locales_ = nullptr;
};

}  // namespace modlock::wasm
