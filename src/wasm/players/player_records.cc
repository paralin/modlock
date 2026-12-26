//go:build deps_only

#include "wasm/players/player_records.h"

#include <format>

#include "modlock/gameinterop/connection_tracker.h"
#include "wasm/core/settings.h"

namespace modlock::wasm {

namespace {

// kHandoffLimit is the most bytes of handoff state a mod holds for the game
// or for one player.
constexpr size_t kHandoffLimit = 64 * 1024;

// Declared returns the setting named key that manifest declares.
Result<const settings::Setting*> Declared(const Manifest& manifest, const std::string& key) {
  if (const auto* setting = FindSetting(manifest, key)) {
    return setting;
  }
  return std::unexpected("mod.json declares no setting " + key);
}

}  // namespace

Result<std::string> PlayerRecords::Setting(const settings::PlayerSettingRequest& request) const {
  MODLOCK_TRY(setting, Declared(mod_.build.manifest, request.key()));
  if (const auto steam_id = SteamId(request.player()); steam_id != 0) {
    if (auto kept = mod_.host.settings->Value(mod_.name, steam_id, request.key())) {
      if (auto value = Canonical(**setting, *kept)) {
        return *value;
      }
    }
  }
  return DefaultValue(**setting);
}

Result<> PlayerRecords::SetSetting(const settings::SetPlayerSettingRequest& request) {
  MODLOCK_TRY(setting, Declared(mod_.build.manifest, request.key()));
  const auto canonical = Canonical(**setting, request.value());
  if (!canonical) {
    return std::unexpected(request.value() + " is not a value of setting " + request.key());
  }
  if (const auto steam_id = SteamId(request.player()); steam_id != 0) {
    mod_.host.settings->Store(mod_.name, steam_id, request.key(), *canonical);
  }
  return {};
}

void PlayerRecords::SettingChanged(uint64_t steam_id, std::string_view key,
                                   std::string_view value) {
  // Deliver only a declared value to a running mod.
  const auto* setting = FindSetting(mod_.build.manifest, key);
  const auto canonical =
      mod_.instance && setting && steam_id != 0 ? Canonical(*setting, value) : std::nullopt;
  if (!canonical) {
    return;
  }

  // Tell the mod for each slot the player holds.
  settings::SettingChangedEvent event;
  event.set_key(std::string(key));
  event.set_value(*canonical);
  for (int32_t slot = 0; slot < gameinterop::kMaxPlayerSlots; ++slot) {
    if (SteamId(slot) == steam_id) {
      event.set_player(slot);
      static_cast<void>(mod_.events.SettingChanged(event));
    }
  }
}

Result<> PlayerRecords::AddMetric(const metrics::AddMetricRequest& request) {
  // Count only a declared metric and label, for a player with an account.
  const auto* metric = FindMetric(mod_.build.manifest, request.name());
  if (!metric) {
    return std::unexpected("mod.json declares no metric " + request.name());
  }
  if (!Labeled(*metric, request.label())) {
    return std::unexpected(request.label() + " is not a label of metric " + request.name());
  }
  const auto steam_id = SteamId(request.player());
  if (steam_id == 0) {
    return {};
  }

  // A new player in the slot starts their own totals.
  if (auto found = tallies_.find(request.player());
      found != tallies_.end() && found->second.first != steam_id) {
    HandOn(request.player());
  }
  auto& [account, tally] = tallies_[request.player()];
  account = steam_id;
  tally.Add(*metric, request.label(), request.value());
  return {};
}

Result<> PlayerRecords::Handoff(std::optional<int32_t> slot, std::string text) {
  // Refuse state past the limit, which the mod's memory limit does not cover.
  if (text.size() > kHandoffLimit) {
    return std::unexpected(std::format("handoff state of {} bytes passes the limit of {}",
                                       text.size(), kHandoffLimit));
  }
  if (!slot) {
    handoff_ = std::move(text);
    return {};
  }

  // Hold a player's state with their account.
  if (const auto steam_id = steam_id_(*slot); steam_id == 0 || text.empty()) {
    handoff_players_.erase(*slot);
  } else {
    handoff_players_.insert_or_assign(*slot, std::pair{steam_id, std::move(text)});
  }
  return {};
}

std::string PlayerRecords::HandedOff(std::optional<int32_t> slot) const {
  if (!slot) {
    return handoff_;
  }

  // A player reads only what was handed off for their own account.
  const auto found = handoff_players_.find(*slot);
  return found != handoff_players_.end() && found->second.first == steam_id_(*slot)
             ? found->second.second
             : std::string();
}

void PlayerRecords::Leave(int32_t slot) {
  HandOn(slot);
  handoff_players_.erase(slot);
}

void PlayerRecords::Stop() {
  while (!tallies_.empty()) {
    HandOn(tallies_.begin()->first);
  }
  handoff_.clear();
  handoff_players_.clear();
}

void PlayerRecords::HandOn(int32_t slot) {
  auto taken = tallies_.extract(slot);
  if (taken.empty() || taken.mapped().second.Empty()) {
    return;
  }
  const auto& [steam_id, tally] = taken.mapped();
  if (mod_.host.metrics) {
    mod_.host.metrics->Keep(mod_.name, steam_id, tally.Totals());
  } else {
    mod_.Log("metrics for " + std::to_string(steam_id) + ": " + tally.Text());
  }
}

uint64_t PlayerRecords::SteamId(int32_t slot) {
  const auto state = gameinterop::ConnectionTracker::StateForSlot(slot);
  return state.occupied && !state.is_bot ? state.xuid : 0;
}

}  // namespace modlock::wasm
