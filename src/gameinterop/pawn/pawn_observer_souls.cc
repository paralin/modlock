#include <algorithm>
#include <cstdio>
#include <limits>
#include <optional>
#include <utility>

#include "modlock/gameinterop/pawn_observer.h"

namespace modlock::gameinterop {

namespace {

// The ECurrencyType values of a wallet, which index a sample's currencies.
constexpr uint32_t kSouls = 0;
constexpr uint32_t kAbilityPoints = 1;
constexpr uint32_t kAbilityUnlocks = 2;
constexpr uint32_t kUnsecuredSouls = 3;

// What ModifyCurrency records as a change's source: ECheats, or the source
// of the souls a hero loses by dying.
constexpr uint32_t kFromCheats = 7;
constexpr uint32_t kFromDeath = 9;

// Grant changes a wallet by amount as a gain the game cannot refuse. A
// silent one plays no pickup feedback.
void Grant(ModifyCurrency modify, void* pawn, uint32_t currency, int32_t amount,
           bool silent = true) {
  modify(pawn, currency, amount, kFromCheats, silent, true, false, nullptr, nullptr);
}

// Spend takes amount from a wallet as spending does.
void Spend(ModifyCurrency modify, void* pawn, uint32_t currency, int32_t amount,
           bool silent = true) {
  modify(pawn, currency, -amount, kFromCheats, silent, false, true, nullptr, nullptr);
}

// Lose takes amount of one currency from a wallet without booking it as spent.
void LoseCurrency(ModifyCurrency modify, void* pawn, uint32_t currency, int32_t amount) {
  modify(pawn, currency, -amount, kFromDeath, true, false, false, nullptr, nullptr);
}

// Lose takes amount of souls from a wallet as a death does.
void Lose(ModifyCurrency modify, void* pawn, int32_t amount) {
  LoseCurrency(modify, pawn, kSouls, amount);
}

// SamePawn reports whether after is of the player and the pawn of before, and
// has a wallet.
bool SamePawn(const std::optional<PawnObserver::Sample>& after,
              const PawnObserver::Sample& before) {
  return after && after->pawn_handle == before.pawn_handle &&
         after->session_generation == before.session_generation &&
         after->steam_id == before.steam_id && after->currencies;
}

}  // namespace

std::expected<ModifyCurrency, std::string> ResolveModifyCurrency(const ModuleImage& server) {
  auto address = ResolveSignature(server, "pawn.modify-currency");
  if (!address) {
    return std::unexpected(address.error());
  }
  return reinterpret_cast<ModifyCurrency>(*address);
}

std::expected<RequiredSouls, std::string> ResolveRequiredSouls(const ModuleImage& server) {
  auto address = ResolveSignature(server, "pawn.required-souls");
  if (!address) {
    return std::unexpected(address.error());
  }
  return reinterpret_cast<RequiredSouls>(*address);
}

std::expected<PawnObserver::Sample, std::string> PawnObserver::AdjustCurrency(
    int32_t slot, uint32_t currency, int32_t delta, bool silent, ModifyCurrency modify) {
  // Read the wallet and check that it covers a spend.
  auto before = Observe(slot);
  if (!modify || !before || !before->currencies || currency >= before->currencies->size()) {
    return std::unexpected("native wallet unavailable");
  }
  const auto balance = (*before->currencies)[currency];
  if (delta == 0) {
    return *before;
  }
  if (delta < 0 && balance < -delta) {
    return std::unexpected("the wallet holds less than the spend");
  }

  if (delta > 0) {
    Grant(modify, PawnForSlot(slot), currency, delta, silent);
  } else {
    Spend(modify, PawnForSlot(slot), currency, -delta, silent);
  }
  auto after = Observe(slot);
  if (!after || after->pawn_handle != before->pawn_handle || !after->currencies) {
    return std::unexpected("native wallet changed owner during adjustment");
  }

  // Native gain modifiers may scale a grant; a spend must remove exactly delta.
  const auto applied = (*after->currencies)[currency] - balance;
  if (delta > 0 ? applied > 0 : applied == delta) {
    return *after;
  }

  // Put back what a spend removed when it was a different amount.
  if (delta < 0 && applied < 0) {
    Grant(modify, PawnForSlot(slot), currency, -applied);
  } else if (delta < 0 && applied > 0) {
    Spend(modify, PawnForSlot(slot), currency, applied);
  }
  return std::unexpected("native wallet did not apply the adjustment");
}

std::expected<PawnObserver::Sample, std::string> PawnObserver::AdjustUnsecuredSouls(
    int32_t slot, int32_t delta, bool silent, bool keep_total, ModifyCurrency modify) {
  // Read total and unsecured souls and validate bounds before mutating.
  auto before = Observe(slot);
  if (!modify || !before || !before->currencies) {
    return std::unexpected("native wallet unavailable");
  }
  if (delta == 0) {
    return *before;
  }
  const int64_t total = (*before->currencies)[kSouls];
  const int64_t unsecured = (*before->currencies)[kUnsecuredSouls];
  const int64_t change = delta;
  if (change > 0) {
    if (keep_total) {
      if (total - unsecured < change) {
        return std::unexpected("the player holds fewer secured souls than the conversion");
      }
    } else if (total + change > std::numeric_limits<int32_t>::max() ||
               unsecured + change > std::numeric_limits<int32_t>::max()) {
      return std::unexpected("unsecured souls adjustment exceeds integer range");
    }
  } else {
    const int64_t amount = -change;
    if (amount > std::numeric_limits<int32_t>::max()) {
      return std::unexpected("unsecured souls adjustment exceeds integer range");
    }
    if (unsecured < amount) {
      return std::unexpected("the player holds fewer unsecured souls than the removal");
    }
    if (!keep_total && total < amount) {
      return std::unexpected("the player holds fewer souls than the removal");
    }
  }

  // Apply the native currency changes.
  void* const pawn = PawnForSlot(slot);
  if (change > 0) {
    if (!keep_total) {
      Grant(modify, pawn, kSouls, delta, silent);
    }
    Grant(modify, pawn, kUnsecuredSouls, delta, true);
  } else {
    const auto amount = static_cast<int32_t>(-change);
    LoseCurrency(modify, pawn, kUnsecuredSouls, amount);
    if (!keep_total) {
      Spend(modify, pawn, kSouls, amount, silent);
    }
  }

  // Verify the pawn still matches and unsecured souls moved as requested.
  auto after = Observe(slot);
  if (!SamePawn(after, *before)) {
    return std::unexpected("native wallet changed owner during adjustment");
  }
  const int64_t applied = (*after->currencies)[kUnsecuredSouls] - unsecured;
  if (change > 0 ? applied > 0 : applied == change) {
    return *after;
  }
  return std::unexpected("native wallet did not apply the unsecured souls adjustment");
}

std::expected<PawnObserver::Sample, std::string> PawnObserver::HoldLevelSouls(
    int32_t slot, int32_t level, int32_t starting_souls, RequiredSouls required,
    ModifyCurrency modify) {
  // Read the wallet and the thresholds of the level and the next one.
  auto before = Observe(slot);
  if (!required || !modify || !before || !before->currencies || !before->spent_souls ||
      !before->pawn) {
    return std::unexpected("native level progression unavailable");
  }
  void* const pawn = before->pawn;
  const int32_t low = required(pawn, std::max(level, 1));
  const int32_t next = required(pawn, level + 1);
  if (level > 1 && low <= 0) {
    return std::unexpected("the hero's level thresholds are unavailable");
  }

  // The last level has no next threshold: the game clamps it to its own.
  const bool last_level = next <= low;
  const int64_t wallet = (*before->currencies)[kSouls];
  const int64_t worth = wallet + *before->spent_souls - starting_souls;
  if (worth >= low && (last_level || worth < next)) {
    return *before;
  }

  // Move the souls to the level's own amount. A grant adds to the wallet; a
  // loss takes from the wallet first, as a hero loses souls on death, and
  // from the spent souls only for what the wallet cannot cover.
  const int64_t delta = low - worth;
  if (delta > 0) {
    Grant(modify, pawn, kSouls, static_cast<int32_t>(delta));
  } else {
    const int64_t from_wallet = std::min(std::max(wallet, int64_t{0}), -delta);
    if (from_wallet > 0) {
      Lose(modify, pawn, static_cast<int32_t>(from_wallet));
    }
    const int64_t from_spent = -delta - from_wallet;
    if (from_spent > 0 &&
        !RestorePawnSpentSouls(pawn, static_cast<int32_t>(*before->spent_souls - from_spent))) {
      return std::unexpected("the hero's spent souls could not be written");
    }
  }

  // Check that the pawn is the same and its souls now fit the level.
  auto after = Observe(slot);
  if (!after || after->pawn_handle != before->pawn_handle || !after->currencies ||
      !after->spent_souls) {
    return std::unexpected("native wallet changed owner during the level adjustment");
  }
  const int64_t held = (*after->currencies)[kSouls] + *after->spent_souls - starting_souls;
  if (held < low || (!last_level && held >= next)) {
    return std::unexpected("native wallet did not reach the level's souls");
  }
  return *after;
}

std::expected<PawnObserver::Sample, std::string> PawnObserver::PrepareStartingSouls(
    int32_t slot, int32_t souls, ModifyCurrency modify) {
  // A wallet that already holds the starting souls is left alone.
  auto before = Observe(slot);
  if (souls < 0 || !modify || !before || !before->currencies) {
    return std::unexpected("native starting economy unavailable");
  }
  const auto balance = (*before->currencies)[kSouls];
  if (balance >= souls) {
    return *before;
  }
  if (!CurrentAbilitiesForSlot(slot)) {
    return std::unexpected("starting pawn ownership changed");
  }

  // The game's own net worth progression runs on the grant.
  Grant(modify, PawnForSlot(slot), kSouls, souls - balance);
  auto after = Observe(slot);
  if (!SamePawn(after, *before) || (*after->currencies)[kSouls] < souls) {
    return std::unexpected("native starting grant did not retain pawn and balance");
  }
  std::fprintf(stderr, "[modlock] starting souls slot=%d previous=%d granted=%d balance=%d\n", slot,
               balance, souls - balance, (*after->currencies)[kSouls]);
  return *after;
}

std::expected<PawnObserver::Sample, std::string> PawnObserver::ResetStartingSouls(
    int32_t slot, int32_t souls, ModifyCurrency modify, ResetHeroPawn reset) {
  // Check the wallet, and match the player before and after each native call.
  auto before = Observe(slot);
  if (souls < 0 || !modify || !reset || !before || !before->currencies ||
      !CurrentAbilitiesForSlot(slot)) {
    return std::unexpected("native starting economy reset unavailable");
  }
  const auto same_player = [&](const std::optional<Sample>& sample) {
    return SamePawn(sample, *before) && sample->hero_id == before->hero_id &&
           sample->team == before->team;
  };

  // Reset the hero.
  reset(PawnForSlot(slot), true);
  auto sample = Observe(slot);
  if (!same_player(sample) || !CurrentAbilitiesForSlot(slot)) {
    return std::unexpected("native hero reset changed pawn ownership");
  }

  // The reset leaves the game's starting gold in the wallet. To find a level,
  // the game subtracts that gold from the wallet plus the spent souls. Spending
  // only the excess over souls would make that sum zero, which is level 1, so
  // spend all of it and grant souls on top.
  int64_t balance = (*sample->currencies)[kSouls];
  if (balance > souls) {
    Spend(modify, PawnForSlot(slot), kSouls, static_cast<int32_t>(balance));
    balance = 0;
  }

  // Bring the balance to the starting souls.
  const int64_t delta = souls - balance;
  if (delta > INT32_MAX) {
    return std::unexpected("native starting currency adjustment exceeds integer range");
  }

  // Native hero reset and currency mutation own progression recalculation.
  // Dispatch even a zero adjustment so the native currency path still runs.
  Grant(modify, PawnForSlot(slot), kSouls, static_cast<int32_t>(delta));
  sample = Observe(slot);
  if (!same_player(sample) || !CurrentAbilitiesForSlot(slot) ||
      (*sample->currencies)[kSouls] != souls) {
    return std::unexpected("native starting reset did not retain pawn and balance");
  }
  return *sample;
}

std::expected<PawnObserver::Sample, std::string> PawnObserver::PrepareAbilityPoints(
    int32_t slot, ModifyCurrency modify) {
  auto sample = Observe(slot);
  if (!modify || !sample || !sample->currencies || !CurrentAbilitiesForSlot(slot)) {
    return std::unexpected("native ability currency unavailable");
  }
  // Each of the four abilities takes one unlock, and one, two and five points
  // for its three upgrades. The game's own call owns replication and
  // progression.
  constexpr int32_t kAbilities = 4;
  constexpr int32_t kPointsPerAbility = 1 + 2 + 5;
  const std::pair<uint32_t, int32_t> targets[] = {
      {kAbilityPoints, kAbilities * kPointsPerAbility},
      {kAbilityUnlocks, kAbilities},
  };
  for (const auto& [currency, target] : targets) {
    // Grant each currency short of its target and check that it held.
    const int32_t balance = (*sample->currencies)[currency];
    if (balance >= target) {
      continue;
    }
    const auto before = *sample;
    Grant(modify, PawnForSlot(slot), currency, target - balance);
    sample = Observe(slot);
    if (!SamePawn(sample, before) || sample->hero_id != before.hero_id ||
        (*sample->currencies)[currency] < target) {
      return std::unexpected("native ability grant did not retain pawn and balance");
    }
  }
  return *sample;
}

}  // namespace modlock::gameinterop
