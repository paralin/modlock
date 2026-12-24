#pragma once

#include <cstdint>
#include <optional>
#include <string>
#include <string_view>

#include "src/wasm/ui/ui.pb.h"
#include "src/wasm/wasm.pb.h"
#include "try.h"
#include "wasm/core/locales.h"
#include "wasm/runtime/mods.h"
#include "wasm/ui/ui.h"

namespace modlock::wasm {

// UiSession is the interface a mod shows its players. It checks and passes on
// the mod's changes to whoever draws them, and delivers to the mod what the
// players do in it, which reaches the server as console commands their games
// send.
class UiSession {
 public:
  // mod outlives the session.
  explicit UiSession(LoadedMod& mod) : mod_(mod) { trees_.SetLocales(&locales_); }

  // Attach loads the attached build's localization catalogs.
  void Attach();

  // Apply changes the interface the mod shows one player.
  Result<> Apply(const ui::UiRequest& request);

  // Localize resolves a key of the mod's catalogs in the player's language.
  std::string Localize(const LocalizeRequest& request) const;

  // Relocalize redraws the player's interface in language.
  void Relocalize(int32_t slot, std::string_view language);

  // Command takes a console line that the interface of the player in slot sent,
  // "<command> <mod> <what happened>". It reports whether the line named this
  // mod's build, or nothing when no interface sent it. An event the mod's
  // interface could not have sent is logged and dropped.
  std::optional<bool> Command(int32_t slot, std::string_view line);

  // Expire tells the mod about each of its documents that ran out of time.
  void Expire();

  // Drop forgets the player's interface, and resets what observers drew of
  // it.
  void Drop(int32_t slot);

  // Clear does the same for every player, as the instance stops.
  void Clear();

 private:
  // Each of these delivers one thing the player did, from the rest of its
  // command's line, or says why the mod's interface could not have sent it.
  Result<> Press(int32_t slot, std::string_view node);
  Result<> Input(int32_t slot, std::string_view line);
  Result<> Action(int32_t slot, std::string_view line);

  // Deliver reads the line with Read and sends the event it describes with
  // Send.
  template <auto Read, auto Send>
  Result<> Deliver(int32_t slot, std::string_view line);

  // Show passes change on to the observers, which draw it.
  void Show(int32_t slot, const ui::Change& change) {
    mod_.Tell(&WasmHostObserver::Ui, slot, change);
  }

  LoadedMod& mod_;
  // locales_ holds the running build's optional locales/*.json catalogs.
  LocaleCatalog locales_;
  // trees_ follows the interface the running instance shows each player.
  UiTrees trees_;
};

}  // namespace modlock::wasm
