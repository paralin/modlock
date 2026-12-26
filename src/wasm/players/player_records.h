#pragma once

#include <cstdint>
#include <functional>
#include <map>
#include <optional>
#include <string>
#include <string_view>
#include <utility>

#include "src/wasm/metrics/metrics.pb.h"
#include "src/wasm/settings/settings.pb.h"
#include "try.h"
#include "wasm/core/metrics.h"
#include "wasm/runtime/mods.h"

namespace modlock::wasm {

// PlayerRecords is what a mod keeps about its players across reloads: their
// settings, which the host's keeper holds, their metric totals, and the state
// a build hands the next one. Each record belongs to the account in the slot,
// so a bot keeps none and a new player in the slot starts their own.
class PlayerRecords {
 public:
  // mod outlives the records.
  explicit PlayerRecords(LoadedMod& mod, std::function<uint64_t(int32_t)> steam_id = SteamId)
      : mod_(mod), steam_id_(std::move(steam_id)) {}

  // Setting returns the player's value of a declared setting: the kept value
  // while the manifest still accepts it, and the default otherwise.
  Result<std::string> Setting(const settings::PlayerSettingRequest& request) const;

  // SetSetting keeps the player's new value of a declared setting.
  Result<> SetSetting(const settings::SetPlayerSettingRequest& request);

  // SettingChanged tells a running mod of a setting a player changed outside
  // it, when the player is in the game and the manifest accepts the value.
  void SettingChanged(uint64_t steam_id, std::string_view key, std::string_view value);

  // AddMetric adds to the player's total of a declared metric.
  Result<> AddMetric(const metrics::AddMetricRequest& request);

  // Handoff replaces the handoff state for the game, or for the player in
  // slot when slot is set: what the running build hands the next one. It
  // outlives instances, so a reload reads it back, but lives only in memory:
  // it ends when the mod stops or, for a player's, when the player leaves.
  Result<> Handoff(std::optional<int32_t> slot, std::string text);

  // HandedOff returns the handoff state for the game, or for the player in
  // slot when slot is set, or empty.
  std::string HandedOff(std::optional<int32_t> slot) const;

  // Leave hands on the player's metric totals and drops their handoff state.
  void Leave(int32_t slot);

  // Stop does the same for every player and the game, as the mod stops.
  void Stop();

 private:
  // SteamId returns the account of the player in slot, or zero for a bot or
  // an empty slot.
  static uint64_t SteamId(int32_t slot);

  // HandOn hands the player's metric totals to the host's metrics, or logs
  // them, and forgets them.
  void HandOn(int32_t slot);

  LoadedMod& mod_;
  std::function<uint64_t(int32_t)> steam_id_;
  // tallies_ holds each player's metric totals by slot, with the account they
  // belong to.
  std::map<int32_t, std::pair<uint64_t, Tally>> tallies_;
  // handoff_ is the game's handoff state, and handoff_players_ each player's
  // by slot, with the account it belongs to.
  std::string handoff_;
  std::map<int32_t, std::pair<uint64_t, std::string>> handoff_players_;
};

}  // namespace modlock::wasm
